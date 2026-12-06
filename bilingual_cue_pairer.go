package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// Errors reported while loading subtitle tracks, planning pairs and committing
// merged display lines.
var (
	ErrInvalidCue        = errors.New("invalid cue")
	ErrDuplicateCue      = errors.New("duplicate cue id")
	ErrTrackNotReady     = errors.New("subtitle track not loaded")
	ErrInvalidThreshold  = errors.New("invalid overlap threshold")
	ErrBatchLimit        = errors.New("invalid batch limit")
	ErrEmptyPlan         = errors.New("empty pairing plan")
	ErrPlanConflict      = errors.New("pairing plan conflict")
	ErrNothingToRollback = errors.New("nothing to roll back")
	ErrBadSnapshot       = errors.New("malformed pairing snapshot")
)

const (
	snapshotVersion = 1
	snapshotMagic   = "gsb-bilingual-cue-pairer-snapshot"
)

// Cue is one subtitle entry on a track. Frames are half-open: the entry covers
// StartFrame up to but not including EndFrame.
type Cue struct {
	ID         string
	StartFrame int
	EndFrame   int
	Text       string
}

// Pairing is one bound primary/secondary cue pair. The merged line keeps the
// primary window and drops the secondary frames outside it.
type Pairing struct {
	PrimaryID     string
	SecondaryID   string
	Overlap       float64
	CroppedFrames int
	MergedText    string
}

// MergedLine is one display line. Source is "merged" for a bound pair and
// "primary" for every standalone line; PrimaryID or SecondaryID identifies
// the track that owns that line.
type MergedLine struct {
	PrimaryID   string
	SecondaryID string
	Source      string
	StartFrame  int
	EndFrame    int
	Text        string
}

// PairerConfig carries the minimum overlap ratio and the per-batch pairing
// budget. A non-positive MaxBatch means no configured reduction.
type PairerConfig struct {
	MinOverlap float64
	MaxBatch   int
}

// PairStats reports track sizes and committed pairing counts.
type PairStats struct {
	Primary   int
	Secondary int
	Committed int
	Unpaired  int
	Batches   int
}

type snapshotPayload struct {
	Magic           string       `json:"magic"`
	Version         int          `json:"version"`
	Config          PairerConfig `json:"config"`
	PrimaryLoaded   bool         `json:"primary_loaded"`
	SecondaryLoaded bool         `json:"secondary_loaded"`
	Primary         []Cue        `json:"primary"`
	Secondary       []Cue        `json:"secondary"`
	Committed       []Pairing    `json:"committed"`
	Batches         [][]Pairing  `json:"batches"`
}

type restoredSnapshot struct {
	cfg             PairerConfig
	primaryLoaded   bool
	secondaryLoaded bool
	primary         []Cue
	secondary       []Cue
	committed       map[string]Pairing
	batches         [][]Pairing
}

// BilingualCuePairer owns both subtitle tracks, the committed one-to-one
// pairings and the batch history used to roll back the last commit.
type BilingualCuePairer struct {
	cfg             PairerConfig
	primaryLoaded   bool
	secondaryLoaded bool
	primary         []Cue
	secondary       []Cue
	committed       map[string]Pairing
	batches         [][]Pairing
	mu              sync.Mutex
}

// NewBilingualCuePairer builds an empty pairer with the given limits.
func NewBilingualCuePairer(cfg PairerConfig) *BilingualCuePairer {
	return &BilingualCuePairer{
		cfg:       cfg,
		committed: make(map[string]Pairing),
	}
}

// Config returns the limits the pairer was built with.
func (p *BilingualCuePairer) Config() PairerConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// LoadPrimary replaces the primary subtitle track after validating its cues.
func (p *BilingualCuePairer) LoadPrimary(cues []Cue) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateCues(cues); err != nil {
		return err
	}
	p.primary = cloneCues(cues)
	p.primaryLoaded = true
	return nil
}

// LoadSecondary replaces the secondary subtitle track after validating its cues.
func (p *BilingualCuePairer) LoadSecondary(cues []Cue) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateCues(cues); err != nil {
		return err
	}
	p.secondary = cloneCues(cues)
	p.secondaryLoaded = true
	return nil
}

// PlanBatch returns the next batch of candidate pairings without changing any
// committed pairing.
func (p *BilingualCuePairer) PlanBatch(limit int) ([]Pairing, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.primaryLoaded || !p.secondaryLoaded {
		return nil, ErrTrackNotReady
	}
	if limit <= 0 {
		return nil, ErrBatchLimit
	}
	if !validThreshold(p.cfg.MinOverlap) {
		return nil, ErrInvalidThreshold
	}

	batchSize := limit
	if p.cfg.MaxBatch > 0 && p.cfg.MaxBatch < batchSize {
		batchSize = p.cfg.MaxBatch
	}

	boundSecondary := p.boundSecondaryIDsLocked()
	candidates := make([]Pairing, 0)
	for _, primary := range p.primary {
		if _, bound := p.committed[primary.ID]; bound {
			continue
		}
		for _, secondary := range p.secondary {
			if _, bound := boundSecondary[secondary.ID]; bound {
				continue
			}
			pairing := makePairing(primary, secondary)
			if pairing.Overlap < p.cfg.MinOverlap {
				continue
			}
			candidates = append(candidates, pairing)
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Overlap != candidates[j].Overlap {
			return candidates[i].Overlap > candidates[j].Overlap
		}
		if candidates[i].PrimaryID != candidates[j].PrimaryID {
			return candidates[i].PrimaryID < candidates[j].PrimaryID
		}
		return candidates[i].SecondaryID < candidates[j].SecondaryID
	})

	plan := make([]Pairing, 0, min(batchSize, len(candidates)))
	usedPrimary := make(map[string]struct{})
	usedSecondary := make(map[string]struct{})
	for _, candidate := range candidates {
		if len(plan) == batchSize {
			break
		}
		if _, used := usedPrimary[candidate.PrimaryID]; used {
			continue
		}
		if _, used := usedSecondary[candidate.SecondaryID]; used {
			continue
		}
		usedPrimary[candidate.PrimaryID] = struct{}{}
		usedSecondary[candidate.SecondaryID] = struct{}{}
		plan = append(plan, candidate)
	}
	return plan, nil
}

// Commit applies one complete pairing batch atomically.
func (p *BilingualCuePairer) Commit(plan []Pairing) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(plan) == 0 {
		return ErrEmptyPlan
	}

	primaryByID := make(map[string]Cue, len(p.primary))
	for _, cue := range p.primary {
		primaryByID[cue.ID] = cue
	}
	secondaryByID := make(map[string]Cue, len(p.secondary))
	for _, cue := range p.secondary {
		secondaryByID[cue.ID] = cue
	}
	boundSecondary := p.boundSecondaryIDsLocked()

	committedBatch := make([]Pairing, 0, len(plan))
	seenPrimary := make(map[string]struct{}, len(plan))
	seenSecondary := make(map[string]struct{}, len(plan))

	for _, item := range plan {
		primary, primaryExists := primaryByID[item.PrimaryID]
		if !primaryExists {
			return ErrPlanConflict
		}
		secondary, secondaryExists := secondaryByID[item.SecondaryID]
		if !secondaryExists {
			return ErrPlanConflict
		}
		if _, bound := p.committed[primary.ID]; bound {
			return ErrPlanConflict
		}
		if _, bound := boundSecondary[secondary.ID]; bound {
			return ErrPlanConflict
		}
		if _, duplicate := seenPrimary[primary.ID]; duplicate {
			return ErrPlanConflict
		}
		if _, duplicate := seenSecondary[secondary.ID]; duplicate {
			return ErrPlanConflict
		}

		seenPrimary[primary.ID] = struct{}{}
		seenSecondary[secondary.ID] = struct{}{}
		committedBatch = append(committedBatch, makePairing(primary, secondary))
	}

	batch := clonePairings(committedBatch)
	for _, pairing := range batch {
		p.committed[pairing.PrimaryID] = pairing
	}
	p.batches = append(p.batches, batch)
	return nil
}

// Rollback removes the most recently committed batch.
func (p *BilingualCuePairer) Rollback() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.batches) == 0 {
		return ErrNothingToRollback
	}

	lastIndex := len(p.batches) - 1
	lastBatch := p.batches[lastIndex]
	p.batches[lastIndex] = nil
	p.batches = p.batches[:lastIndex]

	for _, pairing := range lastBatch {
		delete(p.committed, pairing.PrimaryID)
	}
	return nil
}

// MergedLines returns every display line in frame order.
func (p *BilingualCuePairer) MergedLines() []MergedLine {
	p.mu.Lock()
	defer p.mu.Unlock()

	boundSecondary := p.boundSecondaryIDsLocked()
	lines := make([]MergedLine, 0, len(p.primary)+len(p.secondary))

	for _, primary := range p.primary {
		if pairing, committed := p.committed[primary.ID]; committed {
			lines = append(lines, MergedLine{
				PrimaryID:   primary.ID,
				SecondaryID: pairing.SecondaryID,
				Source:      "merged",
				StartFrame:  primary.StartFrame,
				EndFrame:    primary.EndFrame,
				Text:        pairing.MergedText,
			})
			continue
		}
		lines = append(lines, MergedLine{
			PrimaryID:  primary.ID,
			Source:     "primary",
			StartFrame: primary.StartFrame,
			EndFrame:   primary.EndFrame,
			Text:       primary.Text,
		})
	}

	for _, secondary := range p.secondary {
		if _, bound := boundSecondary[secondary.ID]; bound {
			continue
		}
		lines = append(lines, MergedLine{
			SecondaryID: secondary.ID,
			Source:      "primary",
			StartFrame:  secondary.StartFrame,
			EndFrame:    secondary.EndFrame,
			Text:        secondary.Text,
		})
	}

	sort.SliceStable(lines, func(i, j int) bool {
		if lines[i].StartFrame != lines[j].StartFrame {
			return lines[i].StartFrame < lines[j].StartFrame
		}
		return displayLineID(lines[i]) < displayLineID(lines[j])
	})
	return lines
}

// PairingOf returns the committed pairing of one primary cue.
func (p *BilingualCuePairer) PairingOf(primaryID string) (Pairing, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pairing, ok := p.committed[primaryID]
	return pairing, ok
}

// Stats reports track sizes, committed pairings and batch count.
func (p *BilingualCuePairer) Stats() PairStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	boundSecondary := p.boundSecondaryIDsLocked()
	unpaired := 0
	for _, primary := range p.primary {
		if _, committed := p.committed[primary.ID]; !committed {
			unpaired++
		}
	}
	for _, secondary := range p.secondary {
		if _, bound := boundSecondary[secondary.ID]; !bound {
			unpaired++
		}
	}

	return PairStats{
		Primary:   len(p.primary),
		Secondary: len(p.secondary),
		Committed: len(p.committed),
		Unpaired:  unpaired,
		Batches:   len(p.batches),
	}
}

// Snapshot exports both tracks, committed pairings and batch history.
func (p *BilingualCuePairer) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	payload := snapshotPayload{
		Magic:           snapshotMagic,
		Version:         snapshotVersion,
		Config:          p.cfg,
		PrimaryLoaded:   p.primaryLoaded,
		SecondaryLoaded: p.secondaryLoaded,
		Primary:         cloneCues(p.primary),
		Secondary:       cloneCues(p.secondary),
		Committed:       make([]Pairing, 0, len(p.committed)),
		Batches:         cloneBatches(p.batches),
	}
	for _, pairing := range p.committed {
		payload.Committed = append(payload.Committed, pairing)
	}
	sort.Slice(payload.Committed, func(i, j int) bool {
		return payload.Committed[i].PrimaryID < payload.Committed[j].PrimaryID
	})

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole pairer state from a snapshot.
func (p *BilingualCuePairer) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = state.cfg
	p.primaryLoaded = state.primaryLoaded
	p.secondaryLoaded = state.secondaryLoaded
	p.primary = state.primary
	p.secondary = state.secondary
	p.committed = state.committed
	p.batches = state.batches
	return nil
}

func validateCues(cues []Cue) error {
	seen := make(map[string]struct{}, len(cues))
	for _, cue := range cues {
		if cue.ID == "" || cue.StartFrame < 0 || cue.EndFrame <= cue.StartFrame {
			return ErrInvalidCue
		}
		if _, duplicate := seen[cue.ID]; duplicate {
			return ErrDuplicateCue
		}
		seen[cue.ID] = struct{}{}
	}
	return nil
}

func cloneCues(cues []Cue) []Cue {
	cloned := make([]Cue, len(cues))
	copy(cloned, cues)
	return cloned
}

func clonePairings(pairings []Pairing) []Pairing {
	cloned := make([]Pairing, len(pairings))
	copy(cloned, pairings)
	return cloned
}

func cloneBatches(batches [][]Pairing) [][]Pairing {
	cloned := make([][]Pairing, len(batches))
	for index, batch := range batches {
		cloned[index] = clonePairings(batch)
	}
	return cloned
}

func validThreshold(threshold float64) bool {
	return !math.IsNaN(threshold) && threshold >= 0 && threshold <= 1
}

func frameIntersection(primary, secondary Cue) int {
	start := max(primary.StartFrame, secondary.StartFrame)
	end := min(primary.EndFrame, secondary.EndFrame)
	if end <= start {
		return 0
	}
	return end - start
}

func makePairing(primary, secondary Cue) Pairing {
	intersection := frameIntersection(primary, secondary)
	primaryDuration := primary.EndFrame - primary.StartFrame
	secondaryDuration := secondary.EndFrame - secondary.StartFrame
	shorterDuration := min(primaryDuration, secondaryDuration)

	overlap := 1.0
	if intersection < shorterDuration {
		overlap = float64(intersection) / float64(shorterDuration)
	}

	return Pairing{
		PrimaryID:     primary.ID,
		SecondaryID:   secondary.ID,
		Overlap:       overlap,
		CroppedFrames: secondaryDuration - intersection,
		MergedText:    primary.Text + "\n" + secondary.Text,
	}
}

func (p *BilingualCuePairer) boundSecondaryIDsLocked() map[string]string {
	bound := make(map[string]string, len(p.committed))
	for primaryID, pairing := range p.committed {
		bound[pairing.SecondaryID] = primaryID
	}
	return bound
}

func displayLineID(line MergedLine) string {
	if line.PrimaryID != "" {
		return line.PrimaryID
	}
	return line.SecondaryID
}

func decodeSnapshot(data []byte) (*restoredSnapshot, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic {
		return nil, ErrBadSnapshot
	}
	if err := validateCues(payload.Primary); err != nil {
		return nil, ErrBadSnapshot
	}
	if err := validateCues(payload.Secondary); err != nil {
		return nil, ErrBadSnapshot
	}

	primaryByID := make(map[string]Cue, len(payload.Primary))
	for _, cue := range payload.Primary {
		primaryByID[cue.ID] = cue
	}
	secondaryByID := make(map[string]Cue, len(payload.Secondary))
	for _, cue := range payload.Secondary {
		secondaryByID[cue.ID] = cue
	}

	committed := make(map[string]Pairing, len(payload.Committed))
	committedSecondary := make(map[string]struct{}, len(payload.Committed))
	for _, item := range payload.Committed {
		primary, primaryExists := primaryByID[item.PrimaryID]
		if !primaryExists {
			return nil, ErrBadSnapshot
		}
		secondary, secondaryExists := secondaryByID[item.SecondaryID]
		if !secondaryExists {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := committed[item.PrimaryID]; duplicate {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := committedSecondary[item.SecondaryID]; duplicate {
			return nil, ErrBadSnapshot
		}
		pairing := makePairing(primary, secondary)
		committed[pairing.PrimaryID] = pairing
		committedSecondary[pairing.SecondaryID] = struct{}{}
	}

	batches := make([][]Pairing, 0, len(payload.Batches))
	batchPrimaryIDs := make(map[string]struct{})
	batchSecondaryIDs := make(map[string]struct{})
	for _, rawBatch := range payload.Batches {
		if len(rawBatch) == 0 {
			return nil, ErrBadSnapshot
		}
		batch := make([]Pairing, 0, len(rawBatch))
		seenPrimary := make(map[string]struct{}, len(rawBatch))
		seenSecondary := make(map[string]struct{}, len(rawBatch))
		for _, item := range rawBatch {
			primary, primaryExists := primaryByID[item.PrimaryID]
			if !primaryExists {
				return nil, ErrBadSnapshot
			}
			secondary, secondaryExists := secondaryByID[item.SecondaryID]
			if !secondaryExists {
				return nil, ErrBadSnapshot
			}
			pairing := makePairing(primary, secondary)
			current, committedPair := committed[pairing.PrimaryID]
			if !committedPair || current.SecondaryID != pairing.SecondaryID {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := seenPrimary[pairing.PrimaryID]; duplicate {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := seenSecondary[pairing.SecondaryID]; duplicate {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := batchPrimaryIDs[pairing.PrimaryID]; duplicate {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := batchSecondaryIDs[pairing.SecondaryID]; duplicate {
				return nil, ErrBadSnapshot
			}
			seenPrimary[pairing.PrimaryID] = struct{}{}
			seenSecondary[pairing.SecondaryID] = struct{}{}
			batchPrimaryIDs[pairing.PrimaryID] = struct{}{}
			batchSecondaryIDs[pairing.SecondaryID] = struct{}{}
			batch = append(batch, pairing)
		}
		batches = append(batches, batch)
	}

	if len(batchPrimaryIDs) != len(committed) || len(batchSecondaryIDs) != len(committed) {
		return nil, ErrBadSnapshot
	}

	return &restoredSnapshot{
		cfg:             payload.Config,
		primaryLoaded:   payload.PrimaryLoaded,
		secondaryLoaded: payload.SecondaryLoaded,
		primary:         cloneCues(payload.Primary),
		secondary:       cloneCues(payload.Secondary),
		committed:       committed,
		batches:         batches,
	}, nil
}

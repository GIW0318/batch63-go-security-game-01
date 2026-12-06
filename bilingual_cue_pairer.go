package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// MergedLine is one display line: a merged pair, a primary-only line or a
// secondary-only line.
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

// BilingualCuePairer owns both subtitle tracks, the committed one-to-one
// pairings and the batch history used to roll back the last commit.
type BilingualCuePairer struct {
	cfg        PairerConfig
	primary    []Cue
	secondary  []Cue
	committed  map[string]Pairing
	batches    [][]string
	batchCount int
	mu         sync.Mutex
}

// NewBilingualCuePairer builds an empty pairer with the given limits.
func NewBilingualCuePairer(cfg PairerConfig) *BilingualCuePairer {
	return &BilingualCuePairer{cfg: cfg, committed: make(map[string]Pairing)}
}

// Config returns the limits the pairer was built with.
func (p *BilingualCuePairer) Config() PairerConfig {
	return p.cfg
}

// LoadPrimary replaces the primary subtitle track after validating its cues.
func (p *BilingualCuePairer) LoadPrimary(cues []Cue) error {
	return errNotImplemented
}

// LoadSecondary replaces the secondary subtitle track after validating its
// cues.
func (p *BilingualCuePairer) LoadSecondary(cues []Cue) error {
	return errNotImplemented
}

// PlanBatch returns the next batch of candidate pairings without changing any
// committed pairing.
func (p *BilingualCuePairer) PlanBatch(limit int) ([]Pairing, error) {
	return nil, errNotImplemented
}

// Commit applies one complete pairing batch atomically.
func (p *BilingualCuePairer) Commit(plan []Pairing) error {
	return errNotImplemented
}

// Rollback removes the most recently committed batch.
func (p *BilingualCuePairer) Rollback() error {
	return errNotImplemented
}

// MergedLines returns every display line in frame order.
func (p *BilingualCuePairer) MergedLines() []MergedLine {
	return nil
}

// PairingOf returns the committed pairing of one primary cue.
func (p *BilingualCuePairer) PairingOf(primaryID string) (Pairing, bool) {
	return Pairing{}, false
}

// Stats reports track sizes, committed pairings and batch count.
func (p *BilingualCuePairer) Stats() PairStats {
	return PairStats{}
}

// Snapshot exports both tracks, committed pairings and batch history.
func (p *BilingualCuePairer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole pairer state from a snapshot.
func (p *BilingualCuePairer) Restore(data []byte) error {
	return errNotImplemented
}

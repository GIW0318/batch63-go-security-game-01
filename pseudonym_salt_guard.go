package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while managing datasets, salt generations and pseudonyms.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrDatasetExists        = errors.New("dataset already exists")
	ErrDatasetNotFound      = errors.New("dataset not found")
	ErrMappingLimit         = errors.New("dataset mapping limit reached")
	ErrGenerationLimit      = errors.New("salt generation limit reached")
	ErrBatchTooLarge        = errors.New("pseudonym batch too large")
	ErrNoPreviousGeneration = errors.New("no previous generation is readable")
	ErrCollision            = errors.New("pseudonym collision")
	ErrBadSnapshot          = errors.New("malformed pseudonym snapshot")
)

// PseudonymConfig carries the bounds applied to one guard. A non-positive
// bound means that the corresponding dimension is unlimited.
type PseudonymConfig struct {
	MaxMappingsPerDataset int
	MaxSaltGenerations    int
	MaxBatchSize          int
}

// PseudonymMapping is one stored pseudonym. The raw subject identifier is
// never part of a mapping; the store is keyed by the derived value only.
type PseudonymMapping struct {
	Dataset    string
	Pseudonym  string
	Generation int
	Retired    bool
}

// SaltGeneration describes the readable generations of one dataset. State is
// "current" or "dual"; Readable lists the readable generations in ascending
// order.
type SaltGeneration struct {
	Dataset  string
	Current  int
	Readable []int
	State    string
}

// PseudonymBatch is one batch of subjects resolved inside one dataset.
type PseudonymBatch struct {
	Dataset  string
	Subjects []string
}

// BatchResult reports one batch outcome. Duplicates counts repeated subjects
// and Rejected counts empty subject entries.
type BatchResult struct {
	Mappings   []PseudonymMapping
	Duplicates int
	Rejected   int
}

// PseudonymStats is the cumulative accounting kept by the guard.
type PseudonymStats struct {
	Datasets    int
	Mappings    int
	Retired     int
	Generations int
}

const (
	derivationDomain  = "gsb/batch63-go-safety-other-01/pseudonym-salt-guard/v1"
	fingerprintDomain = derivationDomain + "/subject-fingerprint"
	snapshotFormat    = "pseudonym-salt-guard-snapshot"
	snapshotVersion   = 1
)

// storedMapping is the internal record. The map is keyed by the derived
// pseudonym; subjectKey is a one-way digest used only to tell an idempotent
// repeat of the same subject apart from a genuine cross-subject collision.
// The raw subject identifier is never stored.
type storedMapping struct {
	PseudonymMapping
	subjectKey string
}

type generationRecord struct {
	Number  int
	Retired bool
}

type datasetState struct {
	name        string
	current     int
	previous    int
	generations map[int]*generationRecord
	mappings    map[string]*storedMapping
}

// PseudonymSaltGuard derives one pseudonym per subject, dataset and salt
// generation. The derivation is deterministic: the same subject inside the
// same dataset and generation always produces the same pseudonym, while the
// same subject in another dataset produces an unrelated pseudonym. Rotating a
// salt creates the next generation in dual state: new writes use the current
// generation and the previous generation stays readable. Retiring the previous
// generation marks its mappings retired. Collision detection happens before a
// mapping is written and covers every stored generation.
type PseudonymSaltGuard struct {
	cfg      PseudonymConfig
	mu       sync.Mutex
	datasets map[string]*datasetState
	stats    PseudonymStats
}

// NewPseudonymSaltGuard builds an empty guard with the given bounds.
func NewPseudonymSaltGuard(cfg PseudonymConfig) *PseudonymSaltGuard {
	return &PseudonymSaltGuard{
		cfg:      cfg,
		datasets: make(map[string]*datasetState),
	}
}

// Config returns the bounds the guard was built with.
func (g *PseudonymSaltGuard) Config() PseudonymConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// CreateDataset registers one dataset with its first salt generation, which is
// numbered 1.
func (g *PseudonymSaltGuard) CreateDataset(dataset string) error {
	if !isNonBlank(dataset) {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.datasets == nil {
		g.datasets = make(map[string]*datasetState)
	}
	if _, exists := g.datasets[dataset]; exists {
		return ErrDatasetExists
	}
	g.datasets[dataset] = &datasetState{
		name:        dataset,
		current:     1,
		previous:    0,
		generations: map[int]*generationRecord{1: {Number: 1}},
		mappings:    make(map[string]*storedMapping),
	}
	g.stats.Datasets++
	g.stats.Generations++
	return nil
}

// RotateSalt starts the next salt generation in dual state and returns it.
func (g *PseudonymSaltGuard) RotateSalt(dataset string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ds, err := g.lockedDataset(dataset)
	if err != nil {
		return 0, err
	}
	next := ds.current + 1
	if g.cfg.MaxSaltGenerations > 0 && next > g.cfg.MaxSaltGenerations {
		return 0, ErrGenerationLimit
	}
	// The former current generation becomes the readable previous side of the
	// dual-generation window. Earlier generations stay in storage (and keep
	// their retirement markers) for collision coverage and Lookup.
	ds.previous = ds.current
	ds.current = next
	if ds.generations == nil {
		ds.generations = make(map[int]*generationRecord)
	}
	ds.generations[next] = &generationRecord{Number: next}
	g.stats.Generations++
	return next, nil
}

// RetireGeneration retires the previous readable generation of a dataset in
// dual state and marks every mapping of that generation retired.
func (g *PseudonymSaltGuard) RetireGeneration(dataset string, generation int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	ds, err := g.lockedDataset(dataset)
	if err != nil {
		return err
	}
	if ds.previous == 0 || generation != ds.previous {
		return ErrInvalidRequest
	}
	for _, record := range ds.mappings {
		if record.Generation == generation && !record.Retired {
			record.Retired = true
			g.stats.Retired++
		}
	}
	if gen, ok := ds.generations[generation]; ok {
		gen.Retired = true
	}
	ds.previous = 0
	return nil
}

// GenerationState reports the readable generations of one dataset.
func (g *PseudonymSaltGuard) GenerationState(dataset string) (SaltGeneration, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ds, err := g.lockedDataset(dataset)
	if err != nil {
		return SaltGeneration{}, err
	}
	readable := make([]int, 0, 2)
	state := "current"
	if ds.previous != 0 {
		readable = append(readable, ds.previous, ds.current)
		state = "dual"
	} else {
		readable = append(readable, ds.current)
	}
	return SaltGeneration{
		Dataset:  ds.name,
		Current:  ds.current,
		Readable: readable,
		State:    state,
	}, nil
}

// Resolve returns the pseudonym of one subject in the current generation,
// creating the mapping when needed. The raw subject is used only for the
// derivation and is never stored.
func (g *PseudonymSaltGuard) Resolve(dataset, subject string) (PseudonymMapping, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ds, err := g.lockedDataset(dataset)
	if err != nil {
		return PseudonymMapping{}, err
	}
	if !isNonBlank(subject) {
		return PseudonymMapping{}, ErrInvalidRequest
	}
	plan, err := g.planResolve(ds, ds.current, subject)
	if err != nil {
		return PseudonymMapping{}, err
	}
	if plan.existing != nil {
		return plan.existing.PseudonymMapping, nil
	}
	if !g.withinMappingBudget(ds, 1) {
		return PseudonymMapping{}, ErrMappingLimit
	}
	return g.commitInsert(ds, plan), nil
}

// ResolveBoth returns the previous-generation and current-generation mappings
// of one subject in dual state, creating whichever mapping is missing.
func (g *PseudonymSaltGuard) ResolveBoth(dataset, subject string) (PseudonymMapping, PseudonymMapping, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ds, err := g.lockedDataset(dataset)
	if err != nil {
		return PseudonymMapping{}, PseudonymMapping{}, err
	}
	if !isNonBlank(subject) {
		return PseudonymMapping{}, PseudonymMapping{}, ErrInvalidRequest
	}
	if ds.previous == 0 {
		return PseudonymMapping{}, PseudonymMapping{}, ErrNoPreviousGeneration
	}
	oldPlan, err := g.planResolve(ds, ds.previous, subject)
	if err != nil {
		return PseudonymMapping{}, PseudonymMapping{}, err
	}
	newPlan, err := g.planResolve(ds, ds.current, subject)
	if err != nil {
		return PseudonymMapping{}, PseudonymMapping{}, err
	}
	if oldPlan.pseudonym == newPlan.pseudonym {
		return PseudonymMapping{}, PseudonymMapping{}, ErrCollision
	}
	newCount := 0
	if oldPlan.existing == nil {
		newCount++
	}
	if newPlan.existing == nil {
		newCount++
	}
	if !g.withinMappingBudget(ds, newCount) {
		return PseudonymMapping{}, PseudonymMapping{}, ErrMappingLimit
	}
	var oldMapping PseudonymMapping
	if oldPlan.existing != nil {
		oldMapping = oldPlan.existing.PseudonymMapping
	} else {
		oldMapping = g.commitInsert(ds, oldPlan)
	}
	var newMapping PseudonymMapping
	if newPlan.existing != nil {
		newMapping = newPlan.existing.PseudonymMapping
	} else {
		newMapping = g.commitInsert(ds, newPlan)
	}
	return oldMapping, newMapping, nil
}

// Lookup returns one stored mapping by pseudonym, including retired mappings.
func (g *PseudonymSaltGuard) Lookup(dataset, pseudonym string) (PseudonymMapping, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !isNonBlank(dataset) || !isNonBlank(pseudonym) {
		return PseudonymMapping{}, false
	}
	ds := g.datasets[dataset]
	if ds == nil {
		return PseudonymMapping{}, false
	}
	record, ok := ds.mappings[pseudonym]
	if !ok {
		return PseudonymMapping{}, false
	}
	return record.PseudonymMapping, true
}

// ResolveBatch resolves one batch of subjects inside one dataset. The whole
// batch is planned and budget-checked before any mapping is written, so an
// over-limit or colliding batch fails closed without leaving half mappings.
func (g *PseudonymSaltGuard) ResolveBatch(batch PseudonymBatch) (BatchResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ds, err := g.lockedDataset(batch.Dataset)
	if err != nil {
		return BatchResult{}, err
	}
	if g.cfg.MaxBatchSize > 0 && len(batch.Subjects) > g.cfg.MaxBatchSize {
		return BatchResult{}, ErrBatchTooLarge
	}

	result := BatchResult{Mappings: []PseudonymMapping{}}
	seen := make(map[string]struct{}, len(batch.Subjects))
	uniqueSubjects := make([]string, 0, len(batch.Subjects))
	for _, subject := range batch.Subjects {
		if !isNonBlank(subject) {
			result.Rejected++
			continue
		}
		if _, repeated := seen[subject]; repeated {
			result.Duplicates++
			continue
		}
		seen[subject] = struct{}{}
		uniqueSubjects = append(uniqueSubjects, subject)
	}

	plans := make([]*resolvePlan, 0, len(uniqueSubjects))
	seenPseudonyms := make(map[string]struct{}, len(uniqueSubjects))
	newCount := 0
	for _, subject := range uniqueSubjects {
		plan, planErr := g.planResolve(ds, ds.current, subject)
		if planErr != nil {
			return BatchResult{}, planErr
		}
		if _, clash := seenPseudonyms[plan.pseudonym]; clash {
			return BatchResult{}, ErrCollision
		}
		seenPseudonyms[plan.pseudonym] = struct{}{}
		if plan.existing == nil {
			newCount++
		}
		plans = append(plans, plan)
	}
	if !g.withinMappingBudget(ds, newCount) {
		return BatchResult{}, ErrMappingLimit
	}

	for _, plan := range plans {
		if plan.existing != nil {
			result.Mappings = append(result.Mappings, plan.existing.PseudonymMapping)
			continue
		}
		result.Mappings = append(result.Mappings, g.commitInsert(ds, plan))
	}
	return result, nil
}

// Stats returns the cumulative accounting.
func (g *PseudonymSaltGuard) Stats() PseudonymStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Snapshot exports the bounds, dataset generations, mappings and accounting.
func (g *PseudonymSaltGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := snapshotFile{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Config:  g.cfg,
		Stats:   g.stats,
	}
	names := make([]string, 0, len(g.datasets))
	for name := range g.datasets {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ds := g.datasets[name]
		datasetSnap := datasetSnapshot{
			Name:     ds.name,
			Current:  ds.current,
			Previous: ds.previous,
		}
		generationNumbers := make([]int, 0, len(ds.generations))
		for number := range ds.generations {
			generationNumbers = append(generationNumbers, number)
		}
		sort.Ints(generationNumbers)
		for _, number := range generationNumbers {
			datasetSnap.Generations = append(datasetSnap.Generations, generationSnapshot{
				Number:  number,
				Retired: ds.generations[number].Retired,
			})
		}
		pseudonyms := make([]string, 0, len(ds.mappings))
		for pseudonym := range ds.mappings {
			pseudonyms = append(pseudonyms, pseudonym)
		}
		sort.Strings(pseudonyms)
		for _, pseudonym := range pseudonyms {
			record := ds.mappings[pseudonym]
			datasetSnap.Mappings = append(datasetSnap.Mappings, mappingSnapshot{
				Pseudonym:  record.Pseudonym,
				Generation: record.Generation,
				Retired:    record.Retired,
				SubjectKey: record.subjectKey,
			})
		}
		snap.Datasets = append(snap.Datasets, datasetSnap)
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode pseudonym snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the bounds, dataset generations, mappings and accounting
// from a snapshot. Any empty, corrupted or internally inconsistent payload is
// rejected with ErrBadSnapshot and the guard keeps its previous state.
func (g *PseudonymSaltGuard) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return fmt.Errorf("%w: empty payload", ErrBadSnapshot)
	}
	var snap snapshotFile
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&snap); err != nil {
		return fmt.Errorf("%w: decode snapshot: %v", ErrBadSnapshot, err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("%w: trailing data after snapshot", ErrBadSnapshot)
	}
	if err := validateSnapshot(&snap); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	datasets := make(map[string]*datasetState, len(snap.Datasets))
	for _, datasetSnap := range snap.Datasets {
		ds := &datasetState{
			name:        datasetSnap.Name,
			current:     datasetSnap.Current,
			previous:    datasetSnap.Previous,
			generations: make(map[int]*generationRecord, len(datasetSnap.Generations)),
			mappings:    make(map[string]*storedMapping, len(datasetSnap.Mappings)),
		}
		for _, generationSnap := range datasetSnap.Generations {
			ds.generations[generationSnap.Number] = &generationRecord{
				Number:  generationSnap.Number,
				Retired: generationSnap.Retired,
			}
		}
		for _, mappingSnap := range datasetSnap.Mappings {
			ds.mappings[mappingSnap.Pseudonym] = &storedMapping{
				PseudonymMapping: PseudonymMapping{
					Dataset:    datasetSnap.Name,
					Pseudonym:  mappingSnap.Pseudonym,
					Generation: mappingSnap.Generation,
					Retired:    mappingSnap.Retired,
				},
				subjectKey: mappingSnap.SubjectKey,
			}
		}
		datasets[datasetSnap.Name] = ds
	}

	g.mu.Lock()
	g.cfg = snap.Config
	g.stats = snap.Stats
	g.datasets = datasets
	g.mu.Unlock()
	return nil
}

// resolvePlan is the atomic derive-then-check result for one resolution.
type resolvePlan struct {
	generation int
	pseudonym  string
	subjectKey string
	existing   *storedMapping
}

// lockedDataset returns the dataset state for a non-blank registered name.
// The caller must hold g.mu.
func (g *PseudonymSaltGuard) lockedDataset(dataset string) (*datasetState, error) {
	if !isNonBlank(dataset) {
		return nil, ErrInvalidRequest
	}
	ds := g.datasets[dataset]
	if ds == nil {
		return nil, ErrDatasetNotFound
	}
	return ds, nil
}

// planResolve performs pseudonym derivation and collision detection in one
// locked step. A pseudonym already stored for the same subject digest is the
// idempotent repeat; the same pseudonym bound to a different subject digest is
// a collision and is rejected before anything is written.
// The caller must hold g.mu.
func (g *PseudonymSaltGuard) planResolve(ds *datasetState, generation int, subject string) (*resolvePlan, error) {
	pseudonym := derivePseudonym(ds.name, generation, subject)
	subjectKey := subjectFingerprint(subject)
	if existing, ok := ds.mappings[pseudonym]; ok {
		if existing.subjectKey != subjectKey {
			return nil, ErrCollision
		}
		return &resolvePlan{
			generation: generation,
			pseudonym:  pseudonym,
			subjectKey: subjectKey,
			existing:   existing,
		}, nil
	}
	return &resolvePlan{
		generation: generation,
		pseudonym:  pseudonym,
		subjectKey: subjectKey,
	}, nil
}

// withinMappingBudget reports whether newCount additional mappings fit the
// per-dataset cap. A non-positive bound means unlimited. The caller holds g.mu.
func (g *PseudonymSaltGuard) withinMappingBudget(ds *datasetState, newCount int) bool {
	if g.cfg.MaxMappingsPerDataset <= 0 {
		return true
	}
	return len(ds.mappings)+newCount <= g.cfg.MaxMappingsPerDataset
}

// commitInsert stores a planned new mapping and updates accounting. The caller
// must hold g.mu and have passed the budget and collision checks.
func (g *PseudonymSaltGuard) commitInsert(ds *datasetState, plan *resolvePlan) PseudonymMapping {
	record := &storedMapping{
		PseudonymMapping: PseudonymMapping{
			Dataset:    ds.name,
			Pseudonym:  plan.pseudonym,
			Generation: plan.generation,
			Retired:    false,
		},
		subjectKey: plan.subjectKey,
	}
	ds.mappings[plan.pseudonym] = record
	g.stats.Mappings++
	return record.PseudonymMapping
}

func isNonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

// writeFramedField writes a length-prefixed name/value pair so that the
// derivation inputs cannot be confused by concatenation boundaries.
func writeFramedField(writer io.Writer, name, value string) {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(name)))
	_, _ = writer.Write(length[:])
	_, _ = writer.Write([]byte(name))
	binary.BigEndian.PutUint32(length[:], uint32(len(value)))
	_, _ = writer.Write(length[:])
	_, _ = writer.Write([]byte(value))
}

// derivePseudonym produces the deterministic hex pseudonym for
// (dataset, generation, subject). The output never contains the raw subject
// as a substring: if a derived candidate does, a deterministic attempt counter
// varies the derivation until a clean candidate is found, so repeated calls
// for the same inputs always return the same pseudonym.
func derivePseudonym(dataset string, generation int, subject string) string {
	generationText := strconv.Itoa(generation)
	for attempt := 0; ; attempt++ {
		mac := hmac.New(sha256.New, []byte(derivationDomain))
		writeFramedField(mac, "dataset", dataset)
		writeFramedField(mac, "generation", generationText)
		writeFramedField(mac, "subject", subject)
		if attempt > 0 {
			writeFramedField(mac, "attempt", strconv.Itoa(attempt))
		}
		pseudonym := hex.EncodeToString(mac.Sum(nil))
		if !strings.Contains(pseudonym, subject) {
			return pseudonym
		}
	}
}

// subjectFingerprint is a one-way digest of the raw subject used only for
// collision-versus-repeat discrimination. It is not the raw identifier.
func subjectFingerprint(subject string) string {
	mac := hmac.New(sha256.New, []byte(fingerprintDomain))
	writeFramedField(mac, "subject", subject)
	return hex.EncodeToString(mac.Sum(nil))
}

// snapshotFile is the on-the-wire snapshot envelope.
type snapshotFile struct {
	Format   string            `json:"format"`
	Version  int               `json:"version"`
	Config   PseudonymConfig   `json:"config"`
	Stats    PseudonymStats    `json:"stats"`
	Datasets []datasetSnapshot `json:"datasets"`
}

type datasetSnapshot struct {
	Name        string               `json:"name"`
	Current     int                  `json:"current"`
	Previous    int                  `json:"previous"`
	Generations []generationSnapshot `json:"generations"`
	Mappings    []mappingSnapshot    `json:"mappings"`
}

type generationSnapshot struct {
	Number  int  `json:"number"`
	Retired bool `json:"retired"`
}

type mappingSnapshot struct {
	Pseudonym  string `json:"pseudonym"`
	Generation int    `json:"generation"`
	Retired    bool   `json:"retired"`
	SubjectKey string `json:"subjectKey"`
}

// validateSnapshot checks structural and accounting consistency so that a
// corrupted or forged payload can never resurrect a retired generation or
// break the guarded invariants after Restore.
func validateSnapshot(snap *snapshotFile) error {
	if snap.Format != snapshotFormat || snap.Version != snapshotVersion {
		return errors.New("unsupported snapshot format or version")
	}
	if snap.Stats.Datasets != len(snap.Datasets) {
		return errors.New("dataset count does not match stats")
	}
	datasetNames := make(map[string]struct{}, len(snap.Datasets))
	totalGenerations := 0
	totalMappings := 0
	totalRetired := 0
	for _, datasetSnap := range snap.Datasets {
		if !isNonBlank(datasetSnap.Name) {
			return errors.New("blank dataset name")
		}
		if _, duplicated := datasetNames[datasetSnap.Name]; duplicated {
			return errors.New("duplicate dataset in snapshot")
		}
		datasetNames[datasetSnap.Name] = struct{}{}
		if datasetSnap.Current < 1 {
			return errors.New("current generation must be positive")
		}
		if len(datasetSnap.Generations) == 0 {
			return errors.New("dataset has no generations")
		}
		generationRecords := make(map[int]*generationSnapshot, len(datasetSnap.Generations))
		for _, generationSnap := range datasetSnap.Generations {
			if generationSnap.Number < 1 {
				return errors.New("generation number must be positive")
			}
			if _, duplicated := generationRecords[generationSnap.Number]; duplicated {
				return errors.New("duplicate generation in snapshot")
			}
			generationCopy := generationSnap
			generationRecords[generationSnap.Number] = &generationCopy
			totalGenerations++
		}
		if _, ok := generationRecords[datasetSnap.Current]; !ok {
			return errors.New("current generation is missing")
		}
		if datasetSnap.Previous != 0 {
			previousGeneration, ok := generationRecords[datasetSnap.Previous]
			if !ok || datasetSnap.Previous == datasetSnap.Current {
				return errors.New("previous generation is invalid")
			}
			if previousGeneration.Retired {
				return errors.New("readable previous generation is marked retired")
			}
		}
		pseudonyms := make(map[string]struct{}, len(datasetSnap.Mappings))
		generationHasActive := make(map[int]bool)
		generationHasRetired := make(map[int]bool)
		for _, mappingSnap := range datasetSnap.Mappings {
			if mappingSnap.Pseudonym == "" {
				return errors.New("mapping has empty pseudonym")
			}
			if _, duplicated := pseudonyms[mappingSnap.Pseudonym]; duplicated {
				return errors.New("duplicate pseudonym in snapshot")
			}
			pseudonyms[mappingSnap.Pseudonym] = struct{}{}
			generationRecord, ok := generationRecords[mappingSnap.Generation]
			if !ok {
				return errors.New("mapping references an unknown generation")
			}
			if mappingSnap.Retired {
				totalRetired++
				generationHasRetired[mappingSnap.Generation] = true
			} else {
				generationHasActive[mappingSnap.Generation] = true
			}
			if mappingSnap.Retired != generationRecord.Retired {
				return errors.New("mapping retirement flag disagrees with generation")
			}
			totalMappings++
		}
		for number, generationRecord := range generationRecords {
			if generationRecord.Retired && generationHasActive[number] {
				return errors.New("retired generation still has active mappings")
			}
			if !generationRecord.Retired && generationHasRetired[number] {
				return errors.New("active generation contains retired mappings")
			}
		}
	}
	if snap.Stats.Mappings != totalMappings ||
		snap.Stats.Retired != totalRetired ||
		snap.Stats.Generations != totalGenerations {
		return errors.New("snapshot stats do not match its contents")
	}
	return nil
}

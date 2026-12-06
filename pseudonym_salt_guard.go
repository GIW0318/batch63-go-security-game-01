package task

import (
	"errors"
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

// PseudonymSaltGuard derives one pseudonym per subject, dataset and salt
// generation. The derivation is deterministic: the same subject inside the
// same dataset and generation always produces the same pseudonym, while the
// same subject in another dataset produces an unrelated pseudonym. Rotating a
// salt creates the next generation in dual state: new writes use the current
// generation and the previous generation stays readable. Retiring the previous
// generation marks its mappings retired. Collision detection happens before a
// mapping is written and covers every stored generation.
type PseudonymSaltGuard struct {
	cfg   PseudonymConfig
	mu    sync.Mutex
	stats PseudonymStats
}

// NewPseudonymSaltGuard builds an empty guard with the given bounds.
func NewPseudonymSaltGuard(cfg PseudonymConfig) *PseudonymSaltGuard {
	return &PseudonymSaltGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *PseudonymSaltGuard) Config() PseudonymConfig {
	return g.cfg
}

// CreateDataset registers one dataset with its first salt generation, which is
// numbered 1.
func (g *PseudonymSaltGuard) CreateDataset(dataset string) error {
	return errNotImplemented
}

// RotateSalt starts the next salt generation in dual state and returns it.
func (g *PseudonymSaltGuard) RotateSalt(dataset string) (int, error) {
	return 0, errNotImplemented
}

// RetireGeneration retires the previous readable generation of a dataset in
// dual state and marks every mapping of that generation retired.
func (g *PseudonymSaltGuard) RetireGeneration(dataset string, generation int) error {
	return errNotImplemented
}

// GenerationState reports the readable generations of one dataset.
func (g *PseudonymSaltGuard) GenerationState(dataset string) (SaltGeneration, error) {
	return SaltGeneration{}, errNotImplemented
}

// Resolve returns the pseudonym of one subject in the current generation,
// creating the mapping when needed. The raw subject is used only for the
// derivation and is never stored.
func (g *PseudonymSaltGuard) Resolve(dataset, subject string) (PseudonymMapping, error) {
	return PseudonymMapping{}, errNotImplemented
}

// ResolveBoth returns the previous-generation and current-generation mappings
// of one subject in dual state, creating whichever mapping is missing.
func (g *PseudonymSaltGuard) ResolveBoth(dataset, subject string) (PseudonymMapping, PseudonymMapping, error) {
	return PseudonymMapping{}, PseudonymMapping{}, errNotImplemented
}

// Lookup returns one stored mapping by pseudonym, including retired mappings.
func (g *PseudonymSaltGuard) Lookup(dataset, pseudonym string) (PseudonymMapping, bool) {
	return PseudonymMapping{}, false
}

// ResolveBatch resolves one batch of subjects inside one dataset.
func (g *PseudonymSaltGuard) ResolveBatch(batch PseudonymBatch) (BatchResult, error) {
	return BatchResult{}, errNotImplemented
}

// Stats returns the cumulative accounting.
func (g *PseudonymSaltGuard) Stats() PseudonymStats {
	return PseudonymStats{}
}

// Snapshot exports the bounds, dataset generations, mappings and accounting.
func (g *PseudonymSaltGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the bounds, dataset generations, mappings and accounting
// from a snapshot.
func (g *PseudonymSaltGuard) Restore(data []byte) error {
	return errNotImplemented
}

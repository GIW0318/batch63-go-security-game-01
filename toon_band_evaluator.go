package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering materials and evaluating toon shading.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInvalidTable     = errors.New("invalid band table")
	ErrMaterialExists   = errors.New("material already registered")
	ErrMaterialNotFound = errors.New("material not found")
	ErrBadSnapshot      = errors.New("malformed toon snapshot")
)

// Vec3 is one direction in world space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// BandTable is one material's threshold table, transition width, band
// intensities and rim intensity.
type BandTable struct {
	Thresholds      []float64
	Width           float64
	BandIntensities []float64
	RimIntensity    float64
}

// MaterialSpec is one registered toon material.
type MaterialSpec struct {
	ID    string
	Table BandTable
}

// ShadeRequest is one sample to evaluate for one material.
type ShadeRequest struct {
	MaterialID string
	SampleID   string
	Diffuse    float64
	Hemisphere float64
	Normal     Vec3
	View       Vec3
}

// BandResult is the cached band decision of one sample.
type BandResult struct {
	MaterialID     string
	SampleID       string
	Band           int
	LowerMixQ      int
	UpperMixQ      int
	BaseIntensity  float64
	RimFactor      float64
	FinalIntensity float64
	Updated        bool
}

// FrameReport describes one frame evaluation pass.
type FrameReport struct {
	Frame     int
	Evaluated int
	Deferred  int
}

// ToonConfig bounds one frame evaluation pass. A non-positive bound means
// unlimited.
type ToonConfig struct {
	MaxSamplesPerFrame int
}

// ToonStats reports registered materials, cached results and counters.
type ToonStats struct {
	Materials     int
	CachedResults int
	Evaluations   int
	Deferred      int
}

// ToonBandEvaluator owns the material tables and the cached per-sample band
// decisions.
type ToonBandEvaluator struct {
	cfg ToonConfig
	mu  sync.Mutex
}

// NewToonBandEvaluator builds an empty evaluator with the given bounds.
func NewToonBandEvaluator(cfg ToonConfig) *ToonBandEvaluator {
	return &ToonBandEvaluator{cfg: cfg}
}

// Config returns the bounds the evaluator was created with.
func (e *ToonBandEvaluator) Config() ToonConfig {
	return e.cfg
}

// RegisterMaterial adds one material and its initial band table.
func (e *ToonBandEvaluator) RegisterMaterial(spec MaterialSpec) error {
	return errNotImplemented
}

// SetBandTable replaces the band table of one material and invalidates its
// cached results.
func (e *ToonBandEvaluator) SetBandTable(materialID string, table BandTable) error {
	return errNotImplemented
}

// Table returns the band table of one material.
func (e *ToonBandEvaluator) Table(materialID string) (BandTable, bool) {
	return BandTable{}, false
}

// Evaluate evaluates one sample and caches its band result.
func (e *ToonBandEvaluator) Evaluate(req ShadeRequest) (BandResult, error) {
	return BandResult{}, errNotImplemented
}

// EvaluateFrame evaluates a batch of samples up to the per-frame bound.
func (e *ToonBandEvaluator) EvaluateFrame(reqs []ShadeRequest) (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// Result returns the cached band result of one sample.
func (e *ToonBandEvaluator) Result(materialID, sampleID string) (BandResult, bool) {
	return BandResult{}, false
}

// Stats reports material, result and evaluation counters.
func (e *ToonBandEvaluator) Stats() ToonStats {
	return ToonStats{}
}

// Snapshot exports material tables, cached results and the frame counter.
func (e *ToonBandEvaluator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the evaluator state from a snapshot.
func (e *ToonBandEvaluator) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops every material and cached result.
func (e *ToonBandEvaluator) Reset() {
}

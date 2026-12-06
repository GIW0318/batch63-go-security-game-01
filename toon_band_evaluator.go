package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering materials and evaluating toon shading.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInvalidTable     = errors.New("invalid band table")
	ErrMaterialExists   = errors.New("material already registered")
	ErrMaterialNotFound = errors.New("material not found")
	ErrBadSnapshot      = errors.New("malformed toon snapshot")
)

const toonSnapshotMagic = "gsb.toon-band-evaluator.v1"

const (
	tableSpacingEpsilon = 1e-12
	thresholdEpsilon    = 1e-15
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

type resultKey struct {
	materialID string
	sampleID   string
}

type toonSnapshotMaterial struct {
	ID    string    `json:"id"`
	Table BandTable `json:"table"`
}

type toonSnapshot struct {
	Magic       string                 `json:"magic"`
	Version     int                    `json:"version"`
	Frame       int                    `json:"frame"`
	Evaluations int                    `json:"evaluations"`
	Deferred    int                    `json:"deferred"`
	Materials   []toonSnapshotMaterial `json:"materials"`
	Results     []BandResult           `json:"results"`
}

// ToonBandEvaluator owns the material tables and the cached per-sample band
// decisions.
type ToonBandEvaluator struct {
	cfg  ToonConfig
	mu   sync.Mutex
	mats map[string]BandTable
	rs   map[resultKey]BandResult

	frame       int
	evaluations int
	deferred    int
}

// NewToonBandEvaluator builds an empty evaluator with the given bounds.
func NewToonBandEvaluator(cfg ToonConfig) *ToonBandEvaluator {
	return &ToonBandEvaluator{
		cfg:  cfg,
		mats: make(map[string]BandTable),
		rs:   make(map[resultKey]BandResult),
	}
}

// Config returns the bounds the evaluator was created with.
func (e *ToonBandEvaluator) Config() ToonConfig {
	return e.cfg
}

// RegisterMaterial adds one material and its initial band table.
func (e *ToonBandEvaluator) RegisterMaterial(spec MaterialSpec) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if strings.TrimSpace(spec.ID) == "" {
		return ErrInvalidRequest
	}
	if _, ok := e.mats[spec.ID]; ok {
		return ErrMaterialExists
	}
	if err := validateBandTable(spec.Table); err != nil {
		return err
	}
	e.mats[spec.ID] = cloneTable(spec.Table)
	return nil
}

// SetBandTable replaces the band table of one material and invalidates its
// cached results.
func (e *ToonBandEvaluator) SetBandTable(materialID string, table BandTable) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok := e.mats[materialID]; !ok {
		return ErrMaterialNotFound
	}
	if err := validateBandTable(table); err != nil {
		return err
	}
	e.mats[materialID] = cloneTable(table)
	for key := range e.rs {
		if key.materialID == materialID {
			delete(e.rs, key)
		}
	}
	return nil
}

// Table returns the band table of one material.
func (e *ToonBandEvaluator) Table(materialID string) (BandTable, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	table, ok := e.mats[materialID]
	if !ok {
		return BandTable{}, false
	}
	return cloneTable(table), true
}

// Evaluate evaluates one sample and caches its band result.
func (e *ToonBandEvaluator) Evaluate(req ShadeRequest) (BandResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.evaluateLocked(req)
}

// EvaluateFrame evaluates a batch of samples up to the per-frame bound.
func (e *ToonBandEvaluator) EvaluateFrame(reqs []ShadeRequest) (FrameReport, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.frame++
	report := FrameReport{Frame: e.frame}
	limit := len(reqs)
	if e.cfg.MaxSamplesPerFrame > 0 && limit > e.cfg.MaxSamplesPerFrame {
		limit = e.cfg.MaxSamplesPerFrame
	}

	for i, req := range reqs {
		if i < limit {
			if _, err := e.evaluateLocked(req); err != nil {
				return report, err
			}
			report.Evaluated++
			continue
		}

		report.Deferred++
		e.deferred++
		key := resultKey{materialID: req.MaterialID, sampleID: req.SampleID}
		if cached, ok := e.rs[key]; ok {
			cached.Updated = false
			e.rs[key] = cached
		}
	}
	return report, nil
}

// Result returns the cached band result of one sample.
func (e *ToonBandEvaluator) Result(materialID, sampleID string) (BandResult, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	result, ok := e.rs[resultKey{materialID: materialID, sampleID: sampleID}]
	return result, ok
}

// Stats reports material, result and evaluation counters.
func (e *ToonBandEvaluator) Stats() ToonStats {
	e.mu.Lock()
	defer e.mu.Unlock()

	return ToonStats{
		Materials:     len(e.mats),
		CachedResults: len(e.rs),
		Evaluations:   e.evaluations,
		Deferred:      e.deferred,
	}
}

// Snapshot exports material tables, cached results and the frame counter.
func (e *ToonBandEvaluator) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	snapshot := toonSnapshot{
		Magic:       toonSnapshotMagic,
		Version:     1,
		Frame:       e.frame,
		Evaluations: e.evaluations,
		Deferred:    e.deferred,
		Materials:   make([]toonSnapshotMaterial, 0, len(e.mats)),
		Results:     make([]BandResult, 0, len(e.rs)),
	}

	for id, table := range e.mats {
		snapshot.Materials = append(snapshot.Materials, toonSnapshotMaterial{
			ID:    id,
			Table: cloneTable(table),
		})
	}
	sort.Slice(snapshot.Materials, func(i, j int) bool {
		return snapshot.Materials[i].ID < snapshot.Materials[j].ID
	})

	for _, result := range e.rs {
		snapshot.Results = append(snapshot.Results, result)
	}
	sort.Slice(snapshot.Results, func(i, j int) bool {
		if snapshot.Results[i].MaterialID != snapshot.Results[j].MaterialID {
			return snapshot.Results[i].MaterialID < snapshot.Results[j].MaterialID
		}
		return snapshot.Results[i].SampleID < snapshot.Results[j].SampleID
	})

	return json.Marshal(snapshot)
}

// Restore replaces the evaluator state from a snapshot.
func (e *ToonBandEvaluator) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot toonSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != toonSnapshotMagic || snapshot.Version != 1 {
		return ErrBadSnapshot
	}
	if snapshot.Frame < 0 || snapshot.Evaluations < 0 || snapshot.Deferred < 0 {
		return ErrBadSnapshot
	}

	mats := make(map[string]BandTable, len(snapshot.Materials))
	for _, material := range snapshot.Materials {
		if strings.TrimSpace(material.ID) == "" {
			return ErrBadSnapshot
		}
		if _, ok := mats[material.ID]; ok {
			return ErrBadSnapshot
		}
		if err := validateBandTable(material.Table); err != nil {
			return ErrBadSnapshot
		}
		mats[material.ID] = cloneTable(material.Table)
	}

	results := make(map[resultKey]BandResult, len(snapshot.Results))
	for _, result := range snapshot.Results {
		if result.MaterialID == "" || result.SampleID == "" {
			return ErrBadSnapshot
		}
		if _, ok := mats[result.MaterialID]; !ok {
			return ErrBadSnapshot
		}
		key := resultKey{materialID: result.MaterialID, sampleID: result.SampleID}
		if _, ok := results[key]; ok {
			return ErrBadSnapshot
		}
		results[key] = result
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	e.mats = mats
	e.rs = results
	e.frame = snapshot.Frame
	e.evaluations = snapshot.Evaluations
	e.deferred = snapshot.Deferred
	return nil
}

// Reset drops every material and cached result.
func (e *ToonBandEvaluator) Reset() {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.mats = make(map[string]BandTable)
	e.rs = make(map[resultKey]BandResult)
	e.frame = 0
	e.evaluations = 0
	e.deferred = 0
}

func (e *ToonBandEvaluator) evaluateLocked(req ShadeRequest) (BandResult, error) {
	table, ok := e.mats[req.MaterialID]
	if !ok {
		return BandResult{}, ErrMaterialNotFound
	}
	if err := validateShadeRequest(req); err != nil {
		return BandResult{}, err
	}

	light := 0.7*req.Diffuse + 0.3*req.Hemisphere
	if req.Diffuse == req.Hemisphere {
		light = req.Diffuse
	}
	band, lowerQ, upperQ, base := evaluateBand(table, light)
	result := BandResult{
		MaterialID:    req.MaterialID,
		SampleID:      req.SampleID,
		Band:          band,
		LowerMixQ:     lowerQ,
		UpperMixQ:     upperQ,
		BaseIntensity: base,
		Updated:       true,
	}
	if band == len(table.BandIntensities)-1 {
		result.RimFactor = evaluateRim(table.RimIntensity, req.Normal, req.View)
	}
	result.FinalIntensity = result.BaseIntensity + result.RimFactor

	e.rs[resultKey{materialID: req.MaterialID, sampleID: req.SampleID}] = result
	e.evaluations++
	return result, nil
}

func validateBandTable(table BandTable) error {
	if !isFinite(table.Width) || table.Width < 0 {
		return ErrInvalidTable
	}
	if !isFinite(table.RimIntensity) || table.RimIntensity < 0 {
		return ErrInvalidTable
	}
	if len(table.BandIntensities) != len(table.Thresholds)+1 {
		return ErrInvalidTable
	}

	for i, threshold := range table.Thresholds {
		if !isFinite(threshold) || threshold < 0 || threshold > 1 {
			return ErrInvalidTable
		}
		if i > 0 {
			previous := table.Thresholds[i-1]
			if threshold <= previous {
				return ErrInvalidTable
			}
			if threshold-previous <= 2*table.Width+tableSpacingEpsilon {
				return ErrInvalidTable
			}
		}
	}

	for _, intensity := range table.BandIntensities {
		if !isFinite(intensity) || intensity < 0 {
			return ErrInvalidTable
		}
	}
	return nil
}

func validateShadeRequest(req ShadeRequest) error {
	if req.SampleID == "" {
		return ErrInvalidRequest
	}
	if !isUnitValue(req.Diffuse) || !isUnitValue(req.Hemisphere) {
		return ErrInvalidRequest
	}
	if !isFiniteVec(req.Normal) || !isFiniteVec(req.View) {
		return ErrInvalidRequest
	}
	return nil
}

func evaluateBand(table BandTable, intensity float64) (int, int, int, float64) {
	thresholds := table.Thresholds
	if len(thresholds) < 2 {
		return 0, 0, 0, table.BandIntensities[0]
	}

	band := sort.Search(len(thresholds), func(i int) bool {
		return thresholds[i] > intensity && thresholds[i]-intensity > thresholdEpsilon
	})
	if table.Width == 0 {
		return band, 0, 0, table.BandIntensities[band]
	}

	for i, threshold := range thresholds {
		if intensity < threshold-table.Width || intensity > threshold+table.Width {
			continue
		}

		position := (intensity - (threshold - table.Width)) / (2 * table.Width)
		q := quantizeThousandths(position)
		if !atOrAboveThreshold(intensity, threshold) {
			band = i
			base := table.BandIntensities[i] + (table.BandIntensities[i+1]-table.BandIntensities[i])*float64(q)/1000
			return band, 0, q, base
		}

		lowerQ := 1000 - q
		band = i + 1
		base := table.BandIntensities[i+1] + (table.BandIntensities[i]-table.BandIntensities[i+1])*float64(lowerQ)/1000
		return band, lowerQ, 0, base
	}

	return band, 0, 0, table.BandIntensities[band]
}

func quantizeThousandths(value float64) int {
	if value <= 0 {
		return 0
	}
	if value >= 1 {
		return 1000
	}
	return int(math.Round(value * 1000))
}

func atOrAboveThreshold(value, threshold float64) bool {
	return value >= threshold || threshold-value <= thresholdEpsilon
}

func evaluateRim(rimIntensity float64, normal, view Vec3) float64 {
	if rimIntensity == 0 {
		return 0
	}
	normalLength := math.Sqrt(normal.X*normal.X + normal.Y*normal.Y + normal.Z*normal.Z)
	viewLength := math.Sqrt(view.X*view.X + view.Y*view.Y + view.Z*view.Z)
	if normalLength == 0 || viewLength == 0 {
		return 0
	}

	dot := (normal.X*view.X + normal.Y*view.Y + normal.Z*view.Z) / (normalLength * viewLength)
	if dot < 0 {
		dot = 0
	} else if dot > 1 {
		dot = 1
	}
	return rimIntensity * (1 - dot)
}

func cloneTable(table BandTable) BandTable {
	clone := table
	clone.Thresholds = append([]float64(nil), table.Thresholds...)
	clone.BandIntensities = append([]float64(nil), table.BandIntensities...)
	return clone
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func isUnitValue(value float64) bool {
	return isFinite(value) && value >= 0 && value <= 1
}

func isFiniteVec(vector Vec3) bool {
	return isFinite(vector.X) && isFinite(vector.Y) && isFinite(vector.Z)
}

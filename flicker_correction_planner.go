package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while collecting brightness observations, estimating the
// flicker period and planning per-frame correction gains.
var (
	ErrInvalidSample         = errors.New("invalid brightness sample")
	ErrFrameOrder            = errors.New("frame order violation")
	ErrNotEnoughObservations = errors.New("not enough observations")
	ErrNoEstimate            = errors.New("flicker estimate unavailable")
	ErrInvalidConfig         = errors.New("invalid flicker config")
	ErrBadSnapshot           = errors.New("malformed flicker snapshot")
)

// FlickerConfig carries the candidate periods, the observation window bound,
// the per-frame sample bound and the gain limits.
type FlickerConfig struct {
	CandidatePeriods   []int
	WindowFrames       int
	MaxSamplesPerFrame int
	MinGain            float64
	MaxGain            float64
	GainSlewPerFrame   float64
}

// Observation is the measured mean brightness of one frame.
type Observation struct {
	Frame   int
	Mean    float64
	Samples int
}

// FlickerEstimate is the selected period, phase bucket and residual of one
// estimation pass.
type FlickerEstimate struct {
	PeriodFrames int
	PhaseBucket  int
	Residual     float64
	Mean         float64
	Observations int
	BucketMeans  []float64
}

// FrameGain is the planned correction gain for one frame.
type FrameGain struct {
	Frame  int
	Gain   float64
	Bucket int
}

// FlickerStats reports the current observation window and estimate state.
type FlickerStats struct {
	Observations int
	Samples      int
	OldestFrame  int
	NewestFrame  int
	Candidates   int
	HasEstimate  bool
	PeriodFrames int
	LastGain     float64
}

// FlickerCorrectionPlanner owns the brightness observations, the selected
// period and phase, and the gain applied to the next frames.
type FlickerCorrectionPlanner struct {
	cfg       FlickerConfig
	obs       []Observation
	estimate  *FlickerEstimate
	lastGain  float64
	decaying  bool
	lastFrame int
	mu        sync.Mutex
}

// NewFlickerCorrectionPlanner builds an empty planner with the given limits.
func NewFlickerCorrectionPlanner(cfg FlickerConfig) *FlickerCorrectionPlanner {
	return &FlickerCorrectionPlanner{cfg: cfg, lastGain: 1, lastFrame: -1}
}

// Config returns the limits the planner was built with.
func (p *FlickerCorrectionPlanner) Config() FlickerConfig {
	return p.cfg
}

// Observe appends the mean brightness of one frame and trims the observation
// window to its configured bound.
func (p *FlickerCorrectionPlanner) Observe(frame int, mean float64, samples int) error {
	return errNotImplemented
}

// Estimate selects the candidate period and phase that best explain the
// current observation window.
func (p *FlickerCorrectionPlanner) Estimate() (FlickerEstimate, error) {
	return FlickerEstimate{}, errNotImplemented
}

// LastEstimate returns the most recent estimate without recomputing it.
func (p *FlickerCorrectionPlanner) LastEstimate() (FlickerEstimate, bool) {
	return FlickerEstimate{}, false
}

// ApplyGain plans and records the correction gain for one frame.
func (p *FlickerCorrectionPlanner) ApplyGain(frame int) (FrameGain, error) {
	return FrameGain{}, errNotImplemented
}

// SceneCut clears the observation window and the current estimate so the next
// frames are measured from a fresh scene.
func (p *FlickerCorrectionPlanner) SceneCut(frame int) error {
	return errNotImplemented
}

// Reset returns the planner to its initial empty state.
func (p *FlickerCorrectionPlanner) Reset() error {
	return errNotImplemented
}

// Stats reports the observation window, sample count and estimate state.
func (p *FlickerCorrectionPlanner) Stats() FlickerStats {
	return FlickerStats{}
}

// Snapshot exports observations, the current estimate and the gain state.
func (p *FlickerCorrectionPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole planner state from a snapshot.
func (p *FlickerCorrectionPlanner) Restore(data []byte) error {
	return errNotImplemented
}

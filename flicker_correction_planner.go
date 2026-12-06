package task

import (
	"bytes"
	"encoding/gob"
	"errors"
	"math"
	"sync"
)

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

// snapshotPayload is the on-wire form of a planner snapshot.
type snapshotPayload struct {
	Version   int
	Config    FlickerConfig
	Obs       []Observation
	Estimate  *FlickerEstimate
	LastGain  float64
	Decaying  bool
	LastFrame int
}

const snapshotMagic = "flicker-snapshot-v1:"

// NewFlickerCorrectionPlanner builds an empty planner with the given limits.
func NewFlickerCorrectionPlanner(cfg FlickerConfig) *FlickerCorrectionPlanner {
	return &FlickerCorrectionPlanner{cfg: cfg, lastGain: 1, lastFrame: -1}
}

// Config returns the limits the planner was built with.
func (p *FlickerCorrectionPlanner) Config() FlickerConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// Observe appends the mean brightness of one frame and trims the observation
// window to its configured bound.
func (p *FlickerCorrectionPlanner) Observe(frame int, mean float64, samples int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if frame < 0 || frame <= p.lastFrame {
		return ErrFrameOrder
	}
	if mean <= 0 || mean > 1 || samples <= 0 {
		return ErrInvalidSample
	}

	counted := samples
	if p.cfg.MaxSamplesPerFrame > 0 && counted > p.cfg.MaxSamplesPerFrame {
		counted = p.cfg.MaxSamplesPerFrame
	}

	p.obs = append(p.obs, Observation{Frame: frame, Mean: mean, Samples: counted})
	if p.cfg.WindowFrames > 0 && len(p.obs) > p.cfg.WindowFrames {
		drop := len(p.obs) - p.cfg.WindowFrames
		p.obs = append(p.obs[:0], p.obs[drop:]...)
	}
	p.lastFrame = frame
	return nil
}

func validateConfig(cfg FlickerConfig) error {
	if cfg.WindowFrames <= 0 || cfg.MaxSamplesPerFrame <= 0 {
		return ErrInvalidConfig
	}
	if len(cfg.CandidatePeriods) == 0 {
		return ErrInvalidConfig
	}
	for _, period := range cfg.CandidatePeriods {
		if period <= 0 {
			return ErrInvalidConfig
		}
	}
	if cfg.MinGain <= 0 || cfg.MaxGain < cfg.MinGain || cfg.GainSlewPerFrame < 0 {
		return ErrInvalidConfig
	}
	return nil
}

// Estimate selects the candidate period and phase that best explain the
// current observation window.
func (p *FlickerCorrectionPlanner) Estimate() (FlickerEstimate, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateConfig(p.cfg); err != nil {
		return FlickerEstimate{}, err
	}

	n := len(p.obs)
	if n < 4 {
		return FlickerEstimate{}, ErrNotEnoughObservations
	}

	overallMean := 0.0
	for _, observation := range p.obs {
		overallMean += observation.Mean
	}
	overallMean /= float64(n)

	var best *FlickerEstimate
	for _, period := range p.cfg.CandidatePeriods {
		if period <= 0 || n < 2*period {
			continue
		}

		sums := make([]float64, period)
		counts := make([]int, period)
		for _, observation := range p.obs {
			bucket := observation.Frame % period
			sums[bucket] += observation.Mean
			counts[bucket]++
		}

		bucketMeans := make([]float64, period)
		for bucket := 0; bucket < period; bucket++ {
			if counts[bucket] > 0 {
				bucketMeans[bucket] = sums[bucket] / float64(counts[bucket])
			} else {
				bucketMeans[bucket] = overallMean
			}
		}

		residual := 0.0
		for _, observation := range p.obs {
			diff := observation.Mean - bucketMeans[observation.Frame%period]
			residual += diff * diff
		}

		phaseBucket := -1
		for bucket := 0; bucket < period; bucket++ {
			if counts[bucket] == 0 {
				continue
			}
			if phaseBucket < 0 || bucketMeans[bucket] < bucketMeans[phaseBucket] {
				phaseBucket = bucket
			}
		}
		if phaseBucket < 0 {
			phaseBucket = 0
		}

		candidate := &FlickerEstimate{
			PeriodFrames: period,
			PhaseBucket:  phaseBucket,
			Residual:     residual,
			Mean:         overallMean,
			Observations: n,
			BucketMeans:  bucketMeans,
		}
		if best == nil || candidate.Residual < best.Residual {
			best = candidate
		}
	}

	if best == nil {
		return FlickerEstimate{}, ErrNotEnoughObservations
	}

	p.estimate = best
	return *best, nil
}

// LastEstimate returns the most recent estimate without recomputing it.
func (p *FlickerCorrectionPlanner) LastEstimate() (FlickerEstimate, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.estimate == nil {
		return FlickerEstimate{}, false
	}
	return *p.estimate, true
}

// ApplyGain plans and records the correction gain for one frame.
func (p *FlickerCorrectionPlanner) ApplyGain(frame int) (FrameGain, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if frame < 0 {
		return FrameGain{}, ErrFrameOrder
	}

	if p.estimate == nil {
		if !p.decaying {
			return FrameGain{}, ErrNoEstimate
		}
		gain := slewTowardOne(p.lastGain, p.cfg.GainSlewPerFrame)
		p.lastGain = gain
		if math.Abs(gain-1) <= 1e-12 {
			p.decaying = false
		}
		return FrameGain{Frame: frame, Gain: gain, Bucket: -1}, nil
	}

	estimate := p.estimate
	bucket := frame % estimate.PeriodFrames
	bucketMean := estimate.BucketMeans[bucket]
	gain := estimate.Mean / bucketMean
	if gain < p.cfg.MinGain {
		gain = p.cfg.MinGain
	}
	if gain > p.cfg.MaxGain {
		gain = p.cfg.MaxGain
	}
	p.lastGain = gain
	p.decaying = false
	return FrameGain{Frame: frame, Gain: gain, Bucket: bucket}, nil
}

func slewTowardOne(gain, maxStep float64) float64 {
	if math.Abs(gain-1) <= maxStep {
		return 1
	}
	if gain > 1 {
		return gain - maxStep
	}
	return gain + maxStep
}

// SceneCut clears the observation window and the current estimate so the next
// frames are measured from a fresh scene.
func (p *FlickerCorrectionPlanner) SceneCut(frame int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.obs = nil
	p.estimate = nil
	p.lastFrame = -1
	p.decaying = true
	return nil
}

// Reset returns the planner to its initial empty state.
func (p *FlickerCorrectionPlanner) Reset() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.obs = nil
	p.estimate = nil
	p.lastGain = 1
	p.decaying = false
	p.lastFrame = -1
	return nil
}

// Stats reports the observation window, sample count and estimate state.
func (p *FlickerCorrectionPlanner) Stats() FlickerStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := FlickerStats{
		Observations: len(p.obs),
		Candidates:   len(p.cfg.CandidatePeriods),
		HasEstimate:  p.estimate != nil,
		LastGain:     p.lastGain,
	}
	for _, observation := range p.obs {
		stats.Samples += observation.Samples
	}
	if len(p.obs) > 0 {
		stats.OldestFrame = p.obs[0].Frame
		stats.NewestFrame = p.obs[len(p.obs)-1].Frame
	}
	if p.estimate != nil {
		stats.PeriodFrames = p.estimate.PeriodFrames
	}
	return stats
}

// Snapshot exports observations, the current estimate and the gain state.
func (p *FlickerCorrectionPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	payload := snapshotPayload{
		Version:   1,
		Config:    p.cfg,
		Obs:       append([]Observation(nil), p.obs...),
		LastGain:  p.lastGain,
		Decaying:  p.decaying,
		LastFrame: p.lastFrame,
	}
	if p.estimate != nil {
		estimate := *p.estimate
		payload.Estimate = &estimate
	}

	var buffer bytes.Buffer
	buffer.WriteString(snapshotMagic)
	if err := gob.NewEncoder(&buffer).Encode(&payload); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// Restore replaces the whole planner state from a snapshot.
func (p *FlickerCorrectionPlanner) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := gob.NewDecoder(bytes.NewReader(data[len(snapshotMagic):])).Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != 1 {
		return ErrBadSnapshot
	}

	p.cfg = payload.Config
	p.obs = append([]Observation(nil), payload.Obs...)
	if payload.Estimate != nil {
		estimate := *payload.Estimate
		p.estimate = &estimate
	} else {
		p.estimate = nil
	}
	p.lastGain = payload.LastGain
	p.decaying = payload.Decaying
	p.lastFrame = payload.LastFrame
	return nil
}

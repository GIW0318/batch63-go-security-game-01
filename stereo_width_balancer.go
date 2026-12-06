package task

import (
	"encoding/json"
	"errors"
	"math"
)

// Errors reported while configuring the balancer and while moving its state
// through a snapshot.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBadSnapshot    = errors.New("malformed stereo snapshot")
)

// Band names one frequency band of a stereo frame.
type Band string

const (
	BandLow  Band = "low"
	BandMid  Band = "mid"
	BandHigh Band = "high"
)

// bandOrder fixes the deterministic processing order of the three bands.
var bandOrder = []Band{BandLow, BandMid, BandHigh}

// StereoConfig carries the target width, the per-frame smoothing step and the
// two peak limits of one balancer.
type StereoConfig struct {
	TargetWidth   float64
	SmoothStep    float64
	SidePeakLimit float64
	FoldPeakLimit float64
}

// StereoSample is one left/right sample pair.
type StereoSample struct {
	Left  float64
	Right float64
}

// BandFrame is one frame split into low, mid and high band samples.
type BandFrame struct {
	FrameID int
	Low     []StereoSample
	Mid     []StereoSample
	High    []StereoSample
}

// BandOutput reports one processed band.
type BandOutput struct {
	Band     Band
	Width    float64
	Samples  []StereoSample
	SidePeak float64
	FoldPeak float64
}

// StereoResult reports the width applied to one frame and the rebuilt bands.
type StereoResult struct {
	FrameID       int
	AppliedWidth  float64
	TargetWidth   float64
	RolledBack    bool
	RollbackScale float64
	Bands         []BandOutput
}

// StereoStats counts frames, rollbacks and the limits that triggered them.
type StereoStats struct {
	Frames        int
	Rollbacks     int
	SideLimitHits int
	FoldLimitHits int
}

// StereoWidthBalancer rebuilds stereo frames from mid and side components with
// per-band width and peak protection.
type StereoWidthBalancer struct {
	cfg          StereoConfig
	currentWidth float64
	bandGains    map[Band]float64
	lastResult   StereoResult
	hasLast      bool
	stats        StereoStats
}

// NewStereoWidthBalancer builds a balancer from the supplied bounds.
func NewStereoWidthBalancer(cfg StereoConfig) (*StereoWidthBalancer, error) {
	if !finitePositive(cfg.TargetWidth) ||
		!finitePositive(cfg.SmoothStep) ||
		!finitePositive(cfg.SidePeakLimit) ||
		!finitePositive(cfg.FoldPeakLimit) {
		return nil, ErrInvalidRequest
	}
	return &StereoWidthBalancer{
		cfg:       cfg,
		bandGains: map[Band]float64{BandLow: 0, BandMid: 0, BandHigh: 0},
	}, nil
}

func finitePositive(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// Config returns the bounds the balancer was built with.
func (b *StereoWidthBalancer) Config() StereoConfig {
	return b.cfg
}

// SetTargetWidth replaces the target width used by later frames.
func (b *StereoWidthBalancer) SetTargetWidth(width float64) error {
	if !finite(width) || width < 0 {
		return ErrInvalidRequest
	}
	b.cfg.TargetWidth = width
	return nil
}

// TargetWidth returns the configured target width.
func (b *StereoWidthBalancer) TargetWidth() float64 {
	return b.cfg.TargetWidth
}

// CurrentWidth returns the smoothed width before any per-frame rollback.
func (b *StereoWidthBalancer) CurrentWidth() float64 {
	return b.currentWidth
}

// ProcessFrame decomposes one frame, scales the side component per band and
// protects the output against both peak limits.
func (b *StereoWidthBalancer) ProcessFrame(frame BandFrame) (StereoResult, error) {
	if frame.FrameID < 0 {
		return StereoResult{}, ErrInvalidRequest
	}
	for _, samples := range [][]StereoSample{frame.Low, frame.Mid, frame.High} {
		for _, sample := range samples {
			if !finite(sample.Left) || !finite(sample.Right) {
				return StereoResult{}, ErrInvalidRequest
			}
		}
	}

	// Smooth the width toward the target before touching the samples.
	target := b.cfg.TargetWidth
	switch {
	case b.currentWidth < target:
		b.currentWidth = math.Min(b.currentWidth+b.cfg.SmoothStep, target)
	case b.currentWidth > target:
		b.currentWidth = math.Max(b.currentWidth-b.cfg.SmoothStep, target)
	}
	smoothed := b.currentWidth

	bandSamples := map[Band][]StereoSample{
		BandLow:  frame.Low,
		BandMid:  frame.Mid,
		BandHigh: frame.High,
	}
	gainFor := func(band Band, width float64) float64 {
		if band == BandLow {
			return 0
		}
		return width
	}

	// Measure the side peak at the smoothed width and roll this frame's width
	// back proportionally when it crosses the side limit.
	scale := 1.0
	sidePeak := 0.0
	for _, band := range bandOrder {
		gain := gainFor(band, smoothed)
		for _, sample := range bandSamples[band] {
			side := (sample.Left - sample.Right) / 2
			if peak := math.Abs(side * gain); peak > sidePeak {
				sidePeak = peak
			}
		}
	}
	sideHit := false
	if sidePeak > b.cfg.SidePeakLimit {
		scale *= b.cfg.SidePeakLimit / sidePeak
		sideHit = true
	}

	// Measure the fold-down peak at the rolled-back width and roll back again
	// when it crosses the fold limit.
	applied := smoothed * scale
	foldPeak := 0.0
	for _, band := range bandOrder {
		gain := gainFor(band, applied)
		for _, sample := range bandSamples[band] {
			mid := (sample.Left + sample.Right) / 2
			side := (sample.Left - sample.Right) / 2
			if peak := math.Abs(mid) + math.Abs(side*gain); peak > foldPeak {
				foldPeak = peak
			}
		}
	}
	foldHit := false
	if foldPeak > b.cfg.FoldPeakLimit {
		scale *= b.cfg.FoldPeakLimit / foldPeak
		foldHit = true
	}
	applied = smoothed * scale

	// Rebuild every band with the final per-band gains.
	result := StereoResult{
		FrameID:       frame.FrameID,
		AppliedWidth:  applied,
		TargetWidth:   target,
		RolledBack:    scale < 1,
		RollbackScale: scale,
		Bands:         make([]BandOutput, 0, len(bandOrder)),
	}
	for _, band := range bandOrder {
		gain := gainFor(band, applied)
		samples := bandSamples[band]
		output := BandOutput{
			Band:    band,
			Width:   gain,
			Samples: make([]StereoSample, len(samples)),
		}
		for i, sample := range samples {
			mid := (sample.Left + sample.Right) / 2
			side := (sample.Left - sample.Right) / 2 * gain
			output.Samples[i] = StereoSample{Left: mid + side, Right: mid - side}
			if peak := math.Abs(side); peak > output.SidePeak {
				output.SidePeak = peak
			}
			if peak := math.Abs(mid) + math.Abs(side); peak > output.FoldPeak {
				output.FoldPeak = peak
			}
		}
		b.bandGains[band] = gain
		result.Bands = append(result.Bands, output)
	}

	b.stats.Frames++
	if sideHit {
		b.stats.SideLimitHits++
	}
	if foldHit {
		b.stats.FoldLimitHits++
	}
	if result.RolledBack {
		b.stats.Rollbacks++
	}
	b.lastResult = result
	b.hasLast = true
	return result, nil
}

// BandWidth returns the gain used for one band in the most recent frame.
func (b *StereoWidthBalancer) BandWidth(band Band) float64 {
	return b.bandGains[band]
}

// LastResult returns the most recent frame result.
func (b *StereoWidthBalancer) LastResult() (StereoResult, bool) {
	return b.lastResult, b.hasLast
}

// Stats reports frame and rollback counters.
func (b *StereoWidthBalancer) Stats() StereoStats {
	return b.stats
}

// Reset clears the smoothed width, band gains and statistics while keeping the
// configured target width.
func (b *StereoWidthBalancer) Reset() {
	b.currentWidth = 0
	b.bandGains = map[Band]float64{BandLow: 0, BandMid: 0, BandHigh: 0}
	b.lastResult = StereoResult{}
	b.hasLast = false
	b.stats = StereoStats{}
}

// snapshotVersion tags the payload layout so Restore can reject foreign data.
const snapshotVersion = 1

type stereoSnapshot struct {
	Version      int              `json:"version"`
	CurrentWidth float64          `json:"currentWidth"`
	BandGains    map[Band]float64 `json:"bandGains"`
	HasLast      bool             `json:"hasLast"`
	LastResult   StereoResult     `json:"lastResult"`
	Stats        StereoStats      `json:"stats"`
}

// Snapshot exports the smoothed width, band gains, last result and statistics.
func (b *StereoWidthBalancer) Snapshot() ([]byte, error) {
	payload := stereoSnapshot{
		Version:      snapshotVersion,
		CurrentWidth: b.currentWidth,
		BandGains:    make(map[Band]float64, len(b.bandGains)),
		HasLast:      b.hasLast,
		LastResult:   b.lastResult,
		Stats:        b.stats,
	}
	for band, gain := range b.bandGains {
		payload.BandGains[band] = gain
	}
	return json.Marshal(payload)
}

// Restore replaces balancer state from a snapshot.
func (b *StereoWidthBalancer) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var payload stereoSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if !finite(payload.CurrentWidth) || payload.CurrentWidth < 0 {
		return ErrBadSnapshot
	}
	gains := make(map[Band]float64, len(bandOrder))
	for _, band := range bandOrder {
		gain, ok := payload.BandGains[band]
		if !ok || !finite(gain) || gain < 0 {
			return ErrBadSnapshot
		}
		gains[band] = gain
	}
	b.currentWidth = payload.CurrentWidth
	b.bandGains = gains
	b.hasLast = payload.HasLast
	b.lastResult = payload.LastResult
	b.stats = payload.Stats
	return nil
}

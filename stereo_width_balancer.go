package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
	cfg StereoConfig
}

// NewStereoWidthBalancer builds a balancer from the supplied bounds.
func NewStereoWidthBalancer(cfg StereoConfig) (*StereoWidthBalancer, error) {
	return nil, errNotImplemented
}

// Config returns the bounds the balancer was built with.
func (b *StereoWidthBalancer) Config() StereoConfig {
	return b.cfg
}

// SetTargetWidth replaces the target width used by later frames.
func (b *StereoWidthBalancer) SetTargetWidth(width float64) error {
	return errNotImplemented
}

// TargetWidth returns the configured target width.
func (b *StereoWidthBalancer) TargetWidth() float64 {
	return 0
}

// CurrentWidth returns the smoothed width before any per-frame rollback.
func (b *StereoWidthBalancer) CurrentWidth() float64 {
	return 0
}

// ProcessFrame decomposes one frame, scales the side component per band and
// protects the output against both peak limits.
func (b *StereoWidthBalancer) ProcessFrame(frame BandFrame) (StereoResult, error) {
	return StereoResult{}, errNotImplemented
}

// BandWidth returns the gain used for one band in the most recent frame.
func (b *StereoWidthBalancer) BandWidth(band Band) float64 {
	return 0
}

// LastResult returns the most recent frame result.
func (b *StereoWidthBalancer) LastResult() (StereoResult, bool) {
	return StereoResult{}, false
}

// Stats reports frame and rollback counters.
func (b *StereoWidthBalancer) Stats() StereoStats {
	return StereoStats{}
}

// Reset clears the smoothed width, band gains and statistics while keeping the
// configured target width.
func (b *StereoWidthBalancer) Reset() {}

// Snapshot exports the smoothed width, band gains, last result and statistics.
func (b *StereoWidthBalancer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces balancer state from a snapshot.
func (b *StereoWidthBalancer) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while configuring the synthesizer and while applying grain.
var (
	ErrInvalidConfig  = errors.New("invalid film grain config")
	ErrInvalidRequest = errors.New("invalid grain request")
	ErrInvalidPixel   = errors.New("invalid grain pixel")
	ErrNoLens         = errors.New("lens not set")
	ErrInvalidCurve   = errors.New("invalid grain curve")
	ErrBadSnapshot    = errors.New("malformed film grain snapshot")
)

// GrainConfig carries the per-frame pixel budget, octave count and color
// intensity.
type GrainConfig struct {
	MaxPixelsPerFrame int
	Octaves           int
	ColorIntensity    float64
}

// PixelColor is one input color with components in the zero to one range.
type PixelColor struct {
	R float64
	G float64
	B float64
}

// PixelSample pairs one pixel position with its source color.
type PixelSample struct {
	X     int
	Y     int
	Color PixelColor
}

// GrainPixel is one synthesized grain result.
type GrainPixel struct {
	X         int
	Y         int
	R         float64
	G         float64
	B         float64
	Amplitude float64
	Processed bool
}

// CurvePoint maps one luminance level to a grain amplitude.
type CurvePoint struct {
	Luminance float64
	Amplitude float64
}

// GrainFrameInfo reports the state of the current frame.
type GrainFrameInfo struct {
	LensID    string
	Frame     uint64
	Processed int
	Skipped   int
	Budget    int
}

// GrainStats reports the work accumulated by the synthesizer.
type GrainStats struct {
	Frames        int
	Pixels        int
	Reused        int
	BudgetSkipped int
}

// FilmGrainSynthesizer derives a deterministic grain field per lens and frame
// and applies it under a per-frame pixel budget.
type FilmGrainSynthesizer struct {
	cfg       GrainConfig
	lensID    string
	frame     uint64
	curve     []CurvePoint
	processed int
	cache     map[[2]int]GrainPixel
	stats     GrainStats
	mu        sync.Mutex
}

// NewFilmGrainSynthesizer builds a synthesizer that keeps the given config.
func NewFilmGrainSynthesizer(cfg GrainConfig) *FilmGrainSynthesizer {
	return &FilmGrainSynthesizer{cfg: cfg}
}

// ValidateGrainConfig checks the pixel budget, octave count and color
// intensity.
func ValidateGrainConfig(cfg GrainConfig) error {
	return errNotImplemented
}

// Config returns the parameters the synthesizer was built with.
func (g *FilmGrainSynthesizer) Config() GrainConfig {
	return g.cfg
}

// SetLens selects the lens whose grain seed is used by subsequent frames.
func (g *FilmGrainSynthesizer) SetLens(lensID string) error {
	return errNotImplemented
}

// LensID returns the current lens identifier.
func (g *FilmGrainSynthesizer) LensID() string {
	return ""
}

// AdvanceFrame moves to the next frame and clears the per-frame pixel cache.
func (g *FilmGrainSynthesizer) AdvanceFrame() uint64 {
	return 0
}

// CurrentFrame returns the current frame number.
func (g *FilmGrainSynthesizer) CurrentFrame() uint64 {
	return 0
}

// SetColorIntensity changes the mono to color grain blend.
func (g *FilmGrainSynthesizer) SetColorIntensity(intensity float64) error {
	return errNotImplemented
}

// SetMaxPixelsPerFrame changes the per-frame pixel budget.
func (g *FilmGrainSynthesizer) SetMaxPixelsPerFrame(n int) error {
	return errNotImplemented
}

// SetCurve replaces the luminance to amplitude curve.
func (g *FilmGrainSynthesizer) SetCurve(curve []CurvePoint) error {
	return errNotImplemented
}

// Curve returns a copy of the current luminance mapping curve.
func (g *FilmGrainSynthesizer) Curve() []CurvePoint {
	return nil
}

// ApplyPixel synthesizes grain for one pixel in the current frame.
func (g *FilmGrainSynthesizer) ApplyPixel(x, y int, color PixelColor) (GrainPixel, error) {
	return GrainPixel{}, errNotImplemented
}

// ApplyPixels synthesizes grain for a batch of pixels in the current frame.
func (g *FilmGrainSynthesizer) ApplyPixels(pixels []PixelSample) ([]GrainPixel, error) {
	return nil, errNotImplemented
}

// FrameInfo reports the state of the current frame.
func (g *FilmGrainSynthesizer) FrameInfo() (GrainFrameInfo, bool) {
	return GrainFrameInfo{}, false
}

// Stats reports the accumulated synthesizer counters.
func (g *FilmGrainSynthesizer) Stats() GrainStats {
	return GrainStats{}
}

// Reset clears the lens, frame, curve, cache and counters.
func (g *FilmGrainSynthesizer) Reset() error {
	return errNotImplemented
}

// Snapshot exports the config, lens, frame, curve, cache and counters.
func (g *FilmGrainSynthesizer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the synthesizer state from a snapshot.
func (g *FilmGrainSynthesizer) Restore(data []byte) error {
	return errNotImplemented
}

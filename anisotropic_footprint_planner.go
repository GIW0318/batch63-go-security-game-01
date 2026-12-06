package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while configuring the planner and while planning pixels.
var (
	ErrInvalidConfig    = errors.New("invalid footprint planner config")
	ErrInvalidFootprint = errors.New("invalid pixel derivative")
	ErrBadSnapshot      = errors.New("malformed footprint planner snapshot")
)

// FootprintConfig carries the texture size and the limits used while planning
// one pixel footprint.
type FootprintConfig struct {
	TextureWidth  int
	TextureHeight int
	MaxAnisotropy int
	MaxSamples    int
	MaxMipLevel   int
}

// PixelDerivatives is the per-pixel change of the texture coordinates along
// the screen x and y axes.
type PixelDerivatives struct {
	DDXU float64
	DDXV float64
	DDYU float64
	DDYV float64
}

// Footprint describes the texture space ellipse of one pixel.
type Footprint struct {
	Major      float64
	Minor      float64
	Ratio      float64
	Degenerate bool
	Isotropic  bool
}

// FootprintDecision is the mip level and sample count chosen for one pixel.
type FootprintDecision struct {
	Major         float64
	Minor         float64
	Ratio         float64
	MipLevel      int
	SampleCount   int
	BudgetLimited bool
	Taper         bool
}

// PlannerStats reports the work accumulated by the planner.
type PlannerStats struct {
	Pixels           int
	TotalSamples     int
	BudgetDowngrades int
	Degenerate       int
}

type footprintSnapshot struct {
	Kind    string            `json:"kind"`
	Version int               `json:"version"`
	Config  FootprintConfig   `json:"config"`
	Stats   PlannerStats      `json:"stats"`
	Last    FootprintDecision `json:"last"`
	HasLast bool              `json:"has_last"`
}

// AnisotropicFootprintPlanner turns screen space derivatives into footprint
// axis lengths, mip levels and per-pixel sample counts.
type AnisotropicFootprintPlanner struct {
	cfg     FootprintConfig
	stats   PlannerStats
	last    FootprintDecision
	hasLast bool
	mu      sync.Mutex
}

// NewAnisotropicFootprintPlanner builds a planner that keeps the given config.
func NewAnisotropicFootprintPlanner(cfg FootprintConfig) *AnisotropicFootprintPlanner {
	return &AnisotropicFootprintPlanner{cfg: cfg}
}

// ValidateFootprintConfig checks that every limit can be used while planning.
func ValidateFootprintConfig(cfg FootprintConfig) error {
	return errNotImplemented
}

// Config returns the limits the planner was built with.
func (p *AnisotropicFootprintPlanner) Config() FootprintConfig {
	return p.cfg
}

// Configure replaces the limits after validating the new values.
func (p *AnisotropicFootprintPlanner) Configure(cfg FootprintConfig) error {
	return errNotImplemented
}

// BuildFootprint converts one set of UV derivatives into footprint axes.
func (p *AnisotropicFootprintPlanner) BuildFootprint(d PixelDerivatives) (Footprint, error) {
	return Footprint{}, errNotImplemented
}

// SelectMip returns the mip level implied by the major and minor axis lengths.
func (p *AnisotropicFootprintPlanner) SelectMip(major, minor float64) int {
	return 0
}

// SampleCount returns the cone sample count implied by a footprint.
func (p *AnisotropicFootprintPlanner) SampleCount(f Footprint) int {
	return 0
}

// PlanPixel builds the footprint and decides the mip level and sample count.
func (p *AnisotropicFootprintPlanner) PlanPixel(d PixelDerivatives) (FootprintDecision, error) {
	return FootprintDecision{}, errNotImplemented
}

// PlanRow plans one row of pixels. Every derivative is validated before any
// decision is recorded.
func (p *AnisotropicFootprintPlanner) PlanRow(ds []PixelDerivatives) ([]FootprintDecision, error) {
	return nil, errNotImplemented
}

// SetMaxSamples changes the per-pixel sample budget.
func (p *AnisotropicFootprintPlanner) SetMaxSamples(n int) error {
	return errNotImplemented
}

// SetMaxAnisotropy changes the anisotropy ratio cap.
func (p *AnisotropicFootprintPlanner) SetMaxAnisotropy(n int) error {
	return errNotImplemented
}

// LastDecision returns the most recent successful decision.
func (p *AnisotropicFootprintPlanner) LastDecision() (FootprintDecision, bool) {
	return FootprintDecision{}, false
}

// Stats reports the accumulated planning counters.
func (p *AnisotropicFootprintPlanner) Stats() PlannerStats {
	return PlannerStats{}
}

// Reset clears the accumulated counters and the last decision.
func (p *AnisotropicFootprintPlanner) Reset() error {
	return errNotImplemented
}

// Snapshot exports the configuration, counters and last decision.
func (p *AnisotropicFootprintPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the planner state from a snapshot.
func (p *AnisotropicFootprintPlanner) Restore(data []byte) error {
	return errNotImplemented
}

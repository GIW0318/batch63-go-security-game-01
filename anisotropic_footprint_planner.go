package task

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
)

// Errors reported while configuring the planner and while planning pixels.
var (
	ErrInvalidConfig    = errors.New("invalid footprint planner config")
	ErrInvalidFootprint = errors.New("invalid pixel derivative")
	ErrBadSnapshot      = errors.New("malformed footprint planner snapshot")
)

const (
	snapshotKind    = "anisotropic_footprint_planner"
	snapshotVersion = 1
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
	if cfg.TextureWidth <= 0 || cfg.TextureHeight <= 0 ||
		cfg.MaxAnisotropy <= 0 || cfg.MaxSamples <= 0 || cfg.MaxMipLevel < 0 {
		return ErrInvalidConfig
	}
	return nil
}

// Config returns the limits the planner was built with.
func (p *AnisotropicFootprintPlanner) Config() FootprintConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// Configure replaces the limits after validating the new values.
func (p *AnisotropicFootprintPlanner) Configure(cfg FootprintConfig) error {
	if err := ValidateFootprintConfig(cfg); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = cfg
	return nil
}

// BuildFootprint converts one set of UV derivatives into footprint axes.
func (p *AnisotropicFootprintPlanner) BuildFootprint(d PixelDerivatives) (Footprint, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.buildFootprintLocked(d)
}

// SelectMip returns the mip level implied by the major axis length and the
// anisotropy cap. The minor axis never participates in mip selection.
func (p *AnisotropicFootprintPlanner) SelectMip(major, minor float64) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.selectMipLocked(major)
}

// SampleCount returns the cone sample count implied by a footprint.
func (p *AnisotropicFootprintPlanner) SampleCount(f Footprint) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sampleCountLocked(f)
}

// PlanPixel builds the footprint and decides the mip level and sample count.
func (p *AnisotropicFootprintPlanner) PlanPixel(d PixelDerivatives) (FootprintDecision, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.planLocked(d)
}

// PlanRow plans one row of pixels. Every derivative is validated before any
// decision is recorded.
func (p *AnisotropicFootprintPlanner) PlanRow(ds []PixelDerivatives) ([]FootprintDecision, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, d := range ds {
		if !finiteDerivatives(d) {
			return nil, ErrInvalidFootprint
		}
	}
	decisions := make([]FootprintDecision, 0, len(ds))
	for _, d := range ds {
		decision, err := p.planLocked(d)
		if err != nil {
			return nil, err
		}
		decisions = append(decisions, decision)
	}
	return decisions, nil
}

// SetMaxSamples changes the per-pixel sample budget.
func (p *AnisotropicFootprintPlanner) SetMaxSamples(n int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if n <= 0 {
		return ErrInvalidConfig
	}
	p.cfg.MaxSamples = n
	return nil
}

// SetMaxAnisotropy changes the anisotropy ratio cap.
func (p *AnisotropicFootprintPlanner) SetMaxAnisotropy(n int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if n <= 0 {
		return ErrInvalidConfig
	}
	p.cfg.MaxAnisotropy = n
	return nil
}

// LastDecision returns the most recent successful decision.
func (p *AnisotropicFootprintPlanner) LastDecision() (FootprintDecision, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.hasLast {
		return FootprintDecision{}, false
	}
	return p.last, true
}

// Stats reports the accumulated planning counters.
func (p *AnisotropicFootprintPlanner) Stats() PlannerStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

// Reset clears the accumulated counters and the last decision.
func (p *AnisotropicFootprintPlanner) Reset() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats = PlannerStats{}
	p.last = FootprintDecision{}
	p.hasLast = false
	return nil
}

// Snapshot exports the configuration, counters and last decision.
func (p *AnisotropicFootprintPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	snap := footprintSnapshot{
		Kind:    snapshotKind,
		Version: snapshotVersion,
		Config:  p.cfg,
		Stats:   p.stats,
		Last:    p.last,
		HasLast: p.hasLast,
	}
	return json.Marshal(snap)
}

// Restore replaces the planner state from a snapshot.
func (p *AnisotropicFootprintPlanner) Restore(data []byte) error {
	var snap footprintSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Kind != snapshotKind || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := ValidateFootprintConfig(snap.Config); err != nil {
		return ErrBadSnapshot
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = snap.Config
	p.stats = snap.Stats
	p.last = snap.Last
	p.hasLast = snap.HasLast
	return nil
}

func finiteDerivatives(d PixelDerivatives) bool {
	return !math.IsNaN(d.DDXU) && !math.IsInf(d.DDXU, 0) &&
		!math.IsNaN(d.DDXV) && !math.IsInf(d.DDXV, 0) &&
		!math.IsNaN(d.DDYU) && !math.IsInf(d.DDYU, 0) &&
		!math.IsNaN(d.DDYV) && !math.IsInf(d.DDYV, 0)
}

func (p *AnisotropicFootprintPlanner) buildFootprintLocked(d PixelDerivatives) (Footprint, error) {
	if !finiteDerivatives(d) {
		return Footprint{}, ErrInvalidFootprint
	}
	dxU := math.Abs(d.DDXU) * float64(p.cfg.TextureWidth)
	dxV := math.Abs(d.DDXV) * float64(p.cfg.TextureHeight)
	dyU := math.Abs(d.DDYU) * float64(p.cfg.TextureWidth)
	dyV := math.Abs(d.DDYV) * float64(p.cfg.TextureHeight)

	axisX := math.Hypot(dxU, dxV)
	axisY := math.Hypot(dyU, dyV)
	major := math.Max(axisX, axisY)
	minor := math.Min(axisX, axisY)

	footprint := Footprint{Major: major, Minor: minor}
	if major == 0 {
		footprint.Degenerate = true
		return footprint, nil
	}
	if major == minor {
		footprint.Isotropic = true
	}
	footprint.Ratio = major / math.Max(minor, 1.0)
	return footprint, nil
}

func (p *AnisotropicFootprintPlanner) selectMipLocked(major float64) int {
	if major <= 0 {
		return 0
	}
	mip := int(math.Floor(math.Log2(major / float64(p.cfg.MaxAnisotropy))))
	if mip < 0 {
		mip = 0
	}
	if mip > p.cfg.MaxMipLevel {
		mip = p.cfg.MaxMipLevel
	}
	return mip
}

func (p *AnisotropicFootprintPlanner) sampleCountLocked(f Footprint) int {
	if f.Degenerate {
		return 1
	}
	samples := int(math.Ceil(f.Ratio))
	if samples < 1 {
		samples = 1
	}
	if samples > p.cfg.MaxAnisotropy {
		samples = p.cfg.MaxAnisotropy
	}
	return samples
}

func (p *AnisotropicFootprintPlanner) planLocked(d PixelDerivatives) (FootprintDecision, error) {
	footprint, err := p.buildFootprintLocked(d)
	if err != nil {
		return FootprintDecision{}, err
	}

	decision := FootprintDecision{
		Major: footprint.Major,
		Minor: footprint.Minor,
		Ratio: footprint.Ratio,
	}

	if footprint.Degenerate {
		decision.MipLevel = 0
		decision.SampleCount = 1
		p.stats.Degenerate++
	} else {
		decision.MipLevel = p.selectMipLocked(footprint.Major)
		decision.SampleCount = p.sampleCountLocked(footprint)
		decision.Taper = !footprint.Isotropic

		if decision.SampleCount > p.cfg.MaxSamples {
			decision.BudgetLimited = true
			decision.MipLevel++
			if decision.MipLevel > p.cfg.MaxMipLevel {
				decision.MipLevel = p.cfg.MaxMipLevel
			}
			decision.SampleCount = p.sampleCountLocked(footprint)
			if decision.SampleCount > p.cfg.MaxSamples {
				decision.SampleCount = p.cfg.MaxSamples
			}
		}
	}

	p.stats.Pixels++
	p.stats.TotalSamples += decision.SampleCount
	if decision.BudgetLimited {
		p.stats.BudgetDowngrades++
	}
	p.last = decision
	p.hasLast = true
	return decision, nil
}

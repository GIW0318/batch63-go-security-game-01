package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while adding layers, applying damage and restoring state.
var (
	ErrInvalidConfig  = errors.New("invalid shield configuration")
	ErrInvalidRequest = errors.New("invalid shield request")
	ErrInvalidFrame   = errors.New("invalid frame count")
	ErrShieldExists   = errors.New("shield already exists")
	ErrShieldNotFound = errors.New("shield not found")
	ErrLayerBudget    = errors.New("shield layer budget exhausted")
	ErrBadSnapshot    = errors.New("malformed shield snapshot")
)

// ShieldConfig carries the layer budget, the reduced absorption factor for
// mismatched damage types, the default layer duration and the initial health.
type ShieldConfig struct {
	MaxLayers             int
	MismatchFactorPercent int
	DefaultDurationFrames int
	InitialHealth         int
}

// ShieldRequest asks to add one shield layer with its own damage type.
type ShieldRequest struct {
	ShieldID       string
	DamageType     string
	Amount         int
	DurationFrames int
}

// ShieldLayer is one layer of the shield stack.
type ShieldLayer struct {
	ShieldID     string
	DamageType   string
	Remaining    int
	Max          int
	InsertOrder  int
	ExpiresFrame int
}

// DamageEvent is one damage segment applied to the layer stack.
type DamageEvent struct {
	DamageID   string
	DamageType string
	Amount     int
}

// LayerAbsorb records how much one layer absorbed from a damage segment.
type LayerAbsorb struct {
	ShieldID   string
	DamageType string
	Absorbed   int
	Remaining  int
	Depleted   bool
}

// DamageReport is the per-segment result of shield absorption.
type DamageReport struct {
	DamageID    string
	DamageType  string
	Amount      int
	Absorbed    []LayerAbsorb
	ToHealth    int
	HealthAfter int
	Frame       int
}

// ShieldStats summarises the layer stack and the absorbed totals.
type ShieldStats struct {
	Layers         int
	TotalRemaining int
	Health         int
	AbsorbedTotal  int
	ToHealthTotal  int
	Expired        int
}

// ShieldLayerAbsorber owns the typed shield stack, its per-layer absorption
// budget and the health pool behind it.
type ShieldLayerAbsorber struct {
	cfg           ShieldConfig
	frame         int
	health        int
	layers        []ShieldLayer
	nextOrder     int
	absorbedTotal int
	toHealthTotal int
	expired       int
	mu            sync.Mutex
}

func validConfig(cfg ShieldConfig) bool {
	return cfg.MaxLayers > 0 &&
		cfg.DefaultDurationFrames > 0 &&
		cfg.InitialHealth > 0 &&
		cfg.MismatchFactorPercent >= 0 &&
		cfg.MismatchFactorPercent <= 100
}

// NewShieldLayerAbsorber builds an absorber with the given configuration.
func NewShieldLayerAbsorber(cfg ShieldConfig) (*ShieldLayerAbsorber, error) {
	if !validConfig(cfg) {
		return nil, ErrInvalidConfig
	}
	return &ShieldLayerAbsorber{
		cfg:       cfg,
		health:    cfg.InitialHealth,
		nextOrder: 1,
	}, nil
}

// Config returns the limits the absorber was built with.
func (a *ShieldLayerAbsorber) Config() ShieldConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetFrame moves the logical frame counter used for layer expiry.
func (a *ShieldLayerAbsorber) SetFrame(frame int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.frame = frame
}

// Frame returns the current logical frame.
func (a *ShieldLayerAbsorber) Frame() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frame
}

// AddShield inserts one shield layer into the stack.
func (a *ShieldLayerAbsorber) AddShield(req ShieldRequest) (ShieldLayer, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if req.ShieldID == "" || req.DamageType == "" || req.Amount <= 0 || req.DurationFrames < 0 {
		return ShieldLayer{}, ErrInvalidRequest
	}
	for _, layer := range a.layers {
		if layer.ShieldID == req.ShieldID {
			return ShieldLayer{}, ErrShieldExists
		}
	}

	duration := req.DurationFrames
	if duration == 0 || duration > a.cfg.DefaultDurationFrames {
		duration = a.cfg.DefaultDurationFrames
	}
	layer := ShieldLayer{
		ShieldID:     req.ShieldID,
		DamageType:   req.DamageType,
		Remaining:    req.Amount,
		Max:          req.Amount,
		InsertOrder:  a.nextOrder,
		ExpiresFrame: a.frame + duration,
	}

	if len(a.layers) >= a.cfg.MaxLayers {
		victim := -1
		for i, existing := range a.layers {
			if existing.Remaining >= existing.Max {
				continue
			}
			if victim == -1 || existing.ExpiresFrame < a.layers[victim].ExpiresFrame {
				victim = i
			}
		}
		if victim == -1 {
			return ShieldLayer{}, ErrLayerBudget
		}
		a.layers = append(a.layers[:victim], a.layers[victim+1:]...)
	}

	a.layers = append(a.layers, layer)
	a.nextOrder++
	return layer, nil
}

// expireDueLocked removes every layer whose expiry frame has been reached and
// returns the removed layers in insertion order.
func (a *ShieldLayerAbsorber) expireDueLocked() []ShieldLayer {
	var removed []ShieldLayer
	kept := a.layers[:0]
	for _, layer := range a.layers {
		if layer.ExpiresFrame <= a.frame {
			removed = append(removed, layer)
			continue
		}
		kept = append(kept, layer)
	}
	if len(removed) > 0 {
		a.layers = kept
		a.expired += len(removed)
	}
	return removed
}

// applyDamageLocked settles one damage segment against the layer stack. The
// event must already be validated.
func (a *ShieldLayerAbsorber) applyDamageLocked(ev DamageEvent) DamageReport {
	a.expireDueLocked()

	remaining := ev.Amount
	report := DamageReport{
		DamageID:   ev.DamageID,
		DamageType: ev.DamageType,
		Amount:     ev.Amount,
		Frame:      a.frame,
	}

	absorb := func(mismatched bool) {
		if remaining <= 0 {
			return
		}
		for i := range a.layers {
			if remaining <= 0 {
				return
			}
			layer := &a.layers[i]
			if layer.Remaining <= 0 {
				continue
			}
			if mismatched != (layer.DamageType != ev.DamageType) {
				continue
			}
			amount := remaining
			if mismatched {
				amount = int(int64(remaining) * int64(a.cfg.MismatchFactorPercent) / 100)
			}
			if amount > layer.Remaining {
				amount = layer.Remaining
			}
			if amount <= 0 {
				continue
			}
			layer.Remaining -= amount
			remaining -= amount
			a.absorbedTotal += amount
			report.Absorbed = append(report.Absorbed, LayerAbsorb{
				ShieldID:   layer.ShieldID,
				DamageType: layer.DamageType,
				Absorbed:   amount,
				Remaining:  layer.Remaining,
				Depleted:   layer.Remaining == 0,
			})
		}
	}

	absorb(false)
	absorb(true)

	if remaining > 0 {
		toHealth := remaining
		if toHealth > a.health {
			toHealth = a.health
		}
		a.health -= toHealth
		a.toHealthTotal += toHealth
		report.ToHealth = toHealth
	}
	report.HealthAfter = a.health
	return report
}

func validDamageEvent(ev DamageEvent) bool {
	return ev.DamageID != "" && ev.DamageType != "" && ev.Amount > 0
}

// ApplyDamage absorbs one damage segment across the layer stack and reports
// the penetration to health.
func (a *ShieldLayerAbsorber) ApplyDamage(ev DamageEvent) (DamageReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validDamageEvent(ev) {
		return DamageReport{}, ErrInvalidRequest
	}
	return a.applyDamageLocked(ev), nil
}

// ApplyFrame settles several damage segments of the same frame in ascending
// damage ID order.
func (a *ShieldLayerAbsorber) ApplyFrame(events []DamageEvent) ([]DamageReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	for _, ev := range events {
		if !validDamageEvent(ev) {
			return nil, ErrInvalidRequest
		}
	}
	ordered := make([]DamageEvent, len(events))
	copy(ordered, events)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].DamageID < ordered[j].DamageID
	})

	reports := make([]DamageReport, 0, len(ordered))
	for _, ev := range ordered {
		reports = append(reports, a.applyDamageLocked(ev))
	}
	return reports, nil
}

// Advance moves the frame counter and expires layers.
func (a *ShieldLayerAbsorber) Advance(frames int) ([]ShieldLayer, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frames < 0 {
		return nil, ErrInvalidFrame
	}
	a.frame += frames
	return a.expireDueLocked(), nil
}

// RemoveShield removes one layer by identity.
func (a *ShieldLayerAbsorber) RemoveShield(shieldID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	for i, layer := range a.layers {
		if layer.ShieldID == shieldID {
			a.layers = append(a.layers[:i], a.layers[i+1:]...)
			return nil
		}
	}
	return ErrShieldNotFound
}

// Layers returns the layer stack in insertion order.
func (a *ShieldLayerAbsorber) Layers() []ShieldLayer {
	a.mu.Lock()
	defer a.mu.Unlock()

	layers := make([]ShieldLayer, len(a.layers))
	copy(layers, a.layers)
	return layers
}

// Health returns the remaining health behind the shield stack.
func (a *ShieldLayerAbsorber) Health() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.health
}

// Stats reports layer count, remaining absorption, health and totals.
func (a *ShieldLayerAbsorber) Stats() ShieldStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := ShieldStats{
		Layers:        len(a.layers),
		Health:        a.health,
		AbsorbedTotal: a.absorbedTotal,
		ToHealthTotal: a.toHealthTotal,
		Expired:       a.expired,
	}
	for _, layer := range a.layers {
		stats.TotalRemaining += layer.Remaining
	}
	return stats
}

type snapshotState struct {
	Config        ShieldConfig  `json:"config"`
	Frame         int           `json:"frame"`
	Health        int           `json:"health"`
	Layers        []ShieldLayer `json:"layers"`
	NextOrder     int           `json:"nextOrder"`
	AbsorbedTotal int           `json:"absorbedTotal"`
	ToHealthTotal int           `json:"toHealthTotal"`
	Expired       int           `json:"expired"`
}

// Snapshot exports the configuration, frame, layer stack and totals.
func (a *ShieldLayerAbsorber) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state := snapshotState{
		Config:        a.cfg,
		Frame:         a.frame,
		Health:        a.health,
		Layers:        append([]ShieldLayer(nil), a.layers...),
		NextOrder:     a.nextOrder,
		AbsorbedTotal: a.absorbedTotal,
		ToHealthTotal: a.toHealthTotal,
		Expired:       a.expired,
	}
	return json.Marshal(state)
}

// Restore replaces the whole absorber state from a snapshot.
func (a *ShieldLayerAbsorber) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if !validConfig(state.Config) || state.Health < 0 || state.NextOrder <= 0 ||
		state.AbsorbedTotal < 0 || state.ToHealthTotal < 0 || state.Expired < 0 ||
		len(state.Layers) > state.Config.MaxLayers {
		return ErrBadSnapshot
	}
	seen := make(map[string]bool, len(state.Layers))
	for _, layer := range state.Layers {
		if layer.ShieldID == "" || layer.DamageType == "" || layer.Max <= 0 ||
			layer.Remaining < 0 || layer.Remaining > layer.Max || seen[layer.ShieldID] {
			return ErrBadSnapshot
		}
		seen[layer.ShieldID] = true
	}

	a.cfg = state.Config
	a.frame = state.Frame
	a.health = state.Health
	a.layers = append([]ShieldLayer(nil), state.Layers...)
	a.nextOrder = state.NextOrder
	a.absorbedTotal = state.AbsorbedTotal
	a.toHealthTotal = state.ToHealthTotal
	a.expired = state.Expired
	return nil
}

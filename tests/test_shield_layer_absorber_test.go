package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-02"
)

func newShieldAbsorber(t *testing.T, maxLayers, factor, duration, health int) *impl.ShieldLayerAbsorber {
	t.Helper()
	a, err := impl.NewShieldLayerAbsorber(impl.ShieldConfig{
		MaxLayers:             maxLayers,
		MismatchFactorPercent: factor,
		DefaultDurationFrames: duration,
		InitialHealth:         health,
	})
	if err != nil {
		t.Fatalf("NewShieldLayerAbsorber failed: %v", err)
	}
	return a
}

func mustAddShield(t *testing.T, a *impl.ShieldLayerAbsorber, id, damageType string, amount, duration int) impl.ShieldLayer {
	t.Helper()
	layer, err := a.AddShield(impl.ShieldRequest{
		ShieldID:       id,
		DamageType:     damageType,
		Amount:         amount,
		DurationFrames: duration,
	})
	if err != nil {
		t.Fatalf("AddShield(%q) failed: %v", id, err)
	}
	return layer
}

func mustApplyDamage(t *testing.T, a *impl.ShieldLayerAbsorber, id, damageType string, amount int) impl.DamageReport {
	t.Helper()
	report, err := a.ApplyDamage(impl.DamageEvent{DamageID: id, DamageType: damageType, Amount: amount})
	if err != nil {
		t.Fatalf("ApplyDamage(%q) failed: %v", id, err)
	}
	return report
}

func TestNewShieldLayerAbsorberValidatesConfig(t *testing.T) {
	bad := []impl.ShieldConfig{
		{MaxLayers: 0, MismatchFactorPercent: 25, DefaultDurationFrames: 3, InitialHealth: 100},
		{MaxLayers: 2, MismatchFactorPercent: -1, DefaultDurationFrames: 3, InitialHealth: 100},
		{MaxLayers: 2, MismatchFactorPercent: 101, DefaultDurationFrames: 3, InitialHealth: 100},
		{MaxLayers: 2, MismatchFactorPercent: 25, DefaultDurationFrames: 0, InitialHealth: 100},
		{MaxLayers: 2, MismatchFactorPercent: 25, DefaultDurationFrames: 3, InitialHealth: 0},
	}
	for _, cfg := range bad {
		if _, err := impl.NewShieldLayerAbsorber(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	a, err := impl.NewShieldLayerAbsorber(impl.ShieldConfig{MaxLayers: 2, MismatchFactorPercent: 25, DefaultDurationFrames: 3, InitialHealth: 100})
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if got := a.Config(); got.MaxLayers != 2 || got.MismatchFactorPercent != 25 || got.DefaultDurationFrames != 3 || got.InitialHealth != 100 {
		t.Fatalf("Config = %+v, want the constructor configuration", got)
	}
}

func TestAddShieldStoresLayerAndCapsDuration(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	a.SetFrame(3)
	first := mustAddShield(t, a, "shield-1", "fire", 40, 3)
	if first.ShieldID != "shield-1" || first.DamageType != "fire" || first.Remaining != 40 || first.Max != 40 {
		t.Fatalf("first layer = %+v, want a full fire layer of 40", first)
	}
	if first.InsertOrder != 1 || first.ExpiresFrame != 6 {
		t.Fatalf("first layer order/expiry = %d/%d, want 1/6", first.InsertOrder, first.ExpiresFrame)
	}
	second := mustAddShield(t, a, "shield-2", "frost", 20, 0)
	if second.ExpiresFrame != 8 {
		t.Fatalf("default duration expiry = %d, want 8", second.ExpiresFrame)
	}
	third := mustAddShield(t, a, "shield-3", "physical", 10, 99)
	if third.ExpiresFrame != 8 {
		t.Fatalf("capped duration expiry = %d, want 8", third.ExpiresFrame)
	}
	layers := a.Layers()
	if len(layers) != 3 || layers[0].ShieldID != "shield-1" || layers[1].ShieldID != "shield-2" || layers[2].ShieldID != "shield-3" {
		t.Fatalf("Layers = %+v, want insertion order", layers)
	}
}

func TestAddShieldRejectsInvalidAndDuplicateLayers(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	bad := []impl.ShieldRequest{
		{ShieldID: "", DamageType: "fire", Amount: 10},
		{ShieldID: "shield-1", DamageType: "", Amount: 10},
		{ShieldID: "shield-1", DamageType: "fire", Amount: 0},
		{ShieldID: "shield-1", DamageType: "fire", Amount: -1},
		{ShieldID: "shield-1", DamageType: "fire", Amount: 10, DurationFrames: -1},
	}
	for _, req := range bad {
		if _, err := a.AddShield(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("AddShield(%+v) error = %v, want ErrInvalidRequest", req, err)
		}
	}
	mustAddShield(t, a, "shield-1", "fire", 10, 2)
	if _, err := a.AddShield(impl.ShieldRequest{ShieldID: "shield-1", DamageType: "frost", Amount: 5}); !errors.Is(err, impl.ErrShieldExists) {
		t.Fatalf("duplicate shield error = %v, want ErrShieldExists", err)
	}
	if stats := a.Stats(); stats.Layers != 1 || stats.TotalRemaining != 10 {
		t.Fatalf("stats = %+v, want one layer with 10 remaining", stats)
	}
}

func TestAddShieldReplacesEarliestExpiringNonFullLayer(t *testing.T) {
	a := newShieldAbsorber(t, 2, 0, 5, 100)
	a.SetFrame(0)
	mustAddShield(t, a, "shield-a", "fire", 10, 2)
	mustAddShield(t, a, "shield-b", "frost", 10, 5)
	if _, err := a.AddShield(impl.ShieldRequest{ShieldID: "shield-c", DamageType: "fire", Amount: 10, DurationFrames: 1}); !errors.Is(err, impl.ErrLayerBudget) {
		t.Fatalf("full stack add error = %v, want ErrLayerBudget", err)
	}
	report := mustApplyDamage(t, a, "hit-1", "frost", 4)
	if report.ToHealth != 0 {
		t.Fatalf("damage report = %+v, want full absorption by the matching full layer", report)
	}
	mustAddShield(t, a, "shield-c", "fire", 10, 1)
	layers := a.Layers()
	if len(layers) != 2 {
		t.Fatalf("Layers = %+v, want two layers after replacement", layers)
	}
	seen := map[string]bool{}
	for _, layer := range layers {
		seen[layer.ShieldID] = true
	}
	if seen["shield-b"] || !seen["shield-a"] || !seen["shield-c"] {
		t.Fatalf("layers after replacement = %+v, want shield-a and shield-c", layers)
	}
}

func TestApplyDamageAbsorbsSameTypeLayerFully(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	mustAddShield(t, a, "shield-1", "fire", 100, 5)
	report := mustApplyDamage(t, a, "hit-1", "fire", 40)
	if len(report.Absorbed) != 1 {
		t.Fatalf("report = %+v, want one absorbing layer", report)
	}
	entry := report.Absorbed[0]
	if entry.ShieldID != "shield-1" || entry.Absorbed != 40 || entry.Remaining != 60 || entry.Depleted {
		t.Fatalf("absorbed entry = %+v, want 40 absorbed with 60 remaining", entry)
	}
	if report.ToHealth != 0 || report.HealthAfter != 100 {
		t.Fatalf("report health = %d/%d, want no health loss", report.ToHealth, report.HealthAfter)
	}
	if layers := a.Layers(); layers[0].Remaining != 60 {
		t.Fatalf("layer remaining = %d, want 60", layers[0].Remaining)
	}
	if stats := a.Stats(); stats.AbsorbedTotal != 40 || stats.ToHealthTotal != 0 {
		t.Fatalf("stats = %+v, want 40 absorbed and no health loss", stats)
	}
}

func TestApplyDamageCarriesOverkillToHealth(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	mustAddShield(t, a, "shield-1", "fire", 30, 5)
	mustAddShield(t, a, "shield-2", "fire", 30, 5)
	report := mustApplyDamage(t, a, "hit-1", "fire", 100)
	if len(report.Absorbed) != 2 {
		t.Fatalf("report = %+v, want both same-type layers to absorb", report)
	}
	if report.Absorbed[0].ShieldID != "shield-1" || report.Absorbed[0].Absorbed != 30 || !report.Absorbed[0].Depleted {
		t.Fatalf("first absorbed entry = %+v, want shield-1 fully depleted", report.Absorbed[0])
	}
	if report.Absorbed[1].ShieldID != "shield-2" || report.Absorbed[1].Absorbed != 30 || !report.Absorbed[1].Depleted {
		t.Fatalf("second absorbed entry = %+v, want shield-2 fully depleted", report.Absorbed[1])
	}
	if report.ToHealth != 40 || report.HealthAfter != 60 {
		t.Fatalf("report = %+v, want 40 damage penetrating to health", report)
	}
	stats := a.Stats()
	if stats.AbsorbedTotal != 60 || stats.ToHealthTotal != 40 || stats.Health != 60 {
		t.Fatalf("stats = %+v, want 60 absorbed and 40 health lost", stats)
	}
}

func TestApplyDamageToMismatchedLayerUsesReducedFactor(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	mustAddShield(t, a, "shield-1", "fire", 100, 5)
	report := mustApplyDamage(t, a, "hit-1", "physical", 100)
	if len(report.Absorbed) != 1 {
		t.Fatalf("report = %+v, want the mismatched layer to absorb", report)
	}
	entry := report.Absorbed[0]
	if entry.Absorbed != 25 || entry.Remaining != 75 || entry.Depleted {
		t.Fatalf("mismatched entry = %+v, want 25 absorbed and the layer not depleted", entry)
	}
	if report.ToHealth != 75 || report.HealthAfter != 25 {
		t.Fatalf("report = %+v, want 75 damage to health", report)
	}
}

func TestApplyDamageWithoutLayersHitsHealth(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	report := mustApplyDamage(t, a, "hit-1", "fire", 30)
	if len(report.Absorbed) != 0 {
		t.Fatalf("report = %+v, want no absorbing layer", report)
	}
	if report.ToHealth != 30 || report.HealthAfter != 70 {
		t.Fatalf("report = %+v, want 30 damage to health", report)
	}
	if got := a.Health(); got != 70 {
		t.Fatalf("Health = %d, want 70", got)
	}
}

func TestApplyDamageClampsHealthAtZero(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 20)
	report := mustApplyDamage(t, a, "hit-1", "fire", 100)
	if report.ToHealth != 20 || report.HealthAfter != 0 {
		t.Fatalf("report = %+v, want the health loss capped at 20", report)
	}
	if got := a.Health(); got != 0 {
		t.Fatalf("Health = %d, want 0", got)
	}
}

func TestApplyDamageRejectsInvalidInputAndKeepsState(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	mustAddShield(t, a, "shield-1", "fire", 50, 5)
	bad := []impl.DamageEvent{
		{DamageID: "", DamageType: "fire", Amount: 10},
		{DamageID: "hit-1", DamageType: "", Amount: 10},
		{DamageID: "hit-1", DamageType: "fire", Amount: 0},
		{DamageID: "hit-1", DamageType: "fire", Amount: -5},
	}
	for _, ev := range bad {
		if _, err := a.ApplyDamage(ev); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("ApplyDamage(%+v) error = %v, want ErrInvalidRequest", ev, err)
		}
	}
	if layers := a.Layers(); len(layers) != 1 || layers[0].Remaining != 50 {
		t.Fatalf("layers after rejected damage = %+v, want the untouched layer", layers)
	}
	if got := a.Health(); got != 100 {
		t.Fatalf("Health after rejected damage = %d, want 100", got)
	}
	if stats := a.Stats(); stats.AbsorbedTotal != 0 || stats.ToHealthTotal != 0 {
		t.Fatalf("stats after rejected damage = %+v, want zero totals", stats)
	}
}

func TestAdvanceExpiresLayersAndRejectsNegativeFrames(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	a.SetFrame(2)
	mustAddShield(t, a, "shield-1", "fire", 50, 2)
	removed, err := a.Advance(1)
	if err != nil || len(removed) != 0 {
		t.Fatalf("Advance(1) = %+v/%v, want no removed layer", removed, err)
	}
	if layers := a.Layers(); len(layers) != 1 {
		t.Fatalf("Layers after one frame = %+v, want one layer", layers)
	}
	removed, err = a.Advance(1)
	if err != nil || len(removed) != 1 || removed[0].ShieldID != "shield-1" {
		t.Fatalf("Advance(1) = %+v/%v, want shield-1 removed", removed, err)
	}
	if layers := a.Layers(); len(layers) != 0 {
		t.Fatalf("Layers after expiry = %+v, want an empty stack", layers)
	}
	if stats := a.Stats(); stats.Expired != 1 || stats.Layers != 0 {
		t.Fatalf("stats after expiry = %+v, want one expired layer", stats)
	}
	if _, err := a.Advance(-1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("Advance(-1) error = %v, want ErrInvalidFrame", err)
	}
}

func TestRemoveShieldDeletesLayer(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	mustAddShield(t, a, "shield-1", "fire", 30, 5)
	mustAddShield(t, a, "shield-2", "frost", 20, 5)
	if err := a.RemoveShield("shield-1"); err != nil {
		t.Fatalf("RemoveShield failed: %v", err)
	}
	layers := a.Layers()
	if len(layers) != 1 || layers[0].ShieldID != "shield-2" {
		t.Fatalf("Layers after removal = %+v, want only shield-2", layers)
	}
	if err := a.RemoveShield("shield-1"); !errors.Is(err, impl.ErrShieldNotFound) {
		t.Fatalf("second removal error = %v, want ErrShieldNotFound", err)
	}
	if err := a.RemoveShield("shield-missing"); !errors.Is(err, impl.ErrShieldNotFound) {
		t.Fatalf("unknown removal error = %v, want ErrShieldNotFound", err)
	}
}

func TestLayersPreserveInsertionOrderAndStats(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	a.SetFrame(1)
	mustAddShield(t, a, "shield-a", "fire", 10, 5)
	mustAddShield(t, a, "shield-b", "frost", 20, 4)
	mustAddShield(t, a, "shield-c", "fire", 30, 3)
	layers := a.Layers()
	if len(layers) != 3 {
		t.Fatalf("Layers length = %d, want 3", len(layers))
	}
	wantIDs := []string{"shield-a", "shield-b", "shield-c"}
	wantExpiry := []int{6, 5, 4}
	for i, layer := range layers {
		if layer.ShieldID != wantIDs[i] || layer.InsertOrder != i+1 || layer.ExpiresFrame != wantExpiry[i] {
			t.Fatalf("layer %d = %+v, want %s order %d expiry %d", i, layer, wantIDs[i], i+1, wantExpiry[i])
		}
	}
	if got := a.Frame(); got != 1 {
		t.Fatalf("Frame = %d, want 1", got)
	}
	stats := a.Stats()
	if stats.Layers != 3 || stats.TotalRemaining != 60 || stats.Health != 100 {
		t.Fatalf("stats = %+v, want three layers with 60 remaining and 100 health", stats)
	}
}

func TestSnapshotRestorePreservesLayerStack(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	a.SetFrame(5)
	mustAddShield(t, a, "shield-1", "fire", 100, 5)
	mustAddShield(t, a, "shield-2", "frost", 40, 4)
	mustApplyDamage(t, a, "hit-1", "fire", 30)
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newShieldAbsorber(t, 4, 25, 5, 100)
	restored.SetFrame(50)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	layers := restored.Layers()
	if len(layers) != 2 || layers[0].ShieldID != "shield-1" || layers[0].Remaining != 70 || layers[1].Remaining != 40 {
		t.Fatalf("restored layers = %+v, want the original stack with 70/40 remaining", layers)
	}
	if got := restored.Frame(); got != 5 {
		t.Fatalf("restored frame = %d, want 5", got)
	}
	if restored.Health() != 100 || restored.Stats() != a.Stats() {
		t.Fatalf("restored health/stats = %d/%+v, want 100/%+v", restored.Health(), restored.Stats(), a.Stats())
	}
	report := mustApplyDamage(t, restored, "hit-2", "fire", 80)
	if report.ToHealth != 8 || report.HealthAfter != 92 {
		t.Fatalf("penetrating report = %+v, want 8 damage to health", report)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Health() != 92 {
		t.Fatalf("failed restore changed health to %d", restored.Health())
	}
	if layers := restored.Layers(); layers[0].Remaining != 0 || layers[1].Remaining != 38 {
		t.Fatalf("failed restore changed layers to %+v", layers)
	}
}

func TestConcurrentApplyDamageUsesOneLayerBudget(t *testing.T) {
	a := newShieldAbsorber(t, 4, 25, 5, 100)
	mustAddShield(t, a, "shield-1", "fire", 1000, 10)
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := a.ApplyDamage(impl.DamageEvent{
				DamageID:   fmt.Sprintf("hit-%d", i),
				DamageType: "fire",
				Amount:     10,
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ApplyDamage error = %v, want nil", err)
		}
	}
	layers := a.Layers()
	if len(layers) != 1 || layers[0].Remaining != 800 {
		t.Fatalf("layer after concurrent damage = %+v, want 800 remaining", layers)
	}
	if got := a.Health(); got != 100 {
		t.Fatalf("Health after concurrent damage = %d, want 100", got)
	}
	if stats := a.Stats(); stats.AbsorbedTotal != 200 || stats.ToHealthTotal != 0 {
		t.Fatalf("stats = %+v, want 200 absorbed without health loss", stats)
	}
}

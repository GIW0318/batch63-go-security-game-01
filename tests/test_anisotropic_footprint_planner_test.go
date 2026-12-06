package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-render-06"
)

func newFootprintPlanner() *impl.AnisotropicFootprintPlanner {
	return impl.NewAnisotropicFootprintPlanner(impl.FootprintConfig{
		TextureWidth:  64,
		TextureHeight: 64,
		MaxAnisotropy: 4,
		MaxSamples:    4,
		MaxMipLevel:   6,
	})
}

func almostEqual(got, want float64) bool {
	return math.Abs(got-want) <= 1e-9
}

func TestConfigAndValidation(t *testing.T) {
	cfg := impl.FootprintConfig{
		TextureWidth:  64,
		TextureHeight: 64,
		MaxAnisotropy: 4,
		MaxSamples:    4,
		MaxMipLevel:   6,
	}
	p := impl.NewAnisotropicFootprintPlanner(cfg)
	if got := p.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if err := impl.ValidateFootprintConfig(cfg); err != nil {
		t.Fatalf("ValidateFootprintConfig(valid) = %v, want nil", err)
	}
	bad := []impl.FootprintConfig{
		{TextureWidth: 0, TextureHeight: 64, MaxAnisotropy: 4, MaxSamples: 4, MaxMipLevel: 6},
		{TextureWidth: 64, TextureHeight: 0, MaxAnisotropy: 4, MaxSamples: 4, MaxMipLevel: 6},
		{TextureWidth: 64, TextureHeight: 64, MaxAnisotropy: 0, MaxSamples: 4, MaxMipLevel: 6},
		{TextureWidth: 64, TextureHeight: 64, MaxAnisotropy: 4, MaxSamples: 0, MaxMipLevel: 6},
		{TextureWidth: 64, TextureHeight: 64, MaxAnisotropy: 4, MaxSamples: 4, MaxMipLevel: -1},
	}
	for _, candidate := range bad {
		if err := impl.ValidateFootprintConfig(candidate); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("ValidateFootprintConfig(%+v) = %v, want ErrInvalidConfig", candidate, err)
		}
	}
	if err := p.Configure(bad[0]); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("Configure(invalid) = %v, want ErrInvalidConfig", err)
	}
	if got := p.Config(); got != cfg {
		t.Fatalf("config after rejected Configure = %+v, want %+v", got, cfg)
	}
}

func TestBuildFootprintAxes(t *testing.T) {
	p := newFootprintPlanner()
	f, err := p.BuildFootprint(impl.PixelDerivatives{DDXU: 2.0 / 64.0, DDYV: 1.0 / 64.0})
	if err != nil {
		t.Fatalf("BuildFootprint failed: %v", err)
	}
	if !almostEqual(f.Major, 2) || !almostEqual(f.Minor, 1) || !almostEqual(f.Ratio, 2) {
		t.Fatalf("footprint = %+v, want major 2, minor 1, ratio 2", f)
	}
	if f.Isotropic || f.Degenerate {
		t.Fatalf("footprint flags = %+v, want an anisotropic non-degenerate footprint", f)
	}
}

func TestBuildFootprintRejectsNonFinite(t *testing.T) {
	p := newFootprintPlanner()
	bad := []impl.PixelDerivatives{
		{DDXU: math.NaN(), DDYV: 1.0 / 64.0},
		{DDXU: math.Inf(1), DDYV: 1.0 / 64.0},
		{DDXU: 1.0 / 64.0, DDYV: math.Inf(-1)},
	}
	for _, d := range bad {
		if _, err := p.BuildFootprint(d); !errors.Is(err, impl.ErrInvalidFootprint) {
			t.Fatalf("BuildFootprint(%+v) = %v, want ErrInvalidFootprint", d, err)
		}
	}
	if _, err := p.BuildFootprint(impl.PixelDerivatives{DDXU: 1.0 / 64.0, DDYV: 1.0 / 64.0}); err != nil {
		t.Fatalf("BuildFootprint(valid) = %v, want nil", err)
	}
}

func TestPlanAnisotropicPixel(t *testing.T) {
	p := newFootprintPlanner()
	decision, err := p.PlanPixel(impl.PixelDerivatives{DDXU: 2.0 / 64.0, DDYV: 1.0 / 64.0})
	if err != nil {
		t.Fatalf("PlanPixel failed: %v", err)
	}
	if !almostEqual(decision.Major, 2) || !almostEqual(decision.Minor, 1) || !almostEqual(decision.Ratio, 2) {
		t.Fatalf("decision axes = %+v, want major 2, minor 1, ratio 2", decision)
	}
	if decision.MipLevel != 0 || decision.SampleCount != 2 {
		t.Fatalf("decision = %+v, want mip 0 and 2 samples", decision)
	}
	if !decision.Taper || decision.BudgetLimited {
		t.Fatalf("decision flags = %+v, want taper without budget limitation", decision)
	}
	if got := p.SampleCount(impl.Footprint{Major: 2, Minor: 1, Ratio: 2}); got != 2 {
		t.Fatalf("SampleCount = %d, want 2", got)
	}
}

func TestMipLevelTracksMajorAxis(t *testing.T) {
	p := newFootprintPlanner()
	cases := []struct {
		major float64
		minor float64
		want  int
	}{
		{8, 2, 1},
		{4, 1, 0},
		{32, 8, 3},
		{1, 1, 0},
	}
	for _, c := range cases {
		if got := p.SelectMip(c.major, c.minor); got != c.want {
			t.Fatalf("SelectMip(%v, %v) = %d, want %d", c.major, c.minor, got, c.want)
		}
	}
	decision, err := p.PlanPixel(impl.PixelDerivatives{DDXU: 32.0 / 64.0, DDYV: 8.0 / 64.0})
	if err != nil {
		t.Fatalf("PlanPixel failed: %v", err)
	}
	if decision.MipLevel != 3 || decision.SampleCount != 4 {
		t.Fatalf("decision = %+v, want mip 3 and 4 samples", decision)
	}
}

func TestBudgetDowngradesOneMipLevel(t *testing.T) {
	p := impl.NewAnisotropicFootprintPlanner(impl.FootprintConfig{
		TextureWidth:  64,
		TextureHeight: 64,
		MaxAnisotropy: 8,
		MaxSamples:    2,
		MaxMipLevel:   8,
	})
	decision, err := p.PlanPixel(impl.PixelDerivatives{DDXU: 16.0 / 64.0, DDYV: 1.0 / 64.0})
	if err != nil {
		t.Fatalf("PlanPixel failed: %v", err)
	}
	if decision.MipLevel != 2 || decision.SampleCount != 2 {
		t.Fatalf("decision = %+v, want mip 2 and 2 samples after the budget downgrade", decision)
	}
	if !almostEqual(decision.Ratio, 16) || !decision.BudgetLimited {
		t.Fatalf("decision = %+v, want ratio 16 and a budget-limited flag", decision)
	}
	if stats := p.Stats(); stats.BudgetDowngrades != 1 || stats.Pixels != 1 {
		t.Fatalf("stats = %+v, want one pixel and one downgrade", stats)
	}
}

func TestPlanRowIsAtomicOnInvalidDerivative(t *testing.T) {
	p := newFootprintPlanner()
	valid := impl.PixelDerivatives{DDXU: 2.0 / 64.0, DDYV: 1.0 / 64.0}
	invalid := impl.PixelDerivatives{DDXU: math.NaN(), DDYV: 1.0 / 64.0}
	before := p.Stats()
	if _, err := p.PlanRow([]impl.PixelDerivatives{valid, invalid}); !errors.Is(err, impl.ErrInvalidFootprint) {
		t.Fatalf("PlanRow with invalid derivative = %v, want ErrInvalidFootprint", err)
	}
	if after := p.Stats(); after != before {
		t.Fatalf("stats after rejected row = %+v, want %+v", after, before)
	}
	if _, ok := p.LastDecision(); ok {
		t.Fatal("rejected row recorded a last decision")
	}
	decisions, err := p.PlanRow([]impl.PixelDerivatives{valid, valid})
	if err != nil {
		t.Fatalf("PlanRow(valid) failed: %v", err)
	}
	if len(decisions) != 2 {
		t.Fatalf("row decisions = %d, want 2", len(decisions))
	}
	for i, decision := range decisions {
		if decision.SampleCount != 2 {
			t.Fatalf("decision %d = %+v, want 2 samples", i, decision)
		}
	}
	if stats := p.Stats(); stats.Pixels != 2 || stats.TotalSamples != 4 {
		t.Fatalf("stats after valid row = %+v, want two pixels and four samples", stats)
	}
}

func TestPlanRowPreservesOrder(t *testing.T) {
	p := newFootprintPlanner()
	row := []impl.PixelDerivatives{
		{DDXU: 2.0 / 64.0, DDYV: 1.0 / 64.0},
		{DDXU: 4.0 / 64.0, DDYV: 2.0 / 64.0},
		{DDXU: 8.0 / 64.0, DDYV: 4.0 / 64.0},
	}
	decisions, err := p.PlanRow(row)
	if err != nil {
		t.Fatalf("PlanRow failed: %v", err)
	}
	if len(decisions) != 3 {
		t.Fatalf("row decisions = %d, want 3", len(decisions))
	}
	wantMajors := []float64{2, 4, 8}
	wantMips := []int{0, 0, 1}
	for i, decision := range decisions {
		if !almostEqual(decision.Major, wantMajors[i]) || decision.MipLevel != wantMips[i] {
			t.Fatalf("decision %d = %+v, want major %v and mip %d", i, decision, wantMajors[i], wantMips[i])
		}
		if decision.SampleCount != 2 {
			t.Fatalf("decision %d sample count = %d, want 2", i, decision.SampleCount)
		}
	}
}

func TestSetMaxSamplesAndAnisotropy(t *testing.T) {
	p := newFootprintPlanner()
	if err := p.SetMaxSamples(2); err != nil {
		t.Fatalf("SetMaxSamples(2) = %v, want nil", err)
	}
	if got := p.Config().MaxSamples; got != 2 {
		t.Fatalf("MaxSamples = %d, want 2", got)
	}
	decision, err := p.PlanPixel(impl.PixelDerivatives{DDXU: 8.0 / 64.0, DDYV: 2.0 / 64.0})
	if err != nil {
		t.Fatalf("PlanPixel failed: %v", err)
	}
	if decision.SampleCount != 2 || decision.MipLevel != 2 || !decision.BudgetLimited {
		t.Fatalf("decision = %+v, want 2 samples, mip 2 and a budget flag", decision)
	}
	if err := p.SetMaxSamples(0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("SetMaxSamples(0) = %v, want ErrInvalidConfig", err)
	}
	if got := p.Config().MaxSamples; got != 2 {
		t.Fatalf("MaxSamples after rejected update = %d, want 2", got)
	}
	if err := p.SetMaxAnisotropy(2); err != nil {
		t.Fatalf("SetMaxAnisotropy(2) = %v, want nil", err)
	}
	decision, err = p.PlanPixel(impl.PixelDerivatives{DDXU: 4.0 / 64.0, DDYV: 1.0 / 64.0})
	if err != nil {
		t.Fatalf("PlanPixel after anisotropy update failed: %v", err)
	}
	if decision.SampleCount != 2 {
		t.Fatalf("sample count after anisotropy update = %d, want 2", decision.SampleCount)
	}
	if err := p.SetMaxAnisotropy(0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("SetMaxAnisotropy(0) = %v, want ErrInvalidConfig", err)
	}
	if got := p.Config().MaxAnisotropy; got != 2 {
		t.Fatalf("MaxAnisotropy after rejected update = %d, want 2", got)
	}
}

func TestLastDecisionAndStats(t *testing.T) {
	p := newFootprintPlanner()
	first, err := p.PlanPixel(impl.PixelDerivatives{DDXU: 2.0 / 64.0, DDYV: 1.0 / 64.0})
	if err != nil {
		t.Fatalf("first PlanPixel failed: %v", err)
	}
	if last, ok := p.LastDecision(); !ok || last != first {
		t.Fatalf("LastDecision = %+v/%v, want the first decision", last, ok)
	}
	second, err := p.PlanPixel(impl.PixelDerivatives{DDXU: 4.0 / 64.0, DDYV: 2.0 / 64.0})
	if err != nil {
		t.Fatalf("second PlanPixel failed: %v", err)
	}
	if last, ok := p.LastDecision(); !ok || last != second {
		t.Fatalf("LastDecision = %+v/%v, want the second decision", last, ok)
	}
	stats := p.Stats()
	if stats.Pixels != 2 || stats.TotalSamples != 4 || stats.BudgetDowngrades != 0 || stats.Degenerate != 0 {
		t.Fatalf("stats = %+v, want two pixels and four samples", stats)
	}
	if _, ok := impl.NewAnisotropicFootprintPlanner(impl.FootprintConfig{}).LastDecision(); ok {
		t.Fatal("fresh planner reported a last decision")
	}
}

func TestResetClearsState(t *testing.T) {
	p := newFootprintPlanner()
	if _, err := p.PlanPixel(impl.PixelDerivatives{DDXU: 2.0 / 64.0, DDYV: 1.0 / 64.0}); err != nil {
		t.Fatalf("PlanPixel failed: %v", err)
	}
	before := p.Config()
	if err := p.Reset(); err != nil {
		t.Fatalf("Reset() = %v, want nil", err)
	}
	if stats := p.Stats(); stats != (impl.PlannerStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
	if _, ok := p.LastDecision(); ok {
		t.Fatal("LastDecision after Reset reported a decision")
	}
	if got := p.Config(); got != before {
		t.Fatalf("config after Reset = %+v, want %+v", got, before)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	p := newFootprintPlanner()
	first := impl.PixelDerivatives{DDXU: 2.0 / 64.0, DDYV: 1.0 / 64.0}
	second := impl.PixelDerivatives{DDXU: 8.0 / 64.0, DDYV: 2.0 / 64.0}
	if _, err := p.PlanPixel(first); err != nil {
		t.Fatalf("first PlanPixel failed: %v", err)
	}
	last, err := p.PlanPixel(second)
	if err != nil {
		t.Fatalf("second PlanPixel failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() = %v, want nil", err)
	}
	restored := impl.NewAnisotropicFootprintPlanner(impl.FootprintConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() = %v, want nil", err)
	}
	if got := restored.Config(); got != p.Config() {
		t.Fatalf("restored config = %+v, want %+v", got, p.Config())
	}
	if got := restored.Stats(); got != p.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", got, p.Stats())
	}
	if got, ok := restored.LastDecision(); !ok || got != last {
		t.Fatalf("restored last decision = %+v/%v, want %+v", got, ok, last)
	}
	again, err := restored.PlanPixel(second)
	if err != nil {
		t.Fatalf("PlanPixel after Restore failed: %v", err)
	}
	if again != last {
		t.Fatalf("decision after Restore = %+v, want %+v", again, last)
	}
	if stats := restored.Stats(); stats.Pixels != 3 {
		t.Fatalf("restored pixel count = %d, want 3", stats.Pixels)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	p := newFootprintPlanner()
	if _, err := p.PlanPixel(impl.PixelDerivatives{DDXU: 2.0 / 64.0, DDYV: 1.0 / 64.0}); err != nil {
		t.Fatalf("PlanPixel failed: %v", err)
	}
	before := p.Stats()
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(garbage) = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) = %v, want ErrBadSnapshot", err)
	}
	if after := p.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if _, ok := p.LastDecision(); !ok {
		t.Fatal("rejected restore cleared the last decision")
	}
}

func TestConcurrentPlanDeterministic(t *testing.T) {
	p := newFootprintPlanner()
	d := impl.PixelDerivatives{DDXU: 2.0 / 64.0, DDYV: 1.0 / 64.0}
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.FootprintDecision, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := p.PlanPixel(d)
			results <- decision
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent PlanPixel error = %v, want nil", err)
		}
	}
	var first impl.FootprintDecision
	seen := 0
	for decision := range results {
		if seen == 0 {
			first = decision
		}
		seen++
		if decision != first {
			t.Fatalf("concurrent decisions diverged: %+v vs %+v", decision, first)
		}
	}
	if first.SampleCount != 2 || first.MipLevel != 0 {
		t.Fatalf("concurrent decision = %+v, want mip 0 and 2 samples", first)
	}
	if stats := p.Stats(); stats.Pixels != workers {
		t.Fatalf("pixels after concurrent planning = %d, want %d", stats.Pixels, workers)
	}
}

func TestConfigureReplacesConfig(t *testing.T) {
	p := newFootprintPlanner()
	updated := impl.FootprintConfig{
		TextureWidth:  64,
		TextureHeight: 64,
		MaxAnisotropy: 2,
		MaxSamples:    2,
		MaxMipLevel:   3,
	}
	if err := p.Configure(updated); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
	if got := p.Config(); got != updated {
		t.Fatalf("Config after Configure = %+v, want %+v", got, updated)
	}
	decision, err := p.PlanPixel(impl.PixelDerivatives{DDXU: 8.0 / 64.0, DDYV: 1.0 / 64.0})
	if err != nil {
		t.Fatalf("PlanPixel failed: %v", err)
	}
	if decision.MipLevel != 2 || decision.SampleCount != 2 {
		t.Fatalf("decision = %+v, want mip 2 and 2 samples", decision)
	}
	if err := p.Configure(impl.FootprintConfig{TextureWidth: 64, TextureHeight: 64, MaxAnisotropy: 0, MaxSamples: 2, MaxMipLevel: 3}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("Configure(invalid) = %v, want ErrInvalidConfig", err)
	}
	if got := p.Config(); got != updated {
		t.Fatalf("config after rejected Configure = %+v, want %+v", got, updated)
	}
}

package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-render-10"
)

func newGrainSynth(maxPixels int) *impl.FilmGrainSynthesizer {
	return impl.NewFilmGrainSynthesizer(impl.GrainConfig{
		MaxPixelsPerFrame: maxPixels,
		Octaves:           3,
		ColorIntensity:    0.5,
	})
}

func startGrainSynth(t *testing.T, maxPixels int) *impl.FilmGrainSynthesizer {
	t.Helper()
	g := newGrainSynth(maxPixels)
	if err := g.SetLens("lens-a"); err != nil {
		t.Fatalf("SetLens failed: %v", err)
	}
	return g
}

func midGray() impl.PixelColor {
	return impl.PixelColor{R: 0.5, G: 0.5, B: 0.5}
}

func TestConfigAndValidation(t *testing.T) {
	cfg := impl.GrainConfig{MaxPixelsPerFrame: 8, Octaves: 3, ColorIntensity: 0.5}
	g := impl.NewFilmGrainSynthesizer(cfg)
	if got := g.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if err := impl.ValidateGrainConfig(cfg); err != nil {
		t.Fatalf("ValidateGrainConfig(valid) = %v, want nil", err)
	}
	bad := []impl.GrainConfig{
		{MaxPixelsPerFrame: 0, Octaves: 3, ColorIntensity: 0.5},
		{MaxPixelsPerFrame: -1, Octaves: 3, ColorIntensity: 0.5},
		{MaxPixelsPerFrame: 8, Octaves: 0, ColorIntensity: 0.5},
		{MaxPixelsPerFrame: 8, Octaves: 9, ColorIntensity: 0.5},
		{MaxPixelsPerFrame: 8, Octaves: 3, ColorIntensity: -0.1},
		{MaxPixelsPerFrame: 8, Octaves: 3, ColorIntensity: 1.1},
	}
	for _, candidate := range bad {
		if err := impl.ValidateGrainConfig(candidate); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("ValidateGrainConfig(%+v) = %v, want ErrInvalidConfig", candidate, err)
		}
	}
	if err := g.SetMaxPixelsPerFrame(16); err != nil {
		t.Fatalf("SetMaxPixelsPerFrame(16) = %v, want nil", err)
	}
	if got := g.Config().MaxPixelsPerFrame; got != 16 {
		t.Fatalf("MaxPixelsPerFrame = %d, want 16", got)
	}
	if err := g.SetMaxPixelsPerFrame(0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("SetMaxPixelsPerFrame(0) = %v, want ErrInvalidConfig", err)
	}
	if got := g.Config().MaxPixelsPerFrame; got != 16 {
		t.Fatalf("MaxPixelsPerFrame after rejected update = %d, want 16", got)
	}
}

func TestLensValidation(t *testing.T) {
	g := newGrainSynth(8)
	if got := g.LensID(); got != "" {
		t.Fatalf("LensID() before SetLens = %q, want empty", got)
	}
	if err := g.SetLens(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("SetLens(empty) = %v, want ErrInvalidRequest", err)
	}
	if err := g.SetLens("lens-a"); err != nil {
		t.Fatalf("SetLens(lens-a) = %v, want nil", err)
	}
	if got := g.LensID(); got != "lens-a" {
		t.Fatalf("LensID() = %q, want lens-a", got)
	}
	if err := g.SetLens("lens-b"); err != nil {
		t.Fatalf("SetLens(lens-b) = %v, want nil", err)
	}
	if got := g.LensID(); got != "lens-b" {
		t.Fatalf("LensID() after second SetLens = %q, want lens-b", got)
	}
}

func TestAdvanceFrameAndFrameInfo(t *testing.T) {
	g := startGrainSynth(t, 8)
	if got := g.CurrentFrame(); got != 0 {
		t.Fatalf("CurrentFrame() = %d, want 0", got)
	}
	if got := g.AdvanceFrame(); got != 1 {
		t.Fatalf("AdvanceFrame() = %d, want 1", got)
	}
	if got := g.AdvanceFrame(); got != 2 {
		t.Fatalf("second AdvanceFrame() = %d, want 2", got)
	}
	if got := g.CurrentFrame(); got != 2 {
		t.Fatalf("CurrentFrame() = %d, want 2", got)
	}
	info, ok := g.FrameInfo()
	if !ok {
		t.Fatal("FrameInfo() reported no frame")
	}
	if info.LensID != "lens-a" || info.Frame != 2 || info.Budget != 8 || info.Processed != 0 || info.Skipped != 0 {
		t.Fatalf("FrameInfo() = %+v, want lens-a frame 2 with an empty budget", info)
	}
}

func TestApplyPixelValidation(t *testing.T) {
	g := newGrainSynth(8)
	if _, err := g.ApplyPixel(0, 0, midGray()); !errors.Is(err, impl.ErrNoLens) {
		t.Fatalf("ApplyPixel without lens = %v, want ErrNoLens", err)
	}
	if err := g.SetLens("lens-a"); err != nil {
		t.Fatalf("SetLens failed: %v", err)
	}
	if _, err := g.ApplyPixel(0, 0, impl.PixelColor{R: math.NaN(), G: 0.5, B: 0.5}); !errors.Is(err, impl.ErrInvalidPixel) {
		t.Fatalf("ApplyPixel with NaN = %v, want ErrInvalidPixel", err)
	}
	if _, err := g.ApplyPixel(0, 0, impl.PixelColor{R: 0.5, G: math.Inf(1), B: 0.5}); !errors.Is(err, impl.ErrInvalidPixel) {
		t.Fatalf("ApplyPixel with infinity = %v, want ErrInvalidPixel", err)
	}
	result, err := g.ApplyPixel(0, 0, midGray())
	if err != nil {
		t.Fatalf("ApplyPixel(valid) = %v, want nil", err)
	}
	if !result.Processed || result.Amplitude <= 0 {
		t.Fatalf("result = %+v, want a processed pixel with a positive amplitude", result)
	}
	if result.R < 0 || result.R > 1 || result.G < 0 || result.G > 1 || result.B < 0 || result.B > 1 {
		t.Fatalf("result channels = %v/%v/%v, want values in [0,1]", result.R, result.G, result.B)
	}
}

func TestApplyPixelIsReproducible(t *testing.T) {
	g := startGrainSynth(t, 8)
	if got := g.AdvanceFrame(); got != 1 {
		t.Fatalf("AdvanceFrame() = %d, want 1", got)
	}
	first, err := g.ApplyPixel(3, 4, midGray())
	if err != nil {
		t.Fatalf("first ApplyPixel failed: %v", err)
	}
	second, err := g.ApplyPixel(3, 4, midGray())
	if err != nil {
		t.Fatalf("second ApplyPixel failed: %v", err)
	}
	if first != second {
		t.Fatalf("repeated pixel = %+v, want %+v", second, first)
	}
	stats := g.Stats()
	if stats.Pixels != 1 || stats.Reused != 1 || stats.Frames != 1 {
		t.Fatalf("stats = %+v, want one processed pixel and one reuse", stats)
	}
	if info, ok := g.FrameInfo(); !ok || info.Processed != 1 || info.Skipped != 0 {
		t.Fatalf("frame info = %+v/%v, want one processed pixel", info, ok)
	}
}

func TestDifferentPixelsGetDifferentGrain(t *testing.T) {
	g := startGrainSynth(t, 64)
	if got := g.AdvanceFrame(); got != 1 {
		t.Fatalf("AdvanceFrame() = %d, want 1", got)
	}
	origin, err := g.ApplyPixel(0, 0, midGray())
	if err != nil {
		t.Fatalf("ApplyPixel(0,0) failed: %v", err)
	}
	neighbor, err := g.ApplyPixel(1, 0, midGray())
	if err != nil {
		t.Fatalf("ApplyPixel(1,0) failed: %v", err)
	}
	far, err := g.ApplyPixel(10, 10, midGray())
	if err != nil {
		t.Fatalf("ApplyPixel(10,10) failed: %v", err)
	}
	if origin.R == neighbor.R && origin.G == neighbor.G && origin.B == neighbor.B {
		t.Fatalf("neighbor grain equals origin grain: %+v", neighbor)
	}
	if origin.R == far.R && origin.G == far.G && origin.B == far.B {
		t.Fatalf("far grain equals origin grain: %+v", far)
	}
}

func TestPixelBudgetSkipsRemainingPixels(t *testing.T) {
	g := startGrainSynth(t, 4)
	if got := g.AdvanceFrame(); got != 1 {
		t.Fatalf("AdvanceFrame() = %d, want 1", got)
	}
	pixels := make([]impl.PixelSample, 10)
	for i := range pixels {
		pixels[i] = impl.PixelSample{X: i, Y: 0, Color: midGray()}
	}
	results, err := g.ApplyPixels(pixels)
	if err != nil {
		t.Fatalf("ApplyPixels failed: %v", err)
	}
	if len(results) != 10 {
		t.Fatalf("results = %d, want 10", len(results))
	}
	for i, result := range results {
		if i < 4 {
			if !result.Processed {
				t.Fatalf("pixel %d was not processed inside the budget", i)
			}
			continue
		}
		if result.Processed {
			t.Fatalf("pixel %d was processed beyond the budget", i)
		}
		if result.R != 0.5 || result.G != 0.5 || result.B != 0.5 {
			t.Fatalf("pixel %d = %+v, want the original color", i, result)
		}
	}
	info, ok := g.FrameInfo()
	if !ok || info.Processed != 4 || info.Skipped != 6 || info.Budget != 4 {
		t.Fatalf("frame info = %+v/%v, want four processed and six skipped", info, ok)
	}
	stats := g.Stats()
	if stats.Pixels != 4 || stats.BudgetSkipped != 6 {
		t.Fatalf("stats = %+v, want four pixels and six budget skips", stats)
	}
}

func TestApplyPixelsRejectsInvalidBatch(t *testing.T) {
	g := startGrainSynth(t, 8)
	if got := g.AdvanceFrame(); got != 1 {
		t.Fatalf("AdvanceFrame() = %d, want 1", got)
	}
	batch := []impl.PixelSample{
		{X: 0, Y: 0, Color: midGray()},
		{X: 1, Y: 0, Color: impl.PixelColor{R: math.NaN(), G: 0.5, B: 0.5}},
		{X: 2, Y: 0, Color: midGray()},
	}
	if _, err := g.ApplyPixels(batch); !errors.Is(err, impl.ErrInvalidPixel) {
		t.Fatalf("ApplyPixels(invalid) = %v, want ErrInvalidPixel", err)
	}
	if info, ok := g.FrameInfo(); !ok || info.Processed != 0 || info.Skipped != 0 {
		t.Fatalf("frame info after rejected batch = %+v/%v, want nothing processed", info, ok)
	}
	if stats := g.Stats(); stats.Pixels != 0 {
		t.Fatalf("pixels after rejected batch = %d, want 0", stats.Pixels)
	}
	result, err := g.ApplyPixel(0, 0, midGray())
	if err != nil || !result.Processed {
		t.Fatalf("ApplyPixel after rejected batch = %+v/%v, want a processed pixel", result, err)
	}
}

func TestMidtoneGrainIsVisible(t *testing.T) {
	g := startGrainSynth(t, 8)
	if got := g.AdvanceFrame(); got != 1 {
		t.Fatalf("AdvanceFrame() = %d, want 1", got)
	}
	result, err := g.ApplyPixel(5, 5, impl.PixelColor{R: 0.5, G: 0.5, B: 0.5})
	if err != nil {
		t.Fatalf("ApplyPixel failed: %v", err)
	}
	if result.Amplitude <= 0 {
		t.Fatalf("amplitude = %v, want a positive midtone amplitude", result.Amplitude)
	}
	if math.IsNaN(result.R) || math.IsNaN(result.G) || math.IsNaN(result.B) {
		t.Fatalf("grain channels = %v/%v/%v, want finite values", result.R, result.G, result.B)
	}
}

func TestCurveDrivesAmplitude(t *testing.T) {
	g := startGrainSynth(t, 8)
	curve := []impl.CurvePoint{
		{Luminance: 0, Amplitude: 0},
		{Luminance: 0.5, Amplitude: 0.2},
		{Luminance: 1, Amplitude: 0},
	}
	if err := g.SetCurve(curve); err != nil {
		t.Fatalf("SetCurve(valid) = %v, want nil", err)
	}
	got := g.Curve()
	if len(got) != 3 || got[1].Amplitude != 0.2 {
		t.Fatalf("Curve() = %+v, want the three point curve", got)
	}
	result, err := g.ApplyPixel(2, 2, midGray())
	if err != nil {
		t.Fatalf("ApplyPixel failed: %v", err)
	}
	if math.Abs(result.Amplitude-0.2) > 1e-9 {
		t.Fatalf("amplitude = %v, want 0.2 from the curve", result.Amplitude)
	}
	bad := [][]impl.CurvePoint{
		{},
		{{Luminance: 0.5, Amplitude: 0.1}},
		{{Luminance: 0.2, Amplitude: 0.1}, {Luminance: 0.2, Amplitude: 0.2}},
		{{Luminance: 0, Amplitude: -0.1}, {Luminance: 1, Amplitude: 0}},
		{{Luminance: 0, Amplitude: 0.1}, {Luminance: 1.2, Amplitude: 0}},
	}
	for _, candidate := range bad {
		if err := g.SetCurve(candidate); !errors.Is(err, impl.ErrInvalidCurve) {
			t.Fatalf("SetCurve(%+v) = %v, want ErrInvalidCurve", candidate, err)
		}
	}
}

func TestColorIntensityBlendsChannels(t *testing.T) {
	g := startGrainSynth(t, 32)
	if err := g.SetColorIntensity(0.5); err != nil {
		t.Fatalf("SetColorIntensity(0.5) = %v, want nil", err)
	}
	if got := g.Config().ColorIntensity; got != 0.5 {
		t.Fatalf("ColorIntensity = %v, want 0.5", got)
	}
	if got := g.AdvanceFrame(); got != 1 {
		t.Fatalf("AdvanceFrame() = %d, want 1", got)
	}
	differs := false
	for x := 0; x < 8; x++ {
		result, err := g.ApplyPixel(x, 0, midGray())
		if err != nil {
			t.Fatalf("ApplyPixel(%d) failed: %v", x, err)
		}
		if result.R != result.G || result.G != result.B {
			differs = true
		}
	}
	if !differs {
		t.Fatal("all color channels stayed in phase at intensity 0.5")
	}
	for _, bad := range []float64{-0.1, 1.1, math.NaN()} {
		if err := g.SetColorIntensity(bad); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("SetColorIntensity(%v) = %v, want ErrInvalidConfig", bad, err)
		}
	}
	if got := g.Config().ColorIntensity; got != 0.5 {
		t.Fatalf("ColorIntensity after rejected update = %v, want 0.5", got)
	}
}

func TestStatsAccumulate(t *testing.T) {
	g := startGrainSynth(t, 3)
	if got := g.AdvanceFrame(); got != 1 {
		t.Fatalf("AdvanceFrame() = %d, want 1", got)
	}
	if _, err := g.ApplyPixel(0, 0, midGray()); err != nil {
		t.Fatalf("first ApplyPixel failed: %v", err)
	}
	if _, err := g.ApplyPixel(0, 0, midGray()); err != nil {
		t.Fatalf("second ApplyPixel failed: %v", err)
	}
	pixels := make([]impl.PixelSample, 5)
	for i := range pixels {
		pixels[i] = impl.PixelSample{X: 10 + i, Y: 0, Color: midGray()}
	}
	if _, err := g.ApplyPixels(pixels); err != nil {
		t.Fatalf("ApplyPixels failed: %v", err)
	}
	stats := g.Stats()
	if stats.Frames != 1 || stats.Pixels != 3 || stats.Reused != 1 || stats.BudgetSkipped != 3 {
		t.Fatalf("stats = %+v, want 1 frame, 3 pixels, 1 reuse and 3 skips", stats)
	}
	info, ok := g.FrameInfo()
	if !ok || info.Processed != 3 || info.Skipped != 3 {
		t.Fatalf("frame info = %+v/%v, want three processed and three skipped", info, ok)
	}
}

func TestResetClearsState(t *testing.T) {
	g := startGrainSynth(t, 8)
	if got := g.AdvanceFrame(); got != 1 {
		t.Fatalf("AdvanceFrame() = %d, want 1", got)
	}
	if _, err := g.ApplyPixel(1, 1, midGray()); err != nil {
		t.Fatalf("ApplyPixel failed: %v", err)
	}
	before := g.Config()
	if err := g.Reset(); err != nil {
		t.Fatalf("Reset() = %v, want nil", err)
	}
	if got := g.LensID(); got != "" {
		t.Fatalf("LensID() after Reset = %q, want empty", got)
	}
	if got := g.CurrentFrame(); got != 0 {
		t.Fatalf("CurrentFrame() after Reset = %d, want 0", got)
	}
	if _, ok := g.FrameInfo(); ok {
		t.Fatal("FrameInfo() after Reset reported a frame")
	}
	if stats := g.Stats(); stats != (impl.GrainStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
	if got := g.Config(); got != before {
		t.Fatalf("config after Reset = %+v, want %+v", got, before)
	}
	if err := g.SetLens("lens-a"); err != nil {
		t.Fatalf("SetLens after Reset = %v, want nil", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := startGrainSynth(t, 8)
	g.AdvanceFrame()
	g.AdvanceFrame()
	if _, err := g.ApplyPixel(1, 1, midGray()); err != nil {
		t.Fatalf("first ApplyPixel failed: %v", err)
	}
	last, err := g.ApplyPixel(2, 1, midGray())
	if err != nil {
		t.Fatalf("second ApplyPixel failed: %v", err)
	}
	curve := []impl.CurvePoint{
		{Luminance: 0, Amplitude: 0},
		{Luminance: 0.5, Amplitude: 0.15},
		{Luminance: 1, Amplitude: 0},
	}
	if err := g.SetCurve(curve); err != nil {
		t.Fatalf("SetCurve failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() = %v, want nil", err)
	}
	restored := newGrainSynth(1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() = %v, want nil", err)
	}
	if got := restored.LensID(); got != g.LensID() {
		t.Fatalf("restored lens = %q, want %q", got, g.LensID())
	}
	if got := restored.CurrentFrame(); got != g.CurrentFrame() {
		t.Fatalf("restored frame = %d, want %d", got, g.CurrentFrame())
	}
	if got := restored.Config(); got != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", got, g.Config())
	}
	if got := restored.Curve(); len(got) != len(curve) || got[1].Amplitude != curve[1].Amplitude {
		t.Fatalf("restored curve = %+v, want %+v", got, curve)
	}
	if got, want := restored.Stats(), g.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
	replay, err := restored.ApplyPixel(2, 1, midGray())
	if err != nil {
		t.Fatalf("ApplyPixel after Restore failed: %v", err)
	}
	if replay != last {
		t.Fatalf("replayed pixel = %+v, want %+v", replay, last)
	}
	beforeStats := restored.Stats()
	beforeCurve := restored.Curve()
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(garbage) = %v, want ErrBadSnapshot", err)
	}
	if after := restored.Stats(); after != beforeStats {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, beforeStats)
	}
	if after := restored.Curve(); len(after) != len(beforeCurve) || after[1].Amplitude != beforeCurve[1].Amplitude {
		t.Fatalf("curve after rejected restore = %+v, want %+v", after, beforeCurve)
	}
}

func TestConcurrentApplyPixelIsDeterministic(t *testing.T) {
	g := startGrainSynth(t, 8)
	if got := g.AdvanceFrame(); got != 1 {
		t.Fatalf("AdvanceFrame() = %d, want 1", got)
	}
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.GrainPixel, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.ApplyPixel(7, 9, midGray())
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ApplyPixel error = %v, want nil", err)
		}
	}
	var first impl.GrainPixel
	seen := 0
	for result := range results {
		if seen == 0 {
			first = result
		}
		seen++
		if result != first {
			t.Fatalf("concurrent results diverged: %+v vs %+v", result, first)
		}
	}
	if !first.Processed || first.Amplitude <= 0 {
		t.Fatalf("concurrent result = %+v, want a processed pixel", first)
	}
	stats := g.Stats()
	if stats.Pixels != 1 || stats.Reused != workers-1 {
		t.Fatalf("stats after concurrent apply = %+v, want one pixel and %d reuses", stats, workers-1)
	}
	if info, ok := g.FrameInfo(); !ok || info.Processed != 1 {
		t.Fatalf("frame info after concurrent apply = %+v/%v, want one processed pixel", info, ok)
	}
}

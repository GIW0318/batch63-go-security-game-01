package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch63-go-game-av-02"
)

func baseStereoConfig() impl.StereoConfig {
	return impl.StereoConfig{
		TargetWidth:   2,
		SmoothStep:    2,
		SidePeakLimit: 1000,
		FoldPeakLimit: 1e9,
	}
}

func newStereoBalancer(t *testing.T, cfg impl.StereoConfig) *impl.StereoWidthBalancer {
	t.Helper()
	balancer, err := impl.NewStereoWidthBalancer(cfg)
	if err != nil {
		t.Fatalf("NewStereoWidthBalancer(%+v) failed: %v", cfg, err)
	}
	return balancer
}

func mustStereoResult(t *testing.T, b *impl.StereoWidthBalancer, frame impl.BandFrame) impl.StereoResult {
	t.Helper()
	result, err := b.ProcessFrame(frame)
	if err != nil {
		t.Fatalf("ProcessFrame(%+v) failed: %v", frame, err)
	}
	return result
}

func bandOutput(t *testing.T, result impl.StereoResult, band impl.Band) impl.BandOutput {
	t.Helper()
	for _, output := range result.Bands {
		if output.Band == band {
			return output
		}
	}
	t.Fatalf("result has no %q band", band)
	return impl.BandOutput{}
}

func TestNewRejectsBadConfig(t *testing.T) {
	bad := []impl.StereoConfig{
		{TargetWidth: -1, SmoothStep: 1, SidePeakLimit: 10, FoldPeakLimit: 10},
		{TargetWidth: 1, SmoothStep: 0, SidePeakLimit: 10, FoldPeakLimit: 10},
		{TargetWidth: 1, SmoothStep: -1, SidePeakLimit: 10, FoldPeakLimit: 10},
		{TargetWidth: 1, SmoothStep: 1, SidePeakLimit: 0, FoldPeakLimit: 10},
		{TargetWidth: 1, SmoothStep: 1, SidePeakLimit: 10, FoldPeakLimit: -2},
		{TargetWidth: math.NaN(), SmoothStep: 1, SidePeakLimit: 10, FoldPeakLimit: 10},
	}
	for _, cfg := range bad {
		if _, err := impl.NewStereoWidthBalancer(cfg); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("NewStereoWidthBalancer(%+v) error = %v, want ErrInvalidRequest", cfg, err)
		}
	}
}

func TestConfigAndTargetWidth(t *testing.T) {
	cfg := baseStereoConfig()
	b := newStereoBalancer(t, cfg)
	if got := b.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if width := b.TargetWidth(); width != 2 {
		t.Fatalf("TargetWidth() = %v, want 2", width)
	}
	if err := b.SetTargetWidth(-0.5); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative target error = %v, want ErrInvalidRequest", err)
	}
	if err := b.SetTargetWidth(math.NaN()); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("NaN target error = %v, want ErrInvalidRequest", err)
	}
	if err := b.SetTargetWidth(1.5); err != nil {
		t.Fatalf("SetTargetWidth(1.5) failed: %v", err)
	}
	if width := b.TargetWidth(); width != 1.5 {
		t.Fatalf("TargetWidth() after update = %v, want 1.5", width)
	}
}

func TestMidAndHighScaleSideByAppliedWidth(t *testing.T) {
	b := newStereoBalancer(t, baseStereoConfig())
	result := mustStereoResult(t, b, impl.BandFrame{
		FrameID: 0,
		Mid:     []impl.StereoSample{{Left: 3, Right: 1}},
		High:    []impl.StereoSample{{Left: 1, Right: 3}},
	})
	if math.Abs(result.AppliedWidth-2) > 1e-9 {
		t.Fatalf("applied width = %v, want 2", result.AppliedWidth)
	}
	mid := bandOutput(t, result, impl.BandMid)
	if math.Abs(mid.Samples[0].Left-4) > 1e-9 || math.Abs(mid.Samples[0].Right) > 1e-9 {
		t.Fatalf("mid output = %+v, want {4 0}", mid.Samples[0])
	}
	high := bandOutput(t, result, impl.BandHigh)
	if math.Abs(high.Samples[0].Left) > 1e-9 || math.Abs(high.Samples[0].Right-4) > 1e-9 {
		t.Fatalf("high output = %+v, want {0 4}", high.Samples[0])
	}
}

func TestWidthSmoothingStepsTowardTarget(t *testing.T) {
	cfg := baseStereoConfig()
	cfg.SmoothStep = 1
	b := newStereoBalancer(t, cfg)
	frame := impl.BandFrame{FrameID: 0, Mid: []impl.StereoSample{{Left: 2, Right: 0}}}
	first := mustStereoResult(t, b, frame)
	if math.Abs(first.AppliedWidth-1) > 1e-9 {
		t.Fatalf("first applied width = %v, want 1", first.AppliedWidth)
	}
	second := mustStereoResult(t, b, frame)
	if math.Abs(second.AppliedWidth-2) > 1e-9 {
		t.Fatalf("second applied width = %v, want 2", second.AppliedWidth)
	}
}

func TestSidePeakRollbackScalesFrameWidth(t *testing.T) {
	cfg := baseStereoConfig()
	cfg.SidePeakLimit = 4
	b := newStereoBalancer(t, cfg)
	result := mustStereoResult(t, b, impl.BandFrame{
		FrameID: 0,
		Mid:     []impl.StereoSample{{Left: 10, Right: 0}},
	})
	if !result.RolledBack {
		t.Fatal("side peak above the limit did not roll back the frame")
	}
	if math.Abs(result.RollbackScale-0.4) > 1e-9 {
		t.Fatalf("rollback scale = %v, want 0.4", result.RollbackScale)
	}
	if math.Abs(result.AppliedWidth-0.8) > 1e-9 {
		t.Fatalf("applied width = %v, want 0.8", result.AppliedWidth)
	}
	mid := bandOutput(t, result, impl.BandMid)
	if math.Abs(mid.Samples[0].Left-9) > 1e-9 || math.Abs(mid.Samples[0].Right-1) > 1e-9 {
		t.Fatalf("mid output = %+v, want {9 1}", mid.Samples[0])
	}
	if mid.SidePeak > cfg.SidePeakLimit+1e-9 {
		t.Fatalf("reported side peak = %v, want at most %v", mid.SidePeak, cfg.SidePeakLimit)
	}
}

func TestRollbackKeepsTargetWidth(t *testing.T) {
	cfg := baseStereoConfig()
	cfg.SidePeakLimit = 4
	b := newStereoBalancer(t, cfg)
	mustStereoResult(t, b, impl.BandFrame{FrameID: 0, Mid: []impl.StereoSample{{Left: 10, Right: 0}}})
	if width := b.TargetWidth(); width != 2 {
		t.Fatalf("TargetWidth() after rollback = %v, want 2", width)
	}
}

func TestRollbackKeepsSmoothedWidth(t *testing.T) {
	cfg := baseStereoConfig()
	cfg.SidePeakLimit = 4
	b := newStereoBalancer(t, cfg)
	mustStereoResult(t, b, impl.BandFrame{FrameID: 0, Mid: []impl.StereoSample{{Left: 10, Right: 0}}})
	if width := b.CurrentWidth(); math.Abs(width-2) > 1e-9 {
		t.Fatalf("CurrentWidth() after rollback = %v, want 2", width)
	}
}

func TestDeterministicStereoResults(t *testing.T) {
	frames := []impl.BandFrame{
		{FrameID: 0, Low: []impl.StereoSample{{Left: 2, Right: 2}}, Mid: []impl.StereoSample{{Left: 4, Right: 0}}},
		{FrameID: 1, Mid: []impl.StereoSample{{Left: 6, Right: 2}}},
		{FrameID: 2, High: []impl.StereoSample{{Left: 0, Right: 4}}},
	}
	first := newStereoBalancer(t, baseStereoConfig())
	second := newStereoBalancer(t, baseStereoConfig())
	for _, frame := range frames {
		a := mustStereoResult(t, first, frame)
		b := mustStereoResult(t, second, frame)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("results diverge for frame %d: %+v vs %+v", frame.FrameID, a, b)
		}
	}
	if !reflect.DeepEqual(first.Stats(), second.Stats()) {
		t.Fatalf("stats diverge: %+v vs %+v", first.Stats(), second.Stats())
	}
}

func TestProcessFrameRejectsNonFiniteSamples(t *testing.T) {
	b := newStereoBalancer(t, baseStereoConfig())
	bad := []impl.BandFrame{
		{FrameID: -1, Mid: []impl.StereoSample{{Left: 1, Right: 1}}},
		{FrameID: 0, Mid: []impl.StereoSample{{Left: math.NaN(), Right: 1}}},
		{FrameID: 0, High: []impl.StereoSample{{Left: 1, Right: math.Inf(1)}}},
	}
	for _, frame := range bad {
		if _, err := b.ProcessFrame(frame); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("ProcessFrame(%+v) error = %v, want ErrInvalidRequest", frame, err)
		}
	}
	if stats := b.Stats(); stats != (impl.StereoStats{}) {
		t.Fatalf("stats after rejected frames = %+v, want zero value", stats)
	}
}

func TestSnapshotRestoreContinuesSmoothing(t *testing.T) {
	cfg := baseStereoConfig()
	cfg.SmoothStep = 1
	b := newStereoBalancer(t, cfg)
	mustStereoResult(t, b, impl.BandFrame{FrameID: 0, Mid: []impl.StereoSample{{Left: 2, Right: 0}}})
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newStereoBalancer(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	next := mustStereoResult(t, restored, impl.BandFrame{FrameID: 1, Mid: []impl.StereoSample{{Left: 2, Right: 0}}})
	if math.Abs(next.AppliedWidth-2) > 1e-9 {
		t.Fatalf("applied width after restore = %v, want 2", next.AppliedWidth)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	cfg := baseStereoConfig()
	cfg.SmoothStep = 1
	b := newStereoBalancer(t, cfg)
	mustStereoResult(t, b, impl.BandFrame{FrameID: 0, Mid: []impl.StereoSample{{Left: 2, Right: 0}}})
	before := b.CurrentWidth()
	for _, payload := range [][]byte{nil, []byte("garbage"), []byte(`{"version":7}`)} {
		if err := b.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if after := b.CurrentWidth(); after != before {
		t.Fatalf("CurrentWidth() after rejected restores = %v, want %v", after, before)
	}
}

func TestStatsCountFramesAndRollbacks(t *testing.T) {
	cfg := baseStereoConfig()
	cfg.SidePeakLimit = 4
	b := newStereoBalancer(t, cfg)
	mustStereoResult(t, b, impl.BandFrame{FrameID: 0, Mid: []impl.StereoSample{{Left: 1, Right: 1}}})
	mustStereoResult(t, b, impl.BandFrame{FrameID: 1, Mid: []impl.StereoSample{{Left: 10, Right: 0}}})
	stats := b.Stats()
	if stats.Frames != 2 {
		t.Fatalf("frames = %d, want 2", stats.Frames)
	}
	if stats.Rollbacks != 1 {
		t.Fatalf("rollbacks = %d, want 1", stats.Rollbacks)
	}
	if stats.SideLimitHits != 1 {
		t.Fatalf("side limit hits = %d, want 1", stats.SideLimitHits)
	}
}

func TestResetKeepsTargetWidth(t *testing.T) {
	b := newStereoBalancer(t, baseStereoConfig())
	mustStereoResult(t, b, impl.BandFrame{FrameID: 0, Mid: []impl.StereoSample{{Left: 2, Right: 0}}})
	b.Reset()
	if width := b.CurrentWidth(); width != 0 {
		t.Fatalf("CurrentWidth() after Reset = %v, want 0", width)
	}
	if stats := b.Stats(); stats != (impl.StereoStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero value", stats)
	}
	if width := b.TargetWidth(); width != 2 {
		t.Fatalf("TargetWidth() after Reset = %v, want 2", width)
	}
}

func TestBandWidthReportsLastFrameGains(t *testing.T) {
	cfg := baseStereoConfig()
	cfg.SmoothStep = 1
	b := newStereoBalancer(t, cfg)
	mustStereoResult(t, b, impl.BandFrame{
		FrameID: 0,
		Mid:     []impl.StereoSample{{Left: 2, Right: 0}},
		High:    []impl.StereoSample{{Left: 0, Right: 2}},
	})
	if gain := b.BandWidth(impl.BandMid); math.Abs(gain-1) > 1e-9 {
		t.Fatalf("mid band gain = %v, want 1", gain)
	}
	if gain := b.BandWidth(impl.BandHigh); math.Abs(gain-1) > 1e-9 {
		t.Fatalf("high band gain = %v, want 1", gain)
	}
}

func TestLastResultTracksMostRecentFrame(t *testing.T) {
	b := newStereoBalancer(t, baseStereoConfig())
	result := mustStereoResult(t, b, impl.BandFrame{FrameID: 3, Mid: []impl.StereoSample{{Left: 2, Right: 0}}})
	last, ok := b.LastResult()
	if !ok || !reflect.DeepEqual(last, result) {
		t.Fatalf("LastResult() = %+v/%v, want %+v/true", last, ok, result)
	}
}

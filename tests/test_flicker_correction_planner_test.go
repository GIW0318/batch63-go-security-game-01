package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch63-go-game-av-07"
)

func newFlickerPlanner() *impl.FlickerCorrectionPlanner {
	return impl.NewFlickerCorrectionPlanner(impl.FlickerConfig{
		CandidatePeriods:   []int{2, 4},
		WindowFrames:       16,
		MaxSamplesPerFrame: 4,
		MinGain:            0.75,
		MaxGain:            3,
		GainSlewPerFrame:   0.2,
	})
}

func mustObserve(t *testing.T, p *impl.FlickerCorrectionPlanner, frame int, mean float64, samples int) {
	t.Helper()
	if err := p.Observe(frame, mean, samples); err != nil {
		t.Fatalf("Observe(%d, %v, %d) failed: %v", frame, mean, samples, err)
	}
}

func observePattern(t *testing.T, p *impl.FlickerCorrectionPlanner, cycles int) {
	t.Helper()
	pattern := []float64{0.8, 0.6, 0.2, 0.6}
	frame := 0
	for i := 0; i < cycles; i++ {
		for _, mean := range pattern {
			mustObserve(t, p, frame, mean, 3)
			frame++
		}
	}
}

func mustEstimate(t *testing.T, p *impl.FlickerCorrectionPlanner) impl.FlickerEstimate {
	t.Helper()
	estimate, err := p.Estimate()
	if err != nil {
		t.Fatalf("Estimate() failed: %v", err)
	}
	return estimate
}

func closeEnough(got, want float64) bool {
	return math.Abs(got-want) <= 1e-9
}

func TestObserveRejectsInvalidSample(t *testing.T) {
	p := newFlickerPlanner()
	if err := p.Observe(-1, 0.5, 1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("Observe() negative frame error = %v, want ErrFrameOrder", err)
	}
	if err := p.Observe(0, 0, 1); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("Observe() zero mean error = %v, want ErrInvalidSample", err)
	}
	if err := p.Observe(0, 1.5, 1); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("Observe() high mean error = %v, want ErrInvalidSample", err)
	}
	if err := p.Observe(0, 0.5, 0); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("Observe() zero samples error = %v, want ErrInvalidSample", err)
	}
	if stats := p.Stats(); stats.Observations != 0 || stats.Samples != 0 {
		t.Fatalf("stats after rejected samples = %+v, want empty", stats)
	}
}

func TestObserveRejectsOutOfOrderFrames(t *testing.T) {
	p := newFlickerPlanner()
	mustObserve(t, p, 5, 0.5, 1)
	if err := p.Observe(5, 0.6, 1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("duplicate frame error = %v, want ErrFrameOrder", err)
	}
	if err := p.Observe(4, 0.6, 1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward frame error = %v, want ErrFrameOrder", err)
	}
	if stats := p.Stats(); stats.Observations != 1 || stats.NewestFrame != 5 {
		t.Fatalf("stats after ordered observations = %+v, want one frame at 5", stats)
	}
}

func TestObserveCapsSamplesPerFrame(t *testing.T) {
	p := newFlickerPlanner()
	mustObserve(t, p, 0, 0.5, 100)
	stats := p.Stats()
	if stats.Observations != 1 || stats.Samples != 4 {
		t.Fatalf("stats = %+v, want one observation with four samples", stats)
	}
}

func TestObserveWindowKeepsLatestFrames(t *testing.T) {
	p := impl.NewFlickerCorrectionPlanner(impl.FlickerConfig{
		CandidatePeriods:   []int{2},
		WindowFrames:       4,
		MaxSamplesPerFrame: 4,
		MinGain:            0.75,
		MaxGain:            3,
		GainSlewPerFrame:   0.2,
	})
	for frame := 0; frame < 6; frame++ {
		mustObserve(t, p, frame, 0.5, 1)
	}
	stats := p.Stats()
	if stats.Observations != 4 || stats.OldestFrame != 2 || stats.NewestFrame != 5 {
		t.Fatalf("stats = %+v, want frames 2..5", stats)
	}
}

func TestEstimateRequiresEnoughObservations(t *testing.T) {
	p := newFlickerPlanner()
	mustObserve(t, p, 0, 0.8, 1)
	mustObserve(t, p, 1, 0.2, 1)
	mustObserve(t, p, 2, 0.8, 1)
	if _, err := p.Estimate(); !errors.Is(err, impl.ErrNotEnoughObservations) {
		t.Fatalf("Estimate() with three frames error = %v, want ErrNotEnoughObservations", err)
	}
	if _, ok := p.LastEstimate(); ok {
		t.Fatal("LastEstimate() reports an estimate after a failed pass")
	}
}

func TestEstimateSelectsBestCandidate(t *testing.T) {
	p := newFlickerPlanner()
	observePattern(t, p, 2)
	estimate := mustEstimate(t, p)
	if estimate.PeriodFrames != 4 {
		t.Fatalf("selected period = %d, want 4", estimate.PeriodFrames)
	}
	if estimate.Observations != 8 {
		t.Fatalf("estimate observations = %d, want 8", estimate.Observations)
	}
	if !closeEnough(estimate.Mean, 0.55) {
		t.Fatalf("estimate mean = %v, want 0.55", estimate.Mean)
	}
	if estimate.Residual > 1e-9 {
		t.Fatalf("estimate residual = %v, want zero for the exact period", estimate.Residual)
	}
	wantBuckets := []float64{0.8, 0.6, 0.2, 0.6}
	if len(estimate.BucketMeans) != len(wantBuckets) {
		t.Fatalf("bucket means = %v, want %v", estimate.BucketMeans, wantBuckets)
	}
	for i, want := range wantBuckets {
		if !closeEnough(estimate.BucketMeans[i], want) {
			t.Fatalf("bucket %d = %v, want %v", i, estimate.BucketMeans[i], want)
		}
	}
}

func TestEstimateReportsPhaseBucket(t *testing.T) {
	p := newFlickerPlanner()
	observePattern(t, p, 2)
	estimate := mustEstimate(t, p)
	if estimate.PhaseBucket != 2 {
		t.Fatalf("phase bucket = %d, want 2", estimate.PhaseBucket)
	}
	if estimate.BucketMeans[estimate.PhaseBucket] != 0.2 {
		t.Fatalf("phase bucket mean = %v, want 0.2", estimate.BucketMeans[estimate.PhaseBucket])
	}
}

func TestEstimateIsDeterministic(t *testing.T) {
	p := newFlickerPlanner()
	observePattern(t, p, 3)
	first := mustEstimate(t, p)
	second := mustEstimate(t, p)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated estimate = %+v, want %+v", second, first)
	}
}

func TestApplyGainRequiresEstimate(t *testing.T) {
	p := newFlickerPlanner()
	observePattern(t, p, 2)
	if _, err := p.ApplyGain(0); !errors.Is(err, impl.ErrNoEstimate) {
		t.Fatalf("ApplyGain() without estimate error = %v, want ErrNoEstimate", err)
	}
}

func TestApplyGainHonorsLowerBound(t *testing.T) {
	p := newFlickerPlanner()
	observePattern(t, p, 2)
	mustEstimate(t, p)
	gain, err := p.ApplyGain(0)
	if err != nil {
		t.Fatalf("ApplyGain(0) failed: %v", err)
	}
	if !closeEnough(gain.Gain, 0.75) {
		t.Fatalf("gain = %v, want the configured lower bound 0.75", gain.Gain)
	}
	if gain.Frame != 0 || gain.Bucket != 0 {
		t.Fatalf("gain frame/bucket = %d/%d, want 0/0", gain.Frame, gain.Bucket)
	}
}

func TestApplyGainTracksBucketMean(t *testing.T) {
	p := newFlickerPlanner()
	observePattern(t, p, 2)
	mustEstimate(t, p)
	gain, err := p.ApplyGain(1)
	if err != nil {
		t.Fatalf("ApplyGain(1) failed: %v", err)
	}
	if gain.Bucket != 1 {
		t.Fatalf("gain bucket = %d, want 1", gain.Bucket)
	}
	if !closeEnough(gain.Gain, 0.55/0.6) {
		t.Fatalf("gain = %v, want %v", gain.Gain, 0.55/0.6)
	}
}

func TestSceneCutClearsObservations(t *testing.T) {
	p := newFlickerPlanner()
	observePattern(t, p, 2)
	mustEstimate(t, p)
	if err := p.SceneCut(8); err != nil {
		t.Fatalf("SceneCut(8) failed: %v", err)
	}
	stats := p.Stats()
	if stats.Observations != 0 || stats.Samples != 0 || stats.HasEstimate {
		t.Fatalf("stats after scene cut = %+v, want an empty window", stats)
	}
	if _, err := p.Estimate(); !errors.Is(err, impl.ErrNotEnoughObservations) {
		t.Fatalf("Estimate() after scene cut error = %v, want ErrNotEnoughObservations", err)
	}
	mustObserve(t, p, 9, 0.5, 1)
	if stats := p.Stats(); stats.Observations != 1 || stats.OldestFrame != 9 {
		t.Fatalf("stats after first post-cut frame = %+v", stats)
	}
}

func TestSnapshotRestorePreservesEstimate(t *testing.T) {
	p := newFlickerPlanner()
	observePattern(t, p, 2)
	mustEstimate(t, p)
	gain, err := p.ApplyGain(9)
	if err != nil {
		t.Fatalf("ApplyGain(9) failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newFlickerPlanner()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), p.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), p.Config())
	}
	if restored.Stats() != p.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), p.Stats())
	}
	restoredEstimate := mustEstimate(t, restored)
	if !reflect.DeepEqual(restoredEstimate, mustEstimate(t, p)) {
		t.Fatalf("restored estimate = %+v", restoredEstimate)
	}
	restoredGain, err := restored.ApplyGain(9)
	if err != nil {
		t.Fatalf("restored ApplyGain(9) failed: %v", err)
	}
	if !closeEnough(restoredGain.Gain, gain.Gain) || restoredGain.Bucket != gain.Bucket {
		t.Fatalf("restored gain = %+v, want %+v", restoredGain, gain)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := newFlickerPlanner()
	observePattern(t, p, 2)
	mustEstimate(t, p)
	before := p.Stats()
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore() malformed error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if p.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", p.Stats(), before)
	}
	if _, ok := p.LastEstimate(); !ok {
		t.Fatal("estimate was lost after a rejected restore")
	}
}

func TestStatsReportsWindowAndEstimate(t *testing.T) {
	p := newFlickerPlanner()
	observePattern(t, p, 2)
	mustEstimate(t, p)
	gain, err := p.ApplyGain(0)
	if err != nil {
		t.Fatalf("ApplyGain(0) failed: %v", err)
	}
	stats := p.Stats()
	if stats.Observations != 8 || stats.Samples != 24 {
		t.Fatalf("observation stats = %+v, want eight frames with three samples", stats)
	}
	if stats.OldestFrame != 0 || stats.NewestFrame != 7 {
		t.Fatalf("frame bounds = %d..%d, want 0..7", stats.OldestFrame, stats.NewestFrame)
	}
	if stats.Candidates != 2 || !stats.HasEstimate || stats.PeriodFrames != 4 {
		t.Fatalf("estimate stats = %+v", stats)
	}
	if !closeEnough(stats.LastGain, gain.Gain) {
		t.Fatalf("last gain = %v, want %v", stats.LastGain, gain.Gain)
	}
}

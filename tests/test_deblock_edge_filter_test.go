package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch63-go-game-av-05"
)

func baseDeblockConfig() impl.DeblockConfig {
	return impl.DeblockConfig{
		EdgeBudget:      8,
		SamplesPerSide:  2,
		QPDiffThreshold: 8,
		MaxStrength:     4,
	}
}

func newDeblockFilter(t *testing.T, cfg impl.DeblockConfig) *impl.DeblockEdgeFilter {
	t.Helper()
	filter, err := impl.NewDeblockEdgeFilter(cfg)
	if err != nil {
		t.Fatalf("NewDeblockEdgeFilter(%+v) failed: %v", cfg, err)
	}
	return filter
}

func testEdge(edgeID, qpLeft, qpRight int, intra bool, samples []int) impl.BlockEdge {
	return impl.BlockEdge{
		EdgeID:  edgeID,
		Intra:   intra,
		QPLeft:  qpLeft,
		QPRight: qpRight,
		Samples: samples,
	}
}

func mustBeginDeblock(t *testing.T, f *impl.DeblockEdgeFilter, frameID int) {
	t.Helper()
	if err := f.BeginFrame(frameID); err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frameID, err)
	}
}

func mustSubmitEdge(t *testing.T, f *impl.DeblockEdgeFilter, edge impl.BlockEdge) impl.EdgePlan {
	t.Helper()
	plan, err := f.SubmitEdge(edge)
	if err != nil {
		t.Fatalf("SubmitEdge(%+v) failed: %v", edge, err)
	}
	return plan
}

func mustEndDeblock(t *testing.T, f *impl.DeblockEdgeFilter) impl.DeblockFrameResult {
	t.Helper()
	result, err := f.EndFrame()
	if err != nil {
		t.Fatalf("EndFrame() failed: %v", err)
	}
	return result
}

func TestNewRejectsBadConfig(t *testing.T) {
	bad := []impl.DeblockConfig{
		{EdgeBudget: -1, SamplesPerSide: 2, QPDiffThreshold: 8, MaxStrength: 4},
		{EdgeBudget: 8, SamplesPerSide: 0, QPDiffThreshold: 8, MaxStrength: 4},
		{EdgeBudget: 8, SamplesPerSide: 2, QPDiffThreshold: -1, MaxStrength: 4},
		{EdgeBudget: 8, SamplesPerSide: 2, QPDiffThreshold: 8, MaxStrength: -1},
	}
	for _, cfg := range bad {
		if _, err := impl.NewDeblockEdgeFilter(cfg); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("NewDeblockEdgeFilter(%+v) error = %v, want ErrInvalidRequest", cfg, err)
		}
	}
}

func TestStrengthForIntraBlocksIsPositive(t *testing.T) {
	filter := newDeblockFilter(t, baseDeblockConfig())
	if strength := filter.StrengthFor(testEdge(0, 32, 32, true, nil)); strength <= 0 {
		t.Fatalf("intra strength = %d, want a positive value", strength)
	}
	if strength := filter.StrengthFor(testEdge(1, 4, 4, false, nil)); strength != 0 {
		t.Fatalf("quiet strength = %d, want 0", strength)
	}
}

func TestStrengthForHigherQPIsNotLower(t *testing.T) {
	filter := newDeblockFilter(t, baseDeblockConfig())
	low := filter.StrengthFor(testEdge(0, 16, 16, false, nil))
	high := filter.StrengthFor(testEdge(1, 48, 48, false, nil))
	if high <= 0 {
		t.Fatalf("high QP strength = %d, want a positive value", high)
	}
	if high <= low {
		t.Fatalf("high QP strength = %d, want more than low QP strength %d", high, low)
	}
}

func TestSubmitEdgeMovesSamplesTowardMean(t *testing.T) {
	filter := newDeblockFilter(t, baseDeblockConfig())
	mustBeginDeblock(t, filter, 1)
	plan := mustSubmitEdge(t, filter, testEdge(0, 32, 32, true, []int{80, 80, 120, 120}))
	if plan.Strength != 4 {
		t.Fatalf("strength = %d, want 4", plan.Strength)
	}
	if !plan.Adjusted || plan.Deferred || plan.SkippedZero {
		t.Fatalf("plan = %+v, want an adjusted edge", plan)
	}
	want := []int{84, 84, 116, 116}
	if !reflect.DeepEqual(plan.Samples, want) {
		t.Fatalf("samples = %v, want %v", plan.Samples, want)
	}
}

func TestCorrectionStepCappedByStrength(t *testing.T) {
	filter := newDeblockFilter(t, baseDeblockConfig())
	mustBeginDeblock(t, filter, 1)
	plan := mustSubmitEdge(t, filter, testEdge(0, 32, 32, true, []int{0, 100, 100, 100}))
	want := []int{4, 96, 96, 96}
	if !reflect.DeepEqual(plan.Samples, want) {
		t.Fatalf("samples = %v, want %v", plan.Samples, want)
	}
}

func TestCorrectSamplesValidatesInput(t *testing.T) {
	filter := newDeblockFilter(t, baseDeblockConfig())
	if _, err := filter.CorrectSamples(testEdge(0, 32, 32, true, []int{1, 2, 3}), 2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("short sample error = %v, want ErrInvalidRequest", err)
	}
	if _, err := filter.CorrectSamples(testEdge(0, 32, 32, true, []int{1, 2, 3, 4}), -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative strength error = %v, want ErrInvalidRequest", err)
	}
}

func TestZeroStrengthEdgeIsSkipped(t *testing.T) {
	filter := newDeblockFilter(t, baseDeblockConfig())
	mustBeginDeblock(t, filter, 1)
	samples := []int{10, 20, 30, 40}
	plan := mustSubmitEdge(t, filter, testEdge(0, 4, 4, false, samples))
	if !plan.SkippedZero || plan.Adjusted || plan.Deferred {
		t.Fatalf("plan = %+v, want a skipped zero strength edge", plan)
	}
	if !reflect.DeepEqual(plan.Samples, samples) {
		t.Fatalf("samples = %v, want unchanged %v", plan.Samples, samples)
	}
}

func TestBudgetDefersExtraEdges(t *testing.T) {
	cfg := baseDeblockConfig()
	cfg.EdgeBudget = 1
	filter := newDeblockFilter(t, cfg)
	mustBeginDeblock(t, filter, 1)
	first := mustSubmitEdge(t, filter, testEdge(0, 32, 32, true, []int{80, 80, 120, 120}))
	if !first.Adjusted {
		t.Fatalf("first plan = %+v, want an adjusted edge", first)
	}
	secondSamples := []int{90, 90, 110, 110}
	second := mustSubmitEdge(t, filter, testEdge(1, 32, 32, true, secondSamples))
	if !second.Deferred || second.Adjusted {
		t.Fatalf("second plan = %+v, want a deferred edge", second)
	}
	if !reflect.DeepEqual(second.Samples, secondSamples) {
		t.Fatalf("deferred samples = %v, want unchanged %v", second.Samples, secondSamples)
	}
	if remaining := filter.BudgetRemaining(); remaining != 0 {
		t.Fatalf("BudgetRemaining() = %d, want 0", remaining)
	}
	pending := filter.PendingEdges()
	if len(pending) != 1 || pending[0].EdgeID != 1 {
		t.Fatalf("PendingEdges() = %+v, want edge 1", pending)
	}
}

func TestFrameLifecycleErrors(t *testing.T) {
	filter := newDeblockFilter(t, baseDeblockConfig())
	if _, err := filter.SubmitEdge(testEdge(0, 32, 32, true, []int{1, 2, 3, 4})); !errors.Is(err, impl.ErrNoActiveFrame) {
		t.Fatalf("SubmitEdge before BeginFrame error = %v, want ErrNoActiveFrame", err)
	}
	if _, err := filter.EndFrame(); !errors.Is(err, impl.ErrNoActiveFrame) {
		t.Fatalf("EndFrame before BeginFrame error = %v, want ErrNoActiveFrame", err)
	}
	mustBeginDeblock(t, filter, 5)
	if frameID, ok := filter.ActiveFrame(); !ok || frameID != 5 {
		t.Fatalf("ActiveFrame() = %d/%v, want 5/true", frameID, ok)
	}
	if err := filter.BeginFrame(6); !errors.Is(err, impl.ErrFrameActive) {
		t.Fatalf("second BeginFrame error = %v, want ErrFrameActive", err)
	}
	mustEndDeblock(t, filter)
	if _, err := filter.EndFrame(); !errors.Is(err, impl.ErrNoActiveFrame) {
		t.Fatalf("second EndFrame error = %v, want ErrNoActiveFrame", err)
	}
	if _, ok := filter.ActiveFrame(); ok {
		t.Fatal("ActiveFrame() still reports an open frame")
	}
}

func TestInvalidEdgeRejected(t *testing.T) {
	filter := newDeblockFilter(t, baseDeblockConfig())
	mustBeginDeblock(t, filter, 1)
	bad := []impl.BlockEdge{
		testEdge(0, 32, 32, true, []int{1, 2, 3}),
		testEdge(1, 64, 32, true, []int{1, 2, 3, 4}),
		testEdge(2, 32, -1, true, []int{1, 2, 3, 4}),
		testEdge(3, 32, 32, true, []int{1, 2, 3, 300}),
	}
	for _, edge := range bad {
		if _, err := filter.SubmitEdge(edge); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("SubmitEdge(%+v) error = %v, want ErrInvalidRequest", edge, err)
		}
	}
	if remaining := filter.BudgetRemaining(); remaining != 8 {
		t.Fatalf("BudgetRemaining() after rejected edges = %d, want 8", remaining)
	}
	summary := mustEndDeblock(t, filter)
	if len(summary.Plans) != 0 {
		t.Fatalf("summary plans = %+v, want none", summary.Plans)
	}
}

func TestDeterministicDeblockResults(t *testing.T) {
	edges := []impl.BlockEdge{
		testEdge(0, 32, 32, true, []int{80, 80, 120, 120}),
		testEdge(1, 16, 16, false, []int{40, 50, 60, 70}),
		testEdge(2, 4, 4, false, []int{10, 20, 30, 40}),
	}
	run := func() (impl.DeblockFrameResult, impl.DeblockStats) {
		filter := newDeblockFilter(t, baseDeblockConfig())
		mustBeginDeblock(t, filter, 1)
		for _, edge := range edges {
			mustSubmitEdge(t, filter, edge)
		}
		return mustEndDeblock(t, filter), filter.Stats()
	}
	firstResult, firstStats := run()
	secondResult, secondStats := run()
	if !reflect.DeepEqual(firstResult, secondResult) {
		t.Fatalf("results diverge: %+v vs %+v", firstResult, secondResult)
	}
	if !reflect.DeepEqual(firstStats, secondStats) {
		t.Fatalf("stats diverge: %+v vs %+v", firstStats, secondStats)
	}
}

func TestSnapshotRestoreContinuesFrame(t *testing.T) {
	cfg := baseDeblockConfig()
	filter := newDeblockFilter(t, cfg)
	mustBeginDeblock(t, filter, 1)
	mustSubmitEdge(t, filter, testEdge(0, 32, 32, true, []int{80, 80, 120, 120}))
	mustSubmitEdge(t, filter, testEdge(1, 16, 16, false, []int{40, 50, 60, 70}))
	data, err := filter.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored, err := impl.NewDeblockEdgeFilter(cfg)
	if err != nil {
		t.Fatalf("NewDeblockEdgeFilter failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	mustSubmitEdge(t, restored, testEdge(2, 4, 4, false, []int{10, 20, 30, 40}))
	mustSubmitEdge(t, restored, testEdge(3, 32, 32, true, []int{70, 90, 110, 130}))
	restoredResult := mustEndDeblock(t, restored)

	full := newDeblockFilter(t, cfg)
	mustBeginDeblock(t, full, 1)
	for _, edge := range []impl.BlockEdge{
		testEdge(0, 32, 32, true, []int{80, 80, 120, 120}),
		testEdge(1, 16, 16, false, []int{40, 50, 60, 70}),
		testEdge(2, 4, 4, false, []int{10, 20, 30, 40}),
		testEdge(3, 32, 32, true, []int{70, 90, 110, 130}),
	} {
		mustSubmitEdge(t, full, edge)
	}
	fullResult := mustEndDeblock(t, full)
	if !reflect.DeepEqual(restoredResult, fullResult) {
		t.Fatalf("restored result = %+v, want %+v", restoredResult, fullResult)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	filter := newDeblockFilter(t, baseDeblockConfig())
	mustBeginDeblock(t, filter, 1)
	mustSubmitEdge(t, filter, testEdge(0, 32, 32, true, []int{80, 80, 120, 120}))
	before := filter.BudgetRemaining()
	for _, payload := range [][]byte{nil, []byte("garbage"), []byte(`{"version":4}`)} {
		if err := filter.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if frameID, ok := filter.ActiveFrame(); !ok || frameID != 1 {
		t.Fatalf("ActiveFrame() after rejected restores = %d/%v, want 1/true", frameID, ok)
	}
	if after := filter.BudgetRemaining(); after != before {
		t.Fatalf("BudgetRemaining() after rejected restores = %d, want %d", after, before)
	}
	if plan := mustSubmitEdge(t, filter, testEdge(1, 4, 4, false, []int{1, 2, 3, 4})); !plan.SkippedZero {
		t.Fatalf("edge after rejected restores = %+v, want a zero strength skip", plan)
	}
}

func TestEndFrameSummaryCounts(t *testing.T) {
	cfg := baseDeblockConfig()
	cfg.EdgeBudget = 1
	filter := newDeblockFilter(t, cfg)
	mustBeginDeblock(t, filter, 1)
	mustSubmitEdge(t, filter, testEdge(0, 4, 4, false, []int{10, 20, 30, 40}))
	mustSubmitEdge(t, filter, testEdge(1, 32, 32, true, []int{80, 80, 120, 120}))
	mustSubmitEdge(t, filter, testEdge(2, 32, 32, true, []int{90, 90, 110, 110}))
	summary := mustEndDeblock(t, filter)
	if len(summary.Plans) != 3 {
		t.Fatalf("plans = %+v, want three entries", summary.Plans)
	}
	if summary.Processed != 1 || summary.Deferred != 1 || summary.SkippedZero != 1 || summary.SkippedBoundary != 0 {
		t.Fatalf("summary counts = %+v, want one processed, one deferred and one zero skip", summary)
	}
	if pending := filter.PendingEdges(); len(pending) != 1 || pending[0].EdgeID != 2 {
		t.Fatalf("PendingEdges() = %+v, want edge 2", pending)
	}
	mustBeginDeblock(t, filter, 2)
	if remaining := filter.BudgetRemaining(); remaining != 1 {
		t.Fatalf("BudgetRemaining() for the next frame = %d, want 1", remaining)
	}
}

func TestResetClearsState(t *testing.T) {
	cfg := baseDeblockConfig()
	cfg.EdgeBudget = 1
	filter := newDeblockFilter(t, cfg)
	mustBeginDeblock(t, filter, 1)
	mustSubmitEdge(t, filter, testEdge(0, 32, 32, true, []int{80, 80, 120, 120}))
	mustSubmitEdge(t, filter, testEdge(1, 32, 32, true, []int{90, 90, 110, 110}))
	filter.Reset()
	if _, ok := filter.ActiveFrame(); ok {
		t.Fatal("Reset() kept a frame open")
	}
	if remaining := filter.BudgetRemaining(); remaining != 1 {
		t.Fatalf("BudgetRemaining() after Reset = %d, want 1", remaining)
	}
	if pending := filter.PendingEdges(); len(pending) != 0 {
		t.Fatalf("PendingEdges() after Reset = %+v, want none", pending)
	}
	if stats := filter.Stats(); stats != (impl.DeblockStats{}) {
		t.Fatalf("Stats() after Reset = %+v, want zero value", stats)
	}
}

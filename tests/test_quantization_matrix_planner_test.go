package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch63-go-game-av-03"
)

func baseQPConfig() impl.QPConfig {
	return impl.QPConfig{
		MinQP:            10,
		MaxQP:            40,
		FlatThreshold:    40,
		TextureThreshold: 80,
		FlatOffset:       -4,
		TextureOffset:    4,
		EdgeOffset:       -8,
		AdjustBudget:     8,
	}
}

func testMatrices() []impl.QuantMatrix {
	return []impl.QuantMatrix{
		{Name: "qm-key-sd", ImageType: "key", ResolutionClass: "sd", Weights: []int{16, 32, 64}},
		{Name: "qm-key-hd", ImageType: "key", ResolutionClass: "hd", Weights: []int{20, 40, 80}},
		{Name: "qm-inter-sd", ImageType: "inter", ResolutionClass: "sd", Weights: []int{18, 36, 72}},
		{Name: "qm-inter-hd", ImageType: "inter", ResolutionClass: "hd", Weights: []int{22, 44, 88}},
	}
}

func newQPPlanner(t *testing.T, cfg impl.QPConfig) *impl.QuantizationMatrixPlanner {
	t.Helper()
	planner, err := impl.NewQuantizationMatrixPlanner(cfg)
	if err != nil {
		t.Fatalf("NewQuantizationMatrixPlanner(%+v) failed: %v", cfg, err)
	}
	for _, matrix := range testMatrices() {
		if err := planner.RegisterMatrix(matrix); err != nil {
			t.Fatalf("RegisterMatrix(%q) failed: %v", matrix.Name, err)
		}
	}
	return planner
}

func baseHeader() impl.QPFrameHeader {
	return impl.QPFrameHeader{FrameID: 0, ImageType: "key", ResolutionClass: "sd", BaseQP: 24}
}

func mustBeginFrame(t *testing.T, p *impl.QuantizationMatrixPlanner, header impl.QPFrameHeader) {
	t.Helper()
	if err := p.BeginFrame(header); err != nil {
		t.Fatalf("BeginFrame(%+v) failed: %v", header, err)
	}
}

func mustPlanBlock(t *testing.T, p *impl.QuantizationMatrixPlanner, block impl.QPBlock) impl.QPBlockPlan {
	t.Helper()
	plan, err := p.PlanBlock(block)
	if err != nil {
		t.Fatalf("PlanBlock(%+v) failed: %v", block, err)
	}
	return plan
}

func mustEndFrame(t *testing.T, p *impl.QuantizationMatrixPlanner) impl.QPFrameSummary {
	t.Helper()
	summary, err := p.EndFrame()
	if err != nil {
		t.Fatalf("EndFrame() failed: %v", err)
	}
	return summary
}

func TestNewRejectsBadConfig(t *testing.T) {
	bad := []impl.QPConfig{
		{MinQP: 40, MaxQP: 20, FlatThreshold: 10, TextureThreshold: 20, AdjustBudget: 1},
		{MinQP: -1, MaxQP: 40, FlatThreshold: 10, TextureThreshold: 20, AdjustBudget: 1},
		{MinQP: 0, MaxQP: 40, FlatThreshold: 30, TextureThreshold: 20, AdjustBudget: 1},
		{MinQP: 0, MaxQP: 40, FlatThreshold: 10, TextureThreshold: 20, AdjustBudget: -1},
	}
	for _, cfg := range bad {
		if _, err := impl.NewQuantizationMatrixPlanner(cfg); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("NewQuantizationMatrixPlanner(%+v) error = %v, want ErrInvalidRequest", cfg, err)
		}
	}
}

func TestRegisterMatrixValidatesAndRejectsDuplicates(t *testing.T) {
	planner, err := impl.NewQuantizationMatrixPlanner(baseQPConfig())
	if err != nil {
		t.Fatalf("NewQuantizationMatrixPlanner failed: %v", err)
	}
	if err := planner.RegisterMatrix(impl.QuantMatrix{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty matrix error = %v, want ErrInvalidRequest", err)
	}
	if err := planner.RegisterMatrix(impl.QuantMatrix{Name: "qm-a", ImageType: "key", ResolutionClass: "sd"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("matrix without weights error = %v, want ErrInvalidRequest", err)
	}
	matrix := impl.QuantMatrix{Name: "qm-a", ImageType: "key", ResolutionClass: "sd", Weights: []int{16, 32}}
	if err := planner.RegisterMatrix(matrix); err != nil {
		t.Fatalf("RegisterMatrix(%q) failed: %v", matrix.Name, err)
	}
	if err := planner.RegisterMatrix(matrix); !errors.Is(err, impl.ErrMatrixExists) {
		t.Fatalf("duplicate matrix error = %v, want ErrMatrixExists", err)
	}
	got, ok := planner.MatrixFor("key", "sd")
	if !ok || !reflect.DeepEqual(got.Weights, matrix.Weights) {
		t.Fatalf("MatrixFor(key, sd) = %+v/%v, want weights %v", got, ok, matrix.Weights)
	}
	if _, ok := planner.MatrixFor("inter", "hd"); ok {
		t.Fatal("MatrixFor reported a matrix that was never registered")
	}
}

func TestBeginFrameSelectsMatrix(t *testing.T) {
	planner := newQPPlanner(t, baseQPConfig())
	header := impl.QPFrameHeader{FrameID: 0, ImageType: "key", ResolutionClass: "hd", BaseQP: 24}
	mustBeginFrame(t, planner, header)
	if name := planner.CurrentMatrix(); name != "qm-key-hd" {
		t.Fatalf("CurrentMatrix() = %q, want qm-key-hd", name)
	}
	mustEndFrame(t, planner)
	mustBeginFrame(t, planner, impl.QPFrameHeader{FrameID: 1, ImageType: "inter", ResolutionClass: "sd", BaseQP: 24})
	if name := planner.CurrentMatrix(); name != "qm-inter-sd" {
		t.Fatalf("CurrentMatrix() = %q, want qm-inter-sd", name)
	}
}

func TestFrameLifecycleErrors(t *testing.T) {
	planner := newQPPlanner(t, baseQPConfig())
	if _, err := planner.PlanBlock(impl.QPBlock{BlockID: 0, Activity: 20, Frequency: 0}); !errors.Is(err, impl.ErrNoActiveFrame) {
		t.Fatalf("PlanBlock before BeginFrame error = %v, want ErrNoActiveFrame", err)
	}
	mustBeginFrame(t, planner, baseHeader())
	if err := planner.BeginFrame(baseHeader()); !errors.Is(err, impl.ErrFrameActive) {
		t.Fatalf("second BeginFrame error = %v, want ErrFrameActive", err)
	}
	mustEndFrame(t, planner)
	if _, err := planner.EndFrame(); !errors.Is(err, impl.ErrNoActiveFrame) {
		t.Fatalf("second EndFrame error = %v, want ErrNoActiveFrame", err)
	}
	unknown := impl.QPFrameHeader{FrameID: 2, ImageType: "key", ResolutionClass: "uhd", BaseQP: 24}
	if err := planner.BeginFrame(unknown); !errors.Is(err, impl.ErrMatrixNotFound) {
		t.Fatalf("unknown matrix header error = %v, want ErrMatrixNotFound", err)
	}
	if _, err := planner.PlanBlock(impl.QPBlock{BlockID: 0, Activity: 20, Frequency: 0}); !errors.Is(err, impl.ErrNoActiveFrame) {
		t.Fatalf("PlanBlock after rejected BeginFrame error = %v, want ErrNoActiveFrame", err)
	}
}

func TestFlatAndTextureBlocksTakeDifferentOffsets(t *testing.T) {
	planner := newQPPlanner(t, baseQPConfig())
	mustBeginFrame(t, planner, baseHeader())
	flat := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 0, Activity: 20, Frequency: 0})
	if flat.Class != impl.QPClassFlat || flat.Offset != -4 || flat.EffectiveQP != 20 || !flat.Adjusted {
		t.Fatalf("flat plan = %+v, want class flat offset -4 effective 20", flat)
	}
	texture := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 1, Activity: 120, Frequency: 1})
	if texture.Class != impl.QPClassTexture || texture.Offset != 4 || texture.EffectiveQP != 28 || !texture.Adjusted {
		t.Fatalf("texture plan = %+v, want class texture offset 4 effective 28", texture)
	}
	if flat.Weight != 16 || texture.Weight != 40 {
		t.Fatalf("weights = %d/%d, want 16/40", flat.Weight, texture.Weight)
	}
}

func TestNeutralBlockUsesBaseQP(t *testing.T) {
	planner := newQPPlanner(t, baseQPConfig())
	mustBeginFrame(t, planner, baseHeader())
	plan := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 0, Activity: 60, Frequency: 2})
	if plan.Class != impl.QPClassNeutral || plan.Offset != 0 || plan.EffectiveQP != 24 || plan.Adjusted {
		t.Fatalf("neutral plan = %+v, want class neutral effective 24 without adjustment", plan)
	}
}

func TestEdgeBlockUsesEdgeOffset(t *testing.T) {
	planner := newQPPlanner(t, baseQPConfig())
	mustBeginFrame(t, planner, baseHeader())
	plan := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 0, Activity: 20, Edge: true, Frequency: 0})
	if plan.Class != impl.QPClassEdge || plan.Offset != -8 || plan.EffectiveQP != 16 || !plan.Adjusted {
		t.Fatalf("edge plan = %+v, want class edge offset -8 effective 16", plan)
	}
}

func TestEffectiveQPIsClamped(t *testing.T) {
	planner := newQPPlanner(t, baseQPConfig())
	low := baseHeader()
	low.BaseQP = 10
	mustBeginFrame(t, planner, low)
	flat := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 0, Activity: 20, Frequency: 0})
	if flat.EffectiveQP != 10 || !flat.Clamped {
		t.Fatalf("low clamp plan = %+v, want effective 10 and clamped", flat)
	}
	texture := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 1, Activity: 120, Frequency: 0})
	if texture.EffectiveQP != 14 || texture.Clamped {
		t.Fatalf("unclamped plan = %+v, want effective 14 without clamp", texture)
	}
	first := mustEndFrame(t, planner)
	if first.Clamped != 1 {
		t.Fatalf("frame clamped count = %d, want 1", first.Clamped)
	}

	high := baseHeader()
	high.BaseQP = 40
	mustBeginFrame(t, planner, high)
	highTexture := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 0, Activity: 120, Frequency: 0})
	if highTexture.EffectiveQP != 40 || !highTexture.Clamped {
		t.Fatalf("high clamp plan = %+v, want effective 40 and clamped", highTexture)
	}
	second := mustEndFrame(t, planner)
	if second.Clamped != 1 {
		t.Fatalf("second frame clamped count = %d, want 1", second.Clamped)
	}
}

func TestAdjustBudgetLimitsOffsets(t *testing.T) {
	cfg := baseQPConfig()
	cfg.AdjustBudget = 1
	planner := newQPPlanner(t, cfg)
	mustBeginFrame(t, planner, baseHeader())
	first := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 0, Activity: 20, Frequency: 0})
	if !first.Adjusted || first.EffectiveQP != 20 {
		t.Fatalf("first plan = %+v, want an adjusted block at 20", first)
	}
	second := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 1, Activity: 20, Frequency: 0})
	if second.Adjusted || !second.BudgetExhausted || second.EffectiveQP != 24 {
		t.Fatalf("second plan = %+v, want base QP 24 with exhausted budget", second)
	}
	third := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 2, Activity: 20, Frequency: 0})
	if third.Adjusted || !third.BudgetExhausted || third.EffectiveQP != 24 {
		t.Fatalf("third plan = %+v, want base QP 24 with exhausted budget", third)
	}
	summary := mustEndFrame(t, planner)
	if summary.Adjusted != 1 || summary.BudgetExhausted != 2 {
		t.Fatalf("summary = %+v, want one adjusted and two budget exhausted blocks", summary)
	}
}

func TestDuplicateBlockKeepsCommittedQP(t *testing.T) {
	planner := newQPPlanner(t, baseQPConfig())
	mustBeginFrame(t, planner, baseHeader())
	first := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 5, Activity: 20, Frequency: 0})
	if first.EffectiveQP != 20 {
		t.Fatalf("first plan = %+v, want effective 20", first)
	}
	if _, err := planner.PlanBlock(impl.QPBlock{BlockID: 5, Activity: 120, Frequency: 0}); !errors.Is(err, impl.ErrBlockCommitted) {
		t.Fatalf("duplicate block error = %v, want ErrBlockCommitted", err)
	}
	if qp, ok := planner.CommittedQP(5); !ok || qp != 20 {
		t.Fatalf("CommittedQP(5) = %d/%v, want 20/true", qp, ok)
	}
	summary := mustEndFrame(t, planner)
	if len(summary.Blocks) != 1 || summary.Blocks[0].EffectiveQP != 20 {
		t.Fatalf("summary blocks = %+v, want the single committed block", summary.Blocks)
	}
}

func TestEndFrameSummarizesAndKeepsCommittedQPs(t *testing.T) {
	planner := newQPPlanner(t, baseQPConfig())
	mustBeginFrame(t, planner, baseHeader())
	mustPlanBlock(t, planner, impl.QPBlock{BlockID: 0, Activity: 20, Frequency: 0})
	mustPlanBlock(t, planner, impl.QPBlock{BlockID: 1, Activity: 120, Frequency: 1})
	summary := mustEndFrame(t, planner)
	if len(summary.Blocks) != 2 || summary.Blocks[0].BlockID != 0 || summary.Blocks[1].BlockID != 1 {
		t.Fatalf("summary blocks = %+v, want blocks 0 and 1 in order", summary.Blocks)
	}
	if summary.Matrix != "qm-key-sd" || summary.BaseQP != 24 {
		t.Fatalf("summary header = %+v, want matrix qm-key-sd and base QP 24", summary)
	}
	if qp, ok := planner.CommittedQP(1); !ok || qp != 28 {
		t.Fatalf("CommittedQP(1) after EndFrame = %d/%v, want 28/true", qp, ok)
	}
	if _, err := planner.EndFrame(); !errors.Is(err, impl.ErrNoActiveFrame) {
		t.Fatalf("second EndFrame error = %v, want ErrNoActiveFrame", err)
	}
	if stats := planner.Stats(); stats.Frames != 1 || stats.Blocks != 2 {
		t.Fatalf("stats = %+v, want one frame and two blocks", stats)
	}
}

func TestRequestMatrixSwitchAppliesOnce(t *testing.T) {
	planner := newQPPlanner(t, baseQPConfig())
	if err := planner.RequestMatrixSwitch("qm-missing"); !errors.Is(err, impl.ErrMatrixNotFound) {
		t.Fatalf("unknown switch error = %v, want ErrMatrixNotFound", err)
	}
	if err := planner.RequestMatrixSwitch("qm-inter-sd"); err != nil {
		t.Fatalf("RequestMatrixSwitch failed: %v", err)
	}
	mustBeginFrame(t, planner, baseHeader())
	if name := planner.CurrentMatrix(); name != "qm-inter-sd" {
		t.Fatalf("CurrentMatrix() after switch = %q, want qm-inter-sd", name)
	}
	mustEndFrame(t, planner)
	mustBeginFrame(t, planner, baseHeader())
	if name := planner.CurrentMatrix(); name != "qm-key-sd" {
		t.Fatalf("CurrentMatrix() after one-shot switch = %q, want qm-key-sd", name)
	}
}

func TestDeterministicPlanning(t *testing.T) {
	blocks := []impl.QPBlock{
		{BlockID: 0, Activity: 20, Frequency: 0},
		{BlockID: 1, Activity: 60, Frequency: 1},
		{BlockID: 2, Activity: 120, Frequency: 2},
	}
	run := func() (impl.QPFrameSummary, impl.QPStats) {
		planner := newQPPlanner(t, baseQPConfig())
		mustBeginFrame(t, planner, baseHeader())
		for _, block := range blocks {
			mustPlanBlock(t, planner, block)
		}
		summary := mustEndFrame(t, planner)
		return summary, planner.Stats()
	}
	firstSummary, firstStats := run()
	secondSummary, secondStats := run()
	if !reflect.DeepEqual(firstSummary, secondSummary) {
		t.Fatalf("summaries diverge: %+v vs %+v", firstSummary, secondSummary)
	}
	if !reflect.DeepEqual(firstStats, secondStats) {
		t.Fatalf("stats diverge: %+v vs %+v", firstStats, secondStats)
	}
}

func TestSnapshotRestoreContinuesFrame(t *testing.T) {
	cfg := baseQPConfig()
	planner := newQPPlanner(t, cfg)
	mustBeginFrame(t, planner, baseHeader())
	mustPlanBlock(t, planner, impl.QPBlock{BlockID: 0, Activity: 20, Frequency: 0})
	mustPlanBlock(t, planner, impl.QPBlock{BlockID: 1, Activity: 60, Frequency: 1})
	data, err := planner.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored, err := impl.NewQuantizationMatrixPlanner(cfg)
	if err != nil {
		t.Fatalf("NewQuantizationMatrixPlanner failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	mustPlanBlock(t, restored, impl.QPBlock{BlockID: 2, Activity: 120, Frequency: 2})
	mustPlanBlock(t, restored, impl.QPBlock{BlockID: 3, Activity: 20, Edge: true, Frequency: 0})
	restoredSummary := mustEndFrame(t, restored)

	full := newQPPlanner(t, cfg)
	mustBeginFrame(t, full, baseHeader())
	for _, block := range []impl.QPBlock{
		{BlockID: 0, Activity: 20, Frequency: 0},
		{BlockID: 1, Activity: 60, Frequency: 1},
		{BlockID: 2, Activity: 120, Frequency: 2},
		{BlockID: 3, Activity: 20, Edge: true, Frequency: 0},
	} {
		mustPlanBlock(t, full, block)
	}
	fullSummary := mustEndFrame(t, full)
	if !reflect.DeepEqual(restoredSummary, fullSummary) {
		t.Fatalf("restored summary = %+v, want %+v", restoredSummary, fullSummary)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	planner := newQPPlanner(t, baseQPConfig())
	mustBeginFrame(t, planner, baseHeader())
	mustPlanBlock(t, planner, impl.QPBlock{BlockID: 0, Activity: 20, Frequency: 0})
	for _, payload := range [][]byte{nil, []byte("garbage"), []byte(`{"version":3}`)} {
		if err := planner.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if qp, ok := planner.CommittedQP(0); !ok || qp != 20 {
		t.Fatalf("CommittedQP(0) after rejected restores = %d/%v, want 20/true", qp, ok)
	}
	next := mustPlanBlock(t, planner, impl.QPBlock{BlockID: 1, Activity: 120, Frequency: 1})
	if next.EffectiveQP != 28 {
		t.Fatalf("plan after rejected restores = %+v, want effective 28", next)
	}
}

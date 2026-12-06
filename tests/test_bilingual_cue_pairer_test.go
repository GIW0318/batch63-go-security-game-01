package task

import (
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-av-06"
)

func newCuePairer(minOverlap float64, maxBatch int) *impl.BilingualCuePairer {
	return impl.NewBilingualCuePairer(impl.PairerConfig{MinOverlap: minOverlap, MaxBatch: maxBatch})
}

func mustLoadPrimary(t *testing.T, p *impl.BilingualCuePairer, cues []impl.Cue) {
	t.Helper()
	if err := p.LoadPrimary(cues); err != nil {
		t.Fatalf("LoadPrimary() failed: %v", err)
	}
}

func mustLoadSecondary(t *testing.T, p *impl.BilingualCuePairer, cues []impl.Cue) {
	t.Helper()
	if err := p.LoadSecondary(cues); err != nil {
		t.Fatalf("LoadSecondary() failed: %v", err)
	}
}

func mustPlan(t *testing.T, p *impl.BilingualCuePairer, limit int) []impl.Pairing {
	t.Helper()
	plan, err := p.PlanBatch(limit)
	if err != nil {
		t.Fatalf("PlanBatch(%d) failed: %v", limit, err)
	}
	return plan
}

func mustCommit(t *testing.T, p *impl.BilingualCuePairer, plan []impl.Pairing) {
	t.Helper()
	if err := p.Commit(plan); err != nil {
		t.Fatalf("Commit() failed: %v", err)
	}
}

func sampleTracks(t *testing.T, p *impl.BilingualCuePairer) {
	t.Helper()
	mustLoadPrimary(t, p, []impl.Cue{
		{ID: "p1", StartFrame: 0, EndFrame: 100, Text: "主一"},
		{ID: "p2", StartFrame: 100, EndFrame: 200, Text: "主二"},
	})
	mustLoadSecondary(t, p, []impl.Cue{
		{ID: "s1", StartFrame: 0, EndFrame: 50, Text: "副一"},
		{ID: "s2", StartFrame: 150, EndFrame: 250, Text: "副二"},
	})
}

func TestLoadRejectsInvalidCue(t *testing.T) {
	p := newCuePairer(0.4, 4)
	cases := [][]impl.Cue{
		{{ID: "", StartFrame: 0, EndFrame: 10, Text: "空编号"}},
		{{ID: "p1", StartFrame: -1, EndFrame: 10, Text: "负起点"}},
		{{ID: "p1", StartFrame: 10, EndFrame: 10, Text: "空窗口"}},
		{{ID: "p1", StartFrame: 20, EndFrame: 10, Text: "倒置窗口"}},
	}
	for _, cues := range cases {
		if err := p.LoadPrimary(cues); !errors.Is(err, impl.ErrInvalidCue) {
			t.Fatalf("LoadPrimary(%+v) error = %v, want ErrInvalidCue", cues, err)
		}
	}
	if stats := p.Stats(); stats.Primary != 0 {
		t.Fatalf("stats after rejected loads = %+v, want zero primary cues", stats)
	}
}

func TestLoadRejectsDuplicateCueID(t *testing.T) {
	p := newCuePairer(0.4, 4)
	err := p.LoadSecondary([]impl.Cue{
		{ID: "s1", StartFrame: 0, EndFrame: 20, Text: "甲"},
		{ID: "s1", StartFrame: 30, EndFrame: 50, Text: "乙"},
	})
	if !errors.Is(err, impl.ErrDuplicateCue) {
		t.Fatalf("LoadSecondary() error = %v, want ErrDuplicateCue", err)
	}
	if stats := p.Stats(); stats.Secondary != 0 {
		t.Fatalf("stats after duplicate load = %+v, want zero secondary cues", stats)
	}
}

func TestPlanRequiresBothTracks(t *testing.T) {
	p := newCuePairer(0.4, 4)
	if _, err := p.PlanBatch(4); !errors.Is(err, impl.ErrTrackNotReady) {
		t.Fatalf("PlanBatch() without tracks error = %v, want ErrTrackNotReady", err)
	}
	mustLoadPrimary(t, p, []impl.Cue{{ID: "p1", StartFrame: 0, EndFrame: 100, Text: "主一"}})
	if _, err := p.PlanBatch(4); !errors.Is(err, impl.ErrTrackNotReady) {
		t.Fatalf("PlanBatch() with only primary error = %v, want ErrTrackNotReady", err)
	}
	mustLoadSecondary(t, p, []impl.Cue{{ID: "s1", StartFrame: 0, EndFrame: 50, Text: "副一"}})
	if plan := mustPlan(t, p, 4); len(plan) != 1 {
		t.Fatalf("plan size = %d, want 1", len(plan))
	}
}

func TestPlanRejectsBadConfig(t *testing.T) {
	p := newCuePairer(0.4, 4)
	sampleTracks(t, p)
	if _, err := p.PlanBatch(0); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("PlanBatch(0) error = %v, want ErrBatchLimit", err)
	}
	if _, err := p.PlanBatch(-2); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("PlanBatch(-2) error = %v, want ErrBatchLimit", err)
	}
	bad := newCuePairer(1.5, 4)
	sampleTracks(t, bad)
	if _, err := bad.PlanBatch(4); !errors.Is(err, impl.ErrInvalidThreshold) {
		t.Fatalf("PlanBatch() with high threshold error = %v, want ErrInvalidThreshold", err)
	}
	if stats := p.Stats(); stats.Batches != 0 || stats.Committed != 0 {
		t.Fatalf("planning changed state: %+v", stats)
	}
}

func TestPlanPairsByOverlapOrder(t *testing.T) {
	p := newCuePairer(0.4, 10)
	sampleTracks(t, p)
	plan := mustPlan(t, p, 10)
	if len(plan) != 2 {
		t.Fatalf("plan size = %d, want 2", len(plan))
	}
	if plan[0].PrimaryID != "p1" || plan[0].SecondaryID != "s1" {
		t.Fatalf("first pairing = %s/%s, want p1/s1", plan[0].PrimaryID, plan[0].SecondaryID)
	}
	if plan[1].PrimaryID != "p2" || plan[1].SecondaryID != "s2" {
		t.Fatalf("second pairing = %s/%s, want p2/s2", plan[1].PrimaryID, plan[1].SecondaryID)
	}
	if math.Abs(plan[0].Overlap-1.0) > 1e-9 {
		t.Fatalf("first overlap = %v, want 1", plan[0].Overlap)
	}
	if math.Abs(plan[1].Overlap-0.5) > 1e-9 {
		t.Fatalf("second overlap = %v, want 0.5", plan[1].Overlap)
	}
	if stats := p.Stats(); stats.Committed != 0 || stats.Batches != 0 {
		t.Fatalf("planning mutated state: %+v", stats)
	}
}

func TestPlanKeepsOneToOneBinding(t *testing.T) {
	p := newCuePairer(0.3, 10)
	mustLoadPrimary(t, p, []impl.Cue{
		{ID: "p1", StartFrame: 0, EndFrame: 100, Text: "主一"},
		{ID: "p2", StartFrame: 50, EndFrame: 150, Text: "主二"},
	})
	mustLoadSecondary(t, p, []impl.Cue{
		{ID: "s1", StartFrame: 0, EndFrame: 80, Text: "副一"},
	})
	plan := mustPlan(t, p, 10)
	if len(plan) != 1 {
		t.Fatalf("plan size = %d, want 1", len(plan))
	}
	if plan[0].PrimaryID != "p1" {
		t.Fatalf("paired primary = %s, want p1", plan[0].PrimaryID)
	}
	mustCommit(t, p, plan)
	if _, ok := p.PairingOf("p1"); !ok {
		t.Fatal("p1 has no committed pairing")
	}
	if _, ok := p.PairingOf("p2"); ok {
		t.Fatal("p2 received a second binding of the same secondary cue")
	}
}

func TestCommitMergesWindowAndText(t *testing.T) {
	p := newCuePairer(0.5, 10)
	mustLoadPrimary(t, p, []impl.Cue{{ID: "p1", StartFrame: 10, EndFrame: 110, Text: "主文"}})
	mustLoadSecondary(t, p, []impl.Cue{{ID: "s1", StartFrame: 0, EndFrame: 60, Text: "副文"}})
	plan := mustPlan(t, p, 10)
	if len(plan) != 1 {
		t.Fatalf("plan size = %d, want 1", len(plan))
	}
	if plan[0].CroppedFrames != 10 {
		t.Fatalf("cropped frames = %d, want 10", plan[0].CroppedFrames)
	}
	mustCommit(t, p, plan)
	lines := p.MergedLines()
	if len(lines) != 1 {
		t.Fatalf("merged lines = %d, want 1", len(lines))
	}
	line := lines[0]
	if line.Source != "merged" {
		t.Fatalf("line source = %q, want merged", line.Source)
	}
	if line.StartFrame != 10 || line.EndFrame != 110 {
		t.Fatalf("line window = [%d,%d), want [10,110)", line.StartFrame, line.EndFrame)
	}
	if line.Text != "主文\n副文" {
		t.Fatalf("line text = %q, want primary and secondary text", line.Text)
	}
}

func TestPlanHonorsBatchLimit(t *testing.T) {
	p := newCuePairer(0.3, 2)
	mustLoadPrimary(t, p, []impl.Cue{
		{ID: "p1", StartFrame: 0, EndFrame: 50, Text: "一"},
		{ID: "p2", StartFrame: 60, EndFrame: 110, Text: "二"},
		{ID: "p3", StartFrame: 120, EndFrame: 170, Text: "三"},
	})
	mustLoadSecondary(t, p, []impl.Cue{
		{ID: "s1", StartFrame: 0, EndFrame: 50, Text: "甲"},
		{ID: "s2", StartFrame: 60, EndFrame: 110, Text: "乙"},
		{ID: "s3", StartFrame: 120, EndFrame: 170, Text: "丙"},
	})
	first := mustPlan(t, p, 10)
	if len(first) != 2 {
		t.Fatalf("first batch size = %d, want 2", len(first))
	}
	mustCommit(t, p, first)
	second := mustPlan(t, p, 10)
	if len(second) != 1 {
		t.Fatalf("second batch size = %d, want 1", len(second))
	}
	if second[0].PrimaryID != "p3" {
		t.Fatalf("second batch primary = %s, want p3", second[0].PrimaryID)
	}
	mustCommit(t, p, second)
	if stats := p.Stats(); stats.Committed != 3 || stats.Batches != 2 || stats.Unpaired != 0 {
		t.Fatalf("stats after two batches = %+v", stats)
	}
}

func TestCommitIsAtomicOnConflict(t *testing.T) {
	p := newCuePairer(0.3, 10)
	sampleTracks(t, p)
	good := mustPlan(t, p, 10)
	plan := append([]impl.Pairing{}, good...)
	plan = append(plan, impl.Pairing{PrimaryID: "ghost", SecondaryID: "s9"})
	if err := p.Commit(plan); !errors.Is(err, impl.ErrPlanConflict) {
		t.Fatalf("Commit() with unknown cue error = %v, want ErrPlanConflict", err)
	}
	if stats := p.Stats(); stats.Committed != 0 || stats.Batches != 0 {
		t.Fatalf("failed commit left state: %+v", stats)
	}
	for _, line := range p.MergedLines() {
		if line.Source != "primary" {
			t.Fatalf("line %+v is not single-language after failed commit", line)
		}
	}
}

func TestCommitRejectsDuplicateBinding(t *testing.T) {
	p := newCuePairer(0.3, 10)
	sampleTracks(t, p)
	plan := []impl.Pairing{
		{PrimaryID: "p1", SecondaryID: "s1"},
		{PrimaryID: "p2", SecondaryID: "s1"},
	}
	if err := p.Commit(plan); !errors.Is(err, impl.ErrPlanConflict) {
		t.Fatalf("Commit() with reused secondary error = %v, want ErrPlanConflict", err)
	}
	if stats := p.Stats(); stats.Committed != 0 {
		t.Fatalf("stats after rejected commit = %+v, want zero committed", stats)
	}
}

func TestRollbackRevertsLastBatch(t *testing.T) {
	p := newCuePairer(0.3, 10)
	sampleTracks(t, p)
	plan := mustPlan(t, p, 10)
	mustCommit(t, p, plan)
	if stats := p.Stats(); stats.Committed != 2 || stats.Batches != 1 {
		t.Fatalf("stats after commit = %+v, want two committed", stats)
	}
	if err := p.Rollback(); err != nil {
		t.Fatalf("Rollback() failed: %v", err)
	}
	if stats := p.Stats(); stats.Committed != 0 || stats.Batches != 0 {
		t.Fatalf("stats after rollback = %+v, want empty", stats)
	}
	for _, line := range p.MergedLines() {
		if line.Source != "primary" {
			t.Fatalf("line %+v still merged after rollback", line)
		}
	}
	if err := p.Rollback(); !errors.Is(err, impl.ErrNothingToRollback) {
		t.Fatalf("second Rollback() error = %v, want ErrNothingToRollback", err)
	}
}

func TestMergedLinesIncludeSingleLanguageEntries(t *testing.T) {
	p := newCuePairer(0.3, 10)
	mustLoadPrimary(t, p, []impl.Cue{
		{ID: "p1", StartFrame: 0, EndFrame: 50, Text: "主一"},
		{ID: "p2", StartFrame: 60, EndFrame: 110, Text: "主二"},
	})
	mustLoadSecondary(t, p, []impl.Cue{{ID: "s1", StartFrame: 0, EndFrame: 50, Text: "副一"}})
	mustCommit(t, p, mustPlan(t, p, 10))
	lines := p.MergedLines()
	if len(lines) != 2 {
		t.Fatalf("merged lines = %d, want 2", len(lines))
	}
	if lines[0].Source != "merged" || lines[0].Text != "主一\n副一" {
		t.Fatalf("first line = %+v, want merged p1", lines[0])
	}
	if lines[1].Source != "primary" || lines[1].SecondaryID != "" {
		t.Fatalf("second line = %+v, want primary-only p2", lines[1])
	}
	if lines[1].Text != "主二" || lines[1].StartFrame != 60 {
		t.Fatalf("second line content = %+v, want p2 window and text", lines[1])
	}
}

func TestSnapshotRestorePreservesPairings(t *testing.T) {
	p := newCuePairer(0.3, 10)
	sampleTracks(t, p)
	mustCommit(t, p, mustPlan(t, p, 10))
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newCuePairer(0.1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if restored.Config() != p.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), p.Config())
	}
	if restored.Stats() != p.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), p.Stats())
	}
	if !reflect.DeepEqual(restored.MergedLines(), p.MergedLines()) {
		t.Fatalf("restored lines = %+v, want %+v", restored.MergedLines(), p.MergedLines())
	}
	if plan := mustPlan(t, restored, 10); len(plan) != 0 {
		t.Fatalf("restored pairer planned %d pairs, want none left", len(plan))
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := newCuePairer(0.3, 10)
	sampleTracks(t, p)
	mustCommit(t, p, mustPlan(t, p, 10))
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
	if _, ok := p.PairingOf("p1"); !ok {
		t.Fatal("committed pairing was lost after a rejected restore")
	}
}

func TestConcurrentCommitOnlyOneWins(t *testing.T) {
	p := newCuePairer(0.3, 10)
	sampleTracks(t, p)
	plan := mustPlan(t, p, 10)

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- p.Commit(plan)
		}()
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
			continue
		}
		if !errors.Is(err, impl.ErrPlanConflict) {
			t.Fatalf("concurrent Commit() error = %v, want ErrPlanConflict", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful commits = %d, want 1", success)
	}
	if stats := p.Stats(); stats.Committed != 2 || stats.Batches != 1 {
		t.Fatalf("stats after concurrent commit = %+v, want one batch", stats)
	}
}

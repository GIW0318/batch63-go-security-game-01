package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch63-go-game-av-04"
)

const (
	refreshWidth  = 16
	refreshHeight = 8
	refreshBlock  = 4
)

func baseRefreshConfig() impl.RefreshConfig {
	return impl.RefreshConfig{
		BlockSize:     refreshBlock,
		StripeHeight:  1,
		DiffThreshold: 10,
		AreaBudget:    1000,
	}
}

func newRefreshPlanner(t *testing.T, cfg impl.RefreshConfig) *impl.DirtyRegionRefreshPlanner {
	t.Helper()
	planner, err := impl.NewDirtyRegionRefreshPlanner(cfg, refreshWidth, refreshHeight)
	if err != nil {
		t.Fatalf("NewDirtyRegionRefreshPlanner(%+v) failed: %v", cfg, err)
	}
	return planner
}

func blankFrame(frameID int) impl.FrameBuffer {
	return impl.FrameBuffer{
		FrameID: frameID,
		Width:   refreshWidth,
		Height:  refreshHeight,
		Pixels:  make([]uint8, refreshWidth*refreshHeight),
	}
}

func fillBlock(frame *impl.FrameBuffer, blockX, blockY int, value uint8) {
	for y := blockY * refreshBlock; y < (blockY+1)*refreshBlock; y++ {
		for x := blockX * refreshBlock; x < (blockX+1)*refreshBlock; x++ {
			frame.Pixels[y*refreshWidth+x] = value
		}
	}
}

func mustRefresh(t *testing.T, p *impl.DirtyRegionRefreshPlanner, frame impl.FrameBuffer) impl.RefreshResult {
	t.Helper()
	result, err := p.SubmitFrame(frame)
	if err != nil {
		t.Fatalf("SubmitFrame(%+v) failed: %v", frame, err)
	}
	return result
}

func TestNewValidatesConfigAndDimensions(t *testing.T) {
	bad := []impl.RefreshConfig{
		{BlockSize: 0, StripeHeight: 1, DiffThreshold: 10, AreaBudget: 10},
		{BlockSize: 4, StripeHeight: 0, DiffThreshold: 10, AreaBudget: 10},
		{BlockSize: 4, StripeHeight: 1, DiffThreshold: -1, AreaBudget: 10},
		{BlockSize: 4, StripeHeight: 1, DiffThreshold: 10, AreaBudget: -1},
	}
	for _, cfg := range bad {
		if _, err := impl.NewDirtyRegionRefreshPlanner(cfg, refreshWidth, refreshHeight); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("NewDirtyRegionRefreshPlanner(%+v) error = %v, want ErrInvalidRequest", cfg, err)
		}
	}
	if _, err := impl.NewDirtyRegionRefreshPlanner(baseRefreshConfig(), 10, refreshHeight); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("width not divisible by block size error = %v, want ErrInvalidRequest", err)
	}
	if _, err := impl.NewDirtyRegionRefreshPlanner(baseRefreshConfig(), refreshWidth, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("height not divisible by block size error = %v, want ErrInvalidRequest", err)
	}
}

func TestSetReferenceRejectsFrameMismatch(t *testing.T) {
	planner := newRefreshPlanner(t, baseRefreshConfig())
	mismatched := impl.FrameBuffer{FrameID: 0, Width: 8, Height: 8, Pixels: make([]uint8, 64)}
	if err := planner.SetReference(mismatched); !errors.Is(err, impl.ErrFrameMismatch) {
		t.Fatalf("mismatched reference error = %v, want ErrFrameMismatch", err)
	}
	short := impl.FrameBuffer{FrameID: 0, Width: refreshWidth, Height: refreshHeight, Pixels: make([]uint8, 3)}
	if err := planner.SetReference(short); !errors.Is(err, impl.ErrFrameMismatch) {
		t.Fatalf("short reference error = %v, want ErrFrameMismatch", err)
	}
	reference := blankFrame(0)
	fillBlock(&reference, 0, 0, 200)
	if err := planner.SetReference(reference); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	if value, ok := planner.ReferencePixel(0, 0); !ok || value != 200 {
		t.Fatalf("ReferencePixel(0,0) = %d/%v, want 200/true", value, ok)
	}
	if _, ok := planner.ReferencePixel(refreshWidth, 0); ok {
		t.Fatal("ReferencePixel accepted an out-of-bounds pixel")
	}
}

func TestIdenticalFrameHasNoDirtyBlocks(t *testing.T) {
	planner := newRefreshPlanner(t, baseRefreshConfig())
	reference := blankFrame(0)
	if err := planner.SetReference(reference); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	result := mustRefresh(t, planner, blankFrame(1))
	if len(result.Refreshed) != 0 || len(result.Deferred) != 0 || result.DirtyRemaining != 0 {
		t.Fatalf("result = %+v, want no refresh work", result)
	}
	if blocks := planner.DirtyBlocks(); len(blocks) != 0 {
		t.Fatalf("DirtyBlocks() = %+v, want none", blocks)
	}
}

func TestSingleChangedBlockProducesOneRect(t *testing.T) {
	planner := newRefreshPlanner(t, baseRefreshConfig())
	if err := planner.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	frame := blankFrame(1)
	fillBlock(&frame, 1, 0, 200)
	result := mustRefresh(t, planner, frame)
	if len(result.Refreshed) != 1 {
		t.Fatalf("refreshed rects = %+v, want exactly one", result.Refreshed)
	}
	rect := result.Refreshed[0]
	want := impl.RefreshRect{X: 4, Y: 0, Width: 4, Height: 4, Area: 16, Change: 3200}
	if rect != want {
		t.Fatalf("rect = %+v, want %+v", rect, want)
	}
	if result.DirtyRemaining != 0 {
		t.Fatalf("dirty remaining = %d, want 0", result.DirtyRemaining)
	}
}

func TestBelowThresholdChangeIsClean(t *testing.T) {
	cfg := baseRefreshConfig()
	cfg.DiffThreshold = 100
	planner := newRefreshPlanner(t, cfg)
	if err := planner.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	frame := blankFrame(1)
	frame.Pixels[0] = 50
	result := mustRefresh(t, planner, frame)
	if len(result.Refreshed) != 0 || len(result.Deferred) != 0 {
		t.Fatalf("result = %+v, want a clean frame", result)
	}
}

func TestAdjacentDirtyBlocksMergeIntoOneRect(t *testing.T) {
	planner := newRefreshPlanner(t, baseRefreshConfig())
	if err := planner.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	frame := blankFrame(1)
	fillBlock(&frame, 0, 0, 100)
	fillBlock(&frame, 1, 0, 100)
	result := mustRefresh(t, planner, frame)
	if len(result.Refreshed) != 1 {
		t.Fatalf("refreshed rects = %+v, want one merged rect", result.Refreshed)
	}
	want := impl.RefreshRect{X: 0, Y: 0, Width: 8, Height: 4, Area: 32, Change: 3200}
	if result.Refreshed[0] != want {
		t.Fatalf("merged rect = %+v, want %+v", result.Refreshed[0], want)
	}
}

func TestSeparatedDirtyBlocksStaySeparate(t *testing.T) {
	planner := newRefreshPlanner(t, baseRefreshConfig())
	if err := planner.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	frame := blankFrame(1)
	fillBlock(&frame, 0, 0, 100)
	fillBlock(&frame, 2, 0, 100)
	result := mustRefresh(t, planner, frame)
	if len(result.Refreshed) != 2 {
		t.Fatalf("refreshed rects = %+v, want two rects", result.Refreshed)
	}
	if result.Refreshed[0].X != 0 || result.Refreshed[1].X != 8 {
		t.Fatalf("rect x positions = %d/%d, want 0/8", result.Refreshed[0].X, result.Refreshed[1].X)
	}
}

func TestRectsSortedByChangeThenArea(t *testing.T) {
	planner := newRefreshPlanner(t, baseRefreshConfig())
	if err := planner.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	frame := blankFrame(1)
	fillBlock(&frame, 0, 0, 100)
	fillBlock(&frame, 3, 1, 200)
	result := mustRefresh(t, planner, frame)
	if len(result.Refreshed) != 2 {
		t.Fatalf("refreshed rects = %+v, want two rects", result.Refreshed)
	}
	if result.Refreshed[0].Change != 3200 || result.Refreshed[0].X != 12 || result.Refreshed[0].Y != 4 {
		t.Fatalf("first rect = %+v, want the higher change block at (12,4)", result.Refreshed[0])
	}
	if result.Refreshed[1].Change != 1600 {
		t.Fatalf("second rect = %+v, want change 1600", result.Refreshed[1])
	}
}

func TestBudgetTruncatesAndDefers(t *testing.T) {
	cfg := baseRefreshConfig()
	cfg.AreaBudget = 16
	planner := newRefreshPlanner(t, cfg)
	if err := planner.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	frame := blankFrame(1)
	fillBlock(&frame, 0, 0, 100)
	fillBlock(&frame, 3, 1, 200)
	result := mustRefresh(t, planner, frame)
	if len(result.Refreshed) != 1 {
		t.Fatalf("refreshed rects = %+v, want exactly one", result.Refreshed)
	}
	if result.Refreshed[0].X != 12 || result.Refreshed[0].Y != 4 {
		t.Fatalf("refreshed rect = %+v, want the higher change block", result.Refreshed[0])
	}
	if len(result.Deferred) != 1 || result.Deferred[0].X != 0 {
		t.Fatalf("deferred rects = %+v, want the lower change block", result.Deferred)
	}
	if result.DirtyRemaining != 1 {
		t.Fatalf("dirty remaining = %d, want 1", result.DirtyRemaining)
	}
	if pending := planner.PendingRects(); len(pending) != 1 || pending[0].X != 0 {
		t.Fatalf("PendingRects() = %+v, want the deferred block", pending)
	}
}

func TestZeroBudgetDefersEverything(t *testing.T) {
	cfg := baseRefreshConfig()
	cfg.AreaBudget = 0
	planner := newRefreshPlanner(t, cfg)
	if err := planner.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	frame := blankFrame(1)
	fillBlock(&frame, 0, 0, 100)
	fillBlock(&frame, 3, 1, 200)
	result := mustRefresh(t, planner, frame)
	if len(result.Refreshed) != 0 {
		t.Fatalf("refreshed rects = %+v, want none", result.Refreshed)
	}
	if len(result.Deferred) != 2 || result.DirtyRemaining != 2 {
		t.Fatalf("result = %+v, want two deferred blocks", result)
	}
}

func TestFullRefreshUpdatesReference(t *testing.T) {
	planner := newRefreshPlanner(t, baseRefreshConfig())
	if err := planner.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	frame := blankFrame(1)
	fillBlock(&frame, 1, 0, 200)
	mustRefresh(t, planner, frame)
	if value, ok := planner.ReferencePixel(4, 0); !ok || value != 200 {
		t.Fatalf("ReferencePixel(4,0) = %d/%v, want 200/true", value, ok)
	}
	if value, ok := planner.ReferencePixel(0, 0); !ok || value != 0 {
		t.Fatalf("ReferencePixel(0,0) = %d/%v, want 0/true", value, ok)
	}
}

func TestDeterministicRefreshResults(t *testing.T) {
	frames := []impl.FrameBuffer{blankFrame(0), blankFrame(1), blankFrame(2)}
	fillBlock(&frames[1], 0, 0, 100)
	fillBlock(&frames[1], 1, 0, 120)
	fillBlock(&frames[2], 3, 1, 200)
	first := newRefreshPlanner(t, baseRefreshConfig())
	second := newRefreshPlanner(t, baseRefreshConfig())
	if err := first.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	if err := second.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	for _, frame := range frames[1:] {
		a := mustRefresh(t, first, frame)
		b := mustRefresh(t, second, frame)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("results diverge for frame %d: %+v vs %+v", frame.FrameID, a, b)
		}
	}
	if !reflect.DeepEqual(first.Stats(), second.Stats()) {
		t.Fatalf("stats diverge: %+v vs %+v", first.Stats(), second.Stats())
	}
}

func TestSnapshotRestorePreservesDirtyState(t *testing.T) {
	cfg := baseRefreshConfig()
	cfg.AreaBudget = 16
	planner := newRefreshPlanner(t, cfg)
	if err := planner.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	frame := blankFrame(1)
	fillBlock(&frame, 0, 0, 100)
	fillBlock(&frame, 3, 1, 200)
	mustRefresh(t, planner, frame)
	data, err := planner.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored, err := impl.NewDirtyRegionRefreshPlanner(cfg, refreshWidth, refreshHeight)
	if err != nil {
		t.Fatalf("NewDirtyRegionRefreshPlanner failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if !reflect.DeepEqual(restored.PendingRects(), planner.PendingRects()) {
		t.Fatalf("restored pending rects = %+v, want %+v", restored.PendingRects(), planner.PendingRects())
	}
	if !reflect.DeepEqual(restored.DirtyBlocks(), planner.DirtyBlocks()) {
		t.Fatalf("restored dirty blocks = %+v, want %+v", restored.DirtyBlocks(), planner.DirtyBlocks())
	}
	if restored.Stats() != planner.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), planner.Stats())
	}
	if value, ok := restored.ReferencePixel(12, 4); !ok || value != 200 {
		t.Fatalf("restored ReferencePixel(12,4) = %d/%v, want 200/true", value, ok)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	cfg := baseRefreshConfig()
	cfg.AreaBudget = 16
	planner := newRefreshPlanner(t, cfg)
	if err := planner.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	frame := blankFrame(1)
	fillBlock(&frame, 0, 0, 100)
	fillBlock(&frame, 3, 1, 200)
	mustRefresh(t, planner, frame)
	before := planner.PendingRects()
	for _, payload := range [][]byte{nil, []byte("garbage"), []byte(`{"version":9}`)} {
		if err := planner.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if !reflect.DeepEqual(planner.PendingRects(), before) {
		t.Fatalf("PendingRects() after rejected restores = %+v, want %+v", planner.PendingRects(), before)
	}
	if value, ok := planner.ReferencePixel(12, 4); !ok || value != 200 {
		t.Fatalf("ReferencePixel(12,4) after rejected restores = %d/%v, want 200/true", value, ok)
	}
}

func TestStatsCountFramesAndRefreshes(t *testing.T) {
	planner := newRefreshPlanner(t, baseRefreshConfig())
	if err := planner.SetReference(blankFrame(0)); err != nil {
		t.Fatalf("SetReference failed: %v", err)
	}
	frame := blankFrame(1)
	fillBlock(&frame, 1, 0, 200)
	mustRefresh(t, planner, frame)
	stats := planner.Stats()
	if stats.Frames != 1 {
		t.Fatalf("frames = %d, want 1", stats.Frames)
	}
	if stats.DirtyBlocks != 1 {
		t.Fatalf("dirty blocks = %d, want 1", stats.DirtyBlocks)
	}
	if stats.RefreshedRects != 1 || stats.DeferredRects != 0 {
		t.Fatalf("rect counters = %+v, want one refreshed and zero deferred", stats)
	}
	if stats.RefreshedPixels != 16 {
		t.Fatalf("refreshed pixels = %d, want 16", stats.RefreshedPixels)
	}
}

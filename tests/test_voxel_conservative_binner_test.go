package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-render-08"
)

func newBinner(maxWrites int) *impl.VoxelConservativeBinner {
	return impl.NewVoxelConservativeBinner(impl.BinnerConfig{MaxWritesPerFrame: maxWrites})
}

func installGrid(t *testing.T, b *impl.VoxelConservativeBinner) {
	t.Helper()
	if err := b.SetGrid(impl.Vec3{}, 1, [3]int{6, 4, 4}); err != nil {
		t.Fatalf("SetGrid failed: %v", err)
	}
}

func voxelTriangle(id int, x float64) impl.Triangle {
	return impl.Triangle{
		ID:       id,
		A:        impl.Vec3{X: x + 0.2, Y: 0.2, Z: 0.5},
		B:        impl.Vec3{X: x + 0.8, Y: 0.2, Z: 0.5},
		C:        impl.Vec3{X: x + 0.2, Y: 0.8, Z: 0.5},
		Normal:   impl.Vec3{Z: 1},
		Material: id,
	}
}

func submitTriangle(t *testing.T, b *impl.VoxelConservativeBinner, tri impl.Triangle) {
	t.Helper()
	if err := b.SubmitTriangle(tri); err != nil {
		t.Fatalf("SubmitTriangle(%d) failed: %v", tri.ID, err)
	}
}

func TestConfigAndValidation(t *testing.T) {
	cfg := impl.BinnerConfig{MaxWritesPerFrame: 10}
	b := impl.NewVoxelConservativeBinner(cfg)
	if got := b.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if err := impl.ValidateBinnerConfig(cfg); err != nil {
		t.Fatalf("ValidateBinnerConfig(valid) = %v, want nil", err)
	}
	for _, candidate := range []impl.BinnerConfig{{MaxWritesPerFrame: 0}, {MaxWritesPerFrame: -3}} {
		if err := impl.ValidateBinnerConfig(candidate); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("ValidateBinnerConfig(%+v) = %v, want ErrInvalidConfig", candidate, err)
		}
	}
	if err := b.Configure(impl.BinnerConfig{MaxWritesPerFrame: 0}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("Configure(invalid) = %v, want ErrInvalidConfig", err)
	}
	if got := b.Config(); got != cfg {
		t.Fatalf("config after rejected Configure = %+v, want %+v", got, cfg)
	}
}

func TestGridValidation(t *testing.T) {
	b := newBinner(10)
	if _, _, _, ok := b.Grid(); ok {
		t.Fatal("Grid() reported a grid before SetGrid")
	}
	bad := []struct {
		origin   impl.Vec3
		cellSize float64
		dims     [3]int
	}{
		{impl.Vec3{}, 0, [3]int{4, 4, 4}},
		{impl.Vec3{}, -1, [3]int{4, 4, 4}},
		{impl.Vec3{}, 1, [3]int{0, 4, 4}},
		{impl.Vec3{}, 1, [3]int{4, 0, 4}},
		{impl.Vec3{}, 1, [3]int{4, 4, 0}},
		{impl.Vec3{X: math.NaN()}, 1, [3]int{4, 4, 4}},
	}
	for _, candidate := range bad {
		if err := b.SetGrid(candidate.origin, candidate.cellSize, candidate.dims); !errors.Is(err, impl.ErrInvalidGrid) {
			t.Fatalf("SetGrid(%+v, %v, %v) = %v, want ErrInvalidGrid", candidate.origin, candidate.cellSize, candidate.dims, err)
		}
	}
	if err := b.SetGrid(impl.Vec3{X: -1, Y: -2, Z: -3}, 2, [3]int{3, 4, 5}); err != nil {
		t.Fatalf("SetGrid(valid) = %v, want nil", err)
	}
	origin, cellSize, dims, ok := b.Grid()
	if !ok || origin != (impl.Vec3{X: -1, Y: -2, Z: -3}) || cellSize != 2 || dims != [3]int{3, 4, 5} {
		t.Fatalf("Grid() = %+v/%v/%v/%v, want the installed grid", origin, cellSize, dims, ok)
	}
	if err := b.SetGrid(impl.Vec3{}, 0, [3]int{4, 4, 4}); !errors.Is(err, impl.ErrInvalidGrid) {
		t.Fatalf("SetGrid(invalid after install) = %v, want ErrInvalidGrid", err)
	}
	origin, cellSize, dims, ok = b.Grid()
	if !ok || origin != (impl.Vec3{X: -1, Y: -2, Z: -3}) || cellSize != 2 || dims != [3]int{3, 4, 5} {
		t.Fatalf("grid after rejected SetGrid = %+v/%v/%v/%v, want the previous grid", origin, cellSize, dims, ok)
	}
}

func TestSubmitTriangleValidation(t *testing.T) {
	b := newBinner(10)
	valid := voxelTriangle(1, 0)
	if err := b.SubmitTriangle(valid); err != nil {
		t.Fatalf("SubmitTriangle(valid) = %v, want nil", err)
	}
	if err := b.SubmitTriangle(valid); !errors.Is(err, impl.ErrTriangleExists) {
		t.Fatalf("duplicate SubmitTriangle = %v, want ErrTriangleExists", err)
	}
	bad := []impl.Triangle{
		{ID: -1, A: valid.A, B: valid.B, C: valid.C, Normal: valid.Normal, Material: 1},
		{ID: 2, A: impl.Vec3{X: math.NaN()}, B: valid.B, C: valid.C, Normal: valid.Normal, Material: 1},
		{ID: 3, A: valid.A, B: valid.B, C: valid.C, Normal: impl.Vec3{}, Material: 1},
		{ID: 4, A: valid.A, B: valid.B, C: valid.C, Normal: impl.Vec3{X: math.Inf(1)}, Material: 1},
		{ID: 5, A: valid.A, B: valid.B, C: valid.C, Normal: valid.Normal, Material: -1},
	}
	for _, tri := range bad {
		if err := b.SubmitTriangle(tri); !errors.Is(err, impl.ErrInvalidTriangle) {
			t.Fatalf("SubmitTriangle(%+v) = %v, want ErrInvalidTriangle", tri, err)
		}
	}
	if got := len(b.Triangles()); got != 1 {
		t.Fatalf("submitted triangles = %d, want 1", got)
	}
}

func TestRemoveTriangle(t *testing.T) {
	b := newBinner(10)
	submitTriangle(t, b, voxelTriangle(1, 0))
	submitTriangle(t, b, voxelTriangle(2, 1))
	triangles := b.Triangles()
	if len(triangles) != 2 || triangles[0].ID != 1 || triangles[1].ID != 2 {
		t.Fatalf("Triangles() = %+v, want submission order 1 then 2", triangles)
	}
	if err := b.RemoveTriangle(9); !errors.Is(err, impl.ErrTriangleNotFound) {
		t.Fatalf("RemoveTriangle(9) = %v, want ErrTriangleNotFound", err)
	}
	if err := b.RemoveTriangle(1); err != nil {
		t.Fatalf("RemoveTriangle(1) = %v, want nil", err)
	}
	triangles = b.Triangles()
	if len(triangles) != 1 || triangles[0].ID != 2 {
		t.Fatalf("Triangles() after removal = %+v, want only triangle 2", triangles)
	}
	if err := b.SubmitTriangle(voxelTriangle(1, 0)); err != nil {
		t.Fatalf("re-submit after removal = %v, want nil", err)
	}
}

func TestBuildFrameRequiresGrid(t *testing.T) {
	b := newBinner(10)
	submitTriangle(t, b, voxelTriangle(1, 0))
	if _, err := b.BuildFrame(0); !errors.Is(err, impl.ErrNoGrid) {
		t.Fatalf("BuildFrame without grid = %v, want ErrNoGrid", err)
	}
	if _, ok := b.LastFrame(); ok {
		t.Fatal("LastFrame before any build reported a frame")
	}
	if stats := b.Stats(); stats != (impl.BinnerStats{}) {
		t.Fatalf("stats after rejected build = %+v, want zero", stats)
	}
	installGrid(t, b)
	if stats := b.Stats(); stats != (impl.BinnerStats{}) {
		t.Fatalf("stats after installing grid = %+v, want zero", stats)
	}
}

func TestSingleTriangleWritesVoxel(t *testing.T) {
	b := newBinner(10)
	installGrid(t, b)
	submitTriangle(t, b, voxelTriangle(5, 0))
	result, err := b.BuildFrame(1)
	if err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	if result.Frame != 1 || result.Processed != 1 || result.Skipped != 0 || result.WrittenVoxels != 1 {
		t.Fatalf("result = %+v, want one processed triangle and one written voxel", result)
	}
	if result.BudgetExhausted || !result.Committed {
		t.Fatalf("result flags = %+v, want a committed frame without budget exhaustion", result)
	}
	cell, ok := b.Voxel(0, 0, 0)
	if !ok {
		t.Fatal("Voxel(0,0,0) was not written")
	}
	if math.Abs(cell.Weight-0.18) > 1e-9 || cell.Hits != 1 || cell.Material != 5 {
		t.Fatalf("voxel = %+v, want weight 0.18, one hit and material 5", cell)
	}
	if math.Abs(cell.Normal.X) > 1e-9 || math.Abs(cell.Normal.Y) > 1e-9 || math.Abs(cell.Normal.Z-1) > 1e-9 {
		t.Fatalf("voxel normal = %+v, want unit z normal", cell.Normal)
	}
	if last, ok := b.LastFrame(); !ok || last != result {
		t.Fatalf("LastFrame = %+v/%v, want %+v", last, ok, result)
	}
}

func TestTriangleOutsideGridWritesNothing(t *testing.T) {
	b := newBinner(10)
	installGrid(t, b)
	submitTriangle(t, b, voxelTriangle(1, 10))
	result, err := b.BuildFrame(0)
	if err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	if result.Processed != 1 || result.Skipped != 0 || result.WrittenVoxels != 0 || result.BudgetExhausted {
		t.Fatalf("result = %+v, want one processed triangle and no writes", result)
	}
	if got := len(b.Voxels()); got != 0 {
		t.Fatalf("voxels = %d, want 0", got)
	}
}

func TestBudgetCapsWritesAndSkipsRemainder(t *testing.T) {
	b := newBinner(2)
	installGrid(t, b)
	submitTriangle(t, b, voxelTriangle(1, 0))
	submitTriangle(t, b, voxelTriangle(2, 1))
	submitTriangle(t, b, voxelTriangle(3, 2))
	result, err := b.BuildFrame(0)
	if err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	if result.Processed != 2 || result.Skipped != 1 || result.WrittenVoxels != 2 {
		t.Fatalf("result = %+v, want two processed, one skipped and two writes", result)
	}
	if !result.BudgetExhausted || !result.Committed {
		t.Fatalf("result flags = %+v, want budget exhaustion on a committed frame", result)
	}
	for _, x := range []int{0, 1} {
		if _, ok := b.Voxel(x, 0, 0); !ok {
			t.Fatalf("voxel %d was not written", x)
		}
	}
	if _, ok := b.Voxel(2, 0, 0); ok {
		t.Fatal("over-budget triangle left a partial voxel behind")
	}
}

func TestSkippedTriangleKeepsPreviousFrame(t *testing.T) {
	b := newBinner(10)
	installGrid(t, b)
	submitTriangle(t, b, voxelTriangle(1, 0))
	submitTriangle(t, b, voxelTriangle(2, 1))
	submitTriangle(t, b, voxelTriangle(3, 2))
	if _, err := b.BuildFrame(0); err != nil {
		t.Fatalf("first BuildFrame failed: %v", err)
	}
	previous, ok := b.Voxel(2, 0, 0)
	if !ok {
		t.Fatal("first frame did not write voxel 2")
	}
	if err := b.Configure(impl.BinnerConfig{MaxWritesPerFrame: 2}); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	result, err := b.BuildFrame(1)
	if err != nil {
		t.Fatalf("second BuildFrame failed: %v", err)
	}
	if !result.BudgetExhausted || result.Skipped != 1 || result.WrittenVoxels != 2 {
		t.Fatalf("result = %+v, want one skipped triangle and two writes", result)
	}
	current, ok := b.Voxel(2, 0, 0)
	if !ok || current != previous {
		t.Fatalf("voxel 2 = %+v/%v, want the previous frame value %+v", current, ok, previous)
	}
}

func TestBuildFrameIsDeterministic(t *testing.T) {
	b := newBinner(10)
	installGrid(t, b)
	submitTriangle(t, b, voxelTriangle(1, 0))
	submitTriangle(t, b, voxelTriangle(2, 1))
	first, err := b.BuildFrame(0)
	if err != nil {
		t.Fatalf("first BuildFrame failed: %v", err)
	}
	firstVoxels := b.Voxels()
	second, err := b.BuildFrame(0)
	if err != nil {
		t.Fatalf("second BuildFrame failed: %v", err)
	}
	if first != second {
		t.Fatalf("frame results differ: %+v vs %+v", first, second)
	}
	secondVoxels := b.Voxels()
	if len(firstVoxels) != len(secondVoxels) {
		t.Fatalf("voxel count = %d, want %d", len(secondVoxels), len(firstVoxels))
	}
	for i := range firstVoxels {
		if firstVoxels[i] != secondVoxels[i] {
			t.Fatalf("voxel %d = %+v, want %+v", i, secondVoxels[i], firstVoxels[i])
		}
	}
}

func TestStatsAccumulate(t *testing.T) {
	b := newBinner(10)
	installGrid(t, b)
	submitTriangle(t, b, voxelTriangle(1, 0))
	submitTriangle(t, b, voxelTriangle(2, 1))
	submitTriangle(t, b, voxelTriangle(3, 2))
	if _, err := b.BuildFrame(0); err != nil {
		t.Fatalf("first BuildFrame failed: %v", err)
	}
	stats := b.Stats()
	if stats.Frames != 1 || stats.Triangles != 3 || stats.Voxels != 3 || stats.TotalWrites != 3 || stats.SkippedTriangles != 0 {
		t.Fatalf("stats after first frame = %+v, want 1 frame, 3 triangles, 3 voxels", stats)
	}
	if _, err := b.BuildFrame(1); err != nil {
		t.Fatalf("second BuildFrame failed: %v", err)
	}
	if stats := b.Stats(); stats.Frames != 2 || stats.TotalWrites != 6 {
		t.Fatalf("stats after second frame = %+v, want 2 frames and 6 writes", stats)
	}
	if err := b.Configure(impl.BinnerConfig{MaxWritesPerFrame: 2}); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}
	if _, err := b.BuildFrame(2); err != nil {
		t.Fatalf("third BuildFrame failed: %v", err)
	}
	stats = b.Stats()
	if stats.Frames != 3 || stats.TotalWrites != 8 || stats.SkippedTriangles != 1 || stats.Voxels != 3 {
		t.Fatalf("stats after budget cut = %+v, want 3 frames, 8 writes, 1 skipped", stats)
	}
}

func TestResetClearsState(t *testing.T) {
	b := newBinner(10)
	installGrid(t, b)
	submitTriangle(t, b, voxelTriangle(1, 0))
	if _, err := b.BuildFrame(0); err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	before := b.Config()
	if err := b.Reset(); err != nil {
		t.Fatalf("Reset() = %v, want nil", err)
	}
	if stats := b.Stats(); stats != (impl.BinnerStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
	if len(b.Triangles()) != 0 || len(b.Voxels()) != 0 {
		t.Fatalf("triangles/voxels after Reset = %d/%d, want 0/0", len(b.Triangles()), len(b.Voxels()))
	}
	if _, ok := b.LastFrame(); ok {
		t.Fatal("LastFrame after Reset reported a frame")
	}
	if _, _, dims, ok := b.Grid(); !ok || dims != [3]int{6, 4, 4} {
		t.Fatalf("grid after Reset = %v/%v, want the installed grid", dims, ok)
	}
	if got := b.Config(); got != before {
		t.Fatalf("config after Reset = %+v, want %+v", got, before)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	b := newBinner(10)
	installGrid(t, b)
	submitTriangle(t, b, voxelTriangle(1, 0))
	submitTriangle(t, b, voxelTriangle(2, 1))
	if _, err := b.BuildFrame(4); err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() = %v, want nil", err)
	}
	restored := newBinner(99)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() = %v, want nil", err)
	}
	if got := restored.Config(); got != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", got, b.Config())
	}
	origin, cellSize, dims, ok := restored.Grid()
	if !ok || origin != (impl.Vec3{}) || cellSize != 1 || dims != [3]int{6, 4, 4} {
		t.Fatalf("restored grid = %+v/%v/%v/%v, want the original grid", origin, cellSize, dims, ok)
	}
	if got, want := restored.Triangles(), b.Triangles(); len(got) != len(want) || got[0].ID != want[0].ID || got[1].ID != want[1].ID {
		t.Fatalf("restored triangles = %+v, want %+v", got, want)
	}
	originalVoxels := b.Voxels()
	restoredVoxels := restored.Voxels()
	if len(originalVoxels) != len(restoredVoxels) {
		t.Fatalf("restored voxels = %d, want %d", len(restoredVoxels), len(originalVoxels))
	}
	for i := range originalVoxels {
		if originalVoxels[i] != restoredVoxels[i] {
			t.Fatalf("restored voxel %d = %+v, want %+v", i, restoredVoxels[i], originalVoxels[i])
		}
	}
	result, err := restored.BuildFrame(5)
	if err != nil {
		t.Fatalf("BuildFrame after Restore failed: %v", err)
	}
	if result.WrittenVoxels != 2 || result.Processed != 2 {
		t.Fatalf("result after Restore = %+v, want two processed triangles and two writes", result)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	b := newBinner(10)
	installGrid(t, b)
	submitTriangle(t, b, voxelTriangle(1, 0))
	if _, err := b.BuildFrame(0); err != nil {
		t.Fatalf("BuildFrame failed: %v", err)
	}
	beforeStats := b.Stats()
	beforeVoxels := b.Voxels()
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(garbage) = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) = %v, want ErrBadSnapshot", err)
	}
	if after := b.Stats(); after != beforeStats {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, beforeStats)
	}
	afterVoxels := b.Voxels()
	if len(afterVoxels) != len(beforeVoxels) {
		t.Fatalf("voxels after rejected restore = %d, want %d", len(afterVoxels), len(beforeVoxels))
	}
	for i := range beforeVoxels {
		if beforeVoxels[i] != afterVoxels[i] {
			t.Fatalf("voxel %d after rejected restore = %+v, want %+v", i, afterVoxels[i], beforeVoxels[i])
		}
	}
}

func TestConcurrentBuildFramesAreDeterministic(t *testing.T) {
	b := newBinner(10)
	installGrid(t, b)
	submitTriangle(t, b, voxelTriangle(1, 0))
	const workers = 8
	var wg sync.WaitGroup
	results := make(chan impl.FrameResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := b.BuildFrame(3)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent BuildFrame error = %v, want nil", err)
		}
	}
	var first impl.FrameResult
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
	if first.WrittenVoxels != 1 || first.Processed != 1 {
		t.Fatalf("concurrent result = %+v, want one processed triangle and one write", first)
	}
	if _, ok := b.Voxel(0, 0, 0); !ok {
		t.Fatal("concurrent build did not write the voxel")
	}
	if stats := b.Stats(); stats.Frames != workers {
		t.Fatalf("frames after concurrent builds = %d, want %d", stats.Frames, workers)
	}
}

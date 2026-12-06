package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-render-07"
)

func newChunkSelector() *impl.PointChunkLodSelector {
	return impl.NewPointChunkLodSelector(impl.PointChunkConfig{
		MaxPointsPerFrame: 1000,
		MinPointsPerChunk: 4,
	})
}

func straightAheadCamera() impl.Camera {
	return impl.Camera{
		Position: impl.Vec3{},
		Forward:  impl.Vec3{Z: -1},
		Up:       impl.Vec3{Y: 1},
		FOVY:     math.Pi / 3,
		Aspect:   1,
		Near:     0.1,
		Far:      1000,
	}
}

func chunkDesc(id int, z, radius, density float64, count int) impl.ChunkDesc {
	points := make([]impl.Point, count)
	for i := 0; i < count; i++ {
		points[i] = impl.Point{
			ID:       id*1000 + i,
			Position: impl.Vec3{X: float64(i) * 0.01, Z: z},
		}
	}
	return impl.ChunkDesc{
		ID:      id,
		Center:  impl.Vec3{Z: z},
		Radius:  radius,
		Density: density,
		Points:  points,
	}
}

func registerChunk(t *testing.T, s *impl.PointChunkLodSelector, desc impl.ChunkDesc) {
	t.Helper()
	if err := s.RegisterChunk(desc); err != nil {
		t.Fatalf("RegisterChunk(%d) failed: %v", desc.ID, err)
	}
}

func setStraightCamera(t *testing.T, s *impl.PointChunkLodSelector) {
	t.Helper()
	if err := s.SetCamera(straightAheadCamera()); err != nil {
		t.Fatalf("SetCamera failed: %v", err)
	}
}

func TestConfigAndValidation(t *testing.T) {
	cfg := impl.PointChunkConfig{MaxPointsPerFrame: 1000, MinPointsPerChunk: 4}
	s := impl.NewPointChunkLodSelector(cfg)
	if got := s.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if err := impl.ValidatePointChunkConfig(cfg); err != nil {
		t.Fatalf("ValidatePointChunkConfig(valid) = %v, want nil", err)
	}
	bad := []impl.PointChunkConfig{
		{MaxPointsPerFrame: 0, MinPointsPerChunk: 4},
		{MaxPointsPerFrame: -1, MinPointsPerChunk: 4},
		{MaxPointsPerFrame: 1000, MinPointsPerChunk: 0},
		{MaxPointsPerFrame: 1000, MinPointsPerChunk: -2},
	}
	for _, candidate := range bad {
		if err := impl.ValidatePointChunkConfig(candidate); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("ValidatePointChunkConfig(%+v) = %v, want ErrInvalidConfig", candidate, err)
		}
	}
	if err := s.Configure(bad[0]); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("Configure(invalid) = %v, want ErrInvalidConfig", err)
	}
	if got := s.Config(); got != cfg {
		t.Fatalf("config after rejected Configure = %+v, want %+v", got, cfg)
	}
}

func TestRegisterChunkValidation(t *testing.T) {
	s := newChunkSelector()
	if err := s.RegisterChunk(chunkDesc(1, -10, 1, 1, 100)); err != nil {
		t.Fatalf("RegisterChunk(valid) = %v, want nil", err)
	}
	if err := s.RegisterChunk(chunkDesc(1, -12, 1, 1, 10)); !errors.Is(err, impl.ErrChunkExists) {
		t.Fatalf("duplicate RegisterChunk = %v, want ErrChunkExists", err)
	}
	cases := []impl.ChunkDesc{
		{ID: -1, Center: impl.Vec3{Z: -10}, Radius: 1, Density: 1, Points: []impl.Point{{ID: 1}}},
		{ID: 2, Center: impl.Vec3{Z: -10}, Radius: 0, Density: 1, Points: []impl.Point{{ID: 1}}},
		{ID: 3, Center: impl.Vec3{Z: -10}, Radius: 1, Density: 0, Points: []impl.Point{{ID: 1}}},
		{ID: 4, Center: impl.Vec3{Z: -10}, Radius: 1, Density: 1},
		{ID: 5, Center: impl.Vec3{X: math.NaN(), Z: -10}, Radius: 1, Density: 1, Points: []impl.Point{{ID: 1}}},
		{ID: 6, Center: impl.Vec3{Z: -10}, Radius: 1, Density: 1, Points: []impl.Point{{ID: 1}, {ID: 1}}},
	}
	for _, desc := range cases {
		if err := s.RegisterChunk(desc); !errors.Is(err, impl.ErrInvalidChunk) {
			t.Fatalf("RegisterChunk(%+v) = %v, want ErrInvalidChunk", desc, err)
		}
	}
	if got := len(s.ChunkIDs()); got != 1 {
		t.Fatalf("registered chunks = %d, want 1", got)
	}
}

func TestChunkLookupAndRemoval(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(2, -20, 1, 1, 20))
	registerChunk(t, s, chunkDesc(1, -10, 2, 2, 30))
	desc, ok := s.Chunk(1)
	if !ok || desc.ID != 1 || len(desc.Points) != 30 || desc.Radius != 2 {
		t.Fatalf("Chunk(1) = %+v/%v, want the registered chunk", desc, ok)
	}
	if _, ok := s.Chunk(9); ok {
		t.Fatal("Chunk(9) reported an unknown chunk")
	}
	ids := s.ChunkIDs()
	if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("ChunkIDs = %v, want [1 2]", ids)
	}
	if err := s.RemoveChunk(9); !errors.Is(err, impl.ErrChunkNotFound) {
		t.Fatalf("RemoveChunk(9) = %v, want ErrChunkNotFound", err)
	}
	if err := s.RemoveChunk(1); err != nil {
		t.Fatalf("RemoveChunk(1) = %v, want nil", err)
	}
	if _, ok := s.Chunk(1); ok {
		t.Fatal("removed chunk is still registered")
	}
	if stats := s.Stats(); stats.Chunks != 1 {
		t.Fatalf("chunk count = %d, want 1", stats.Chunks)
	}
}

func TestCameraValidation(t *testing.T) {
	s := newChunkSelector()
	base := straightAheadCamera()
	bad := []impl.Camera{
		{Position: base.Position, Forward: impl.Vec3{}, Up: base.Up, FOVY: base.FOVY, Aspect: base.Aspect, Near: base.Near, Far: base.Far},
		{Position: base.Position, Forward: base.Forward, Up: impl.Vec3{}, FOVY: base.FOVY, Aspect: base.Aspect, Near: base.Near, Far: base.Far},
		{Position: base.Position, Forward: base.Forward, Up: impl.Vec3{Z: -1}, FOVY: base.FOVY, Aspect: base.Aspect, Near: base.Near, Far: base.Far},
		{Position: base.Position, Forward: base.Forward, Up: base.Up, FOVY: 0, Aspect: base.Aspect, Near: base.Near, Far: base.Far},
		{Position: base.Position, Forward: base.Forward, Up: base.Up, FOVY: base.FOVY, Aspect: 0, Near: base.Near, Far: base.Far},
		{Position: base.Position, Forward: base.Forward, Up: base.Up, FOVY: base.FOVY, Aspect: base.Aspect, Near: 0, Far: base.Far},
		{Position: base.Position, Forward: base.Forward, Up: base.Up, FOVY: base.FOVY, Aspect: base.Aspect, Near: 10, Far: 5},
	}
	for _, cam := range bad {
		if err := s.SetCamera(cam); !errors.Is(err, impl.ErrInvalidCamera) {
			t.Fatalf("SetCamera(%+v) = %v, want ErrInvalidCamera", cam, err)
		}
	}
	if err := s.SetCamera(base); err != nil {
		t.Fatalf("SetCamera(valid) = %v, want nil", err)
	}
}

func TestPlanFrameRequiresCameraAndBudget(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(1, -10, 1, 1, 100))
	if _, err := s.PlanFrame(0, 10); !errors.Is(err, impl.ErrNoCamera) {
		t.Fatalf("PlanFrame without camera = %v, want ErrNoCamera", err)
	}
	if _, ok := s.Allocation(1); ok {
		t.Fatal("Allocation before any plan reported a decision")
	}
	if _, err := s.SampledPointIDs(1); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("SampledPointIDs before any plan = %v, want ErrNoPlan", err)
	}
	setStraightCamera(t, s)
	if _, err := s.PlanFrame(0, -1); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("PlanFrame(-1) = %v, want ErrInvalidBudget", err)
	}
	if _, err := s.PlanFrame(0, 1001); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("PlanFrame over hard cap = %v, want ErrInvalidBudget", err)
	}
}

func TestPlanFrameAllocatesVisibleChunk(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(1, -10, 1, 1, 100))
	setStraightCamera(t, s)
	plan, err := s.PlanFrame(0, 20)
	if err != nil {
		t.Fatalf("PlanFrame failed: %v", err)
	}
	if len(plan.Allocations) != 1 || plan.AllocatedTotal != 20 || plan.Budget != 20 || plan.Frame != 0 {
		t.Fatalf("plan = %+v, want one allocation of 20 points", plan)
	}
	alloc := plan.Allocations[0]
	if !alloc.Visible || alloc.Allocated != 20 || alloc.Score <= 0 || alloc.Skipped {
		t.Fatalf("allocation = %+v, want a visible 20 point allocation", alloc)
	}
	stored, ok := s.Allocation(1)
	if !ok || stored != alloc {
		t.Fatalf("Allocation(1) = %+v/%v, want %+v", stored, ok, alloc)
	}
	ids, err := s.SampledPointIDs(1)
	if err != nil {
		t.Fatalf("SampledPointIDs failed: %v", err)
	}
	if len(ids) != 20 {
		t.Fatalf("sampled points = %d, want 20", len(ids))
	}
}

func TestHigherScoreGetsBudgetPriority(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(1, -5, 2, 1, 100))
	registerChunk(t, s, chunkDesc(2, -30, 1, 1, 100))
	setStraightCamera(t, s)
	plan, err := s.PlanFrame(1, 50)
	if err != nil {
		t.Fatalf("PlanFrame failed: %v", err)
	}
	near, ok := s.Allocation(1)
	if !ok || near.Allocated != 50 {
		t.Fatalf("near allocation = %+v/%v, want 50 points", near, ok)
	}
	far, ok := s.Allocation(2)
	if !ok || far.Allocated != 0 {
		t.Fatalf("far allocation = %+v/%v, want zero points", far, ok)
	}
	if near.Score <= far.Score {
		t.Fatalf("scores = %v/%v, want the near chunk to score higher", near.Score, far.Score)
	}
	if plan.AllocatedTotal != 50 {
		t.Fatalf("allocated total = %d, want 50", plan.AllocatedTotal)
	}
}

func TestTieBreakUsesChunkID(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(7, -10, 1, 1, 50))
	registerChunk(t, s, chunkDesc(3, -10, 1, 1, 50))
	setStraightCamera(t, s)
	if _, err := s.PlanFrame(2, 50); err != nil {
		t.Fatalf("PlanFrame failed: %v", err)
	}
	low, ok := s.Allocation(3)
	if !ok || low.Allocated != 50 {
		t.Fatalf("allocation of chunk 3 = %+v/%v, want 50 points", low, ok)
	}
	high, ok := s.Allocation(7)
	if !ok || high.Allocated != 0 {
		t.Fatalf("allocation of chunk 7 = %+v/%v, want zero points", high, ok)
	}
	if low.Score != high.Score {
		t.Fatalf("scores = %v/%v, want equal scores", low.Score, high.Score)
	}
}

func TestBudgetIsHardCap(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(1, -10, 1, 1, 100))
	registerChunk(t, s, chunkDesc(2, -10, 1, 1, 100))
	registerChunk(t, s, chunkDesc(3, -10, 1, 1, 100))
	setStraightCamera(t, s)
	plan, err := s.PlanFrame(0, 120)
	if err != nil {
		t.Fatalf("PlanFrame failed: %v", err)
	}
	if plan.AllocatedTotal != 120 {
		t.Fatalf("allocated total = %d, want 120", plan.AllocatedTotal)
	}
	want := map[int]int{1: 100, 2: 20, 3: 0}
	total := 0
	for id, count := range want {
		alloc, ok := s.Allocation(id)
		if !ok || alloc.Allocated != count {
			t.Fatalf("allocation of chunk %d = %+v/%v, want %d", id, alloc, ok, count)
		}
		total += alloc.Allocated
	}
	if total != 120 {
		t.Fatalf("sum of allocations = %d, want 120", total)
	}
	sampled := 0
	for _, id := range []int{1, 2, 3} {
		ids, err := s.SampledPointIDs(id)
		if err != nil {
			t.Fatalf("SampledPointIDs(%d) failed: %v", id, err)
		}
		sampled += len(ids)
	}
	if sampled > 120 || sampled == 0 {
		t.Fatalf("sampled points = %d, want between 1 and 120", sampled)
	}
}

func TestSampledPointsAreDeterministicAndOrdered(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(0, -10, 1, 1, 100))
	setStraightCamera(t, s)
	if _, err := s.PlanFrame(0, 10); err != nil {
		t.Fatalf("PlanFrame failed: %v", err)
	}
	ids, err := s.SampledPointIDs(0)
	if err != nil {
		t.Fatalf("SampledPointIDs failed: %v", err)
	}
	if len(ids) != 10 {
		t.Fatalf("sampled points = %d, want 10", len(ids))
	}
	for i := 1; i < len(ids); i++ {
		if ids[i] <= ids[i-1] {
			t.Fatalf("sampled ids = %v, want strictly ascending order", ids)
		}
	}
	for _, id := range ids {
		if id < 0 || id >= 100 {
			t.Fatalf("sampled id %d is outside the chunk", id)
		}
	}
	if _, err := s.PlanFrame(0, 10); err != nil {
		t.Fatalf("second PlanFrame failed: %v", err)
	}
	again, err := s.SampledPointIDs(0)
	if err != nil {
		t.Fatalf("second SampledPointIDs failed: %v", err)
	}
	if len(again) != len(ids) {
		t.Fatalf("sampled points after replay = %d, want %d", len(again), len(ids))
	}
	for i := range ids {
		if again[i] != ids[i] {
			t.Fatalf("sampled point %d = %d, want %d", i, again[i], ids[i])
		}
	}
}

func TestPlanFrameIsDeterministic(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(1, -5, 2, 1, 80))
	registerChunk(t, s, chunkDesc(2, -20, 1, 3, 60))
	setStraightCamera(t, s)
	first, err := s.PlanFrame(3, 40)
	if err != nil {
		t.Fatalf("first PlanFrame failed: %v", err)
	}
	firstNear, _ := s.SampledPointIDs(1)
	firstFar, _ := s.SampledPointIDs(2)
	second, err := s.PlanFrame(3, 40)
	if err != nil {
		t.Fatalf("second PlanFrame failed: %v", err)
	}
	if len(first.Allocations) != len(second.Allocations) || first.AllocatedTotal != second.AllocatedTotal {
		t.Fatalf("plans differ: %+v vs %+v", first, second)
	}
	for i := range first.Allocations {
		if first.Allocations[i] != second.Allocations[i] {
			t.Fatalf("allocation %d = %+v, want %+v", i, second.Allocations[i], first.Allocations[i])
		}
	}
	secondNear, _ := s.SampledPointIDs(1)
	secondFar, _ := s.SampledPointIDs(2)
	for _, pair := range [][2][]int{{firstNear, secondNear}, {firstFar, secondFar}} {
		if len(pair[0]) != len(pair[1]) {
			t.Fatalf("sampled lengths = %d/%d, want equal", len(pair[0]), len(pair[1]))
		}
		for i := range pair[0] {
			if pair[0][i] != pair[1][i] {
				t.Fatalf("sampled id %d = %d, want %d", i, pair[1][i], pair[0][i])
			}
		}
	}
}

func TestStatsAccumulate(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(1, -10, 1, 1, 100))
	registerChunk(t, s, chunkDesc(2, -10, 1, 1, 100))
	setStraightCamera(t, s)
	if _, err := s.PlanFrame(0, 25); err != nil {
		t.Fatalf("first PlanFrame failed: %v", err)
	}
	stats := s.Stats()
	if stats.Frames != 1 || stats.Chunks != 2 || stats.SampledPoints != 25 || stats.BudgetSkipped != 1 {
		t.Fatalf("stats after first frame = %+v, want 1 frame, 2 chunks, 25 points, 1 skipped", stats)
	}
	if _, err := s.PlanFrame(1, 30); err != nil {
		t.Fatalf("second PlanFrame failed: %v", err)
	}
	stats = s.Stats()
	if stats.Frames != 2 || stats.SampledPoints != 55 || stats.BudgetSkipped != 2 {
		t.Fatalf("stats after second frame = %+v, want 2 frames, 55 points, 2 skipped", stats)
	}
}

func TestResetAndConfigure(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(1, -10, 1, 1, 100))
	setStraightCamera(t, s)
	if _, err := s.PlanFrame(0, 10); err != nil {
		t.Fatalf("PlanFrame failed: %v", err)
	}
	if err := s.Reset(); err != nil {
		t.Fatalf("Reset() = %v, want nil", err)
	}
	if stats := s.Stats(); stats != (impl.SelectorStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
	if len(s.ChunkIDs()) != 0 {
		t.Fatalf("chunks after Reset = %v, want none", s.ChunkIDs())
	}
	if _, ok := s.Allocation(1); ok {
		t.Fatal("Allocation after Reset reported a decision")
	}
	if _, err := s.SampledPointIDs(1); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("SampledPointIDs after Reset = %v, want ErrNoPlan", err)
	}
	updated := impl.PointChunkConfig{MaxPointsPerFrame: 500, MinPointsPerChunk: 2}
	if err := s.Configure(updated); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
	if got := s.Config(); got != updated {
		t.Fatalf("Config after Configure = %+v, want %+v", got, updated)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(1, -5, 2, 1, 80))
	registerChunk(t, s, chunkDesc(2, -20, 1, 2, 60))
	setStraightCamera(t, s)
	if _, err := s.PlanFrame(4, 40); err != nil {
		t.Fatalf("PlanFrame failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() = %v, want nil", err)
	}
	restored := impl.NewPointChunkLodSelector(impl.PointChunkConfig{MaxPointsPerFrame: 1, MinPointsPerChunk: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() = %v, want nil", err)
	}
	if got := restored.Config(); got != s.Config() {
		t.Fatalf("restored config = %+v, want %+v", got, s.Config())
	}
	if got, want := restored.ChunkIDs(), s.ChunkIDs(); len(got) != len(want) {
		t.Fatalf("restored chunks = %v, want %v", got, want)
	}
	replay, err := restored.PlanFrame(4, 40)
	if err != nil {
		t.Fatalf("PlanFrame after Restore failed: %v", err)
	}
	original, err := s.PlanFrame(4, 40)
	if err != nil {
		t.Fatalf("second PlanFrame on original failed: %v", err)
	}
	if len(replay.Allocations) != len(original.Allocations) {
		t.Fatalf("restored allocations = %d, want %d", len(replay.Allocations), len(original.Allocations))
	}
	for i := range replay.Allocations {
		if replay.Allocations[i] != original.Allocations[i] {
			t.Fatalf("restored allocation %d = %+v, want %+v", i, replay.Allocations[i], original.Allocations[i])
		}
	}
	before := restored.Stats()
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(garbage) = %v, want ErrBadSnapshot", err)
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
}

func TestConcurrentPlanFramesAreDeterministic(t *testing.T) {
	s := newChunkSelector()
	registerChunk(t, s, chunkDesc(1, -10, 1, 1, 100))
	setStraightCamera(t, s)
	const workers = 16
	var wg sync.WaitGroup
	plans := make(chan impl.FramePlan, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			plan, err := s.PlanFrame(5, 10)
			plans <- plan
			errs <- err
		}()
	}
	wg.Wait()
	close(plans)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent PlanFrame error = %v, want nil", err)
		}
	}
	var first impl.FramePlan
	seen := 0
	for plan := range plans {
		if seen == 0 {
			first = plan
		}
		seen++
		if plan.AllocatedTotal != 10 || len(plan.Allocations) != 1 {
			t.Fatalf("concurrent plan = %+v, want one allocation of 10 points", plan)
		}
		if plan.Allocations[0] != first.Allocations[0] {
			t.Fatalf("concurrent allocations diverged: %+v vs %+v", plan.Allocations[0], first.Allocations[0])
		}
	}
	if stats := s.Stats(); stats.Frames != workers {
		t.Fatalf("frames after concurrent planning = %d, want %d", stats.Frames, workers)
	}
}

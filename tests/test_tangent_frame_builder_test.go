package task

import (
	"math"
	"testing"

	impl "gsb/batch63-go-game-render-01"
)

func newTangentBuilder(maxVertices, maxTriangles int) *impl.TangentFrameBuilder {
	return impl.NewTangentFrameBuilder(impl.TangentConfig{
		MaxVerticesPerRebuild:  maxVertices,
		MaxTrianglesPerRebuild: maxTriangles,
	})
}

func addVertex(t *testing.T, b *impl.TangentFrameBuilder, id int, px, py, pz, nx, ny, nz float64) {
	t.Helper()
	err := b.RegisterVertex(impl.VertexInput{
		ID:       id,
		Position: impl.Vec3{X: px, Y: py, Z: pz},
		Normal:   impl.Vec3{X: nx, Y: ny, Z: nz},
	})
	if err != nil {
		t.Fatalf("RegisterVertex(%d) failed: %v", id, err)
	}
}

func addTriangle(t *testing.T, b *impl.TangentFrameBuilder, id, a, bb, c, island, group int, ua, ub, uc impl.Vec2) {
	t.Helper()
	err := b.RegisterTriangle(impl.TriangleInput{
		ID:          id,
		A:           a,
		B:           bb,
		C:           c,
		UA:          ua,
		UB:          ub,
		UC:          uc,
		Island:      island,
		SmoothGroup: group,
	})
	if err != nil {
		t.Fatalf("RegisterTriangle(%d) failed: %v", id, err)
	}
}

// addQuad registers four coplanar vertices and two triangles that share the
// diagonal from vertex 0 to vertex 2.
func addQuad(t *testing.T, b *impl.TangentFrameBuilder) {
	t.Helper()
	addVertex(t, b, 0, 0, 0, 0, 0, 0, 1)
	addVertex(t, b, 1, 1, 0, 0, 0, 0, 1)
	addVertex(t, b, 2, 1, 1, 0, 0, 0, 1)
	addVertex(t, b, 3, 0, 1, 0, 0, 0, 1)
	addTriangle(t, b, 1, 0, 1, 2, 0, 0,
		impl.Vec2{U: 0, V: 0}, impl.Vec2{U: 1, V: 0}, impl.Vec2{U: 1, V: 1})
	addTriangle(t, b, 2, 0, 2, 3, 0, 0,
		impl.Vec2{U: 0, V: 0}, impl.Vec2{U: 1, V: 1}, impl.Vec2{U: 0, V: 1})
}

func vecLength(v impl.Vec3) float64 {
	return math.Sqrt(v.X*v.X + v.Y*v.Y + v.Z*v.Z)
}

func dotVec(a, b impl.Vec3) float64 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

func TestRegisterVertexRejectsDuplicatesAndBadData(t *testing.T) {
	b := newTangentBuilder(0, 0)
	if err := b.RegisterVertex(impl.VertexInput{ID: 0, Position: impl.Vec3{X: math.NaN()}, Normal: impl.Vec3{Z: 1}}); err != impl.ErrInvalidInput {
		t.Fatalf("NaN position error = %v, want ErrInvalidInput", err)
	}
	if err := b.RegisterVertex(impl.VertexInput{ID: 1, Position: impl.Vec3{}, Normal: impl.Vec3{}}); err != impl.ErrInvalidInput {
		t.Fatalf("zero normal error = %v, want ErrInvalidInput", err)
	}
	if err := b.RegisterVertex(impl.VertexInput{ID: -1, Position: impl.Vec3{}, Normal: impl.Vec3{Z: 1}}); err != impl.ErrInvalidInput {
		t.Fatalf("negative id error = %v, want ErrInvalidInput", err)
	}
	addVertex(t, b, 7, 0, 0, 0, 0, 0, 1)
	if err := b.RegisterVertex(impl.VertexInput{ID: 7, Position: impl.Vec3{}, Normal: impl.Vec3{Z: 1}}); err != impl.ErrDuplicateVertex {
		t.Fatalf("duplicate vertex error = %v, want ErrDuplicateVertex", err)
	}
}

func TestRegisterTriangleRejectsDuplicatesAndUnknownVertices(t *testing.T) {
	b := newTangentBuilder(0, 0)
	addVertex(t, b, 0, 0, 0, 0, 0, 0, 1)
	addVertex(t, b, 1, 1, 0, 0, 0, 0, 1)
	addVertex(t, b, 2, 0, 1, 0, 0, 0, 1)
	if err := b.RegisterTriangle(impl.TriangleInput{ID: 1, A: 0, B: 1, C: 9}); err != impl.ErrUnknownVertex {
		t.Fatalf("unknown vertex error = %v, want ErrUnknownVertex", err)
	}
	if err := b.RegisterTriangle(impl.TriangleInput{ID: 2, A: 0, B: 1, C: 2, UA: impl.Vec2{U: math.Inf(1)}}); err != impl.ErrInvalidInput {
		t.Fatalf("infinite UV error = %v, want ErrInvalidInput", err)
	}
	addTriangle(t, b, 3, 0, 1, 2, 0, 0,
		impl.Vec2{}, impl.Vec2{U: 1}, impl.Vec2{V: 1})
	if err := b.RegisterTriangle(impl.TriangleInput{ID: 3, A: 0, B: 1, C: 2}); err != impl.ErrDuplicateTriangle {
		t.Fatalf("duplicate triangle error = %v, want ErrDuplicateTriangle", err)
	}
}

func TestRebuildBuildsOrthonormalFrames(t *testing.T) {
	b := newTangentBuilder(0, 0)
	addQuad(t, b)
	report, err := b.Rebuild()
	if err != nil {
		t.Fatalf("Rebuild failed: %v", err)
	}
	if !report.Complete || report.ProcessedTriangles != 2 {
		t.Fatalf("report = %+v, want a complete pass over two triangles", report)
	}
	frames := b.Frames()
	if len(frames) != 4 {
		t.Fatalf("frames = %d, want 4", len(frames))
	}
	normal := impl.Vec3{Z: 1}
	for _, frame := range frames {
		if math.Abs(vecLength(frame.Tangent)-1) > 1e-9 {
			t.Fatalf("tangent length at vertex %d = %v", frame.Vertex, vecLength(frame.Tangent))
		}
		if math.Abs(vecLength(frame.Bitangent)-1) > 1e-9 {
			t.Fatalf("bitangent length at vertex %d = %v", frame.Vertex, vecLength(frame.Bitangent))
		}
		if math.Abs(dotVec(frame.Tangent, normal)) > 1e-9 {
			t.Fatalf("tangent not orthogonal to normal at vertex %d", frame.Vertex)
		}
		if math.Abs(dotVec(frame.Bitangent, normal)) > 1e-9 {
			t.Fatalf("bitangent not orthogonal to normal at vertex %d", frame.Vertex)
		}
		if math.Abs(dotVec(frame.Tangent, frame.Bitangent)) > 1e-9 {
			t.Fatalf("tangent and bitangent not orthogonal at vertex %d", frame.Vertex)
		}
		if frame.Handedness != 1 || !frame.Updated {
			t.Fatalf("frame at vertex %d = %+v, want handedness 1 and updated", frame.Vertex, frame)
		}
	}
}

func TestHandednessFollowsUVOrientation(t *testing.T) {
	build := func(mirrored bool) impl.TangentFrame {
		t.Helper()
		b := newTangentBuilder(0, 0)
		addVertex(t, b, 0, 0, 0, 0, 0, 0, 1)
		addVertex(t, b, 1, 1, 0, 0, 0, 0, 1)
		addVertex(t, b, 2, 0, 1, 0, 0, 0, 1)
		if mirrored {
			addTriangle(t, b, 1, 0, 1, 2, 0, 0,
				impl.Vec2{}, impl.Vec2{V: 1}, impl.Vec2{U: 1})
		} else {
			addTriangle(t, b, 1, 0, 1, 2, 0, 0,
				impl.Vec2{}, impl.Vec2{U: 1}, impl.Vec2{V: 1})
		}
		if _, err := b.Rebuild(); err != nil {
			t.Fatalf("Rebuild failed: %v", err)
		}
		frame, ok := b.Frame(0, impl.GroupKey{})
		if !ok {
			t.Fatal("missing frame for vertex 0")
		}
		return frame
	}
	straight := build(false)
	mirrored := build(true)
	if straight.Handedness != 1 {
		t.Fatalf("straight handedness = %v, want 1", straight.Handedness)
	}
	if mirrored.Handedness != -1 {
		t.Fatalf("mirrored handedness = %v, want -1", mirrored.Handedness)
	}
}

func TestFramesStableAcrossRepeatedRebuild(t *testing.T) {
	b := newTangentBuilder(0, 0)
	addQuad(t, b)
	if _, err := b.Rebuild(); err != nil {
		t.Fatalf("first Rebuild failed: %v", err)
	}
	before := b.Frames()
	report, err := b.Rebuild()
	if err != nil {
		t.Fatalf("second Rebuild failed: %v", err)
	}
	if !report.Complete || report.ProcessedTriangles != 0 || report.PendingTriangles != 0 {
		t.Fatalf("second report = %+v, want a completed no-op pass", report)
	}
	after := b.Frames()
	if len(before) != len(after) {
		t.Fatalf("frame count changed from %d to %d", len(before), len(after))
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("frame %d changed from %+v to %+v", i, before[i], after[i])
		}
	}
}

func TestFramesIndependentOfRegistrationOrder(t *testing.T) {
	first := newTangentBuilder(0, 0)
	addQuad(t, first)

	second := newTangentBuilder(0, 0)
	addVertex(t, second, 0, 0, 0, 0, 0, 0, 1)
	addVertex(t, second, 1, 1, 0, 0, 0, 0, 1)
	addVertex(t, second, 2, 1, 1, 0, 0, 0, 1)
	addVertex(t, second, 3, 0, 1, 0, 0, 0, 1)
	addTriangle(t, second, 2, 0, 2, 3, 0, 0,
		impl.Vec2{U: 0, V: 0}, impl.Vec2{U: 1, V: 1}, impl.Vec2{U: 0, V: 1})
	addTriangle(t, second, 1, 0, 1, 2, 0, 0,
		impl.Vec2{U: 0, V: 0}, impl.Vec2{U: 1, V: 0}, impl.Vec2{U: 1, V: 1})

	if _, err := first.Rebuild(); err != nil {
		t.Fatalf("first Rebuild failed: %v", err)
	}
	if _, err := second.Rebuild(); err != nil {
		t.Fatalf("second Rebuild failed: %v", err)
	}
	a := first.Frames()
	b := second.Frames()
	if len(a) != 4 || len(b) != 4 {
		t.Fatalf("frame counts = %d/%d, want 4/4", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("frame %d differs: %+v vs %+v", i, a[i], b[i])
		}
	}
}

func TestGroupIsolationProducesDistinctFrames(t *testing.T) {
	b := newTangentBuilder(0, 0)
	addQuad(t, b)
	addTriangle(t, b, 3, 0, 1, 2, 0, 1,
		impl.Vec2{U: 1}, impl.Vec2{U: 0}, impl.Vec2{V: 1})
	addTriangle(t, b, 4, 0, 2, 3, 0, 1,
		impl.Vec2{U: 1}, impl.Vec2{V: 1}, impl.Vec2{U: 0, V: 1})
	if _, err := b.Rebuild(); err != nil {
		t.Fatalf("Rebuild failed: %v", err)
	}
	base, ok := b.Frame(0, impl.GroupKey{SmoothGroup: 0})
	if !ok || base.Handedness != 1 {
		t.Fatalf("base frame = %+v/%v, want handedness 1", base, ok)
	}
	other, ok := b.Frame(0, impl.GroupKey{SmoothGroup: 1})
	if !ok {
		t.Fatal("missing frame for the second smooth group")
	}
	if other.Handedness != -1 {
		t.Fatalf("second group handedness = %v, want -1", other.Handedness)
	}
	stats := b.Stats()
	if stats.Groups != 2 {
		t.Fatalf("groups = %d, want 2", stats.Groups)
	}
}

func TestBudgetCapsTrianglesPerRebuild(t *testing.T) {
	b := newTangentBuilder(0, 1)
	addQuad(t, b)
	first, err := b.Rebuild()
	if err != nil {
		t.Fatalf("first Rebuild failed: %v", err)
	}
	if first.ProcessedTriangles != 1 || first.PendingTriangles != 1 || first.Complete {
		t.Fatalf("first report = %+v, want one processed and one pending", first)
	}
	if pending := b.PendingTriangles(); pending != 1 {
		t.Fatalf("pending triangles = %d, want 1", pending)
	}
	second, err := b.Rebuild()
	if err != nil {
		t.Fatalf("second Rebuild failed: %v", err)
	}
	if second.ProcessedTriangles != 1 || second.PendingTriangles != 0 || !second.Complete {
		t.Fatalf("second report = %+v, want a completed pass", second)
	}
	if frames := b.Frames(); len(frames) != 4 {
		t.Fatalf("frames = %d, want 4", len(frames))
	}
}

func TestBudgetLeavesUncommittedFramesStale(t *testing.T) {
	b := newTangentBuilder(3, 0)
	addVertex(t, b, 0, 0, 0, 0, 0, 0, 1)
	addVertex(t, b, 1, 1, 0, 0, 0, 0, 1)
	addVertex(t, b, 2, 0, 1, 0, 0, 0, 1)
	addVertex(t, b, 3, 5, 0, 0, 0, 0, 1)
	addVertex(t, b, 4, 6, 0, 0, 0, 0, 1)
	addVertex(t, b, 5, 5, 1, 0, 0, 0, 1)
	addTriangle(t, b, 1, 0, 1, 2, 0, 0,
		impl.Vec2{}, impl.Vec2{U: 1}, impl.Vec2{V: 1})
	addTriangle(t, b, 2, 3, 4, 5, 1, 0,
		impl.Vec2{}, impl.Vec2{U: 1}, impl.Vec2{V: 1})
	first, err := b.Rebuild()
	if err != nil {
		t.Fatalf("first Rebuild failed: %v", err)
	}
	if first.CommittedFrames != 3 || first.StaleFrames != 3 || first.Complete {
		t.Fatalf("first report = %+v, want three committed and three stale", first)
	}
	if _, ok := b.Frame(3, impl.GroupKey{Island: 1}); ok {
		t.Fatal("second island produced a frame before its budget was available")
	}
	second, err := b.Rebuild()
	if err != nil {
		t.Fatalf("second Rebuild failed: %v", err)
	}
	if second.CommittedFrames != 3 || second.StaleFrames != 0 || !second.Complete {
		t.Fatalf("second report = %+v, want the remaining frames committed", second)
	}
	if frame, ok := b.Frame(3, impl.GroupKey{Island: 1}); !ok || frame.Handedness != 1 {
		t.Fatalf("second island frame = %+v/%v, want a committed frame", frame, ok)
	}
}

func TestSnapshotRestoreMidRebuildContinues(t *testing.T) {
	partial := newTangentBuilder(0, 1)
	addQuad(t, partial)
	if _, err := partial.Rebuild(); err != nil {
		t.Fatalf("first Rebuild failed: %v", err)
	}
	data, err := partial.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTangentBuilder(0, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for i := 0; i < 4; i++ {
		report, err := restored.Rebuild()
		if err != nil {
			t.Fatalf("restored Rebuild %d failed: %v", i, err)
		}
		if report.Complete {
			break
		}
	}
	full := newTangentBuilder(0, 0)
	addQuad(t, full)
	if _, err := full.Rebuild(); err != nil {
		t.Fatalf("full Rebuild failed: %v", err)
	}
	want := full.Frames()
	got := restored.Frames()
	if len(got) != len(want) {
		t.Fatalf("restored frames = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("restored frame %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestSnapshotRestorePreservesFramesAndStats(t *testing.T) {
	b := newTangentBuilder(0, 0)
	addQuad(t, b)
	if _, err := b.Rebuild(); err != nil {
		t.Fatalf("Rebuild failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTangentBuilder(0, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.Stats(), b.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
	got := restored.Frames()
	want := b.Frames()
	if len(got) != len(want) {
		t.Fatalf("restored frames = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("restored frame %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	b := newTangentBuilder(0, 0)
	addQuad(t, b)
	if _, err := b.Rebuild(); err != nil {
		t.Fatalf("Rebuild failed: %v", err)
	}
	before := b.Frames()
	if err := b.Restore([]byte("not-a-tangent-snapshot")); err != impl.ErrBadSnapshot {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); err != impl.ErrBadSnapshot {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after := b.Frames()
	if len(after) != len(before) {
		t.Fatalf("frames after rejected restore = %d, want %d", len(after), len(before))
	}
	for i := range before {
		if after[i] != before[i] {
			t.Fatalf("frame %d changed after rejected restore", i)
		}
	}
}

func TestStatsReportsCounts(t *testing.T) {
	b := newTangentBuilder(0, 0)
	addQuad(t, b)
	if _, err := b.Rebuild(); err != nil {
		t.Fatalf("Rebuild failed: %v", err)
	}
	stats := b.Stats()
	if stats.Vertices != 4 || stats.Triangles != 2 || stats.Groups != 1 {
		t.Fatalf("stats = %+v, want four vertices, two triangles and one group", stats)
	}
	if stats.ProcessedTriangles != 2 || stats.PendingTriangles != 0 || stats.CommittedFrames != 4 {
		t.Fatalf("progress = %+v, want two processed and four committed frames", stats)
	}
}

func TestResetClearsState(t *testing.T) {
	b := newTangentBuilder(0, 0)
	addQuad(t, b)
	if _, err := b.Rebuild(); err != nil {
		t.Fatalf("Rebuild failed: %v", err)
	}
	b.Reset()
	if stats := b.Stats(); stats.Vertices != 0 || stats.Triangles != 0 || stats.CommittedFrames != 0 {
		t.Fatalf("stats after reset = %+v, want an empty builder", stats)
	}
	if _, ok := b.Frame(0, impl.GroupKey{}); ok {
		t.Fatal("frame survived reset")
	}
	addVertex(t, b, 0, 0, 0, 0, 0, 0, 1)
	addVertex(t, b, 1, 1, 0, 0, 0, 0, 1)
	addVertex(t, b, 2, 0, 1, 0, 0, 0, 1)
	addTriangle(t, b, 1, 0, 1, 2, 0, 0,
		impl.Vec2{}, impl.Vec2{U: 1}, impl.Vec2{V: 1})
	if _, err := b.Rebuild(); err != nil {
		t.Fatalf("Rebuild after reset failed: %v", err)
	}
}

func TestFrameLookupMissesUnknownGroups(t *testing.T) {
	b := newTangentBuilder(0, 0)
	addQuad(t, b)
	if _, err := b.Rebuild(); err != nil {
		t.Fatalf("Rebuild failed: %v", err)
	}
	if _, ok := b.Frame(0, impl.GroupKey{}); !ok {
		t.Fatal("known frame is missing")
	}
	if _, ok := b.Frame(99, impl.GroupKey{}); ok {
		t.Fatal("unknown vertex returned a frame")
	}
	if _, ok := b.Frame(0, impl.GroupKey{Island: 4, SmoothGroup: 5}); ok {
		t.Fatal("unknown group returned a frame")
	}
	if err := b.RegisterTriangle(impl.TriangleInput{ID: 9, A: 0, B: 1, C: 2}); err != impl.ErrRebuildClosed {
		t.Fatalf("registration after rebuild error = %v, want ErrRebuildClosed", err)
	}
}

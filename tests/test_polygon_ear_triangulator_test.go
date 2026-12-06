package task

import (
	"math"
	"testing"

	impl "gsb/batch63-go-game-render-02"
)

func newTriangulator(maxTriangles, maxBridges int) *impl.PolygonEarTriangulator {
	return impl.NewPolygonEarTriangulator(impl.TriangulatorConfig{
		MaxTrianglesPerRun: maxTriangles,
		MaxBridgesPerRun:   maxBridges,
	})
}

func squareContour(originX, originY, size float64) []impl.Point {
	return []impl.Point{
		{X: originX, Y: originY},
		{X: originX + size, Y: originY},
		{X: originX + size, Y: originY + size},
		{X: originX, Y: originY + size},
	}
}

func mustOuter(t *testing.T, p *impl.PolygonEarTriangulator, points []impl.Point) {
	t.Helper()
	if err := p.RegisterOuter(points); err != nil {
		t.Fatalf("RegisterOuter failed: %v", err)
	}
}

func mustHole(t *testing.T, p *impl.PolygonEarTriangulator, points []impl.Point) {
	t.Helper()
	if err := p.RegisterHole(points); err != nil {
		t.Fatalf("RegisterHole failed: %v", err)
	}
}

func mustTriangulate(t *testing.T, p *impl.PolygonEarTriangulator) impl.TriangulateReport {
	t.Helper()
	report, err := p.Triangulate()
	if err != nil {
		t.Fatalf("Triangulate failed: %v", err)
	}
	return report
}

func triangleArea(tri impl.Triangle) float64 {
	cross := (tri.B.X-tri.A.X)*(tri.C.Y-tri.A.Y) - (tri.C.X-tri.A.X)*(tri.B.Y-tri.A.Y)
	return math.Abs(cross) / 2
}

func totalTriangleArea(tris []impl.Triangle) float64 {
	total := 0.0
	for _, tri := range tris {
		total += triangleArea(tri)
	}
	return total
}

func TestRegisterOuterValidatesContour(t *testing.T) {
	p := newTriangulator(0, 0)
	if err := p.RegisterOuter([]impl.Point{{X: 0, Y: 0}, {X: 1, Y: 0}}); err != impl.ErrInvalidContour {
		t.Fatalf("two-point contour error = %v, want ErrInvalidContour", err)
	}
	if err := p.RegisterOuter([]impl.Point{{X: 0, Y: 0}, {X: math.NaN(), Y: 0}, {X: 0, Y: 1}}); err != impl.ErrInvalidContour {
		t.Fatalf("NaN contour error = %v, want ErrInvalidContour", err)
	}
	if err := p.RegisterOuter([]impl.Point{{X: 0, Y: 0}, {X: 1, Y: 1}, {X: 2, Y: 2}}); err != impl.ErrInvalidContour {
		t.Fatalf("zero-area contour error = %v, want ErrInvalidContour", err)
	}
	mustOuter(t, p, squareContour(0, 0, 4))
	if err := p.RegisterOuter(squareContour(0, 0, 2)); err != impl.ErrOuterExists {
		t.Fatalf("second outer error = %v, want ErrOuterExists", err)
	}
}

func TestRegisterHoleRequiresOuterAndValidPoints(t *testing.T) {
	p := newTriangulator(0, 0)
	if err := p.RegisterHole(squareContour(1, 1, 1)); err != impl.ErrNoOuter {
		t.Fatalf("hole before outer error = %v, want ErrNoOuter", err)
	}
	mustOuter(t, p, squareContour(0, 0, 4))
	if err := p.RegisterHole([]impl.Point{{X: 1, Y: 1}, {X: 2, Y: 2}}); err != impl.ErrInvalidContour {
		t.Fatalf("two-point hole error = %v, want ErrInvalidContour", err)
	}
	if err := p.RegisterHole([]impl.Point{{X: 0, Y: 0}, {X: math.Inf(1), Y: 0}, {X: 0, Y: 1}}); err != impl.ErrInvalidContour {
		t.Fatalf("infinite hole error = %v, want ErrInvalidContour", err)
	}
	mustHole(t, p, squareContour(1, 1, 1))
	if stats := p.Stats(); stats.Holes != 1 || stats.HolePoints != 4 {
		t.Fatalf("stats = %+v, want one four-point hole", stats)
	}
}

func TestTriangulateRejectsMissingOuter(t *testing.T) {
	p := newTriangulator(0, 0)
	if _, err := p.Triangulate(); err != impl.ErrNoOuter {
		t.Fatalf("missing outer error = %v, want ErrNoOuter", err)
	}
}

func TestConvexContoursProduceEars(t *testing.T) {
	tri := newTriangulator(0, 0)
	mustOuter(t, tri, []impl.Point{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}})
	report := mustTriangulate(t, tri)
	if !report.Complete || report.TrianglesEmitted != 1 {
		t.Fatalf("triangle report = %+v, want one emitted triangle", report)
	}
	if got := tri.Triangles(); len(got) != 1 || math.Abs(totalTriangleArea(got)-0.5) > 1e-9 {
		t.Fatalf("triangle output = %+v, want area 0.5", got)
	}

	square := newTriangulator(0, 0)
	mustOuter(t, square, squareContour(0, 0, 4))
	squareReport := mustTriangulate(t, square)
	if !squareReport.Complete || squareReport.TrianglesEmitted != 2 {
		t.Fatalf("square report = %+v, want two emitted triangles", squareReport)
	}
	if got := square.Triangles(); len(got) != 2 || math.Abs(totalTriangleArea(got)-16) > 1e-9 {
		t.Fatalf("square output = %+v, want area 16", got)
	}
}

func TestSquareWithSquareHoleEmitsEightTriangles(t *testing.T) {
	p := newTriangulator(0, 0)
	mustOuter(t, p, squareContour(0, 0, 4))
	mustHole(t, p, squareContour(1, 1, 2))
	report := mustTriangulate(t, p)
	if !report.Complete {
		t.Fatalf("report = %+v, want a completed triangulation", report)
	}
	tris := p.Triangles()
	if len(tris) != 8 {
		t.Fatalf("triangles = %d, want 8", len(tris))
	}
	if area := totalTriangleArea(tris); math.Abs(area-12) > 1e-9 {
		t.Fatalf("triangle area = %v, want outer area 16 minus hole area 4", area)
	}
	if bridges := p.Bridges(); len(bridges) != 1 {
		t.Fatalf("bridges = %d, want 1", len(bridges))
	}
}

func TestBudgetLimitsTrianglesPerRun(t *testing.T) {
	p := newTriangulator(1, 0)
	mustOuter(t, p, squareContour(0, 0, 4))
	first := mustTriangulate(t, p)
	if first.TrianglesEmitted != 1 || first.PendingTriangles != 1 || first.Complete {
		t.Fatalf("first report = %+v, want one emitted and one pending", first)
	}
	second := mustTriangulate(t, p)
	if second.TrianglesEmitted != 1 || second.PendingTriangles != 0 || !second.Complete {
		t.Fatalf("second report = %+v, want a completed pass", second)
	}
	if tris := p.Triangles(); len(tris) != 2 {
		t.Fatalf("triangles = %d, want 2", len(tris))
	}
}

func TestBudgetLimitsBridgesPerRun(t *testing.T) {
	p := newTriangulator(0, 1)
	mustOuter(t, p, squareContour(0, 0, 4))
	mustHole(t, p, squareContour(0.5, 0.5, 1))
	mustHole(t, p, squareContour(2.5, 2.5, 1))
	first := mustTriangulate(t, p)
	if first.BridgesMade != 1 || first.PendingBridges != 1 || first.TrianglesEmitted != 0 || first.Complete {
		t.Fatalf("first report = %+v, want one bridge and one pending", first)
	}
	second := mustTriangulate(t, p)
	if second.BridgesMade != 1 || second.PendingBridges != 0 || !second.Complete {
		t.Fatalf("second report = %+v, want the remaining bridge and completed ears", second)
	}
	if bridges := p.Bridges(); len(bridges) != 2 {
		t.Fatalf("bridges = %d, want 2", len(bridges))
	}
	if tris := p.Triangles(); len(tris) != 14 {
		t.Fatalf("triangles = %d, want 14", len(tris))
	}
	if area := totalTriangleArea(p.Triangles()); math.Abs(area-14) > 1e-9 {
		t.Fatalf("triangle area = %v, want 16 minus two unit holes", area)
	}
}

func TestTriangulationIsDeterministic(t *testing.T) {
	build := func() *impl.PolygonEarTriangulator {
		p := newTriangulator(0, 0)
		mustOuter(t, p, squareContour(0, 0, 4))
		mustHole(t, p, squareContour(1, 1, 2))
		mustTriangulate(t, p)
		return p
	}
	first := build()
	second := build()
	a := first.Triangles()
	b := second.Triangles()
	if len(a) != len(b) || len(a) != 8 {
		t.Fatalf("triangle counts = %d/%d, want 8/8", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("triangle %d differs: %+v vs %+v", i, a[i], b[i])
		}
	}
	ba := first.Bridges()
	bb := second.Bridges()
	if len(ba) != len(bb) {
		t.Fatalf("bridge counts = %d/%d", len(ba), len(bb))
	}
	for i := range ba {
		if ba[i] != bb[i] {
			t.Fatalf("bridge %d differs: %+v vs %+v", i, ba[i], bb[i])
		}
	}
}

func TestEmittedTrianglesAreNonDegenerate(t *testing.T) {
	p := newTriangulator(0, 0)
	mustOuter(t, p, squareContour(0, 0, 4))
	mustHole(t, p, squareContour(1, 1, 2))
	mustTriangulate(t, p)
	for i, tri := range p.Triangles() {
		if area := triangleArea(tri); area <= 1e-9 {
			t.Fatalf("triangle %d has area %v, want a positive area", i, area)
		}
	}
	if ring := p.Ring(); len(ring) != 3 {
		t.Fatalf("final ring = %d points, want 3", len(ring))
	}
}

func TestSnapshotRestoreResumesTriangulation(t *testing.T) {
	partial := newTriangulator(3, 0)
	mustOuter(t, partial, squareContour(0, 0, 4))
	mustHole(t, partial, squareContour(1, 1, 2))
	first := mustTriangulate(t, partial)
	if first.TrianglesEmitted != 3 || first.Complete {
		t.Fatalf("first report = %+v, want three emitted triangles", first)
	}
	data, err := partial.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTriangulator(3, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for i := 0; i < 6; i++ {
		report, err := restored.Triangulate()
		if err != nil {
			t.Fatalf("restored Triangulate %d failed: %v", i, err)
		}
		if report.Complete {
			break
		}
	}
	full := newTriangulator(0, 0)
	mustOuter(t, full, squareContour(0, 0, 4))
	mustHole(t, full, squareContour(1, 1, 2))
	mustTriangulate(t, full)
	want := full.Triangles()
	got := restored.Triangles()
	if len(got) != len(want) {
		t.Fatalf("restored triangles = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("restored triangle %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestSnapshotRestorePreservesBridges(t *testing.T) {
	partial := newTriangulator(2, 0)
	mustOuter(t, partial, squareContour(0, 0, 4))
	mustHole(t, partial, squareContour(1, 1, 2))
	if report := mustTriangulate(t, partial); report.TrianglesEmitted != 2 {
		t.Fatalf("first report = %+v, want two emitted triangles", report)
	}
	before := partial.Bridges()
	if len(before) != 1 {
		t.Fatalf("bridges before snapshot = %d, want 1", len(before))
	}
	data, err := partial.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTriangulator(2, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := restored.Bridges()
	if len(after) != 1 || after[0] != before[0] {
		t.Fatalf("bridges after restore = %+v, want %+v", after, before)
	}
	for i := 0; i < 8; i++ {
		report, err := restored.Triangulate()
		if err != nil {
			t.Fatalf("restored Triangulate %d failed: %v", i, err)
		}
		if report.Complete {
			break
		}
	}
	if got := restored.Stats(); got.Triangles != 8 || !got.Complete {
		t.Fatalf("restored stats = %+v, want eight triangles and completion", got)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	p := newTriangulator(2, 0)
	mustOuter(t, p, squareContour(0, 0, 4))
	mustHole(t, p, squareContour(1, 1, 2))
	mustTriangulate(t, p)
	before := p.Triangles()
	if err := p.Restore([]byte("broken-contour-snapshot")); err != impl.ErrBadSnapshot {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); err != impl.ErrBadSnapshot {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after := p.Triangles()
	if len(after) != len(before) {
		t.Fatalf("triangles after rejected restore = %d, want %d", len(after), len(before))
	}
	if report := mustTriangulate(t, p); !report.Complete {
		t.Fatalf("continue after rejected restore = %+v, want completion", report)
	}
}

func TestStatsReportsContoursAndTriangles(t *testing.T) {
	p := newTriangulator(0, 0)
	mustOuter(t, p, squareContour(0, 0, 4))
	mustHole(t, p, squareContour(1, 1, 2))
	mustTriangulate(t, p)
	stats := p.Stats()
	if stats.OuterPoints != 4 || stats.HolePoints != 4 || stats.Holes != 1 {
		t.Fatalf("contour stats = %+v, want four outer points and one four-point hole", stats)
	}
	if stats.Bridges != 1 || stats.Triangles != 8 || !stats.Complete {
		t.Fatalf("geometry stats = %+v, want one bridge and eight triangles", stats)
	}
}

func TestResetClearsState(t *testing.T) {
	p := newTriangulator(0, 0)
	mustOuter(t, p, squareContour(0, 0, 4))
	mustTriangulate(t, p)
	p.Reset()
	if stats := p.Stats(); stats.OuterPoints != 0 || stats.Triangles != 0 || stats.Complete {
		t.Fatalf("stats after reset = %+v, want an empty triangulator", stats)
	}
	if tris := p.Triangles(); len(tris) != 0 {
		t.Fatalf("triangles after reset = %d, want 0", len(tris))
	}
	mustOuter(t, p, squareContour(0, 0, 2))
	if report := mustTriangulate(t, p); !report.Complete || report.TrianglesEmitted != 2 {
		t.Fatalf("report after reset = %+v, want a completed square", report)
	}
}

func TestTriangulateAfterCompletionIsNoOp(t *testing.T) {
	p := newTriangulator(0, 0)
	mustOuter(t, p, squareContour(0, 0, 4))
	mustTriangulate(t, p)
	before := p.Triangles()
	report := mustTriangulate(t, p)
	if !report.Complete || report.TrianglesEmitted != 0 || report.PendingTriangles != 0 {
		t.Fatalf("repeat report = %+v, want a completed no-op pass", report)
	}
	after := p.Triangles()
	if len(after) != len(before) {
		t.Fatalf("triangles after repeat = %d, want %d", len(after), len(before))
	}
}

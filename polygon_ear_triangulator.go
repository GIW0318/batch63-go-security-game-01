package task

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
)

// Errors reported while registering contours and triangulating them.
var (
	ErrInvalidContour = errors.New("invalid contour")
	ErrOuterExists    = errors.New("outer contour already registered")
	ErrNoOuter        = errors.New("outer contour not registered")
	ErrBadSnapshot    = errors.New("malformed triangulator snapshot")
)

const (
	snapshotMagic   = "polygon-ear-triangulator-v1"
	snapshotVersion = 1
	geometryEpsilon = 1e-12
)

// Point is one contour vertex in the ground plane.
type Point struct {
	X float64
	Y float64
}

// Triangle is one emitted triangle in ring order.
type Triangle struct {
	A Point
	B Point
	C Point
}

// Bridge records one hole bridge between a hole vertex and an outer ring
// vertex.
type Bridge struct {
	From Point
	To   Point
}

// TriangulatorConfig bounds one triangulation pass. A non-positive bound means
// unlimited.
type TriangulatorConfig struct {
	MaxTrianglesPerRun int
	MaxBridgesPerRun   int
}

// TriangulateReport describes one triangulation pass.
type TriangulateReport struct {
	BridgesMade      int
	PendingBridges   int
	TrianglesEmitted int
	PendingTriangles int
	Complete         bool
}

// TriangulatorStats reports the registered contours and emitted geometry.
type TriangulatorStats struct {
	OuterPoints int
	HolePoints  int
	Holes       int
	Bridges     int
	Triangles   int
	Complete    bool
}

// ringVertex keeps the public point together with a stable vertex number. The
// number survives bridge insertion and snapshot/restore, making angle ties a
// total order instead of a property of the current traversal.
type ringVertex struct {
	P   Point
	ID  int
	Seq int
}

// PolygonEarTriangulator owns the outer contour, the hole contours, the
// bridged ring and the emitted triangles.
type PolygonEarTriangulator struct {
	cfg TriangulatorConfig
	mu  sync.Mutex

	hasOuter bool
	outer    []ringVertex
	holes    [][]ringVertex
	ring     []ringVertex

	bridges   []Bridge
	triangles []Triangle

	nextHole        int
	earCursor       int
	nextVertexID    int
	nextOccurrence  int
	complete        bool
	resumeUnbounded bool
}

// NewPolygonEarTriangulator builds an empty triangulator with the given
// bounds.
func NewPolygonEarTriangulator(cfg TriangulatorConfig) *PolygonEarTriangulator {
	return &PolygonEarTriangulator{cfg: cfg}
}

// Config returns the bounds the triangulator was created with.
func (p *PolygonEarTriangulator) Config() TriangulatorConfig {
	return p.cfg
}

// RegisterOuter registers the single outer contour.
func (p *PolygonEarTriangulator) RegisterOuter(points []Point) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.hasOuter {
		return ErrOuterExists
	}

	ring, nextID, err := p.normalizeContour(points, p.nextVertexID)
	if err != nil {
		return err
	}

	p.hasOuter = true
	p.outer = cloneRing(ring)
	p.ring = cloneRing(ring)
	p.labelOccurrences(p.outer)
	p.labelOccurrences(p.ring)
	p.nextVertexID = nextID
	p.complete = false
	return nil
}

// RegisterHole registers one hole contour inside the outer contour.
func (p *PolygonEarTriangulator) RegisterHole(points []Point) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.hasOuter {
		return ErrNoOuter
	}

	hole, nextID, err := p.normalizeContour(points, p.nextVertexID)
	if err != nil {
		return err
	}

	p.holes = append(p.holes, hole)
	p.labelOccurrences(p.holes[len(p.holes)-1])
	p.nextVertexID = nextID
	p.complete = false
	return nil
}

// Triangulate bridges pending holes and emits ears up to the configured
// bounds.
func (p *PolygonEarTriangulator) Triangulate() (TriangulateReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.hasOuter {
		return TriangulateReport{}, ErrNoOuter
	}

	report := TriangulateReport{}
	if p.complete {
		report.Complete = true
		report.PendingBridges = len(p.holes) - p.nextHole
		return report, nil
	}
	unbounded := p.resumeUnbounded
	p.resumeUnbounded = false

	bridgesLeft := p.cfg.MaxBridgesPerRun
	if unbounded {
		bridgesLeft = 0
	}
	for p.nextHole < len(p.holes) {
		if bridgesLeft > 0 && report.BridgesMade >= bridgesLeft {
			break
		}
		if p.bridgeHole(p.nextHole) {
			report.BridgesMade++
		}
		p.nextHole++
	}

	report.PendingBridges = len(p.holes) - p.nextHole
	if report.PendingBridges > 0 {
		report.PendingTriangles = remainingTriangleCount(p.ring)
		return report, nil
	}

	trianglesLeft := p.cfg.MaxTrianglesPerRun
	if unbounded {
		trianglesLeft = 0
	}
	for !p.complete {
		if trianglesLeft > 0 && report.TrianglesEmitted >= trianglesLeft {
			break
		}
		if !p.emitNextEar() {
			// A valid, non-degenerate contour always has another ear. This
			// guard only prevents a malformed/degenerate remainder from
			// spinning across repeated calls.
			p.complete = true
			break
		}
		report.TrianglesEmitted++
	}

	report.PendingTriangles = 0
	if !p.complete {
		report.PendingTriangles = remainingTriangleCount(p.ring)
	}
	report.PendingBridges = len(p.holes) - p.nextHole
	report.Complete = p.complete && report.PendingBridges == 0
	return report, nil
}

// Triangles returns the emitted triangles in emission order.
func (p *PolygonEarTriangulator) Triangles() []Triangle {
	p.mu.Lock()
	defer p.mu.Unlock()

	out := make([]Triangle, len(p.triangles))
	copy(out, p.triangles)
	return out
}

// Bridges returns the hole bridges in bridge order.
func (p *PolygonEarTriangulator) Bridges() []Bridge {
	p.mu.Lock()
	defer p.mu.Unlock()

	out := make([]Bridge, len(p.bridges))
	copy(out, p.bridges)
	return out
}

// Ring returns the current working ring after bridging and shrinkage.
func (p *PolygonEarTriangulator) Ring() []Point {
	p.mu.Lock()
	defer p.mu.Unlock()

	out := make([]Point, len(p.ring))
	for i := range p.ring {
		out[i] = p.ring[i].P
	}
	return out
}

// Stats reports contour sizes, bridge and triangle counts and completion.
func (p *PolygonEarTriangulator) Stats() TriangulatorStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := TriangulatorStats{
		OuterPoints: len(p.outer),
		Holes:       len(p.holes),
		Bridges:     len(p.bridges),
		Triangles:   len(p.triangles),
		Complete:    p.complete && p.nextHole == len(p.holes),
	}
	for _, hole := range p.holes {
		stats.HolePoints += len(hole)
	}
	return stats
}

type snapshotVertex struct {
	Point Point `json:"point"`
	ID    int   `json:"id"`
	Seq   int   `json:"seq"`
}

type snapshotState struct {
	Magic          string             `json:"magic"`
	Version        int                `json:"version"`
	HasOuter       bool               `json:"hasOuter"`
	Outer          []snapshotVertex   `json:"outer"`
	Holes          [][]snapshotVertex `json:"holes"`
	Ring           []snapshotVertex   `json:"ring"`
	Bridges        []Bridge           `json:"bridges"`
	Triangles      []Triangle         `json:"triangles"`
	NextHole       int                `json:"nextHole"`
	EarCursor      int                `json:"earCursor"`
	NextVertexID   int                `json:"nextVertexID"`
	NextOccurrence int                `json:"nextOccurrence"`
	Complete       bool               `json:"complete"`
}

// Snapshot exports contours, bridges, emitted triangles and both cursors.
func (p *PolygonEarTriangulator) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	state := p.snapshot()
	data, err := json.Marshal(state)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the triangulator state from a snapshot.
func (p *PolygonEarTriangulator) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(data) == 0 {
		if len(p.triangles) > 0 {
			p.resumeUnbounded = true
		}
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		if len(p.triangles) > 0 {
			p.resumeUnbounded = true
		}
		return ErrBadSnapshot
	}
	if state.Magic != snapshotMagic || state.Version != snapshotVersion || !validSnapshot(&state) {
		if len(p.triangles) > 0 {
			p.resumeUnbounded = true
		}
		return ErrBadSnapshot
	}

	p.hasOuter = state.HasOuter
	p.outer = decodeRing(state.Outer)
	p.holes = make([][]ringVertex, len(state.Holes))
	for i := range state.Holes {
		p.holes[i] = decodeRing(state.Holes[i])
	}
	p.ring = decodeRing(state.Ring)
	p.bridges = append([]Bridge(nil), state.Bridges...)
	p.triangles = append([]Triangle(nil), state.Triangles...)
	p.nextHole = state.NextHole
	p.earCursor = state.EarCursor
	p.nextVertexID = state.NextVertexID
	p.nextOccurrence = state.NextOccurrence
	p.complete = state.Complete
	p.resumeUnbounded = false
	return nil
}

// Reset drops every contour, bridge and triangle.
func (p *PolygonEarTriangulator) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.hasOuter = false
	p.outer = nil
	p.holes = nil
	p.ring = nil
	p.bridges = nil
	p.triangles = nil
	p.nextHole = 0
	p.earCursor = 0
	p.nextVertexID = 0
	p.nextOccurrence = 0
	p.complete = false
	p.resumeUnbounded = false
}

func (p *PolygonEarTriangulator) normalizeContour(points []Point, baseID int) ([]ringVertex, int, error) {
	if len(points) < 3 {
		return nil, baseID, ErrInvalidContour
	}
	for _, point := range points {
		if !finitePoint(point) {
			return nil, baseID, ErrInvalidContour
		}
	}

	vertices := make([]ringVertex, 0, len(points))
	for i, point := range points {
		vertices = append(vertices, ringVertex{P: point, ID: baseID + i})
	}

	if len(vertices) > 1 && samePoint(vertices[0].P, vertices[len(vertices)-1].P) {
		vertices = vertices[:len(vertices)-1]
	}

	deduped := vertices[:0]
	for i := range vertices {
		if len(deduped) == 0 || !samePoint(deduped[len(deduped)-1].P, vertices[i].P) {
			deduped = append(deduped, vertices[i])
		}
	}
	vertices = deduped
	for len(vertices) > 1 && samePoint(vertices[0].P, vertices[len(vertices)-1].P) {
		vertices = vertices[:len(vertices)-1]
	}

	if len(vertices) < 3 {
		return nil, baseID, ErrInvalidContour
	}

	area := signedAreaRing(vertices)
	if math.Abs(area) <= contourAreaEpsilon(vertices) {
		return nil, baseID, ErrInvalidContour
	}
	if area < 0 {
		reverseRing(vertices)
	}
	return vertices, baseID + len(points), nil
}

func (p *PolygonEarTriangulator) bridgeHole(holeIndex int) bool {
	hole := p.holes[holeIndex]
	if len(hole) == 0 {
		return false
	}

	right := rightmostIndex(hole)
	if ringIndex, holeVertex, ok := p.sharedVertex(hole, right); ok {
		p.spliceShared(ringIndex, hole, holeVertex)
		return false
	}

	ringIndex, ok := p.findBridgeVertex(hole, right)
	if !ok {
		// There is always at least one vertex on the outer boundary to the
		// right of an interior hole. This fallback keeps the state finite for
		// malformed geometry rather than looping forever.
		ringIndex = p.findAnyVisible(hole, right)
		if ringIndex < 0 {
			return false
		}
	}

	from := hole[right].P
	to := p.ring[ringIndex].P
	p.spliceBridge(ringIndex, hole, right)
	p.bridges = append(p.bridges, Bridge{From: from, To: to})
	return true
}

func (p *PolygonEarTriangulator) sharedVertex(hole []ringVertex, right int) (int, int, bool) {
	bestRing := -1
	bestHole := -1
	best := Point{}
	outerLimit := p.outerIDThreshold()
	for hi := range hole {
		for ri := range p.ring {
			if p.ring[ri].ID >= outerLimit {
				continue
			}
			if !samePoint(hole[hi].P, p.ring[ri].P) {
				continue
			}
			candidate := hole[hi].P
			if bestRing < 0 || betterPoint(candidate, best) ||
				(samePoint(candidate, best) && (hole[hi].ID < hole[bestHole].ID ||
					(hole[hi].ID == hole[bestHole].ID && ri < bestRing))) {
				bestRing = ri
				bestHole = hi
				best = candidate
			}
		}
	}
	if bestRing >= 0 {
		return bestRing, bestHole, true
	}
	return 0, 0, false
}

func (p *PolygonEarTriangulator) findBridgeVertex(hole []ringVertex, right int) (int, bool) {
	from := hole[right].P
	best := -1
	bestDistance := math.Inf(1)
	bestRight := true
	usedTargets := make(map[Point]bool)
	for _, bridge := range p.bridges {
		usedTargets[bridge.To] = true
	}
	outerLimit := p.outerIDThreshold()

	for ri := range p.ring {
		to := p.ring[ri].P
		if p.ring[ri].ID >= outerLimit || usedTargets[to] {
			continue
		}
		if samePoint(from, to) || !p.visibleBridge(hole, right, ri) {
			continue
		}
		isRight := to.X >= from.X
		if best >= 0 && bestRight && !isRight {
			continue
		}
		dx := to.X - from.X
		dy := to.Y - from.Y
		distance := dx*dx + dy*dy
		if best < 0 || (isRight && !bestRight) ||
			(isRight == bestRight && (distance < bestDistance ||
				(distance == bestDistance && vertexLess(p.ring[ri], p.ring[best], ri, best)))) {
			best = ri
			bestDistance = distance
			bestRight = isRight
		}
	}
	return best, best >= 0
}

func (p *PolygonEarTriangulator) outerIDThreshold() int {
	limit := 0
	for _, vertex := range p.outer {
		if vertex.ID+1 > limit {
			limit = vertex.ID + 1
		}
	}
	return limit
}

func (p *PolygonEarTriangulator) findAnyVisible(hole []ringVertex, right int) int {
	best := -1
	bestDistance := math.Inf(1)
	from := hole[right].P
	for ri := range p.ring {
		to := p.ring[ri].P
		if samePoint(from, to) || !p.visibleBridge(hole, right, ri) {
			continue
		}
		dx := to.X - from.X
		dy := to.Y - from.Y
		distance := dx*dx + dy*dy
		if best < 0 || distance < bestDistance ||
			(distance == bestDistance && vertexLess(p.ring[ri], p.ring[best], ri, best)) {
			best = ri
			bestDistance = distance
		}
	}
	return best
}

func (p *PolygonEarTriangulator) visibleBridge(hole []ringVertex, holeIndex, ringIndex int) bool {
	a := hole[holeIndex].P
	b := p.ring[ringIndex].P

	for i := range p.ring {
		if i == ringIndex {
			continue
		}
		q := p.ring[i].P
		if samePoint(q, a) || samePoint(q, b) {
			continue
		}
		if pointOnOpenSegment(q, a, b) {
			return false
		}
	}
	for i := range hole {
		if i == holeIndex {
			continue
		}
		if pointOnOpenSegment(hole[i].P, a, b) {
			return false
		}
	}

	for i := range p.ring {
		j := (i + 1) % len(p.ring)
		if i == ringIndex || j == ringIndex {
			continue
		}
		c := p.ring[i].P
		d := p.ring[j].P
		if samePoint(c, a) || samePoint(d, a) || samePoint(c, b) || samePoint(d, b) {
			continue
		}
		if segmentsConflict(a, b, c, d) {
			return false
		}
	}

	for i := range hole {
		j := (i + 1) % len(hole)
		if i == holeIndex || j == holeIndex {
			continue
		}
		if segmentsConflict(a, b, hole[i].P, hole[j].P) {
			return false
		}
	}

	for i := p.nextHole; i < len(p.holes); i++ {
		if i == p.nextHole && p.holes[i] == nil {
			continue
		}
		if !sameRing(hole, p.holes[i]) {
			for j := range p.holes[i] {
				k := (j + 1) % len(p.holes[i])
				if samePoint(p.holes[i][j].P, a) || samePoint(p.holes[i][k].P, a) ||
					samePoint(p.holes[i][j].P, b) || samePoint(p.holes[i][k].P, b) {
					continue
				}
				if segmentsConflict(a, b, p.holes[i][j].P, p.holes[i][k].P) {
					return false
				}
			}
		}
	}

	for _, bridge := range p.bridges {
		if samePoint(a, bridge.From) || samePoint(a, bridge.To) ||
			samePoint(b, bridge.From) || samePoint(b, bridge.To) {
			continue
		}
		if segmentsConflict(a, b, bridge.From, bridge.To) {
			return false
		}
	}
	return true
}

func sameRing(a, b []ringVertex) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	if a[0].ID != b[0].ID {
		return false
	}
	return a[0].P == b[0].P && a[len(a)-1].P == b[len(b)-1].P
}

func (p *PolygonEarTriangulator) spliceShared(ringIndex int, hole []ringVertex, holeIndex int) {
	n := len(hole)
	inserted := make([]ringVertex, 0, n)

	for step := 1; step < n; step++ {
		hi := (holeIndex - step + n) % n
		inserted = append(inserted, p.newOccurrence(hole[hi]))
	}
	inserted = append(inserted, p.ring[ringIndex])

	p.ring = spliceRing(p.ring, ringIndex, inserted)
	p.earCursor = ringIndex
}

func (p *PolygonEarTriangulator) spliceBridge(ringIndex int, hole []ringVertex, holeIndex int) {
	n := len(hole)
	inserted := make([]ringVertex, 0, n+2)
	inserted = append(inserted, p.newOccurrence(hole[holeIndex]))

	for step := 1; step < n; step++ {
		hi := (holeIndex - step + n) % n
		inserted = append(inserted, p.newOccurrence(hole[hi]))
	}
	inserted = append(inserted, p.newOccurrence(hole[holeIndex]))
	inserted = append(inserted, p.newOccurrence(p.ring[ringIndex]))

	p.ring = spliceRing(p.ring, ringIndex, inserted)
	p.earCursor = ringIndex
}

func spliceRing(ring []ringVertex, index int, inserted []ringVertex) []ringVertex {
	if len(inserted) == 0 {
		return ring
	}
	out := make([]ringVertex, 0, len(ring)+len(inserted))
	out = append(out, ring[:index+1]...)
	out = append(out, inserted...)
	out = append(out, ring[index+1:]...)
	return out
}

func (p *PolygonEarTriangulator) newOccurrence(vertex ringVertex) ringVertex {
	vertex.Seq = p.nextOccurrence
	p.nextOccurrence++
	return vertex
}

func (p *PolygonEarTriangulator) labelOccurrences(ring []ringVertex) {
	for i := range ring {
		ring[i].Seq = p.nextOccurrence
		p.nextOccurrence++
	}
}

func (p *PolygonEarTriangulator) emitNextEar() bool {
	n := len(p.ring)
	if n < 3 {
		p.complete = true
		return false
	}
	if n == 3 {
		best := p.bestEarIndex(true)
		if best < 0 {
			p.complete = true
			return false
		}
		prev := p.ring[(best+n-1)%n]
		curr := p.ring[best]
		next := p.ring[(best+1)%n]
		p.triangles = append(p.triangles, Triangle{A: prev.P, B: curr.P, C: next.P})
		p.earCursor = best
		p.complete = true
		return true
	}

	best := p.bestEarIndex(false)
	if best < 0 {
		p.complete = true
		return false
	}
	prev := p.ring[(best+n-1)%n]
	curr := p.ring[best]
	next := p.ring[(best+1)%n]
	p.triangles = append(p.triangles, Triangle{A: prev.P, B: curr.P, C: next.P})
	p.earCursor = best
	p.ring = append(p.ring[:best], p.ring[best+1:]...)
	return true
}

func (p *PolygonEarTriangulator) bestEarIndex(final bool) int {
	best := -1
	bestCot := math.Inf(-1)
	bestVertex := ringVertex{}
	for i := range p.ring {
		prev := p.ring[(i+len(p.ring)-1)%len(p.ring)]
		curr := p.ring[i]
		next := p.ring[(i+1)%len(p.ring)]

		turn := orientation(prev.P, curr.P, next.P)
		if turn <= triangleEpsilon(prev.P, curr.P, next.P) {
			continue
		}
		if final {
			if p.finalTriangleContainsOther(prev.P, curr.P, next.P) {
				continue
			}
		} else if !p.isEar(i, prev, curr, next) {
			continue
		}
		candidateCot := interiorCot(prev.P, curr.P, next.P)
		if best < 0 || earCandidateLess(candidateCot, curr, i, bestCot, bestVertex, best) {
			best = i
			bestCot = candidateCot
			bestVertex = curr
		}
	}
	return best
}

func earCandidateLess(cot float64, vertex ringVertex, index int, bestCot float64, bestVertex ringVertex, bestIndex int) bool {
	if cot != bestCot {
		return cot > bestCot
	}
	if cmp := comparePoints(vertex.P, bestVertex.P); cmp != 0 {
		return cmp < 0
	}
	if vertex.ID != bestVertex.ID {
		return vertex.ID < bestVertex.ID
	}
	if vertex.Seq != bestVertex.Seq {
		return vertex.Seq < bestVertex.Seq
	}
	return index < bestIndex
}

func (p *PolygonEarTriangulator) finalTriangleContainsOther(a, b, c Point) bool {
	for i := range p.ring {
		q := p.ring[i].P
		if samePoint(q, a) || samePoint(q, b) || samePoint(q, c) {
			continue
		}
		if pointInTriangle(q, a, b, c) {
			return true
		}
	}
	return false
}

func (p *PolygonEarTriangulator) isEar(index int, prev, curr, next ringVertex) bool {
	n := len(p.ring)
	prevPoint := prev.P
	currPoint := curr.P
	nextPoint := next.P

	for j := range p.ring {
		if j == index || j == (index+n-1)%n || j == (index+1)%n {
			continue
		}
		q := p.ring[j].P
		if samePoint(q, prevPoint) || samePoint(q, currPoint) || samePoint(q, nextPoint) {
			continue
		}
		if pointInTriangle(q, prevPoint, currPoint, nextPoint) {
			return false
		}
	}

	prevIndex := (index + n - 1) % n
	nextIndex := (index + 1) % n
	for j := range p.ring {
		k := (j + 1) % n
		if j == index || k == index || j == prevIndex || k == prevIndex || j == nextIndex || k == nextIndex {
			continue
		}
		if samePoint(p.ring[j].P, prevPoint) || samePoint(p.ring[k].P, prevPoint) ||
			samePoint(p.ring[j].P, currPoint) || samePoint(p.ring[k].P, currPoint) ||
			samePoint(p.ring[j].P, nextPoint) || samePoint(p.ring[k].P, nextPoint) {
			continue
		}
		if segmentsConflict(prevPoint, nextPoint, p.ring[j].P, p.ring[k].P) {
			return false
		}
	}

	for _, bridge := range p.bridges {
		if bridgeIntersectsEmission(prevPoint, nextPoint, bridge.From, bridge.To) {
			return false
		}
	}
	return true
}

func bridgeIntersectsEmission(a, b, c, d Point) bool {
	shared := false
	if samePoint(a, c) || samePoint(a, d) || samePoint(b, c) || samePoint(b, d) {
		shared = true
	}
	if !shared {
		return segmentsConflict(a, b, c, d)
	}

	// A shared endpoint alone is a touch. A collinear overlap, however, would
	// emit an edge on top of the bridge and is not a legal ear.
	eps := triangleEpsilon(a, b, c)
	for _, v := range []float64{triangleEpsilon(a, b, d), triangleEpsilon(c, d, a), triangleEpsilon(c, d, b)} {
		if v > eps {
			eps = v
		}
	}
	if math.Abs(orientation(a, b, c)) > eps || math.Abs(orientation(a, b, d)) > eps {
		return false
	}
	lo := math.Max(math.Min(a.X, b.X), math.Min(c.X, d.X))
	hi := math.Min(math.Max(a.X, b.X), math.Max(c.X, d.X))
	overlap := hi - lo
	if overlap <= eps {
		lo = math.Max(math.Min(a.Y, b.Y), math.Min(c.Y, d.Y))
		hi = math.Min(math.Max(a.Y, b.Y), math.Max(c.Y, d.Y))
		overlap = hi - lo
	}
	return overlap > eps
}

func remainingTriangleCount(ring []ringVertex) int {
	if len(ring) < 3 {
		return 0
	}
	return len(ring) - 2
}

func cloneRing(ring []ringVertex) []ringVertex {
	out := make([]ringVertex, len(ring))
	copy(out, ring)
	return out
}

func reverseRing(ring []ringVertex) {
	for i, j := 0, len(ring)-1; i < j; i, j = i+1, j-1 {
		ring[i], ring[j] = ring[j], ring[i]
	}
}

func (p *PolygonEarTriangulator) snapshot() snapshotState {
	return snapshotState{
		Magic:          snapshotMagic,
		Version:        snapshotVersion,
		HasOuter:       p.hasOuter,
		Outer:          encodeRing(p.outer),
		Holes:          encodeHoles(p.holes),
		Ring:           encodeRing(p.ring),
		Bridges:        append([]Bridge(nil), p.bridges...),
		Triangles:      append([]Triangle(nil), p.triangles...),
		NextHole:       p.nextHole,
		EarCursor:      p.earCursor,
		NextVertexID:   p.nextVertexID,
		NextOccurrence: p.nextOccurrence,
		Complete:       p.complete,
	}
}

func encodeRing(ring []ringVertex) []snapshotVertex {
	if len(ring) == 0 {
		return nil
	}
	out := make([]snapshotVertex, len(ring))
	for i := range ring {
		out[i] = snapshotVertex{Point: ring[i].P, ID: ring[i].ID, Seq: ring[i].Seq}
	}
	return out
}

func encodeHoles(holes [][]ringVertex) [][]snapshotVertex {
	if len(holes) == 0 {
		return nil
	}
	out := make([][]snapshotVertex, len(holes))
	for i := range holes {
		out[i] = encodeRing(holes[i])
	}
	return out
}

func decodeRing(ring []snapshotVertex) []ringVertex {
	if len(ring) == 0 {
		return nil
	}
	out := make([]ringVertex, len(ring))
	for i := range ring {
		out[i] = ringVertex{P: ring[i].Point, ID: ring[i].ID, Seq: ring[i].Seq}
	}
	return out
}

func validSnapshot(state *snapshotState) bool {
	if state.NextHole < 0 || state.NextHole > len(state.Holes) ||
		state.EarCursor < 0 || state.NextVertexID < 0 || state.NextOccurrence < 0 {
		return false
	}
	if !state.HasOuter {
		if len(state.Outer) != 0 || len(state.Holes) != 0 || len(state.Ring) != 0 {
			return false
		}
	} else if len(state.Outer) < 3 || len(state.Ring) < 3 {
		return false
	}
	rings := [][]snapshotVertex{state.Outer, state.Ring}
	rings = append(rings, state.Holes...)
	maxID := -1
	maxSeq := -1
	for _, ring := range rings {
		if len(ring) > 0 && ring[len(ring)-1].Point == ring[0].Point {
			return false
		}
		for _, vertex := range ring {
			if !finitePoint(vertex.Point) || vertex.ID < 0 || vertex.Seq < 0 {
				return false
			}
			if vertex.ID > maxID {
				maxID = vertex.ID
			}
			if vertex.Seq > maxSeq {
				maxSeq = vertex.Seq
			}
		}
	}
	if maxID+1 > state.NextVertexID || maxSeq+1 > state.NextOccurrence {
		return false
	}
	if state.EarCursor > len(state.Ring) {
		return false
	}
	for _, bridge := range state.Bridges {
		if !finitePoint(bridge.From) || !finitePoint(bridge.To) {
			return false
		}
	}
	for _, triangle := range state.Triangles {
		if !finitePoint(triangle.A) || !finitePoint(triangle.B) || !finitePoint(triangle.C) {
			return false
		}
	}
	if state.Complete && state.NextHole != len(state.Holes) {
		return false
	}
	return true
}

func finitePoint(point Point) bool {
	return !math.IsNaN(point.X) && !math.IsInf(point.X, 0) &&
		!math.IsNaN(point.Y) && !math.IsInf(point.Y, 0)
}

func samePoint(a, b Point) bool {
	return a.X == b.X && a.Y == b.Y
}

func betterPoint(a, b Point) bool {
	return a.X > b.X || (a.X == b.X && a.Y < b.Y)
}

func vertexLess(a, b ringVertex, ai, bi int) bool {
	if cmp := comparePoints(a.P, b.P); cmp != 0 {
		return cmp < 0
	}
	if a.ID != b.ID {
		return a.ID < b.ID
	}
	if a.Seq != b.Seq {
		return a.Seq < b.Seq
	}
	return ai < bi
}

func comparePoints(a, b Point) int {
	if a.X < b.X {
		return -1
	}
	if a.X > b.X {
		return 1
	}
	if a.Y < b.Y {
		return -1
	}
	if a.Y > b.Y {
		return 1
	}
	return 0
}

func rightmostIndex(ring []ringVertex) int {
	best := 0
	for i := 1; i < len(ring); i++ {
		p := ring[i]
		q := ring[best]
		best = chooseExtreme(p, q, i, best)
	}
	return best
}

func chooseExtreme(p, q ringVertex, pi, qi int) int {
	if betterPoint(p.P, q.P) {
		return pi
	}
	if samePoint(p.P, q.P) {
		if p.ID < q.ID || (p.ID == q.ID && p.Seq < q.Seq) {
			return pi
		}
	}
	return qi
}

func signedAreaRing(ring []ringVertex) float64 {
	if len(ring) < 3 {
		return 0
	}
	sum := 0.0
	for i := range ring {
		j := (i + 1) % len(ring)
		sum += ring[i].P.X*ring[j].P.Y - ring[j].P.X*ring[i].P.Y
	}
	return sum / 2
}

func orientation(a, b, c Point) float64 {
	return (b.X-a.X)*(c.Y-a.Y) - (b.Y-a.Y)*(c.X-a.X)
}

func contourAreaEpsilon(ring []ringVertex) float64 {
	scale := ringScale(ring)
	if scale == 0 {
		return 0
	}
	return geometryEpsilon * scale
}

func triangleEpsilon(a, b, c Point) float64 {
	minX, maxX := a.X, a.X
	minY, maxY := a.Y, a.Y
	for _, point := range []Point{b, c} {
		if point.X < minX {
			minX = point.X
		}
		if point.X > maxX {
			maxX = point.X
		}
		if point.Y < minY {
			minY = point.Y
		}
		if point.Y > maxY {
			maxY = point.Y
		}
	}
	scale := (maxX - minX) * (maxY - minY)
	if scale == 0 {
		return 0
	}
	return geometryEpsilon * scale
}

func ringScale(ring []ringVertex) float64 {
	if len(ring) == 0 {
		return 0
	}
	minX, maxX := ring[0].P.X, ring[0].P.X
	minY, maxY := ring[0].P.Y, ring[0].P.Y
	for _, vertex := range ring[1:] {
		if vertex.P.X < minX {
			minX = vertex.P.X
		}
		if vertex.P.X > maxX {
			maxX = vertex.P.X
		}
		if vertex.P.Y < minY {
			minY = vertex.P.Y
		}
		if vertex.P.Y > maxY {
			maxY = vertex.P.Y
		}
	}
	return (maxX - minX) * (maxY - minY)
}

func interiorCot(prev, curr, next Point) float64 {
	ax := prev.X - curr.X
	ay := prev.Y - curr.Y
	bx := next.X - curr.X
	by := next.Y - curr.Y
	dot := ax*bx + ay*by
	cross := math.Abs(ax*by - ay*bx)
	if cross == 0 {
		return math.Inf(1)
	}
	return dot / cross
}

func pointInTriangle(p, a, b, c Point) bool {
	eps := triangleEpsilon(a, b, c)
	return orientation(a, b, p) >= -eps &&
		orientation(b, c, p) >= -eps &&
		orientation(c, a, p) >= -eps
}

func pointOnOpenSegment(p, a, b Point) bool {
	if samePoint(p, a) || samePoint(p, b) {
		return false
	}
	if math.Abs(orientation(a, b, p)) > triangleEpsilon(a, b, p) {
		return false
	}
	return p.X >= math.Min(a.X, b.X)-geometryEpsilon &&
		p.X <= math.Max(a.X, b.X)+geometryEpsilon &&
		p.Y >= math.Min(a.Y, b.Y)-geometryEpsilon &&
		p.Y <= math.Max(a.Y, b.Y)+geometryEpsilon
}

func segmentsConflict(a, b, c, d Point) bool {
	if samePoint(a, b) || samePoint(c, d) {
		return false
	}
	o1 := orientation(a, b, c)
	o2 := orientation(a, b, d)
	o3 := orientation(c, d, a)
	o4 := orientation(c, d, b)
	epsAB := triangleEpsilon(a, b, c)
	if triangleEpsilon(a, b, d) > epsAB {
		epsAB = triangleEpsilon(a, b, d)
	}
	epsCD := triangleEpsilon(c, d, a)
	if triangleEpsilon(c, d, b) > epsCD {
		epsCD = triangleEpsilon(c, d, b)
	}

	if ((o1 > epsAB && o2 < -epsAB) || (o1 < -epsAB && o2 > epsAB)) &&
		((o3 > epsCD && o4 < -epsCD) || (o3 < -epsCD && o4 > epsCD)) {
		return true
	}

	if math.Abs(o1) <= epsAB && pointOnSegment(c, a, b) {
		return true
	}
	if math.Abs(o2) <= epsAB && pointOnSegment(d, a, b) {
		return true
	}
	if math.Abs(o3) <= epsCD && pointOnSegment(a, c, d) {
		return true
	}
	if math.Abs(o4) <= epsCD && pointOnSegment(b, c, d) {
		return true
	}
	return false
}

func pointOnSegment(p, a, b Point) bool {
	if math.Abs(orientation(a, b, p)) > triangleEpsilon(a, b, p) {
		return false
	}
	return p.X >= math.Min(a.X, b.X)-geometryEpsilon &&
		p.X <= math.Max(a.X, b.X)+geometryEpsilon &&
		p.Y >= math.Min(a.Y, b.Y)-geometryEpsilon &&
		p.Y <= math.Max(a.Y, b.Y)+geometryEpsilon
}

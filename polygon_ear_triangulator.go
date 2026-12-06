package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering contours and triangulating them.
var (
	ErrInvalidContour = errors.New("invalid contour")
	ErrOuterExists    = errors.New("outer contour already registered")
	ErrNoOuter        = errors.New("outer contour not registered")
	ErrBadSnapshot    = errors.New("malformed triangulator snapshot")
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

// PolygonEarTriangulator owns the outer contour, the hole contours, the
// bridged ring and the emitted triangles.
type PolygonEarTriangulator struct {
	cfg TriangulatorConfig
	mu  sync.Mutex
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
	return errNotImplemented
}

// RegisterHole registers one hole contour inside the outer contour.
func (p *PolygonEarTriangulator) RegisterHole(points []Point) error {
	return errNotImplemented
}

// Triangulate bridges pending holes and emits ears up to the configured
// bounds.
func (p *PolygonEarTriangulator) Triangulate() (TriangulateReport, error) {
	return TriangulateReport{}, errNotImplemented
}

// Triangles returns the emitted triangles in emission order.
func (p *PolygonEarTriangulator) Triangles() []Triangle {
	return nil
}

// Bridges returns the hole bridges in bridge order.
func (p *PolygonEarTriangulator) Bridges() []Bridge {
	return nil
}

// Ring returns the current working ring after bridging and shrinkage.
func (p *PolygonEarTriangulator) Ring() []Point {
	return nil
}

// Stats reports contour sizes, bridge and triangle counts and completion.
func (p *PolygonEarTriangulator) Stats() TriangulatorStats {
	return TriangulatorStats{}
}

// Snapshot exports contours, bridges, emitted triangles and both cursors.
func (p *PolygonEarTriangulator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the triangulator state from a snapshot.
func (p *PolygonEarTriangulator) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops every contour, bridge and triangle.
func (p *PolygonEarTriangulator) Reset() {
}

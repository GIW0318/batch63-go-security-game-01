package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering geometry and rebuilding tangent frames.
var (
	ErrInvalidInput      = errors.New("invalid input")
	ErrDuplicateVertex   = errors.New("duplicate vertex")
	ErrDuplicateTriangle = errors.New("duplicate triangle")
	ErrUnknownVertex     = errors.New("unknown vertex")
	ErrRebuildClosed     = errors.New("triangle table closed")
	ErrBadSnapshot       = errors.New("malformed tangent snapshot")
)

// Vec3 is one point or direction in object space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// Vec2 is one texture coordinate.
type Vec2 struct {
	U float64
	V float64
}

// TangentConfig bounds one rebuild pass. A non-positive bound means unlimited.
type TangentConfig struct {
	MaxVerticesPerRebuild  int
	MaxTrianglesPerRebuild int
}

// VertexInput is one registered vertex with its position and shading normal.
type VertexInput struct {
	ID       int
	Position Vec3
	Normal   Vec3
}

// TriangleInput is one registered triangle with texture coordinates, a UV
// island and a smooth group.
type TriangleInput struct {
	ID          int
	A           int
	B           int
	C           int
	UA          Vec2
	UB          Vec2
	UC          Vec2
	Island      int
	SmoothGroup int
}

// GroupKey identifies the accumulation group of a triangle: UV island plus
// smooth group.
type GroupKey struct {
	Island      int
	SmoothGroup int
}

// TangentFrame is the tangent basis of one vertex inside one group.
type TangentFrame struct {
	Vertex     int
	Group      GroupKey
	Tangent    Vec3
	Bitangent  Vec3
	Handedness float64
	Updated    bool
}

// RebuildReport describes one rebuild pass.
type RebuildReport struct {
	ProcessedTriangles int
	SkippedTriangles   int
	PendingTriangles   int
	CommittedFrames    int
	StaleFrames        int
	Complete           bool
}

// TangentStats reports the registered geometry and rebuild progress.
type TangentStats struct {
	Vertices           int
	Triangles          int
	Groups             int
	ProcessedTriangles int
	PendingTriangles   int
	CommittedFrames    int
}

// TangentFrameBuilder owns the vertex table, the triangle table and the
// per-group tangent frames.
type TangentFrameBuilder struct {
	cfg TangentConfig
	mu  sync.Mutex
}

// NewTangentFrameBuilder builds an empty builder with the given bounds.
func NewTangentFrameBuilder(cfg TangentConfig) *TangentFrameBuilder {
	return &TangentFrameBuilder{cfg: cfg}
}

// Config returns the bounds the builder was created with.
func (b *TangentFrameBuilder) Config() TangentConfig {
	return b.cfg
}

// RegisterVertex adds one vertex. It is rejected once a rebuild has started.
func (b *TangentFrameBuilder) RegisterVertex(v VertexInput) error {
	return errNotImplemented
}

// RegisterTriangle adds one triangle. It is rejected once a rebuild has
// started.
func (b *TangentFrameBuilder) RegisterTriangle(t TriangleInput) error {
	return errNotImplemented
}

// Rebuild accumulates pending triangles and commits vertex frames up to the
// configured bounds.
func (b *TangentFrameBuilder) Rebuild() (RebuildReport, error) {
	return RebuildReport{}, errNotImplemented
}

// Frame returns the committed frame of one vertex inside one group.
func (b *TangentFrameBuilder) Frame(vertex int, group GroupKey) (TangentFrame, bool) {
	return TangentFrame{}, false
}

// Frames returns every committed frame ordered by group and vertex.
func (b *TangentFrameBuilder) Frames() []TangentFrame {
	return nil
}

// PendingTriangles returns the number of registered triangles not yet
// processed.
func (b *TangentFrameBuilder) PendingTriangles() int {
	return 0
}

// Stats reports registered counts and rebuild progress.
func (b *TangentFrameBuilder) Stats() TangentStats {
	return TangentStats{}
}

// Snapshot exports vertices, triangles, accumulation state and the rebuild
// cursor.
func (b *TangentFrameBuilder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the builder state from a snapshot.
func (b *TangentFrameBuilder) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops every registered vertex, triangle and frame.
func (b *TangentFrameBuilder) Reset() {
}

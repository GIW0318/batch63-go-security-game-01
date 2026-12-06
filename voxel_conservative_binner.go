package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while configuring the binner and while building a frame.
var (
	ErrInvalidConfig    = errors.New("invalid voxel binner config")
	ErrNoGrid           = errors.New("voxel grid not set")
	ErrInvalidGrid      = errors.New("invalid voxel grid")
	ErrInvalidTriangle  = errors.New("invalid triangle")
	ErrTriangleExists   = errors.New("triangle already submitted")
	ErrTriangleNotFound = errors.New("triangle not found")
	ErrBadSnapshot      = errors.New("malformed voxel binner snapshot")
)

// Vec3 is a position or direction in grid space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// Triangle is one submitted face with its material and normal.
type Triangle struct {
	ID       int
	A        Vec3
	B        Vec3
	C        Vec3
	Normal   Vec3
	Material int
}

// VoxelKey identifies one cell of the voxel grid.
type VoxelKey struct {
	X int
	Y int
	Z int
}

// VoxelCell is one committed voxel with its accumulated attributes.
type VoxelCell struct {
	Key      VoxelKey
	Normal   Vec3
	Material int
	Weight   float64
	Hits     int
}

// BinnerConfig carries the hard cap on voxels written by one frame.
type BinnerConfig struct {
	MaxWritesPerFrame int
}

// FrameResult reports what one frame committed.
type FrameResult struct {
	Frame           uint64
	Processed       int
	Skipped         int
	WrittenVoxels   int
	BudgetExhausted bool
	Committed       bool
}

// BinnerStats reports the work accumulated by the binner.
type BinnerStats struct {
	Frames           int
	Triangles        int
	Voxels           int
	TotalWrites      int
	SkippedTriangles int
}

// VoxelConservativeBinner accumulates triangle attributes into voxels under a
// per-frame write budget.
type VoxelConservativeBinner struct {
	cfg       BinnerConfig
	origin    Vec3
	cellSize  float64
	dims      [3]int
	hasGrid   bool
	triangles []Triangle
	voxels    map[VoxelKey]VoxelCell
	last      FrameResult
	hasFrame  bool
	stats     BinnerStats
	mu        sync.Mutex
}

// NewVoxelConservativeBinner builds an empty binner that keeps the given
// config.
func NewVoxelConservativeBinner(cfg BinnerConfig) *VoxelConservativeBinner {
	return &VoxelConservativeBinner{cfg: cfg}
}

// ValidateBinnerConfig checks the per-frame write cap.
func ValidateBinnerConfig(cfg BinnerConfig) error {
	return errNotImplemented
}

// Config returns the limits the binner was built with.
func (b *VoxelConservativeBinner) Config() BinnerConfig {
	return b.cfg
}

// Configure replaces the limits after validating the new values.
func (b *VoxelConservativeBinner) Configure(cfg BinnerConfig) error {
	return errNotImplemented
}

// SetGrid installs the voxel grid used by subsequent frames.
func (b *VoxelConservativeBinner) SetGrid(origin Vec3, cellSize float64, dims [3]int) error {
	return errNotImplemented
}

// Grid returns the installed grid.
func (b *VoxelConservativeBinner) Grid() (Vec3, float64, [3]int, bool) {
	return Vec3{}, 0, [3]int{}, false
}

// SubmitTriangle adds one triangle to the frame input table.
func (b *VoxelConservativeBinner) SubmitTriangle(t Triangle) error {
	return errNotImplemented
}

// RemoveTriangle drops one submitted triangle.
func (b *VoxelConservativeBinner) RemoveTriangle(triangleID int) error {
	return errNotImplemented
}

// Triangles returns the submitted triangles in submission order.
func (b *VoxelConservativeBinner) Triangles() []Triangle {
	return nil
}

// BuildFrame bins every submitted triangle and commits the frame atomically.
func (b *VoxelConservativeBinner) BuildFrame(frame uint64) (FrameResult, error) {
	return FrameResult{}, errNotImplemented
}

// Voxel returns one committed voxel.
func (b *VoxelConservativeBinner) Voxel(x, y, z int) (VoxelCell, bool) {
	return VoxelCell{}, false
}

// Voxels returns every committed voxel in key order.
func (b *VoxelConservativeBinner) Voxels() []VoxelCell {
	return nil
}

// LastFrame returns the result of the most recent committed frame.
func (b *VoxelConservativeBinner) LastFrame() (FrameResult, bool) {
	return FrameResult{}, false
}

// Stats reports the accumulated binner counters.
func (b *VoxelConservativeBinner) Stats() BinnerStats {
	return BinnerStats{}
}

// Reset clears triangles, voxels, frame record and counters.
func (b *VoxelConservativeBinner) Reset() error {
	return errNotImplemented
}

// Snapshot exports the grid, triangles, voxels, counters and last frame.
func (b *VoxelConservativeBinner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the binner state from a snapshot.
func (b *VoxelConservativeBinner) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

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
	if cfg.MaxWritesPerFrame <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

// Config returns the limits the binner was built with.
func (b *VoxelConservativeBinner) Config() BinnerConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// Configure replaces the limits after validating the new values.
func (b *VoxelConservativeBinner) Configure(cfg BinnerConfig) error {
	if err := ValidateBinnerConfig(cfg); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = cfg
	return nil
}

// SetGrid installs the voxel grid used by subsequent frames.
func (b *VoxelConservativeBinner) SetGrid(origin Vec3, cellSize float64, dims [3]int) error {
	if !finiteVec(origin) || !finite(cellSize) || cellSize <= 0 {
		return ErrInvalidGrid
	}
	for _, d := range dims {
		if d <= 0 {
			return ErrInvalidGrid
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.origin = origin
	b.cellSize = cellSize
	b.dims = dims
	b.hasGrid = true
	return nil
}

// Grid returns the installed grid.
func (b *VoxelConservativeBinner) Grid() (Vec3, float64, [3]int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.origin, b.cellSize, b.dims, b.hasGrid
}

// SubmitTriangle adds one triangle to the frame input table.
func (b *VoxelConservativeBinner) SubmitTriangle(t Triangle) error {
	if err := validateTriangle(t); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, existing := range b.triangles {
		if existing.ID == t.ID {
			return ErrTriangleExists
		}
	}
	b.triangles = append(b.triangles, t)
	return nil
}

// RemoveTriangle drops one submitted triangle.
func (b *VoxelConservativeBinner) RemoveTriangle(triangleID int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, t := range b.triangles {
		if t.ID == triangleID {
			b.triangles = append(b.triangles[:i], b.triangles[i+1:]...)
			return nil
		}
	}
	return ErrTriangleNotFound
}

// Triangles returns the submitted triangles in submission order.
func (b *VoxelConservativeBinner) Triangles() []Triangle {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Triangle, len(b.triangles))
	copy(out, b.triangles)
	return out
}

// BuildFrame bins every submitted triangle and commits the frame atomically.
func (b *VoxelConservativeBinner) BuildFrame(frame uint64) (FrameResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ValidateBinnerConfig(b.cfg); err != nil {
		return FrameResult{}, err
	}
	if !b.hasGrid {
		return FrameResult{}, ErrNoGrid
	}

	pending := make(map[VoxelKey]VoxelCell)
	materialSum := make(map[VoxelKey]float64)
	result := FrameResult{Frame: frame, Committed: true}

	for _, tri := range b.triangles {
		area := triangleArea(tri)
		if area == 0 {
			// Degenerate (collinear) triangles are processed but never
			// tested for overlap and never consume write budget.
			result.Processed++
			continue
		}
		hits := b.hitCells(tri)
		newKeys := 0
		for _, key := range hits {
			if _, ok := pending[key]; !ok {
				newKeys++
			}
		}
		if len(pending)+newKeys > b.cfg.MaxWritesPerFrame {
			// The whole triangle is skipped; none of its voxels are
			// written and it consumes no budget.
			result.Skipped++
			result.BudgetExhausted = true
			continue
		}
		result.Processed++
		for _, key := range hits {
			cell := pending[key]
			cell.Key = key
			cell.Weight += area
			cell.Normal.X += area * tri.Normal.X
			cell.Normal.Y += area * tri.Normal.Y
			cell.Normal.Z += area * tri.Normal.Z
			cell.Hits++
			pending[key] = cell
			materialSum[key] += area * float64(tri.Material)
		}
	}

	// Atomic commit: the frame's writes are applied over a copy of the
	// previously committed voxels, then swapped in one shot.
	committed := make(map[VoxelKey]VoxelCell, len(b.voxels)+len(pending))
	for key, cell := range b.voxels {
		committed[key] = cell
	}
	for key, cell := range pending {
		if n := vecLen(cell.Normal); n > 0 {
			cell.Normal.X /= n
			cell.Normal.Y /= n
			cell.Normal.Z /= n
		}
		if cell.Weight > 0 {
			cell.Material = int(math.Round(materialSum[key] / cell.Weight))
		}
		committed[key] = cell
	}
	b.voxels = committed

	result.WrittenVoxels = len(pending)
	b.last = result
	b.hasFrame = true
	b.stats.Frames++
	b.stats.Triangles = len(b.triangles)
	b.stats.Voxels = len(b.voxels)
	b.stats.TotalWrites += result.WrittenVoxels
	b.stats.SkippedTriangles += result.Skipped
	return result, nil
}

// Voxel returns one committed voxel.
func (b *VoxelConservativeBinner) Voxel(x, y, z int) (VoxelCell, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cell, ok := b.voxels[VoxelKey{X: x, Y: y, Z: z}]
	return cell, ok
}

// Voxels returns every committed voxel in key order.
func (b *VoxelConservativeBinner) Voxels() []VoxelCell {
	b.mu.Lock()
	defer b.mu.Unlock()
	return sortedVoxels(b.voxels)
}

// LastFrame returns the result of the most recent committed frame.
func (b *VoxelConservativeBinner) LastFrame() (FrameResult, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.last, b.hasFrame
}

// Stats reports the accumulated binner counters.
func (b *VoxelConservativeBinner) Stats() BinnerStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Reset clears triangles, voxels, frame record and counters.
func (b *VoxelConservativeBinner) Reset() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.triangles = nil
	b.voxels = nil
	b.last = FrameResult{}
	b.hasFrame = false
	b.stats = BinnerStats{}
	return nil
}

// binnerSnapshot is the serialized form of the binner state.
type binnerSnapshot struct {
	Cfg       BinnerConfig
	Origin    Vec3
	CellSize  float64
	Dims      [3]int
	HasGrid   bool
	Triangles []Triangle
	Voxels    []VoxelCell
	Last      FrameResult
	HasFrame  bool
	Stats     BinnerStats
}

// Snapshot exports the grid, triangles, voxels, counters and last frame.
func (b *VoxelConservativeBinner) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	triangles := make([]Triangle, len(b.triangles))
	copy(triangles, b.triangles)
	snap := binnerSnapshot{
		Cfg:       b.cfg,
		Origin:    b.origin,
		CellSize:  b.cellSize,
		Dims:      b.dims,
		HasGrid:   b.hasGrid,
		Triangles: triangles,
		Voxels:    sortedVoxels(b.voxels),
		Last:      b.last,
		HasFrame:  b.hasFrame,
		Stats:     b.stats,
	}
	return json.Marshal(snap)
}

// Restore replaces the binner state from a snapshot.
func (b *VoxelConservativeBinner) Restore(data []byte) error {
	var snap binnerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := ValidateBinnerConfig(snap.Cfg); err != nil {
		return ErrBadSnapshot
	}
	if snap.HasGrid {
		if !finiteVec(snap.Origin) || !finite(snap.CellSize) || snap.CellSize <= 0 {
			return ErrBadSnapshot
		}
		for _, d := range snap.Dims {
			if d <= 0 {
				return ErrBadSnapshot
			}
		}
	}
	seen := make(map[int]bool, len(snap.Triangles))
	for _, t := range snap.Triangles {
		if err := validateTriangle(t); err != nil {
			return ErrBadSnapshot
		}
		if seen[t.ID] {
			return ErrBadSnapshot
		}
		seen[t.ID] = true
	}
	voxels := make(map[VoxelKey]VoxelCell, len(snap.Voxels))
	for _, cell := range snap.Voxels {
		if cell.Hits < 0 || !finiteVec(cell.Normal) || !finite(cell.Weight) {
			return ErrBadSnapshot
		}
		voxels[cell.Key] = cell
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = snap.Cfg
	b.origin = snap.Origin
	b.cellSize = snap.CellSize
	b.dims = snap.Dims
	b.hasGrid = snap.HasGrid
	b.triangles = append([]Triangle(nil), snap.Triangles...)
	b.voxels = voxels
	b.last = snap.Last
	b.hasFrame = snap.HasFrame
	b.stats = snap.Stats
	return nil
}

// hitCells returns every grid cell whose closed box overlaps the triangle's
// conservative bounding range. Cells merely touched at a corner or face are
// included.
func (b *VoxelConservativeBinner) hitCells(t Triangle) []VoxelKey {
	min := t.A
	max := t.A
	for _, v := range []Vec3{t.B, t.C} {
		min.X = math.Min(min.X, v.X)
		min.Y = math.Min(min.Y, v.Y)
		min.Z = math.Min(min.Z, v.Z)
		max.X = math.Max(max.X, v.X)
		max.Y = math.Max(max.Y, v.Y)
		max.Z = math.Max(max.Z, v.Z)
	}
	lo := b.cellIndex(min)
	hi := b.cellIndex(max)
	for axis := 0; axis < 3; axis++ {
		if lo[axis] < 0 {
			lo[axis] = 0
		}
		if hi[axis] > b.dims[axis]-1 {
			hi[axis] = b.dims[axis] - 1
		}
		if lo[axis] > hi[axis] {
			return nil
		}
	}
	var hits []VoxelKey
	for x := lo[0]; x <= hi[0]; x++ {
		for y := lo[1]; y <= hi[1]; y++ {
			for z := lo[2]; z <= hi[2]; z++ {
				if b.overlapsCell(min, max, x, y, z) {
					hits = append(hits, VoxelKey{X: x, Y: y, Z: z})
				}
			}
		}
	}
	return hits
}

// cellIndex maps a world position to the unclamped grid cell index per axis.
func (b *VoxelConservativeBinner) cellIndex(p Vec3) [3]int {
	return [3]int{
		int(math.Floor((p.X - b.origin.X) / b.cellSize)),
		int(math.Floor((p.Y - b.origin.Y) / b.cellSize)),
		int(math.Floor((p.Z - b.origin.Z) / b.cellSize)),
	}
}

// overlapsCell reports whether the triangle bounding range overlaps the
// closed box of one cell on every axis.
func (b *VoxelConservativeBinner) overlapsCell(min, max Vec3, x, y, z int) bool {
	cellMin := Vec3{
		X: b.origin.X + float64(x)*b.cellSize,
		Y: b.origin.Y + float64(y)*b.cellSize,
		Z: b.origin.Z + float64(z)*b.cellSize,
	}
	cellMax := Vec3{
		X: cellMin.X + b.cellSize,
		Y: cellMin.Y + b.cellSize,
		Z: cellMin.Z + b.cellSize,
	}
	return min.X <= cellMax.X && max.X >= cellMin.X &&
		min.Y <= cellMax.Y && max.Y >= cellMin.Y &&
		min.Z <= cellMax.Z && max.Z >= cellMin.Z
}

// triangleArea returns twice-cross-product half length, i.e. the triangle
// area. Collinear vertices yield exactly zero.
func triangleArea(t Triangle) float64 {
	ux, uy, uz := t.B.X-t.A.X, t.B.Y-t.A.Y, t.B.Z-t.A.Z
	vx, vy, vz := t.C.X-t.A.X, t.C.Y-t.A.Y, t.C.Z-t.A.Z
	cx := uy*vz - uz*vy
	cy := uz*vx - ux*vz
	cz := ux*vy - uy*vx
	return 0.5 * math.Sqrt(cx*cx+cy*cy+cz*cz)
}

func validateTriangle(t Triangle) error {
	if t.ID < 0 || t.Material < 0 {
		return ErrInvalidTriangle
	}
	if !finiteVec(t.A) || !finiteVec(t.B) || !finiteVec(t.C) || !finiteVec(t.Normal) {
		return ErrInvalidTriangle
	}
	if t.Normal.X == 0 && t.Normal.Y == 0 && t.Normal.Z == 0 {
		return ErrInvalidTriangle
	}
	return nil
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func finiteVec(v Vec3) bool {
	return finite(v.X) && finite(v.Y) && finite(v.Z)
}

func vecLen(v Vec3) float64 {
	return math.Sqrt(v.X*v.X + v.Y*v.Y + v.Z*v.Z)
}

func sortedVoxels(voxels map[VoxelKey]VoxelCell) []VoxelCell {
	out := make([]VoxelCell, 0, len(voxels))
	for _, cell := range voxels {
		out = append(out, cell)
	}
	sort.Slice(out, func(i, j int) bool {
		a, c := out[i].Key, out[j].Key
		if a.X != c.X {
			return a.X < c.X
		}
		if a.Y != c.Y {
			return a.Y < c.Y
		}
		return a.Z < c.Z
	})
	return out
}

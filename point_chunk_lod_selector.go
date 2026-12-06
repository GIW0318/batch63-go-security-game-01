package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"sync"
)

const (
	snapshotKind    = "point_chunk_lod_selector"
	snapshotVersion = 1
)

// Errors reported while registering chunks, setting the camera and planning
// frames.
var (
	ErrInvalidConfig = errors.New("invalid point chunk selector config")
	ErrInvalidChunk  = errors.New("invalid point chunk")
	ErrChunkExists   = errors.New("point chunk already registered")
	ErrChunkNotFound = errors.New("point chunk not found")
	ErrInvalidCamera = errors.New("invalid camera")
	ErrNoCamera      = errors.New("camera not set")
	ErrInvalidBudget = errors.New("invalid point budget")
	ErrNoPlan        = errors.New("no frame plan")
	ErrBadSnapshot   = errors.New("malformed point chunk selector snapshot")
)

// Vec3 is a position or direction in world space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

func (v Vec3) sub(o Vec3) Vec3 {
	return Vec3{X: v.X - o.X, Y: v.Y - o.Y, Z: v.Z - o.Z}
}

func (v Vec3) dot(o Vec3) float64 {
	return v.X*o.X + v.Y*o.Y + v.Z*o.Z
}

func (v Vec3) cross(o Vec3) Vec3 {
	return Vec3{
		X: v.Y*o.Z - v.Z*o.Y,
		Y: v.Z*o.X - v.X*o.Z,
		Z: v.X*o.Y - v.Y*o.X,
	}
}

func (v Vec3) length() float64 {
	return math.Sqrt(v.dot(v))
}

func (v Vec3) normalized() Vec3 {
	n := v.length()
	if n == 0 {
		return Vec3{}
	}
	return Vec3{X: v.X / n, Y: v.Y / n, Z: v.Z / n}
}

func finiteFloat(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func finiteVec(value Vec3) bool {
	return finiteFloat(value.X) && finiteFloat(value.Y) && finiteFloat(value.Z)
}

// Camera describes the view used to score point chunks.
type Camera struct {
	Position Vec3
	Forward  Vec3
	Up       Vec3
	FOVY     float64
	Aspect   float64
	Near     float64
	Far      float64
}

// Point is one drawable point inside a chunk.
type Point struct {
	ID       int
	Position Vec3
}

// ChunkDesc describes one spatial point chunk.
type ChunkDesc struct {
	ID      int
	Center  Vec3
	Radius  float64
	Density float64
	Points  []Point
}

// PointChunkConfig carries the hard frame budget and the minimum share of a
// chunk that is worth drawing.
type PointChunkConfig struct {
	MaxPointsPerFrame int
	MinPointsPerChunk int
}

// ChunkAllocation is the per-frame decision for one chunk.
type ChunkAllocation struct {
	ChunkID   int
	Score     float64
	Allocated int
	Stride    int
	Visible   bool
	Skipped   bool
}

// FramePlan is the allocation table of one frame.
type FramePlan struct {
	Frame          uint64
	Budget         int
	AllocatedTotal int
	Allocations    []ChunkAllocation
	sampled        map[int][]int
}

// SelectorStats reports the work accumulated by the selector.
type SelectorStats struct {
	Frames        int
	Chunks        int
	SampledPoints int
	BudgetSkipped int
}

type selectorSnapshot struct {
	Kind      string           `json:"kind"`
	Version   int              `json:"version"`
	Config    PointChunkConfig `json:"config"`
	Chunks    []ChunkDesc      `json:"chunks"`
	Camera    Camera           `json:"camera"`
	HasCamera bool             `json:"has_camera"`
	Plan      *planSnapshot    `json:"plan,omitempty"`
	Stats     SelectorStats    `json:"stats"`
}

type planSnapshot struct {
	Frame          uint64            `json:"frame"`
	Budget         int               `json:"budget"`
	AllocatedTotal int               `json:"allocated_total"`
	Allocations    []ChunkAllocation `json:"allocations"`
	Sampled        map[int][]int     `json:"sampled"`
}

// PointChunkLodSelector registers point chunks and decides how many points of
// each chunk are drawn under a hard per-frame budget.
type PointChunkLodSelector struct {
	cfg       PointChunkConfig
	chunks    map[int]ChunkDesc
	camera    Camera
	hasCamera bool
	last      FramePlan
	hasPlan   bool
	stats     SelectorStats
	mu        sync.Mutex
}

type cameraBasis struct {
	position Vec3
	forward  Vec3
	right    Vec3
	up       Vec3
	tanHalfY float64
	tanHalfX float64
}

type chunkEvaluation struct {
	desc     ChunkDesc
	score    float64
	visible  bool
	distance float64
}

// NewPointChunkLodSelector builds an empty selector that keeps the given
// config.
func NewPointChunkLodSelector(cfg PointChunkConfig) *PointChunkLodSelector {
	return &PointChunkLodSelector{
		cfg:    cfg,
		chunks: make(map[int]ChunkDesc),
	}
}

// ValidatePointChunkConfig checks the frame budget and the minimum chunk
// share.
func ValidatePointChunkConfig(cfg PointChunkConfig) error {
	if cfg.MaxPointsPerFrame <= 0 || cfg.MinPointsPerChunk <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

// Config returns the limits the selector was built with.
func (s *PointChunkLodSelector) Config() PointChunkConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// Configure replaces the limits after validating the new values.
func (s *PointChunkLodSelector) Configure(cfg PointChunkConfig) error {
	if err := ValidatePointChunkConfig(cfg); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
	return nil
}

func validateChunkDesc(desc ChunkDesc) error {
	if desc.ID < 0 ||
		!finiteVec(desc.Center) ||
		!finiteFloat(desc.Radius) || desc.Radius <= 0 ||
		!finiteFloat(desc.Density) || desc.Density <= 0 ||
		len(desc.Points) == 0 {
		return ErrInvalidChunk
	}

	seenPointIDs := make(map[int]struct{}, len(desc.Points))
	for _, point := range desc.Points {
		if _, exists := seenPointIDs[point.ID]; exists {
			return ErrInvalidChunk
		}
		seenPointIDs[point.ID] = struct{}{}
	}
	return nil
}

func cloneChunk(desc ChunkDesc) ChunkDesc {
	cloned := desc
	cloned.Points = append([]Point(nil), desc.Points...)
	return cloned
}

// RegisterChunk adds one chunk and copies its points.
func (s *PointChunkLodSelector) RegisterChunk(desc ChunkDesc) error {
	if err := validateChunkDesc(desc); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.chunks[desc.ID]; exists {
		return ErrChunkExists
	}
	if s.chunks == nil {
		s.chunks = make(map[int]ChunkDesc)
	}
	s.chunks[desc.ID] = cloneChunk(desc)
	s.stats.Chunks = len(s.chunks)
	return nil
}

// RemoveChunk drops one registered chunk.
func (s *PointChunkLodSelector) RemoveChunk(chunkID int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.chunks[chunkID]; !exists {
		return ErrChunkNotFound
	}
	delete(s.chunks, chunkID)
	s.stats.Chunks = len(s.chunks)
	return nil
}

// Chunk returns the registered description of one chunk.
func (s *PointChunkLodSelector) Chunk(chunkID int) (ChunkDesc, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	desc, exists := s.chunks[chunkID]
	if !exists {
		return ChunkDesc{}, false
	}
	return cloneChunk(desc), true
}

// ChunkIDs returns the registered chunk identifiers in ascending order.
func (s *PointChunkLodSelector) ChunkIDs() []int {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]int, 0, len(s.chunks))
	for chunkID := range s.chunks {
		ids = append(ids, chunkID)
	}
	sort.Ints(ids)
	return ids
}

func validateCamera(cam Camera) error {
	if !finiteVec(cam.Forward) || !finiteVec(cam.Up) ||
		cam.Forward.length() == 0 || cam.Up.length() == 0 ||
		cam.Forward.cross(cam.Up).length() == 0 {
		return ErrInvalidCamera
	}
	if !finiteFloat(cam.FOVY) || cam.FOVY <= 0 || cam.FOVY >= math.Pi {
		return ErrInvalidCamera
	}
	if !finiteFloat(cam.Aspect) || cam.Aspect <= 0 {
		return ErrInvalidCamera
	}
	if !finiteFloat(cam.Near) || cam.Near <= 0 {
		return ErrInvalidCamera
	}
	if !finiteFloat(cam.Far) || cam.Far <= cam.Near {
		return ErrInvalidCamera
	}
	return nil
}

func newCameraBasis(cam Camera) cameraBasis {
	forward := cam.Forward.normalized()
	right := forward.cross(cam.Up).normalized()
	up := right.cross(forward).normalized()
	tanHalfY := math.Tan(cam.FOVY / 2)
	return cameraBasis{
		position: cam.Position,
		forward:  forward,
		right:    right,
		up:       up,
		tanHalfY: tanHalfY,
		tanHalfX: tanHalfY * cam.Aspect,
	}
}

func sphereOutsideFrustum(cam Camera, basis cameraBasis, depth, rightCoord, upCoord, radius float64) bool {
	if depth+radius < cam.Near || depth-radius > cam.Far {
		return true
	}

	rightPlane := rightCoord - basis.tanHalfX*depth
	if rightPlane > radius*math.Sqrt(1+basis.tanHalfX*basis.tanHalfX) {
		return true
	}
	leftPlane := -rightCoord - basis.tanHalfX*depth
	if leftPlane > radius*math.Sqrt(1+basis.tanHalfX*basis.tanHalfX) {
		return true
	}

	topPlane := upCoord - basis.tanHalfY*depth
	if topPlane > radius*math.Sqrt(1+basis.tanHalfY*basis.tanHalfY) {
		return true
	}
	bottomPlane := -upCoord - basis.tanHalfY*depth
	if bottomPlane > radius*math.Sqrt(1+basis.tanHalfY*basis.tanHalfY) {
		return true
	}
	return false
}

func evaluateChunk(desc ChunkDesc, cam Camera, basis cameraBasis) chunkEvaluation {
	relative := desc.Center.sub(cam.Position)
	depth := relative.dot(basis.forward)
	rightCoord := relative.dot(basis.right)
	upCoord := relative.dot(basis.up)
	distance := relative.length()

	if sphereOutsideFrustum(cam, basis, depth, rightCoord, upCoord, desc.Radius) {
		return chunkEvaluation{desc: desc, score: 0, visible: false, distance: distance}
	}

	projectionDepth := depth
	if projectionDepth <= 0 || !finiteFloat(projectionDepth) {
		projectionDepth = distance
	}
	if projectionDepth <= 0 {
		projectionDepth = cam.Near
	}

	projectedRadius := desc.Radius / math.Max(projectionDepth, cam.Near) / basis.tanHalfY
	projectedArea := math.Pi * projectedRadius * projectedRadius
	score := projectedArea * desc.Density / math.Max(distance, math.SmallestNonzeroFloat64)

	return chunkEvaluation{
		desc:     desc,
		score:    score,
		visible:  true,
		distance: distance,
	}
}

func samplingStride(pointCount, allocated int) int {
	if allocated <= 0 {
		return 0
	}
	stride := pointCount / allocated
	if stride < 1 {
		return 1
	}
	return stride
}

func samplePointIDs(points []Point, frame uint64, allocated, stride int) []int {
	if allocated <= 0 {
		return []int{}
	}
	if allocated >= len(points) {
		ids := make([]int, len(points))
		for index, point := range points {
			ids[index] = point.ID
		}
		return ids
	}

	phase := int(frame % uint64(stride))
	ids := make([]int, 0, allocated)
	for index := 0; index < allocated; index++ {
		pointIndex := (phase + index*stride) % len(points)
		ids = append(ids, points[pointIndex].ID)
	}
	return ids
}

// SetCamera validates and stores the camera used by subsequent frames.
func (s *PointChunkLodSelector) SetCamera(cam Camera) error {
	if err := validateCamera(cam); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.camera = cam
	s.hasCamera = true
	return nil
}

// PlanFrame scores every chunk and allocates the point budget of one frame.
func (s *PointChunkLodSelector) PlanFrame(frame uint64, budget int) (FramePlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasCamera {
		return FramePlan{}, ErrNoCamera
	}
	if budget <= 0 || budget > s.cfg.MaxPointsPerFrame {
		return FramePlan{}, ErrInvalidBudget
	}

	basis := newCameraBasis(s.camera)
	evaluations := make([]chunkEvaluation, 0, len(s.chunks))
	for _, desc := range s.chunks {
		evaluations = append(evaluations, evaluateChunk(desc, s.camera, basis))
	}
	sort.Slice(evaluations, func(i, j int) bool {
		if evaluations[i].score != evaluations[j].score {
			return evaluations[i].score > evaluations[j].score
		}
		return evaluations[i].desc.ID < evaluations[j].desc.ID
	})

	plan := FramePlan{
		Frame:       frame,
		Budget:      budget,
		Allocations: make([]ChunkAllocation, 0, len(evaluations)),
		sampled:     make(map[int][]int, len(evaluations)),
	}

	remaining := budget
	allocatedTotal := 0
	budgetSkippedChunks := 0

	for _, evaluation := range evaluations {
		desc := evaluation.desc
		allocation := ChunkAllocation{
			ChunkID: desc.ID,
			Score:   evaluation.score,
			Visible: evaluation.visible,
		}

		if !evaluation.visible {
			allocation.Skipped = true
			plan.Allocations = append(plan.Allocations, allocation)
			continue
		}

		if remaining < s.cfg.MinPointsPerChunk {
			allocation.Skipped = true
			plan.Allocations = append(plan.Allocations, allocation)
			budgetSkippedChunks++
			continue
		}

		allocated := remaining
		if allocated > len(desc.Points) {
			allocated = len(desc.Points)
		}

		stride := samplingStride(len(desc.Points), allocated)
		sampledIDs := samplePointIDs(desc.Points, frame, allocated, stride)

		allocation.Allocated = allocated
		allocation.Stride = stride
		allocation.Skipped = false
		plan.Allocations = append(plan.Allocations, allocation)
		plan.sampled[desc.ID] = sampledIDs

		remaining -= allocated
		allocatedTotal += allocated
	}

	plan.AllocatedTotal = allocatedTotal
	s.last = plan
	s.hasPlan = true

	s.stats.Frames++
	s.stats.Chunks = len(s.chunks)
	s.stats.SampledPoints += allocatedTotal
	s.stats.BudgetSkipped += budgetSkippedChunks

	return plan, nil
}

// Allocation returns the decision of one chunk in the last frame plan.
func (s *PointChunkLodSelector) Allocation(chunkID int) (ChunkAllocation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasPlan {
		return ChunkAllocation{}, false
	}
	for _, allocation := range s.last.Allocations {
		if allocation.ChunkID == chunkID {
			return allocation, true
		}
	}
	return ChunkAllocation{}, false
}

// SampledPointIDs returns the point identifiers selected for one chunk in the
// last frame plan.
func (s *PointChunkLodSelector) SampledPointIDs(chunkID int) ([]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.hasPlan {
		return nil, ErrNoPlan
	}

	ids, exists := s.last.sampled[chunkID]
	if exists {
		return append([]int(nil), ids...), nil
	}
	if _, registered := s.chunks[chunkID]; registered {
		return []int{}, nil
	}
	return nil, ErrChunkNotFound
}

// Stats reports the accumulated selector counters.
func (s *PointChunkLodSelector) Stats() SelectorStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// Reset clears chunks, camera, frame plan and counters.
func (s *PointChunkLodSelector) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.chunks = make(map[int]ChunkDesc)
	s.camera = Camera{}
	s.hasCamera = false
	s.last = FramePlan{}
	s.hasPlan = false
	s.stats = SelectorStats{}
	return nil
}

// Snapshot exports the config, chunks, camera, last plan and counters.
func (s *PointChunkLodSelector) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := selectorSnapshot{
		Kind:      snapshotKind,
		Version:   snapshotVersion,
		Config:    s.cfg,
		Chunks:    make([]ChunkDesc, 0, len(s.chunks)),
		Camera:    s.camera,
		HasCamera: s.hasCamera,
		Stats:     s.stats,
	}

	ids := make([]int, 0, len(s.chunks))
	for chunkID := range s.chunks {
		ids = append(ids, chunkID)
	}
	sort.Ints(ids)
	for _, chunkID := range ids {
		snapshot.Chunks = append(snapshot.Chunks, cloneChunk(s.chunks[chunkID]))
	}

	if s.hasPlan {
		planSnapshotData := &planSnapshot{
			Frame:          s.last.Frame,
			Budget:         s.last.Budget,
			AllocatedTotal: s.last.AllocatedTotal,
			Allocations:    append([]ChunkAllocation(nil), s.last.Allocations...),
			Sampled:        make(map[int][]int, len(s.last.sampled)),
		}
		for chunkID, ids := range s.last.sampled {
			planSnapshotData.Sampled[chunkID] = append([]int(nil), ids...)
		}
		snapshot.Plan = planSnapshotData
	}

	return json.Marshal(snapshot)
}

func decodeSelectorSnapshot(data []byte) (selectorSnapshot, error) {
	var snapshot selectorSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return selectorSnapshot{}, ErrBadSnapshot
	}

	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return selectorSnapshot{}, ErrBadSnapshot
	}
	if snapshot.Kind != snapshotKind || snapshot.Version != snapshotVersion {
		return selectorSnapshot{}, ErrBadSnapshot
	}
	return snapshot, nil
}

func sameInts(left, right []int) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func buildRestoredState(snapshot selectorSnapshot) (map[int]ChunkDesc, FramePlan, error) {
	if err := ValidatePointChunkConfig(snapshot.Config); err != nil {
		return nil, FramePlan{}, ErrBadSnapshot
	}
	if snapshot.Stats.Frames < 0 || snapshot.Stats.Chunks < 0 ||
		snapshot.Stats.SampledPoints < 0 || snapshot.Stats.BudgetSkipped < 0 {
		return nil, FramePlan{}, ErrBadSnapshot
	}
	if snapshot.HasCamera && validateCamera(snapshot.Camera) != nil {
		return nil, FramePlan{}, ErrBadSnapshot
	}

	chunks := make(map[int]ChunkDesc, len(snapshot.Chunks))
	for _, desc := range snapshot.Chunks {
		if validateChunkDesc(desc) != nil {
			return nil, FramePlan{}, ErrBadSnapshot
		}
		if _, exists := chunks[desc.ID]; exists {
			return nil, FramePlan{}, ErrBadSnapshot
		}
		chunks[desc.ID] = cloneChunk(desc)
	}

	plan := FramePlan{}
	if snapshot.Plan == nil {
		return chunks, plan, nil
	}

	planData := snapshot.Plan
	if planData.Budget <= 0 || planData.Budget > snapshot.Config.MaxPointsPerFrame || planData.AllocatedTotal < 0 {
		return nil, FramePlan{}, ErrBadSnapshot
	}

	allocations := make([]ChunkAllocation, 0, len(planData.Allocations))
	allocationsByID := make(map[int]ChunkAllocation, len(planData.Allocations))
	allocatedTotal := 0
	for _, allocation := range planData.Allocations {
		if _, exists := chunks[allocation.ChunkID]; !exists {
			return nil, FramePlan{}, ErrBadSnapshot
		}
		if _, exists := allocationsByID[allocation.ChunkID]; exists {
			return nil, FramePlan{}, ErrBadSnapshot
		}
		if allocation.Allocated < 0 || allocation.Stride < 0 || allocation.Score < 0 || !finiteFloat(allocation.Score) {
			return nil, FramePlan{}, ErrBadSnapshot
		}
		allocationsByID[allocation.ChunkID] = allocation
		allocations = append(allocations, allocation)
		allocatedTotal += allocation.Allocated
	}
	if allocatedTotal != planData.AllocatedTotal {
		return nil, FramePlan{}, ErrBadSnapshot
	}

	sampled := make(map[int][]int, len(planData.Sampled))
	for chunkID, ids := range planData.Sampled {
		desc, exists := chunks[chunkID]
		if !exists {
			return nil, FramePlan{}, ErrBadSnapshot
		}
		allocation, exists := allocationsByID[chunkID]
		if !exists || allocation.Allocated <= 0 || len(ids) != allocation.Allocated {
			return nil, FramePlan{}, ErrBadSnapshot
		}

		pointIDs := make(map[int]struct{}, len(desc.Points))
		for _, point := range desc.Points {
			pointIDs[point.ID] = struct{}{}
		}
		for _, pointID := range ids {
			if _, exists := pointIDs[pointID]; !exists {
				return nil, FramePlan{}, ErrBadSnapshot
			}
		}

		expectedStride := samplingStride(len(desc.Points), allocation.Allocated)
		if allocation.Stride != expectedStride {
			return nil, FramePlan{}, ErrBadSnapshot
		}
		expectedIDs := samplePointIDs(desc.Points, planData.Frame, allocation.Allocated, expectedStride)
		if !sameInts(ids, expectedIDs) {
			return nil, FramePlan{}, ErrBadSnapshot
		}
		sampled[chunkID] = append([]int(nil), ids...)
	}

	for chunkID, allocation := range allocationsByID {
		if allocation.Allocated > 0 {
			ids, exists := planData.Sampled[chunkID]
			if !exists || len(ids) != allocation.Allocated {
				return nil, FramePlan{}, ErrBadSnapshot
			}
		}
	}

	plan = FramePlan{
		Frame:          planData.Frame,
		Budget:         planData.Budget,
		AllocatedTotal: planData.AllocatedTotal,
		Allocations:    append([]ChunkAllocation(nil), allocations...),
		sampled:        sampled,
	}
	return chunks, plan, nil
}

// Restore replaces the selector state from a snapshot.
func (s *PointChunkLodSelector) Restore(data []byte) error {
	snapshot, err := decodeSelectorSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	chunks, plan, err := buildRestoredState(snapshot)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.cfg = snapshot.Config
	s.chunks = chunks
	s.camera = snapshot.Camera
	s.hasCamera = snapshot.HasCamera
	s.stats = snapshot.Stats
	s.stats.Chunks = len(chunks)
	s.last = plan
	s.hasPlan = snapshot.Plan != nil
	return nil
}

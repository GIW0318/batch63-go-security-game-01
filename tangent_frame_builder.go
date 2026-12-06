package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"sync"
)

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

type tangentAccum struct {
	Tangent          Vec3
	HandednessWeight float64
	Weight           float64
}

type groupState struct {
	vertices map[int]struct{}
	accum    map[int]tangentAccum
}

type frameKey struct {
	Vertex int
	Group  GroupKey
}

// TangentFrameBuilder owns the vertex table, the triangle table and the
// per-group tangent frames.
type TangentFrameBuilder struct {
	cfg TangentConfig
	mu  sync.Mutex

	vertices    map[int]VertexInput
	triangles   map[int]TriangleInput
	triangleIDs []int
	groups      map[GroupKey]*groupState
	frames      map[frameKey]TangentFrame
	pending     map[frameKey]struct{}
	cursor      int
	closed      bool
}

// NewTangentFrameBuilder builds an empty builder with the given bounds.
func NewTangentFrameBuilder(cfg TangentConfig) *TangentFrameBuilder {
	return &TangentFrameBuilder{
		cfg:       cfg,
		vertices:  make(map[int]VertexInput),
		triangles: make(map[int]TriangleInput),
		groups:    make(map[GroupKey]*groupState),
		frames:    make(map[frameKey]TangentFrame),
		pending:   make(map[frameKey]struct{}),
	}
}

// Config returns the bounds the builder was created with.
func (b *TangentFrameBuilder) Config() TangentConfig {
	return b.cfg
}

// RegisterVertex adds one vertex. It is rejected once a rebuild has started.
func (b *TangentFrameBuilder) RegisterVertex(v VertexInput) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()

	if b.closed {
		return ErrRebuildClosed
	}
	if v.ID < 0 {
		return ErrInvalidInput
	}
	if _, exists := b.vertices[v.ID]; exists {
		return ErrDuplicateVertex
	}
	if !vec3Finite(v.Position) || !normalUsable(v.Normal) {
		return ErrInvalidInput
	}
	b.vertices[v.ID] = v
	return nil
}

// RegisterTriangle adds one triangle. It is rejected once a rebuild has
// started.
func (b *TangentFrameBuilder) RegisterTriangle(t TriangleInput) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()

	if b.closed {
		return ErrRebuildClosed
	}
	if t.ID < 0 {
		return ErrInvalidInput
	}
	if _, exists := b.triangles[t.ID]; exists {
		return ErrDuplicateTriangle
	}
	if _, exists := b.vertices[t.A]; !exists {
		return ErrUnknownVertex
	}
	if _, exists := b.vertices[t.B]; !exists {
		return ErrUnknownVertex
	}
	if _, exists := b.vertices[t.C]; !exists {
		return ErrUnknownVertex
	}
	if !vec2Finite(t.UA) || !vec2Finite(t.UB) || !vec2Finite(t.UC) {
		return ErrInvalidInput
	}

	b.triangles[t.ID] = t
	pos := sort.SearchInts(b.triangleIDs, t.ID)
	b.triangleIDs = append(b.triangleIDs, 0)
	copy(b.triangleIDs[pos+1:], b.triangleIDs[pos:])
	b.triangleIDs[pos] = t.ID
	return nil
}

// Rebuild accumulates pending triangles and commits vertex frames up to the
// configured bounds.
func (b *TangentFrameBuilder) Rebuild() (RebuildReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()

	b.closed = true
	processed := 0
	skipped := 0
	maxTriangles := b.cfg.MaxTrianglesPerRebuild

	for b.cursor < len(b.triangleIDs) {
		if maxTriangles > 0 && processed >= maxTriangles {
			break
		}
		t := b.triangles[b.triangleIDs[b.cursor]]
		b.cursor++
		processed++
		if !b.accumulateTriangleLocked(t) {
			skipped++
		}
	}

	maxVertices := b.cfg.MaxVerticesPerRebuild
	committed := 0
	if len(b.pending) != 0 {
		keys := b.sortedPendingKeysLocked()
		for _, key := range keys {
			if maxVertices > 0 && committed >= maxVertices {
				break
			}
			frame, ok := b.frameForKeyLocked(key)
			if !ok {
				delete(b.pending, key)
				continue
			}
			b.frames[key] = frame
			delete(b.pending, key)
			committed++
		}
	}

	pendingTriangles := len(b.triangleIDs) - b.cursor
	complete := pendingTriangles == 0 && len(b.pending) == 0
	return RebuildReport{
		ProcessedTriangles: processed,
		SkippedTriangles:   skipped,
		PendingTriangles:   pendingTriangles,
		CommittedFrames:    committed,
		StaleFrames:        len(b.pending),
		Complete:           complete,
	}, nil
}

// Frame returns the committed frame of one vertex inside one group.
func (b *TangentFrameBuilder) Frame(vertex int, group GroupKey) (TangentFrame, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()

	frame, ok := b.frames[frameKey{Vertex: vertex, Group: group}]
	return frame, ok
}

// Frames returns every committed frame ordered by group and vertex.
func (b *TangentFrameBuilder) Frames() []TangentFrame {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()

	keys := b.sortedFrameKeysLocked()
	out := make([]TangentFrame, 0, len(keys))
	for _, key := range keys {
		out = append(out, b.frames[key])
	}
	return out
}

// PendingTriangles returns the number of registered triangles not yet
// processed.
func (b *TangentFrameBuilder) PendingTriangles() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()
	return len(b.triangleIDs) - b.cursor
}

// Stats reports registered counts and rebuild progress.
func (b *TangentFrameBuilder) Stats() TangentStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()

	return TangentStats{
		Vertices:           len(b.vertices),
		Triangles:          len(b.triangles),
		Groups:             len(b.groups),
		ProcessedTriangles: b.cursor,
		PendingTriangles:   len(b.triangleIDs) - b.cursor,
		CommittedFrames:    len(b.frames),
	}
}

const (
	snapshotMagic   = "gsb.tangent-frame-builder"
	snapshotVersion = 1
)

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotVertex struct {
	ID       int  `json:"id"`
	Position Vec3 `json:"position"`
	Normal   Vec3 `json:"normal"`
}

type snapshotAccum struct {
	Vertex           int     `json:"vertex"`
	Tangent          Vec3    `json:"tangent"`
	HandednessWeight float64 `json:"handedness_weight"`
	Weight           float64 `json:"weight"`
}

type snapshotGroup struct {
	Key      GroupKey        `json:"key"`
	Vertices []int           `json:"vertices"`
	Accum    []snapshotAccum `json:"accum"`
}

type snapshotFrameKey struct {
	Vertex int      `json:"vertex"`
	Group  GroupKey `json:"group"`
}

type snapshotState struct {
	Vertices  []snapshotVertex   `json:"vertices"`
	Triangles []TriangleInput    `json:"triangles"`
	Groups    []snapshotGroup    `json:"groups"`
	Frames    []TangentFrame     `json:"frames"`
	Pending   []snapshotFrameKey `json:"pending"`
	Cursor    int                `json:"cursor"`
	Closed    bool               `json:"closed"`
}

// Snapshot exports vertices, triangles, accumulation state and the rebuild
// cursor.
func (b *TangentFrameBuilder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureLocked()

	state := b.snapshotStateLocked()
	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  payload,
	}
	return json.Marshal(envelope)
}

// Restore replaces the builder state from a snapshot.
func (b *TangentFrameBuilder) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if envelope.Checksum != hex.EncodeToString(sum[:]) {
		return ErrBadSnapshot
	}

	dec := json.NewDecoder(bytes.NewReader(envelope.Payload))
	dec.DisallowUnknownFields()
	var state snapshotState
	if err := dec.Decode(&state); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}

	next, err := buildRestoredState(state)
	if err != nil {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.vertices = next.vertices
	b.triangles = next.triangles
	b.triangleIDs = next.triangleIDs
	b.groups = next.groups
	b.frames = next.frames
	b.pending = next.pending
	b.cursor = next.cursor
	b.closed = next.closed
	return nil
}

// Reset drops every registered vertex, triangle and frame.
func (b *TangentFrameBuilder) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.vertices = make(map[int]VertexInput)
	b.triangles = make(map[int]TriangleInput)
	b.triangleIDs = nil
	b.groups = make(map[GroupKey]*groupState)
	b.frames = make(map[frameKey]TangentFrame)
	b.pending = make(map[frameKey]struct{})
	b.cursor = 0
	b.closed = false
}

func (b *TangentFrameBuilder) ensureLocked() {
	if b.vertices == nil {
		b.vertices = make(map[int]VertexInput)
	}
	if b.triangles == nil {
		b.triangles = make(map[int]TriangleInput)
	}
	if b.groups == nil {
		b.groups = make(map[GroupKey]*groupState)
	}
	if b.frames == nil {
		b.frames = make(map[frameKey]TangentFrame)
	}
	if b.pending == nil {
		b.pending = make(map[frameKey]struct{})
	}
}

func (b *TangentFrameBuilder) accumulateTriangleLocked(t TriangleInput) bool {
	key := GroupKey{Island: t.Island, SmoothGroup: t.SmoothGroup}
	group := b.groups[key]
	if group == nil {
		group = &groupState{
			vertices: make(map[int]struct{}),
			accum:    make(map[int]tangentAccum),
		}
		b.groups[key] = group
	}

	vertices := [...]int{t.A, t.B, t.C}
	for _, vertex := range vertices {
		if _, exists := group.vertices[vertex]; exists {
			continue
		}
		group.vertices[vertex] = struct{}{}
		b.markFramePendingLocked(frameKey{Vertex: vertex, Group: key})
	}

	du1 := Vec2{U: t.UB.U - t.UA.U, V: t.UB.V - t.UA.V}
	du2 := Vec2{U: t.UC.U - t.UA.U, V: t.UC.V - t.UA.V}
	det := du1.U*du2.V - du1.V*du2.U
	if det == 0 {
		return false
	}

	p0 := b.vertices[t.A].Position
	p1 := b.vertices[t.B].Position
	p2 := b.vertices[t.C].Position
	e1 := subVec3(p1, p0)
	e2 := subVec3(p2, p0)
	area := triangleArea(e1, e2)
	if area == 0 {
		return true
	}

	dir, ok := triangleTangentDirection(e1, e2, du1, du2, det)
	if !ok {
		return true
	}

	handednessSign := 1.0
	if det < 0 {
		handednessSign = -1.0
	}
	contribution := scaleVec3(dir, area)
	for _, vertex := range vertices {
		acc := group.accum[vertex]
		acc.Tangent = addVec3(acc.Tangent, contribution)
		acc.HandednessWeight += handednessSign * area
		acc.Weight += area
		group.accum[vertex] = acc
		b.markFramePendingLocked(frameKey{Vertex: vertex, Group: key})
	}
	return true
}

func (b *TangentFrameBuilder) markFramePendingLocked(key frameKey) {
	b.pending[key] = struct{}{}
	if frame, exists := b.frames[key]; exists && frame.Updated {
		frame.Updated = false
		b.frames[key] = frame
	}
}

func (b *TangentFrameBuilder) frameForKeyLocked(key frameKey) (TangentFrame, bool) {
	vertex, exists := b.vertices[key.Vertex]
	if !exists {
		return TangentFrame{}, false
	}
	normal, ok := normalizeVec3(vertex.Normal)
	if !ok {
		return TangentFrame{}, false
	}

	var acc tangentAccum
	if group := b.groups[key.Group]; group != nil {
		acc = group.accum[key.Vertex]
	}

	tangent := Vec3{}
	handedness := 1.0
	if acc.Weight != 0 {
		candidate := subVec3(acc.Tangent, scaleVec3(normal, dotVec3(acc.Tangent, normal)))
		if t, ok := normalizeVec3(candidate); ok {
			tangent = t
			if acc.HandednessWeight < 0 {
				handedness = -1
			}
		}
	}
	if tangent == (Vec3{}) {
		tangent = fallbackTangent(normal)
		handedness = 1
	}

	bitangent := scaleVec3(crossVec3(normal, tangent), handedness)
	return TangentFrame{
		Vertex:     key.Vertex,
		Group:      key.Group,
		Tangent:    tangent,
		Bitangent:  bitangent,
		Handedness: handedness,
		Updated:    true,
	}, true
}

func (b *TangentFrameBuilder) sortedPendingKeysLocked() []frameKey {
	keys := make([]frameKey, 0, len(b.pending))
	for key := range b.pending {
		keys = append(keys, key)
	}
	sortFrameKeys(keys)
	return keys
}

func (b *TangentFrameBuilder) sortedFrameKeysLocked() []frameKey {
	keys := make([]frameKey, 0, len(b.frames))
	for key := range b.frames {
		keys = append(keys, key)
	}
	sortFrameKeys(keys)
	return keys
}

func sortFrameKeys(keys []frameKey) {
	sort.Slice(keys, func(i, j int) bool {
		a, z := keys[i], keys[j]
		if a.Group.Island != z.Group.Island {
			return a.Group.Island < z.Group.Island
		}
		if a.Group.SmoothGroup != z.Group.SmoothGroup {
			return a.Group.SmoothGroup < z.Group.SmoothGroup
		}
		return a.Vertex < z.Vertex
	})
}

func (b *TangentFrameBuilder) snapshotStateLocked() snapshotState {
	state := snapshotState{
		Cursor: b.cursor,
		Closed: b.closed,
	}

	vertexIDs := make([]int, 0, len(b.vertices))
	for id := range b.vertices {
		vertexIDs = append(vertexIDs, id)
	}
	sort.Ints(vertexIDs)
	state.Vertices = make([]snapshotVertex, 0, len(vertexIDs))
	for _, id := range vertexIDs {
		vertex := b.vertices[id]
		state.Vertices = append(state.Vertices, snapshotVertex{
			ID:       id,
			Position: vertex.Position,
			Normal:   vertex.Normal,
		})
	}

	state.Triangles = make([]TriangleInput, 0, len(b.triangles))
	for _, id := range b.triangleIDs {
		state.Triangles = append(state.Triangles, b.triangles[id])
	}

	groupKeys := make([]GroupKey, 0, len(b.groups))
	for key := range b.groups {
		groupKeys = append(groupKeys, key)
	}
	sortGroupKeys(groupKeys)
	state.Groups = make([]snapshotGroup, 0, len(groupKeys))
	for _, key := range groupKeys {
		group := b.groups[key]
		groupVertices := make([]int, 0, len(group.vertices))
		for vertex := range group.vertices {
			groupVertices = append(groupVertices, vertex)
		}
		sort.Ints(groupVertices)
		accum := make([]snapshotAccum, 0, len(group.accum))
		for vertex, value := range group.accum {
			accum = append(accum, snapshotAccum{
				Vertex:           vertex,
				Tangent:          value.Tangent,
				HandednessWeight: value.HandednessWeight,
				Weight:           value.Weight,
			})
		}
		sort.Slice(accum, func(i, j int) bool { return accum[i].Vertex < accum[j].Vertex })
		state.Groups = append(state.Groups, snapshotGroup{
			Key:      key,
			Vertices: groupVertices,
			Accum:    accum,
		})
	}

	state.Frames = make([]TangentFrame, 0, len(b.frames))
	for _, key := range b.sortedFrameKeysLocked() {
		state.Frames = append(state.Frames, b.frames[key])
	}

	state.Pending = make([]snapshotFrameKey, 0, len(b.pending))
	for _, key := range b.sortedPendingKeysLocked() {
		state.Pending = append(state.Pending, snapshotFrameKey{Vertex: key.Vertex, Group: key.Group})
	}
	return state
}

type restoredState struct {
	vertices    map[int]VertexInput
	triangles   map[int]TriangleInput
	triangleIDs []int
	groups      map[GroupKey]*groupState
	frames      map[frameKey]TangentFrame
	pending     map[frameKey]struct{}
	cursor      int
	closed      bool
}

func buildRestoredState(state snapshotState) (restoredState, error) {
	next := restoredState{
		vertices:  make(map[int]VertexInput, len(state.Vertices)),
		triangles: make(map[int]TriangleInput, len(state.Triangles)),
		groups:    make(map[GroupKey]*groupState, len(state.Groups)),
		frames:    make(map[frameKey]TangentFrame, len(state.Frames)),
		pending:   make(map[frameKey]struct{}, len(state.Pending)),
		cursor:    state.Cursor,
		closed:    state.Closed,
	}

	for _, vertex := range state.Vertices {
		input := VertexInput{ID: vertex.ID, Position: vertex.Position, Normal: vertex.Normal}
		if input.ID < 0 || !vec3Finite(input.Position) || !normalUsable(input.Normal) {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := next.vertices[input.ID]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		next.vertices[input.ID] = input
	}

	next.triangleIDs = make([]int, 0, len(state.Triangles))
	for _, triangle := range state.Triangles {
		if triangle.ID < 0 {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := next.triangles[triangle.ID]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := next.vertices[triangle.A]; !exists {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := next.vertices[triangle.B]; !exists {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := next.vertices[triangle.C]; !exists {
			return restoredState{}, ErrBadSnapshot
		}
		if !vec2Finite(triangle.UA) || !vec2Finite(triangle.UB) || !vec2Finite(triangle.UC) {
			return restoredState{}, ErrBadSnapshot
		}
		next.triangles[triangle.ID] = triangle
		next.triangleIDs = append(next.triangleIDs, triangle.ID)
	}
	sort.Ints(next.triangleIDs)

	for _, group := range state.Groups {
		if _, exists := next.groups[group.Key]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		groupState := &groupState{
			vertices: make(map[int]struct{}, len(group.Vertices)),
			accum:    make(map[int]tangentAccum, len(group.Accum)),
		}
		for _, vertex := range group.Vertices {
			if _, exists := next.vertices[vertex]; !exists {
				return restoredState{}, ErrBadSnapshot
			}
			if _, exists := groupState.vertices[vertex]; exists {
				return restoredState{}, ErrBadSnapshot
			}
			groupState.vertices[vertex] = struct{}{}
		}
		for _, accum := range group.Accum {
			if _, exists := groupState.vertices[accum.Vertex]; !exists {
				return restoredState{}, ErrBadSnapshot
			}
			if _, exists := groupState.accum[accum.Vertex]; exists {
				return restoredState{}, ErrBadSnapshot
			}
			if !vec3Finite(accum.Tangent) || !finiteFloat(accum.HandednessWeight) || !finiteFloat(accum.Weight) {
				return restoredState{}, ErrBadSnapshot
			}
			groupState.accum[accum.Vertex] = tangentAccum{
				Tangent:          accum.Tangent,
				HandednessWeight: accum.HandednessWeight,
				Weight:           accum.Weight,
			}
		}
		next.groups[group.Key] = groupState
	}

	for _, frame := range state.Frames {
		group, exists := next.groups[frame.Group]
		if !exists {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := group.vertices[frame.Vertex]; !exists {
			return restoredState{}, ErrBadSnapshot
		}
		key := frameKey{Vertex: frame.Vertex, Group: frame.Group}
		if _, exists := next.frames[key]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		if !vec3Finite(frame.Tangent) || !vec3Finite(frame.Bitangent) || !finiteFloat(frame.Handedness) {
			return restoredState{}, ErrBadSnapshot
		}
		next.frames[key] = frame
	}

	for _, pending := range state.Pending {
		group, exists := next.groups[pending.Group]
		if !exists {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := group.vertices[pending.Vertex]; !exists {
			return restoredState{}, ErrBadSnapshot
		}
		key := frameKey{Vertex: pending.Vertex, Group: pending.Group}
		if _, exists := next.pending[key]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		next.pending[key] = struct{}{}
	}

	if next.cursor < 0 || next.cursor > len(next.triangleIDs) {
		return restoredState{}, ErrBadSnapshot
	}
	return next, nil
}

func sortGroupKeys(keys []GroupKey) {
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Island != keys[j].Island {
			return keys[i].Island < keys[j].Island
		}
		return keys[i].SmoothGroup < keys[j].SmoothGroup
	})
}

func finiteFloat(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func vec3Finite(v Vec3) bool {
	return finiteFloat(v.X) && finiteFloat(v.Y) && finiteFloat(v.Z)
}

func vec2Finite(v Vec2) bool {
	return finiteFloat(v.U) && finiteFloat(v.V)
}

func normalUsable(v Vec3) bool {
	if !vec3Finite(v) {
		return false
	}
	return math.Abs(v.X) != 0 || math.Abs(v.Y) != 0 || math.Abs(v.Z) != 0
}

func vec3MaxAbs(v Vec3) float64 {
	return math.Max(math.Abs(v.X), math.Max(math.Abs(v.Y), math.Abs(v.Z)))
}

func normalizeVec3(v Vec3) (Vec3, bool) {
	scale := vec3MaxAbs(v)
	if scale == 0 || !finiteFloat(scale) {
		return Vec3{}, false
	}
	x, y, z := v.X/scale, v.Y/scale, v.Z/scale
	length := math.Sqrt(x*x + y*y + z*z)
	if length == 0 || !finiteFloat(length) {
		return Vec3{}, false
	}
	return Vec3{X: x / length, Y: y / length, Z: z / length}, true
}

func subVec3(a, b Vec3) Vec3 {
	return Vec3{X: a.X - b.X, Y: a.Y - b.Y, Z: a.Z - b.Z}
}

func addVec3(a, b Vec3) Vec3 {
	return Vec3{X: a.X + b.X, Y: a.Y + b.Y, Z: a.Z + b.Z}
}

func scaleVec3(v Vec3, scale float64) Vec3 {
	return Vec3{X: v.X * scale, Y: v.Y * scale, Z: v.Z * scale}
}

func dotVec3(a, b Vec3) float64 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

func crossVec3(a, b Vec3) Vec3 {
	return Vec3{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

func triangleTangentDirection(e1, e2 Vec3, du1, du2 Vec2, det float64) (Vec3, bool) {
	edgeScale := math.Max(vec3MaxAbs(e1), vec3MaxAbs(e2))
	if edgeScale == 0 {
		return Vec3{}, false
	}
	uvScale := math.Max(
		math.Max(math.Abs(du1.U), math.Abs(du1.V)),
		math.Max(math.Abs(du2.U), math.Abs(du2.V)),
	)
	if uvScale == 0 {
		return Vec3{}, false
	}

	e1 = scaleVec3(e1, 1/edgeScale)
	e2 = scaleVec3(e2, 1/edgeScale)
	du1 = Vec2{U: du1.U / uvScale, V: du1.V / uvScale}
	du2 = Vec2{U: du2.U / uvScale, V: du2.V / uvScale}

	numerator := Vec3{
		X: e1.X*du2.V - e2.X*du1.V,
		Y: e1.Y*du2.V - e2.Y*du1.V,
		Z: e1.Z*du2.V - e2.Z*du1.V,
	}
	if det < 0 {
		numerator = scaleVec3(numerator, -1)
	}
	return normalizeVec3(numerator)
}

func triangleArea(e1, e2 Vec3) float64 {
	edgeScale := math.Max(vec3MaxAbs(e1), vec3MaxAbs(e2))
	if edgeScale == 0 {
		return 0
	}
	cross := crossVec3(scaleVec3(e1, 1/edgeScale), scaleVec3(e2, 1/edgeScale))
	relativeArea := math.Sqrt(dotVec3(cross, cross))
	area := 0.5 * relativeArea * edgeScale * edgeScale
	if math.IsInf(area, 1) {
		return math.MaxFloat64
	}
	return area
}

func fallbackTangent(normal Vec3) Vec3 {
	ax, ay, az := math.Abs(normal.X), math.Abs(normal.Y), math.Abs(normal.Z)
	reference := Vec3{X: 1}
	if ax <= ay && ax <= az {
		reference = Vec3{X: 1}
	} else if ay <= az {
		reference = Vec3{Y: 1}
	} else {
		reference = Vec3{Z: 1}
	}

	candidate := subVec3(reference, scaleVec3(normal, dotVec3(reference, normal)))
	if tangent, ok := normalizeVec3(candidate); ok {
		return tangent
	}
	for _, axis := range [...]Vec3{{X: 1}, {Y: 1}, {Z: 1}} {
		candidate = subVec3(axis, scaleVec3(normal, dotVec3(axis, normal)))
		if tangent, ok := normalizeVec3(candidate); ok && tangent != (Vec3{}) {
			return tangent
		}
	}
	return Vec3{X: 1}
}

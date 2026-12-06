package task

import (
	"encoding/json"
	"errors"
	"hash/crc32"
	"sort"
	"sync"
)

const (
	maxStencilWidth = 64
	snapshotMagic   = "gsb/batch63-go-game-render-09/stencil-snapshot"
	snapshotVersion = 1
)

// Errors reported while reserving stencil bit planes.
var (
	ErrInvalidConfig       = errors.New("invalid stencil config")
	ErrInvalidRequest      = errors.New("invalid effect request")
	ErrEffectExists        = errors.New("effect already reserved")
	ErrEffectNotFound      = errors.New("effect not found")
	ErrNoContiguousSegment = errors.New("no contiguous stencil segment")
	ErrInvalidFrame        = errors.New("invalid frame number")
	ErrBadSnapshot         = errors.New("malformed stencil allocator snapshot")
)

// StencilConfig carries the fixed stencil bit plane width.
type StencilConfig struct {
	Width int
}

// EffectRequest asks for a contiguous run of stencil bit planes.
type EffectRequest struct {
	EffectID     string
	Width        int
	Priority     int
	Preemptible  bool
	Persistent   bool
	RestoreValue uint64
}

// EffectSegment is one active effect and the bit planes it owns.
type EffectSegment struct {
	EffectID     string
	Start        int
	Width        int
	Priority     int
	Preemptible  bool
	Persistent   bool
	Mask         uint64
	RestoreValue uint64
}

// ReclaimResult reports which effects were reclaimed and which were kept at
// the end of a frame.
type ReclaimResult struct {
	Reclaimed []string
	Kept      []string
}

// AllocatorStats reports the work accumulated by the allocator.
type AllocatorStats struct {
	Effects     int
	Preemptions int
	Reclaimed   int
	Rejected    int
	Frame       int
}

// StencilBitAllocator hands out contiguous stencil bit planes to effects.
type StencilBitAllocator struct {
	cfg          StencilConfig
	segments     map[string]EffectSegment
	currentFrame int
	hasFrame     bool
	stats        AllocatorStats
	mu           sync.Mutex
}

type allocationPlan struct {
	start   int
	victims []EffectSegment
}

type snapshotEnvelope struct {
	Magic   string          `json:"magic"`
	Version int             `json:"version"`
	Payload json.RawMessage `json:"payload"`
	CRC32   uint32          `json:"crc32"`
}

type snapshotPayload struct {
	Config   StencilConfig   `json:"config"`
	Frame    int             `json:"frame"`
	HasFrame bool            `json:"has_frame"`
	Stats    AllocatorStats  `json:"stats"`
	Segments []EffectSegment `json:"segments"`
}

// NewStencilBitAllocator builds an empty allocator with the given width.
func NewStencilBitAllocator(cfg StencilConfig) *StencilBitAllocator {
	return &StencilBitAllocator{
		cfg:      cfg,
		segments: make(map[string]EffectSegment),
	}
}

// ValidateStencilConfig checks that the bit plane width is representable.
func ValidateStencilConfig(cfg StencilConfig) error {
	if cfg.Width <= 0 || cfg.Width > maxStencilWidth {
		return ErrInvalidConfig
	}
	return nil
}

// Config returns the width the allocator was built with.
func (a *StencilBitAllocator) Config() StencilConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Reserve tries to hand one contiguous run of bit planes to an effect.
func (a *StencilBitAllocator) Reserve(req EffectRequest) (EffectSegment, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.segments == nil {
		a.segments = make(map[string]EffectSegment)
	}
	if err := ValidateStencilConfig(a.cfg); err != nil {
		return EffectSegment{}, err
	}
	if req.EffectID == "" || req.Width < 0 || req.Width > a.cfg.Width {
		return EffectSegment{}, ErrInvalidRequest
	}
	if _, exists := a.segments[req.EffectID]; exists {
		return EffectSegment{}, ErrEffectExists
	}

	if req.Width == 0 {
		segment := newEffectSegment(req, 0)
		a.commitSegmentLocked(segment, nil)
		return segment, nil
	}

	plan, err := a.planAllocationLocked(req)
	if err != nil {
		a.stats.Rejected++
		return EffectSegment{}, err
	}

	segment := newEffectSegment(req, plan.start)
	a.commitSegmentLocked(segment, plan.victims)
	a.stats.Preemptions += len(plan.victims)
	return segment, nil
}

// Release frees the segment of one effect.
func (a *StencilBitAllocator) Release(effectID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.segments == nil {
		return ErrEffectNotFound
	}
	if _, ok := a.segments[effectID]; !ok {
		return ErrEffectNotFound
	}
	delete(a.segments, effectID)
	a.stats.Effects = len(a.segments)
	return nil
}

// Segment returns the active segment of one effect.
func (a *StencilBitAllocator) Segment(effectID string) (EffectSegment, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	segment, ok := a.segments[effectID]
	return segment, ok
}

// Segments returns every active segment ordered by start bit.
func (a *StencilBitAllocator) Segments() []EffectSegment {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sortedSegmentsLocked()
}

// BeginFrame starts a new frame and enforces increasing frame numbers.
func (a *StencilBitAllocator) BeginFrame(frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frame < 0 || (a.hasFrame && frame <= a.currentFrame) {
		return ErrInvalidFrame
	}
	a.currentFrame = frame
	a.hasFrame = true
	a.stats.Frame = frame
	return nil
}

// EndFrame reclaims every non-persistent effect.
func (a *StencilBitAllocator) EndFrame() (ReclaimResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	result := ReclaimResult{
		Reclaimed: make([]string, 0),
		Kept:      make([]string, 0),
	}
	if a.segments == nil {
		return result, nil
	}

	reclaimedCount := 0
	for _, segment := range a.sortedSegmentsLocked() {
		if segment.Persistent {
			result.Kept = append(result.Kept, segment.EffectID)
			continue
		}
		result.Reclaimed = append(result.Reclaimed, segment.EffectID)
		delete(a.segments, segment.EffectID)
		reclaimedCount++
	}

	a.stats.Reclaimed += reclaimedCount
	a.stats.Effects = len(a.segments)
	return result, nil
}

// Stats reports the accumulated allocator counters.
func (a *StencilBitAllocator) Stats() AllocatorStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Reset clears segments, frame number and counters.
func (a *StencilBitAllocator) Reset() error {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.segments = make(map[string]EffectSegment)
	a.currentFrame = 0
	a.hasFrame = false
	a.stats = AllocatorStats{}
	return nil
}

// Snapshot exports the config, segments, frame number and counters.
func (a *StencilBitAllocator) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := snapshotPayload{
		Config:   a.cfg,
		Frame:    a.currentFrame,
		HasFrame: a.hasFrame,
		Stats:    a.stats,
		Segments: a.sortedSegmentsLocked(),
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	envelope := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Payload: rawPayload,
		CRC32:   crc32.ChecksumIEEE(rawPayload),
	}
	return json.Marshal(envelope)
}

// Restore replaces the allocator state from a snapshot.
func (a *StencilBitAllocator) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic ||
		envelope.Version != snapshotVersion ||
		crc32.ChecksumIEEE(envelope.Payload) != envelope.CRC32 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshotPayload(payload); err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = payload.Config
	a.currentFrame = payload.Frame
	a.hasFrame = payload.HasFrame
	a.stats = payload.Stats
	a.segments = make(map[string]EffectSegment, len(payload.Segments))
	for _, segment := range payload.Segments {
		a.segments[segment.EffectID] = segment
	}
	return nil
}

func newEffectSegment(req EffectRequest, start int) EffectSegment {
	return EffectSegment{
		EffectID:     req.EffectID,
		Start:        start,
		Width:        req.Width,
		Priority:     req.Priority,
		Preemptible:  req.Preemptible,
		Persistent:   req.Persistent,
		Mask:         stencilMask(start, req.Width),
		RestoreValue: req.RestoreValue,
	}
}

func stencilMask(start, width int) uint64 {
	if width <= 0 {
		return 0
	}
	if width >= maxStencilWidth {
		return ^uint64(0)
	}
	return (uint64(1)<<uint(width) - 1) << uint(start)
}

func (a *StencilBitAllocator) sortedSegmentsLocked() []EffectSegment {
	segments := make([]EffectSegment, 0, len(a.segments))
	for _, segment := range a.segments {
		segments = append(segments, segment)
	}
	sort.Slice(segments, func(i, j int) bool {
		if segments[i].Start != segments[j].Start {
			return segments[i].Start < segments[j].Start
		}
		return segments[i].EffectID < segments[j].EffectID
	})
	return segments
}

func (a *StencilBitAllocator) commitSegmentLocked(segment EffectSegment, victims []EffectSegment) {
	nextSegments := make(map[string]EffectSegment, len(a.segments)+1)
	for effectID, existing := range a.segments {
		nextSegments[effectID] = existing
	}
	for _, victim := range victims {
		delete(nextSegments, victim.EffectID)
	}
	nextSegments[segment.EffectID] = segment
	a.segments = nextSegments
	a.stats.Effects = len(a.segments)
}

func (a *StencilBitAllocator) planAllocationLocked(req EffectRequest) (allocationPlan, error) {
	owners := occupancyOwnersLocked(a.segments, a.cfg.Width)
	if start, found := earliestFreeStart(owners, req.Width); found {
		return allocationPlan{start: start}, nil
	}

	for start := 0; start <= a.cfg.Width-req.Width; start++ {
		victimIDs := make(map[string]struct{})
		feasible := true
		for bit := start; bit < start+req.Width; bit++ {
			effectID := owners[bit]
			if effectID == "" {
				continue
			}
			if _, seen := victimIDs[effectID]; seen {
				continue
			}
			victim, ok := a.segments[effectID]
			if !ok || !victim.Preemptible || victim.Priority >= req.Priority {
				feasible = false
				break
			}
			victimIDs[effectID] = struct{}{}
		}
		if !feasible {
			continue
		}

		victims := make([]EffectSegment, 0, len(victimIDs))
		for effectID := range victimIDs {
			victims = append(victims, a.segments[effectID])
		}
		sort.Slice(victims, func(i, j int) bool {
			if victims[i].Start != victims[j].Start {
				return victims[i].Start < victims[j].Start
			}
			return victims[i].EffectID < victims[j].EffectID
		})
		return allocationPlan{start: start, victims: victims}, nil
	}

	return allocationPlan{}, ErrNoContiguousSegment
}

func occupancyOwnersLocked(segments map[string]EffectSegment, width int) []string {
	owners := make([]string, width)
	for effectID, segment := range segments {
		if segment.Width <= 0 {
			continue
		}
		for bit := segment.Start; bit < segment.Start+segment.Width; bit++ {
			owners[bit] = effectID
		}
	}
	return owners
}

func earliestFreeStart(owners []string, width int) (int, bool) {
	runStart := -1
	for bit := 0; bit <= len(owners); bit++ {
		if bit < len(owners) && owners[bit] == "" {
			if runStart == -1 {
				runStart = bit
			}
			continue
		}
		if runStart != -1 {
			if bit-runStart >= width {
				return runStart, true
			}
			runStart = -1
		}
	}
	return 0, false
}

func validateSnapshotPayload(payload snapshotPayload) error {
	if ValidateStencilConfig(payload.Config) != nil {
		return ErrBadSnapshot
	}
	if payload.Frame < 0 || payload.Stats.Frame < 0 ||
		payload.Stats.Effects < 0 || payload.Stats.Preemptions < 0 ||
		payload.Stats.Reclaimed < 0 || payload.Stats.Rejected < 0 ||
		payload.Stats.Frame != payload.Frame ||
		payload.Stats.Effects != len(payload.Segments) {
		return ErrBadSnapshot
	}
	if !payload.HasFrame && payload.Frame != 0 {
		return ErrBadSnapshot
	}

	seenIDs := make(map[string]struct{}, len(payload.Segments))
	occupied := make([]bool, payload.Config.Width)
	for _, segment := range payload.Segments {
		if segment.EffectID == "" {
			return ErrBadSnapshot
		}
		if _, exists := seenIDs[segment.EffectID]; exists {
			return ErrBadSnapshot
		}
		seenIDs[segment.EffectID] = struct{}{}

		if segment.Width < 0 || segment.Width > payload.Config.Width ||
			segment.Start < 0 || segment.Start > payload.Config.Width {
			return ErrBadSnapshot
		}
		if segment.Width == 0 {
			if segment.Start != 0 || segment.Mask != 0 {
				return ErrBadSnapshot
			}
			continue
		}
		if segment.Start > payload.Config.Width-segment.Width {
			return ErrBadSnapshot
		}
		if segment.Mask != stencilMask(segment.Start, segment.Width) {
			return ErrBadSnapshot
		}
		for bit := segment.Start; bit < segment.Start+segment.Width; bit++ {
			if occupied[bit] {
				return ErrBadSnapshot
			}
			occupied[bit] = true
		}
	}
	return nil
}

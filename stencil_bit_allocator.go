package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// NewStencilBitAllocator builds an empty allocator with the given width.
func NewStencilBitAllocator(cfg StencilConfig) *StencilBitAllocator {
	return &StencilBitAllocator{cfg: cfg}
}

// ValidateStencilConfig checks that the bit plane width is representable.
func ValidateStencilConfig(cfg StencilConfig) error {
	return errNotImplemented
}

// Config returns the width the allocator was built with.
func (a *StencilBitAllocator) Config() StencilConfig {
	return a.cfg
}

// Reserve tries to hand one contiguous run of bit planes to an effect.
func (a *StencilBitAllocator) Reserve(req EffectRequest) (EffectSegment, error) {
	return EffectSegment{}, errNotImplemented
}

// Release frees the segment of one effect.
func (a *StencilBitAllocator) Release(effectID string) error {
	return errNotImplemented
}

// Segment returns the active segment of one effect.
func (a *StencilBitAllocator) Segment(effectID string) (EffectSegment, bool) {
	return EffectSegment{}, false
}

// Segments returns every active segment ordered by start bit.
func (a *StencilBitAllocator) Segments() []EffectSegment {
	return nil
}

// BeginFrame starts a new frame and enforces increasing frame numbers.
func (a *StencilBitAllocator) BeginFrame(frame int) error {
	return errNotImplemented
}

// EndFrame reclaims every non-persistent effect.
func (a *StencilBitAllocator) EndFrame() (ReclaimResult, error) {
	return ReclaimResult{}, errNotImplemented
}

// Stats reports the accumulated allocator counters.
func (a *StencilBitAllocator) Stats() AllocatorStats {
	return AllocatorStats{}
}

// Reset clears segments, frame number and counters.
func (a *StencilBitAllocator) Reset() error {
	return errNotImplemented
}

// Snapshot exports the config, segments, frame number and counters.
func (a *StencilBitAllocator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the allocator state from a snapshot.
func (a *StencilBitAllocator) Restore(data []byte) error {
	return errNotImplemented
}

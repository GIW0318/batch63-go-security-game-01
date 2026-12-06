package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while setting the baseline frame, submitting frames and
// moving the planner through a snapshot.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBadSnapshot    = errors.New("malformed refresh snapshot")
	ErrFrameMismatch  = errors.New("frame does not match planner dimensions")
)

// RefreshConfig carries the block grid, stripe height, difference threshold and
// the per-frame refresh area budget.
type RefreshConfig struct {
	BlockSize     int
	StripeHeight  int
	DiffThreshold int
	AreaBudget    int
}

// FrameBuffer is one grayscale frame submitted for comparison.
type FrameBuffer struct {
	FrameID int
	Width   int
	Height  int
	Pixels  []uint8
}

// DirtyBlock is one block whose difference exceeded the threshold.
type DirtyBlock struct {
	BlockX int
	BlockY int
	Diff   int
}

// RefreshRect is one non-overlapping refresh rectangle in pixel units.
type RefreshRect struct {
	X      int
	Y      int
	Width  int
	Height int
	Area   int
	Change int
}

// RefreshResult reports which rectangles were refreshed and which were kept.
type RefreshResult struct {
	FrameID        int
	Refreshed      []RefreshRect
	Deferred       []RefreshRect
	DirtyRemaining int
}

// RefreshStats counts frames, dirty blocks, rectangles and refreshed pixels.
type RefreshStats struct {
	Frames          int
	DirtyBlocks     int
	RefreshedRects  int
	DeferredRects   int
	RefreshedPixels int
}

// DirtyRegionRefreshPlanner compares frames against a baseline, merges dirty
// blocks into rectangles and refreshes them under an area budget.
type DirtyRegionRefreshPlanner struct {
	cfg RefreshConfig
}

// NewDirtyRegionRefreshPlanner builds a planner for a fixed frame grid.
func NewDirtyRegionRefreshPlanner(cfg RefreshConfig, width, height int) (*DirtyRegionRefreshPlanner, error) {
	return nil, errNotImplemented
}

// Config returns the bounds the planner was built with.
func (p *DirtyRegionRefreshPlanner) Config() RefreshConfig {
	return p.cfg
}

// SetReference replaces the baseline frame and clears dirty state.
func (p *DirtyRegionRefreshPlanner) SetReference(frame FrameBuffer) error {
	return errNotImplemented
}

// SubmitFrame compares one frame against the baseline, refreshes what fits the
// area budget and keeps the rest dirty.
func (p *DirtyRegionRefreshPlanner) SubmitFrame(frame FrameBuffer) (RefreshResult, error) {
	return RefreshResult{}, errNotImplemented
}

// DirtyBlocks returns the dirty blocks still waiting for a refresh.
func (p *DirtyRegionRefreshPlanner) DirtyBlocks() []DirtyBlock {
	return nil
}

// PendingRects returns the rectangles deferred by the area budget.
func (p *DirtyRegionRefreshPlanner) PendingRects() []RefreshRect {
	return nil
}

// ReferencePixel returns one baseline pixel and whether it is inside the frame.
func (p *DirtyRegionRefreshPlanner) ReferencePixel(x, y int) (uint8, bool) {
	return 0, false
}

// LastResult returns the most recent frame result.
func (p *DirtyRegionRefreshPlanner) LastResult() (RefreshResult, bool) {
	return RefreshResult{}, false
}

// Stats reports frame, dirty block and refresh counters.
func (p *DirtyRegionRefreshPlanner) Stats() RefreshStats {
	return RefreshStats{}
}

// Reset clears dirty state and statistics while keeping the baseline frame.
func (p *DirtyRegionRefreshPlanner) Reset() {}

// Snapshot exports the baseline frame, dirty bitmap, pending rectangles and
// statistics.
func (p *DirtyRegionRefreshPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces planner state from a snapshot.
func (p *DirtyRegionRefreshPlanner) Restore(data []byte) error {
	return errNotImplemented
}

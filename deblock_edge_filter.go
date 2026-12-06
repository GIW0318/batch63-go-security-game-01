package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while driving frame state and moving the filter through a
// snapshot.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBadSnapshot    = errors.New("malformed deblock snapshot")
	ErrFrameActive    = errors.New("frame already active")
	ErrNoActiveFrame  = errors.New("no active frame")
)

// DeblockConfig carries the per-frame edge budget, the fixed sample count per
// side, the QP difference threshold and the strength cap.
type DeblockConfig struct {
	EdgeBudget      int
	SamplesPerSide  int
	QPDiffThreshold int
	MaxStrength     int
}

// BlockEdge is one block boundary submitted for deblocking.
type BlockEdge struct {
	EdgeID         int
	FrameBoundary  bool
	Intra          bool
	MotionBoundary bool
	QPLeft         int
	QPRight        int
	Samples        []int
}

// EdgePlan reports what the filter did with one boundary.
type EdgePlan struct {
	EdgeID          int
	Strength        int
	Samples         []int
	Adjusted        bool
	Deferred        bool
	SkippedZero     bool
	SkippedBoundary bool
}

// DeblockFrameResult reports one sealed frame.
type DeblockFrameResult struct {
	FrameID         int
	Plans           []EdgePlan
	Processed       int
	Deferred        int
	SkippedZero     int
	SkippedBoundary int
}

// DeblockStats counts frames, edges and the dispositions applied to edges.
type DeblockStats struct {
	Frames          int
	Processed       int
	Deferred        int
	SkippedZero     int
	SkippedBoundary int
}

// DeblockEdgeFilter computes boundary strengths and applies bounded sample
// corrections under a per-frame edge budget.
type DeblockEdgeFilter struct {
	cfg DeblockConfig
}

// NewDeblockEdgeFilter builds a filter from the supplied bounds.
func NewDeblockEdgeFilter(cfg DeblockConfig) (*DeblockEdgeFilter, error) {
	return nil, errNotImplemented
}

// Config returns the bounds the filter was built with.
func (f *DeblockEdgeFilter) Config() DeblockConfig {
	return f.cfg
}

// BeginFrame opens a frame and restores the edge budget.
func (f *DeblockEdgeFilter) BeginFrame(frameID int) error {
	return errNotImplemented
}

// SubmitEdge computes the strength of one boundary and applies the bounded
// correction when the edge budget allows it.
func (f *DeblockEdgeFilter) SubmitEdge(edge BlockEdge) (EdgePlan, error) {
	return EdgePlan{}, errNotImplemented
}

// EndFrame seals the active frame and returns its summary.
func (f *DeblockEdgeFilter) EndFrame() (DeblockFrameResult, error) {
	return DeblockFrameResult{}, errNotImplemented
}

// StrengthFor returns the boundary strength derived from the two side QPs and
// the edge flags.
func (f *DeblockEdgeFilter) StrengthFor(edge BlockEdge) int {
	return 0
}

// CorrectSamples applies the bounded correction to a copy of the edge samples.
func (f *DeblockEdgeFilter) CorrectSamples(edge BlockEdge, strength int) ([]int, error) {
	return nil, errNotImplemented
}

// PendingEdges returns the edges deferred by the edge budget.
func (f *DeblockEdgeFilter) PendingEdges() []BlockEdge {
	return nil
}

// BudgetRemaining returns the remaining edge budget of the active frame.
func (f *DeblockEdgeFilter) BudgetRemaining() int {
	return 0
}

// ActiveFrame returns the open frame identifier.
func (f *DeblockEdgeFilter) ActiveFrame() (int, bool) {
	return 0, false
}

// Stats reports frame, edge and disposition counters.
func (f *DeblockEdgeFilter) Stats() DeblockStats {
	return DeblockStats{}
}

// Reset closes the active frame, clears deferred edges and statistics and
// restores the edge budget.
func (f *DeblockEdgeFilter) Reset() {}

// Snapshot exports the active frame, edge cursor, corrected samples, budget
// remainder and statistics.
func (f *DeblockEdgeFilter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces filter state from a snapshot.
func (f *DeblockEdgeFilter) Restore(data []byte) error {
	return errNotImplemented
}

package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while building matrices, driving frame state and moving the
// planner through a snapshot.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBadSnapshot    = errors.New("malformed quantization snapshot")
	ErrMatrixExists   = errors.New("matrix already registered")
	ErrMatrixNotFound = errors.New("matrix not found")
	ErrFrameActive    = errors.New("frame already active")
	ErrNoActiveFrame  = errors.New("no active frame")
	ErrBlockCommitted = errors.New("block already committed")
)

// QPClass names the content class assigned to one block.
type QPClass string

const (
	QPClassFlat    QPClass = "flat"
	QPClassTexture QPClass = "texture"
	QPClassEdge    QPClass = "edge"
	QPClassNeutral QPClass = "neutral"
)

// QPConfig carries the allowed QP interval, block class thresholds, per-class
// offsets and the per-frame adjustment budget.
type QPConfig struct {
	MinQP            int
	MaxQP            int
	FlatThreshold    int
	TextureThreshold int
	FlatOffset       int
	TextureOffset    int
	EdgeOffset       int
	AdjustBudget     int
}

// QuantMatrix is one frequency scaling table bound to an image type and a
// resolution class.
type QuantMatrix struct {
	Name            string
	ImageType       string
	ResolutionClass string
	Weights         []int
}

// QPFrameHeader opens one frame with its matrix key and base QP.
type QPFrameHeader struct {
	FrameID         int
	ImageType       string
	ResolutionClass string
	BaseQP          int
}

// QPBlock describes one block waiting for its effective QP.
type QPBlock struct {
	BlockID   int
	Activity  int
	Edge      bool
	Frequency int
}

// QPBlockPlan reports the class, offset and effective QP of one block.
type QPBlockPlan struct {
	BlockID         int
	Class           QPClass
	Offset          int
	EffectiveQP     int
	Weight          int
	Adjusted        bool
	Clamped         bool
	BudgetExhausted bool
}

// QPFrameSummary reports one sealed frame.
type QPFrameSummary struct {
	FrameID         int
	Matrix          string
	BaseQP          int
	Blocks          []QPBlockPlan
	Adjusted        int
	Clamped         int
	BudgetExhausted int
}

// QPStats counts frames, blocks and the dispositions applied to blocks.
type QPStats struct {
	Frames          int
	Blocks          int
	Adjusted        int
	Clamped         int
	BudgetExhausted int
	Switches        int
}

// QuantizationMatrixPlanner selects a quantization matrix per frame and assigns
// per-block QP offsets under a per-frame budget.
type QuantizationMatrixPlanner struct {
	cfg QPConfig
}

// NewQuantizationMatrixPlanner builds a planner from the supplied bounds.
func NewQuantizationMatrixPlanner(cfg QPConfig) (*QuantizationMatrixPlanner, error) {
	return nil, errNotImplemented
}

// Config returns the bounds the planner was built with.
func (p *QuantizationMatrixPlanner) Config() QPConfig {
	return p.cfg
}

// RegisterMatrix adds one quantization matrix to the planner.
func (p *QuantizationMatrixPlanner) RegisterMatrix(matrix QuantMatrix) error {
	return errNotImplemented
}

// MatrixFor returns the matrix registered for an image type and resolution
// class.
func (p *QuantizationMatrixPlanner) MatrixFor(imageType, resolutionClass string) (QuantMatrix, bool) {
	return QuantMatrix{}, false
}

// RequestMatrixSwitch queues a matrix override for the next frame.
func (p *QuantizationMatrixPlanner) RequestMatrixSwitch(name string) error {
	return errNotImplemented
}

// CurrentMatrix returns the matrix name used by the current or most recent
// frame.
func (p *QuantizationMatrixPlanner) CurrentMatrix() string {
	return ""
}

// BeginFrame opens a frame at a matrix boundary.
func (p *QuantizationMatrixPlanner) BeginFrame(header QPFrameHeader) error {
	return errNotImplemented
}

// PlanBlock classifies one block and commits its effective QP.
func (p *QuantizationMatrixPlanner) PlanBlock(block QPBlock) (QPBlockPlan, error) {
	return QPBlockPlan{}, errNotImplemented
}

// EndFrame seals the active frame and returns its summary.
func (p *QuantizationMatrixPlanner) EndFrame() (QPFrameSummary, error) {
	return QPFrameSummary{}, errNotImplemented
}

// CommittedQP returns the QP committed for a block in the current or most
// recent frame.
func (p *QuantizationMatrixPlanner) CommittedQP(blockID int) (int, bool) {
	return 0, false
}

// Stats reports frame, block and disposition counters.
func (p *QuantizationMatrixPlanner) Stats() QPStats {
	return QPStats{}
}

// Reset clears the active frame, committed blocks and statistics.
func (p *QuantizationMatrixPlanner) Reset() {}

// Snapshot exports matrices, the active frame cursor, committed QPs and
// statistics.
func (p *QuantizationMatrixPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces planner state from a snapshot.
func (p *QuantizationMatrixPlanner) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while assembling header blocks across frames.
var (
	ErrInvalidFrame      = errors.New("invalid header frame")
	ErrFrameTooLarge     = errors.New("header frame exceeds the frame byte limit")
	ErrStreamInterleaved = errors.New("another stream interrupted the header block")
	ErrBudgetExceeded    = errors.New("header block budget exhausted")
	ErrConnectionBudget  = errors.New("connection header budget exhausted")
	ErrStreamReset       = errors.New("stream header block was reset")
	ErrStreamComplete    = errors.New("stream header block is already complete")
	ErrStreamNotFound    = errors.New("stream has no header block")
	ErrAssemblerClosed   = errors.New("assembler is closed")
	ErrBadSnapshot       = errors.New("malformed assembler snapshot")
)

// AssemblerConfig carries the frame, block, continuation and connection
// budgets. A non-positive value means the corresponding bound is not applied.
type AssemblerConfig struct {
	MaxFrameBytes      int
	MaxBlockBytes      int
	MaxContinuations   int
	MaxConnectionBytes int
}

// HeaderFrame is one HEADERS or CONTINUATION frame.
type HeaderFrame struct {
	StreamID   uint32
	Payload    []byte
	EndHeaders bool
	EndStream  bool
}

// BlockResult reports the assembly progress of one stream.
type BlockResult struct {
	StreamID uint32
	Block    []byte
	Complete bool
	Frames   int
}

// StreamStatus describes one stream's assembly slot.
type StreamStatus struct {
	StreamID uint32
	Active   bool
	Bytes    int
	Frames   int
	Complete bool
	Reset    bool
}

// AssemblerStats reports the accepted frames and completed blocks.
type AssemblerStats struct {
	Frames    int
	Completed int
	Resets    int
	Bytes     int
}

// H2HeaderBlockAssembler owns the single open header block window of one
// connection.
type H2HeaderBlockAssembler struct {
	cfg AssemblerConfig
	mu  sync.Mutex
}

// NewH2HeaderBlockAssembler builds an idle assembler.
func NewH2HeaderBlockAssembler(cfg AssemblerConfig) *H2HeaderBlockAssembler {
	return &H2HeaderBlockAssembler{cfg: cfg}
}

// Config returns the assembled budgets.
func (a *H2HeaderBlockAssembler) Config() AssemblerConfig {
	return a.cfg
}

// AcceptFrame consumes one header frame.
func (a *H2HeaderBlockAssembler) AcceptFrame(frame HeaderFrame) (BlockResult, error) {
	return BlockResult{}, errNotImplemented
}

// ActiveStream returns the stream that owns the open window.
func (a *H2HeaderBlockAssembler) ActiveStream() (uint32, bool) {
	return 0, false
}

// StreamState returns the assembly slot of one stream.
func (a *H2HeaderBlockAssembler) StreamState(streamID uint32) (StreamStatus, bool) {
	return StreamStatus{}, false
}

// CompletedBlock returns the finished header block of one stream.
func (a *H2HeaderBlockAssembler) CompletedBlock(streamID uint32) ([]byte, bool) {
	return nil, false
}

// ResetStream marks one stream as reset and drops any partial or completed
// payload.
func (a *H2HeaderBlockAssembler) ResetStream(streamID uint32) error {
	return errNotImplemented
}

// ConnectionBytes returns the bytes accepted across all streams.
func (a *H2HeaderBlockAssembler) ConnectionBytes() int {
	return 0
}

// Stats returns the assembler counters.
func (a *H2HeaderBlockAssembler) Stats() AssemblerStats {
	return AssemblerStats{}
}

// Snapshot exports the window, stream slots and counters.
func (a *H2HeaderBlockAssembler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the assembler state from a snapshot.
func (a *H2HeaderBlockAssembler) Restore(data []byte) error {
	return errNotImplemented
}

// Close resets the open window and closes the assembler.
func (a *H2HeaderBlockAssembler) Close() error {
	return errNotImplemented
}

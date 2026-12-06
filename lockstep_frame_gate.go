package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while admitting peers and while advancing or skipping the
// lockstep frame gate.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrPeerUnknown      = errors.New("peer unknown")
	ErrPeerExists       = errors.New("peer already online")
	ErrPeerBudget       = errors.New("peer budget exhausted")
	ErrHostLeave        = errors.New("host peer cannot leave")
	ErrFrameClosed      = errors.New("frame already closed")
	ErrFrameAhead       = errors.New("frame ahead of the gate")
	ErrDuplicateInput   = errors.New("duplicate input for the current frame")
	ErrSkipNotEligible  = errors.New("stall threshold not reached")
	ErrHostInputPending = errors.New("host input pending for the current frame")
	ErrBadSnapshot      = errors.New("malformed frame gate snapshot")
)

// GateConfig carries the stall threshold, the number of frames one host skip
// may cover, and the number of online peers the gate accepts. Non-positive
// values fall back to one.
type GateConfig struct {
	StallLimit   int
	MaxSkipBurst int
	MaxPeers     int
}

// SubmitReport describes the outcome of one input submission.
type SubmitReport struct {
	Frame     uint64
	PeerID    string
	Digest    string
	Accepted  bool
	Duplicate bool
	Online    int
	Ready     bool
}

// AdvanceReport describes one attempt to advance the frame gate.
type AdvanceReport struct {
	Frame        uint64
	Advanced     bool
	Digest       string
	Missing      []string
	StallFrames  int
	SkipEligible bool
}

// SkipReport describes a host-initiated skip.
type SkipReport struct {
	FromFrame uint64
	Count     int
	ToFrame   uint64
	Remaining []string
}

// FrameMarker records one committed frame. A skipped frame carries the skip
// flag and is never rewritten afterwards.
type FrameMarker struct {
	Frame   uint64
	Digest  string
	Skipped bool
}

// GateStats reports the gate occupancy and the cumulative counters.
type GateStats struct {
	CurrentFrame uint64
	Online       int
	Advanced     int
	Skipped      int
	Duplicates   int
	Stall        int
}

// LockstepFrameGate owns the online peer set, the pending frame inputs and the
// committed frame markers.
type LockstepFrameGate struct {
	cfg  GateConfig
	host string
	mu   sync.Mutex
}

// NewLockstepFrameGate builds an empty gate whose host peer is online from the
// start.
func NewLockstepFrameGate(cfg GateConfig, hostPeerID string) *LockstepFrameGate {
	return &LockstepFrameGate{cfg: cfg, host: hostPeerID}
}

// Config returns the limits the gate was built with.
func (g *LockstepFrameGate) Config() GateConfig {
	return g.cfg
}

// HostPeer returns the host peer identifier.
func (g *LockstepFrameGate) HostPeer() string {
	return g.host
}

// JoinPeer admits one peer to the online set.
func (g *LockstepFrameGate) JoinPeer(peerID string) error {
	return errNotImplemented
}

// LeavePeer removes one peer from the online set. The host cannot leave.
func (g *LockstepFrameGate) LeavePeer(peerID string) error {
	return errNotImplemented
}

// OnlinePeers returns the online peer identifiers in ascending order.
func (g *LockstepFrameGate) OnlinePeers() []string {
	return nil
}

// SubmitInput records the input digest of one peer for one frame.
func (g *LockstepFrameGate) SubmitInput(frame uint64, peerID, digest string) (SubmitReport, error) {
	return SubmitReport{}, errNotImplemented
}

// Advance commits the current frame when every online peer has submitted its
// input, otherwise it records one stalled attempt.
func (g *LockstepFrameGate) Advance() AdvanceReport {
	return AdvanceReport{}
}

// Skip lets the host skip frames after the stall threshold has been exceeded.
func (g *LockstepFrameGate) Skip(frames int) (SkipReport, error) {
	return SkipReport{}, errNotImplemented
}

// CurrentFrame returns the frame that is currently accepting input.
func (g *LockstepFrameGate) CurrentFrame() uint64 {
	return 0
}

// FrameRecord returns the committed marker of one frame.
func (g *LockstepFrameGate) FrameRecord(frame uint64) (FrameMarker, bool) {
	return FrameMarker{}, false
}

// Stats reports the current frame and the cumulative counters.
func (g *LockstepFrameGate) Stats() GateStats {
	return GateStats{}
}

// Snapshot exports peers, pending inputs, markers and counters.
func (g *LockstepFrameGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *LockstepFrameGate) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering receivers and while exchanging baseline
// snapshots with them.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrReceiverExists   = errors.New("receiver already registered")
	ErrReceiverBudget   = errors.New("receiver budget exhausted")
	ErrReceiverNotFound = errors.New("receiver not found")
	ErrNoBaseline       = errors.New("no confirmed baseline")
	ErrBaselineMismatch = errors.New("baseline mismatch")
	ErrDeltaTooLarge    = errors.New("delta exceeds the entry budget")
	ErrUnackedBudget    = errors.New("unacknowledged delta budget exhausted")
	ErrInvalidEntry     = errors.New("invalid delta entry")
	ErrUnknownDelta     = errors.New("unknown delta sequence")
	ErrNoPendingDelta   = errors.New("no pending delta")
	ErrRebuilding       = errors.New("receiver is rebuilding its baseline")
	ErrBadSnapshot      = errors.New("malformed baseline snapshot")
)

// BaselineConfig carries the tracker-wide limits. Non-positive values fall
// back to one.
type BaselineConfig struct {
	MaxUnackedTotal    int
	MaxEntriesPerDelta int
	MaxReceivers       int
}

// Entry is one keyed value carried by a full snapshot or a delta.
type Entry struct {
	Key   string
	Value string
}

// FullFrame is one full snapshot handed to a receiver.
type FullFrame struct {
	ReceiverID string
	Revision   string
	Entries    []Entry
}

// DeltaFrame is one delta encoded against a confirmed baseline.
type DeltaFrame struct {
	ReceiverID   string
	Seq          uint64
	BaseRevision string
	Entries      []Entry
	Reused       bool
}

// AckResult describes one delta confirmation.
type AckResult struct {
	ReceiverID       string
	Seq              uint64
	Applied          bool
	AlreadyConfirmed bool
	NeedFull         bool
	BaselineID       string
}

// ReceiverStatus reports the baseline and the pending delta of one receiver.
type ReceiverStatus struct {
	ReceiverID       string
	HasBaseline      bool
	BaselineID       string
	PendingSeq       uint64
	PendingEntries   int
	NeedFull         bool
	LastConfirmedSeq uint64
}

// BaselineStats reports the tracker occupancy and the cumulative counters.
type BaselineStats struct {
	Receivers        int
	Baselines        int
	PendingDeltas    int
	ConfirmedDeltas  int
	ConfirmedEntries int
	Rebuilds         int
}

// SnapshotBaselineTracker owns the per-receiver baselines, the unacknowledged
// deltas and the acknowledgement counters.
type SnapshotBaselineTracker struct {
	cfg BaselineConfig
	mu  sync.Mutex
}

// NewSnapshotBaselineTracker builds an empty tracker with the given limits.
func NewSnapshotBaselineTracker(cfg BaselineConfig) *SnapshotBaselineTracker {
	return &SnapshotBaselineTracker{cfg: cfg}
}

// Config returns the limits the tracker was built with.
func (t *SnapshotBaselineTracker) Config() BaselineConfig {
	return t.cfg
}

// RegisterReceiver admits one receiver.
func (t *SnapshotBaselineTracker) RegisterReceiver(receiverID string) error {
	return errNotImplemented
}

// SendFull hands a full snapshot to a receiver and returns its revision.
func (t *SnapshotBaselineTracker) SendFull(receiverID string, entries []Entry) (FullFrame, error) {
	return FullFrame{}, errNotImplemented
}

// ConfirmFull confirms a previously sent full snapshot as the new baseline.
func (t *SnapshotBaselineTracker) ConfirmFull(receiverID, revisionID string) error {
	return errNotImplemented
}

// SendDelta encodes the changes against the confirmed baseline of a receiver.
func (t *SnapshotBaselineTracker) SendDelta(receiverID string, changes []Entry) (DeltaFrame, error) {
	return DeltaFrame{}, errNotImplemented
}

// ConfirmDelta applies one delta acknowledgement and moves the baseline.
func (t *SnapshotBaselineTracker) ConfirmDelta(receiverID string, seq uint64, baseRevision string) (AckResult, error) {
	return AckResult{}, errNotImplemented
}

// Status reports the baseline and the pending delta of one receiver.
func (t *SnapshotBaselineTracker) Status(receiverID string) (ReceiverStatus, error) {
	return ReceiverStatus{}, errNotImplemented
}

// Stats reports the tracker counters.
func (t *SnapshotBaselineTracker) Stats() BaselineStats {
	return BaselineStats{}
}

// Snapshot exports receivers, baselines, pending deltas and counters.
func (t *SnapshotBaselineTracker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole tracker state from a snapshot.
func (t *SnapshotBaselineTracker) Restore(data []byte) error {
	return errNotImplemented
}

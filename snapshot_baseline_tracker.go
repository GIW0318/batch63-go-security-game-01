package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

type pendingDelta struct {
	seq          uint64
	baseRevision string
	entries      []Entry
}

type receiverState struct {
	id                   string
	hasBaseline          bool
	baselineID           string
	revision             uint64
	pending              *pendingDelta
	lastIssuedSeq        uint64
	lastConfirmedSeq     uint64
	needFull             bool
	expectedFullRevision string
}

// SnapshotBaselineTracker owns the per-receiver baselines, the unacknowledged
// deltas and the acknowledgement counters.
type SnapshotBaselineTracker struct {
	cfg BaselineConfig
	mu  sync.Mutex

	receivers        map[string]*receiverState
	pendingDeltas    int
	confirmedDeltas  int
	confirmedEntries int
	rebuilds         int
}

const snapshotMagic = "snapshot-baseline-tracker/v1"

type snapshotEnvelope struct {
	Magic            string             `json:"magic"`
	Config           BaselineConfig     `json:"config"`
	Receivers        []snapshotReceiver `json:"receivers"`
	ConfirmedDeltas  int                `json:"confirmed_deltas"`
	ConfirmedEntries int                `json:"confirmed_entries"`
	Rebuilds         int                `json:"rebuilds"`
}

type snapshotReceiver struct {
	ReceiverID           string           `json:"receiver_id"`
	HasBaseline          bool             `json:"has_baseline"`
	BaselineID           string           `json:"baseline_id,omitempty"`
	Revision             uint64           `json:"revision"`
	Pending              *snapshotPending `json:"pending,omitempty"`
	LastIssuedSeq        uint64           `json:"last_issued_seq"`
	LastConfirmedSeq     uint64           `json:"last_confirmed_seq"`
	NeedFull             bool             `json:"need_full"`
	ExpectedFullRevision string           `json:"expected_full_revision,omitempty"`
}

type snapshotPending struct {
	Seq          uint64  `json:"seq"`
	BaseRevision string  `json:"base_revision"`
	Entries      []Entry `json:"entries"`
}

func normalizeConfig(cfg BaselineConfig) BaselineConfig {
	if cfg.MaxUnackedTotal <= 0 {
		cfg.MaxUnackedTotal = 1
	}
	if cfg.MaxEntriesPerDelta <= 0 {
		cfg.MaxEntriesPerDelta = 1
	}
	if cfg.MaxReceivers <= 0 {
		cfg.MaxReceivers = 1
	}
	return cfg
}

func validReceiverID(receiverID string) bool {
	return strings.TrimSpace(receiverID) != ""
}

func copyEntries(entries []Entry) []Entry {
	if entries == nil {
		return nil
	}
	return append([]Entry(nil), entries...)
}

func validDeltaEntries(entries []Entry, maxEntries int) error {
	if len(entries) == 0 {
		return ErrInvalidEntry
	}
	if len(entries) > maxEntries {
		return ErrDeltaTooLarge
	}
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if strings.TrimSpace(entry.Key) == "" {
			return ErrInvalidEntry
		}
		if _, exists := seen[entry.Key]; exists {
			return ErrInvalidEntry
		}
		seen[entry.Key] = struct{}{}
	}
	return nil
}

func makeRevision(receiverID string, revision uint64) string {
	return fmt.Sprintf("%s:%d", receiverID, revision)
}

func (t *SnapshotBaselineTracker) receiverLocked(receiverID string) (*receiverState, error) {
	if !validReceiverID(receiverID) {
		return nil, ErrInvalidRequest
	}
	receiver, ok := t.receivers[receiverID]
	if !ok {
		return nil, ErrReceiverNotFound
	}
	return receiver, nil
}

func (t *SnapshotBaselineTracker) dropPendingLocked(receiver *receiverState) {
	if receiver.pending == nil {
		return
	}
	receiver.pending = nil
	t.pendingDeltas--
}

func (t *SnapshotBaselineTracker) advanceBaselineLocked(receiver *receiverState) string {
	receiver.revision++
	receiver.baselineID = makeRevision(receiver.id, receiver.revision)
	receiver.hasBaseline = true
	receiver.expectedFullRevision = ""
	return receiver.baselineID
}

func ackResult(receiver *receiverState, seq uint64) AckResult {
	result := AckResult{
		ReceiverID: receiver.id,
		Seq:        seq,
		NeedFull:   receiver.needFull,
	}
	if receiver.hasBaseline {
		result.BaselineID = receiver.baselineID
	}
	return result
}

// NewSnapshotBaselineTracker builds an empty tracker with the given limits.
func NewSnapshotBaselineTracker(cfg BaselineConfig) *SnapshotBaselineTracker {
	return &SnapshotBaselineTracker{
		cfg:       normalizeConfig(cfg),
		receivers: make(map[string]*receiverState),
	}
}

// Config returns the limits the tracker was built with.
func (t *SnapshotBaselineTracker) Config() BaselineConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// RegisterReceiver admits one receiver.
func (t *SnapshotBaselineTracker) RegisterReceiver(receiverID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !validReceiverID(receiverID) {
		return ErrInvalidRequest
	}
	if _, exists := t.receivers[receiverID]; exists {
		return ErrReceiverExists
	}
	if len(t.receivers) >= t.cfg.MaxReceivers {
		return ErrReceiverBudget
	}
	t.receivers[receiverID] = &receiverState{id: receiverID}
	return nil
}

// SendFull hands a full snapshot to a receiver and returns its revision.
func (t *SnapshotBaselineTracker) SendFull(receiverID string, entries []Entry) (FullFrame, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	receiver, err := t.receiverLocked(receiverID)
	if err != nil {
		return FullFrame{}, err
	}
	receiver.revision++
	revision := makeRevision(receiver.id, receiver.revision)
	receiver.expectedFullRevision = revision
	return FullFrame{
		ReceiverID: receiver.id,
		Revision:   revision,
		Entries:    copyEntries(entries),
	}, nil
}

// ConfirmFull confirms a previously sent full snapshot as the new baseline.
func (t *SnapshotBaselineTracker) ConfirmFull(receiverID, revisionID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	receiver, err := t.receiverLocked(receiverID)
	if err != nil {
		return err
	}
	if receiver.expectedFullRevision != "" {
		if revisionID != receiver.expectedFullRevision {
			return ErrBaselineMismatch
		}
		t.dropPendingLocked(receiver)
		receiver.hasBaseline = true
		receiver.baselineID = revisionID
		receiver.needFull = false
		receiver.expectedFullRevision = ""
		return nil
	}
	if receiver.hasBaseline && !receiver.needFull && receiver.baselineID == revisionID {
		return nil
	}
	return ErrBaselineMismatch
}

// SendDelta encodes the changes against the confirmed baseline of a receiver.
func (t *SnapshotBaselineTracker) SendDelta(receiverID string, changes []Entry) (DeltaFrame, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	receiver, err := t.receiverLocked(receiverID)
	if err != nil {
		return DeltaFrame{}, err
	}
	if !receiver.hasBaseline || receiver.needFull {
		return DeltaFrame{}, ErrNoBaseline
	}
	if receiver.pending != nil {
		return DeltaFrame{
			ReceiverID:   receiver.id,
			Seq:          receiver.pending.seq,
			BaseRevision: receiver.pending.baseRevision,
			Entries:      copyEntries(receiver.pending.entries),
			Reused:       true,
		}, nil
	}
	if err := validDeltaEntries(changes, t.cfg.MaxEntriesPerDelta); err != nil {
		return DeltaFrame{}, err
	}
	if t.pendingDeltas >= t.cfg.MaxUnackedTotal {
		return DeltaFrame{}, ErrUnackedBudget
	}

	seq := receiver.lastIssuedSeq + 1
	pending := &pendingDelta{
		seq:          seq,
		baseRevision: receiver.baselineID,
		entries:      copyEntries(changes),
	}
	receiver.pending = pending
	receiver.lastIssuedSeq = seq
	t.pendingDeltas++
	return DeltaFrame{
		ReceiverID:   receiver.id,
		Seq:          pending.seq,
		BaseRevision: pending.baseRevision,
		Entries:      copyEntries(pending.entries),
	}, nil
}

// ConfirmDelta applies one delta acknowledgement and moves the baseline.
func (t *SnapshotBaselineTracker) ConfirmDelta(receiverID string, seq uint64, baseRevision string) (AckResult, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	receiver, err := t.receiverLocked(receiverID)
	if err != nil {
		return AckResult{}, err
	}
	if receiver.needFull {
		return ackResult(receiver, seq), ErrRebuilding
	}
	if !receiver.hasBaseline {
		return ackResult(receiver, seq), ErrNoBaseline
	}
	if receiver.pending != nil {
		if baseRevision != receiver.pending.baseRevision {
			t.dropPendingLocked(receiver)
			receiver.hasBaseline = false
			receiver.baselineID = ""
			receiver.needFull = true
			receiver.expectedFullRevision = ""
			t.rebuilds++
			return AckResult{
				ReceiverID: receiver.id,
				Seq:        seq,
				NeedFull:   true,
			}, ErrBaselineMismatch
		}
		switch {
		case seq == receiver.pending.seq:
			entries := len(receiver.pending.entries)
			receiver.lastConfirmedSeq = seq
			t.dropPendingLocked(receiver)
			baselineID := t.advanceBaselineLocked(receiver)
			t.confirmedDeltas++
			t.confirmedEntries += entries
			return AckResult{
				ReceiverID: receiver.id,
				Seq:        seq,
				Applied:    true,
				BaselineID: baselineID,
			}, nil
		case seq <= receiver.lastConfirmedSeq:
			return AckResult{
				ReceiverID:       receiver.id,
				Seq:              seq,
				AlreadyConfirmed: true,
				BaselineID:       receiver.baselineID,
			}, nil
		default:
			return ackResult(receiver, seq), ErrUnknownDelta
		}
	}
	if seq > 0 && seq <= receiver.lastConfirmedSeq {
		return AckResult{
			ReceiverID:       receiver.id,
			Seq:              seq,
			AlreadyConfirmed: true,
			BaselineID:       receiver.baselineID,
		}, nil
	}
	return ackResult(receiver, seq), ErrNoPendingDelta
}

// Status reports the baseline and the pending delta of one receiver.
func (t *SnapshotBaselineTracker) Status(receiverID string) (ReceiverStatus, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	receiver, err := t.receiverLocked(receiverID)
	if err != nil {
		return ReceiverStatus{}, err
	}
	status := ReceiverStatus{
		ReceiverID:       receiver.id,
		HasBaseline:      receiver.hasBaseline,
		NeedFull:         receiver.needFull,
		LastConfirmedSeq: receiver.lastConfirmedSeq,
	}
	if receiver.hasBaseline {
		status.BaselineID = receiver.baselineID
	}
	if receiver.pending != nil {
		status.PendingSeq = receiver.pending.seq
		status.PendingEntries = len(receiver.pending.entries)
	}
	return status, nil
}

// Stats reports the tracker counters.
func (t *SnapshotBaselineTracker) Stats() BaselineStats {
	t.mu.Lock()
	defer t.mu.Unlock()

	stats := BaselineStats{
		Receivers:        len(t.receivers),
		PendingDeltas:    t.pendingDeltas,
		ConfirmedDeltas:  t.confirmedDeltas,
		ConfirmedEntries: t.confirmedEntries,
		Rebuilds:         t.rebuilds,
	}
	for _, receiver := range t.receivers {
		if receiver.hasBaseline {
			stats.Baselines++
		}
	}
	return stats
}

// Snapshot exports receivers, baselines, pending deltas and counters.
func (t *SnapshotBaselineTracker) Snapshot() ([]byte, error) {
	t.mu.Lock()
	envelope := snapshotEnvelope{
		Magic:            snapshotMagic,
		Config:           t.cfg,
		Receivers:        make([]snapshotReceiver, 0, len(t.receivers)),
		ConfirmedDeltas:  t.confirmedDeltas,
		ConfirmedEntries: t.confirmedEntries,
		Rebuilds:         t.rebuilds,
	}
	receiverIDs := make([]string, 0, len(t.receivers))
	for receiverID := range t.receivers {
		receiverIDs = append(receiverIDs, receiverID)
	}
	sort.Strings(receiverIDs)
	for _, receiverID := range receiverIDs {
		receiver := t.receivers[receiverID]
		state := snapshotReceiver{
			ReceiverID:           receiver.id,
			HasBaseline:          receiver.hasBaseline,
			BaselineID:           receiver.baselineID,
			Revision:             receiver.revision,
			LastIssuedSeq:        receiver.lastIssuedSeq,
			LastConfirmedSeq:     receiver.lastConfirmedSeq,
			NeedFull:             receiver.needFull,
			ExpectedFullRevision: receiver.expectedFullRevision,
		}
		if receiver.pending != nil {
			state.Pending = &snapshotPending{
				Seq:          receiver.pending.seq,
				BaseRevision: receiver.pending.baseRevision,
				Entries:      copyEntries(receiver.pending.entries),
			}
		}
		envelope.Receivers = append(envelope.Receivers, state)
	}
	t.mu.Unlock()

	return json.Marshal(envelope)
}

// Restore replaces the whole tracker state from a snapshot.
func (t *SnapshotBaselineTracker) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic {
		return ErrBadSnapshot
	}
	if envelope.ConfirmedDeltas < 0 || envelope.ConfirmedEntries < 0 || envelope.Rebuilds < 0 {
		return ErrBadSnapshot
	}

	cfg := normalizeConfig(envelope.Config)
	receivers := make(map[string]*receiverState, len(envelope.Receivers))
	pendingDeltas := 0
	for _, state := range envelope.Receivers {
		if !validReceiverID(state.ReceiverID) {
			return ErrBadSnapshot
		}
		if _, exists := receivers[state.ReceiverID]; exists {
			return ErrBadSnapshot
		}
		receiver := &receiverState{
			id:                   state.ReceiverID,
			hasBaseline:          state.HasBaseline,
			baselineID:           state.BaselineID,
			revision:             state.Revision,
			lastIssuedSeq:        state.LastIssuedSeq,
			lastConfirmedSeq:     state.LastConfirmedSeq,
			needFull:             state.NeedFull,
			expectedFullRevision: state.ExpectedFullRevision,
		}
		if receiver.hasBaseline {
			if receiver.baselineID == "" || receiver.needFull {
				return ErrBadSnapshot
			}
		} else if receiver.baselineID != "" {
			return ErrBadSnapshot
		}
		if state.Pending != nil {
			if !receiver.hasBaseline || receiver.needFull {
				return ErrBadSnapshot
			}
			if state.Pending.Seq == 0 || state.Pending.Seq != receiver.lastIssuedSeq {
				return ErrBadSnapshot
			}
			if state.Pending.BaseRevision != receiver.baselineID {
				return ErrBadSnapshot
			}
			if err := validDeltaEntries(state.Pending.Entries, cfg.MaxEntriesPerDelta); err != nil {
				return ErrBadSnapshot
			}
			receiver.pending = &pendingDelta{
				seq:          state.Pending.Seq,
				baseRevision: state.Pending.BaseRevision,
				entries:      copyEntries(state.Pending.Entries),
			}
			pendingDeltas++
		}
		if receiver.lastConfirmedSeq > receiver.lastIssuedSeq {
			return ErrBadSnapshot
		}
		receivers[receiver.id] = receiver
	}
	if len(receivers) > cfg.MaxReceivers || pendingDeltas > cfg.MaxUnackedTotal {
		return ErrBadSnapshot
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.cfg = cfg
	t.receivers = receivers
	t.pendingDeltas = pendingDeltas
	t.confirmedDeltas = envelope.ConfirmedDeltas
	t.confirmedEntries = envelope.ConfirmedEntries
	t.rebuilds = envelope.Rebuilds
	return nil
}

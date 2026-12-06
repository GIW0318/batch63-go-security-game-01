package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported while locking entries, rerolling the board and restoring
// state.
var (
	ErrInvalidConfig  = errors.New("invalid commission board configuration")
	ErrInvalidRequest = errors.New("invalid commission board request")
	ErrSlotNotFound   = errors.New("commission slot not found")
	ErrLockLimit      = errors.New("commission lock limit reached")
	ErrRerollBudget   = errors.New("commission reroll budget exhausted")
	ErrBadSnapshot    = errors.New("malformed commission board snapshot")
)

// BoardConfig carries the board size, the daily reroll budget and the lock
// limit.
type BoardConfig struct {
	EntryCount   int
	DailyRerolls int
	MaxLocked    int
}

// BoardEntry is one commission entry on the board.
type BoardEntry struct {
	Slot       int
	EntryID    string
	Locked     bool
	Generation int
}

// BoardState is the visible state of the whole board.
type BoardState struct {
	Day         int
	Generation  int
	RerollsLeft int
	Entries     []BoardEntry
}

// RerollRequest asks to reroll every unlocked entry.
type RerollRequest struct {
	RequestID string
}

// RerollResult is the settled verdict of one reroll request.
type RerollResult struct {
	RequestID   string
	Day         int
	Generation  int
	RerollsLeft int
	Rerolled    []BoardEntry
	Rejected    bool
}

// BoardStats summarises the board generation, locks and reroll counters.
type BoardStats struct {
	Day          int
	Generation   int
	Locked       int
	RerollsLeft  int
	RerollsUsed  int
	DaysAdvanced int
}

// snapshotVersion marks the snapshot envelope format produced by this
// implementation.
const snapshotVersion = 1

// snapshotSeen records the first settled result of a request id so replays
// are idempotent across calls and snapshot restores.
type snapshotSeen struct {
	RequestID string       `json:"request_id"`
	Result    RerollResult `json:"result"`
}

// snapshotEnvelope is the persisted representation of the board.
type snapshotEnvelope struct {
	Version      int            `json:"version"`
	Config       BoardConfig    `json:"config"`
	Day          int            `json:"day"`
	Generation   int            `json:"generation"`
	RerollsLeft  int            `json:"rerolls_left"`
	RerollsUsed  int            `json:"rerolls_used"`
	DaysAdvanced int            `json:"days_advanced"`
	IDSequence   int64          `json:"id_sequence"`
	Entries      []BoardEntry   `json:"entries"`
	Seen         []snapshotSeen `json:"seen"`
}

// CommissionBoardReroll owns the daily commission board, its lock markers and
// the reroll budget. All state transitions are serialised by mu so that the
// request-id ledger and the per-day budget stay consistent under concurrent
// calls.
type CommissionBoardReroll struct {
	cfg BoardConfig
	mu  sync.Mutex

	day          int
	generation   int
	entries      []BoardEntry
	lockedCount  int
	rerollsLeft  int
	rerollsUsed  int
	daysAdvanced int
	idSequence   int64
	seen         map[string]RerollResult
}

// NewCommissionBoardReroll builds a board with the given configuration.
func NewCommissionBoardReroll(cfg BoardConfig) (*CommissionBoardReroll, error) {
	if cfg.EntryCount <= 0 || cfg.DailyRerolls <= 0 || cfg.MaxLocked <= 0 || cfg.MaxLocked > cfg.EntryCount {
		return nil, ErrInvalidConfig
	}

	board := &CommissionBoardReroll{
		cfg:         cfg,
		day:         1,
		generation:  1,
		entries:     make([]BoardEntry, cfg.EntryCount),
		rerollsLeft: cfg.DailyRerolls,
		seen:        make(map[string]RerollResult),
	}
	for slot := 1; slot <= cfg.EntryCount; slot++ {
		board.entries[slot-1] = BoardEntry{
			Slot:       slot,
			EntryID:    board.nextEntryID(),
			Locked:     false,
			Generation: 1,
		}
	}
	return board, nil
}

// Config returns the limits the board was built with.
func (b *CommissionBoardReroll) Config() BoardConfig {
	return b.cfg
}

// Day returns the current day number.
func (b *CommissionBoardReroll) Day() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.day
}

// AdvanceDay moves to the next day and refreshes the whole board. Unlocked
// entries are redrawn in the new generation while locked entries keep their
// slot and entry identifier. The daily reroll budget is reset to the configured
// maximum and both the day and generation advance by one.
func (b *CommissionBoardReroll) AdvanceDay() (BoardState, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	nextDay := b.day + 1
	nextGeneration := b.generation + 1
	nextEntries := cloneBoardEntries(b.entries)
	for i := range nextEntries {
		entry := &nextEntries[i]
		if entry.Locked {
			// Locked entries are carried over verbatim: same slot, same
			// identifier and same lock marker; they are never redrawn.
			continue
		}
		entry.EntryID = b.nextEntryID()
		entry.Generation = nextGeneration
	}

	b.day = nextDay
	b.generation = nextGeneration
	b.entries = nextEntries
	b.rerollsLeft = b.cfg.DailyRerolls
	b.daysAdvanced++

	return BoardState{
		Day:         b.day,
		Generation:  b.generation,
		RerollsLeft: b.rerollsLeft,
		Entries:     cloneBoardEntries(b.entries),
	}, nil
}

// Entry returns one entry by slot.
func (b *CommissionBoardReroll) Entry(slot int) (BoardEntry, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if slot < 1 || slot > len(b.entries) {
		return BoardEntry{}, false
	}
	return b.entries[slot-1], true
}

// Entries returns the whole board in slot order.
func (b *CommissionBoardReroll) Entries() []BoardEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	return cloneBoardEntries(b.entries)
}

// Lock marks one entry as locked against rerolls. Locking an already locked
// slot is idempotent.
func (b *CommissionBoardReroll) Lock(slot int) (BoardEntry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	index := slot - 1
	if index < 0 || index >= len(b.entries) {
		return BoardEntry{}, ErrSlotNotFound
	}
	entry := &b.entries[index]
	if entry.Locked {
		return *entry, nil
	}
	if b.lockedCount >= b.cfg.MaxLocked {
		return BoardEntry{}, ErrLockLimit
	}
	entry.Locked = true
	b.lockedCount++
	return *entry, nil
}

// Unlock removes the lock marker of one entry. Unlocking an unlocked slot is
// idempotent.
func (b *CommissionBoardReroll) Unlock(slot int) (BoardEntry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	index := slot - 1
	if index < 0 || index >= len(b.entries) {
		return BoardEntry{}, ErrSlotNotFound
	}
	entry := &b.entries[index]
	if !entry.Locked {
		return *entry, nil
	}
	entry.Locked = false
	b.lockedCount--
	return *entry, nil
}

// Reroll replaces every unlocked entry and consumes one reroll. A request id
// settles exactly once: replays return the first result without touching the
// budget.
func (b *CommissionBoardReroll) Reroll(req RerollRequest) (RerollResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if req.RequestID == "" {
		return RerollResult{}, ErrInvalidRequest
	}
	if cached, ok := b.seen[req.RequestID]; ok {
		return cloneRerollResult(cached), nil
	}
	if b.rerollsLeft <= 0 {
		return RerollResult{}, ErrRerollBudget
	}
	return b.settleRerollLocked(req.RequestID), nil
}

// RerollBatch settles several reroll requests of the same frame in ascending
// request ID order. Every request is adjudicated independently against the
// evolving budget; budget rejections are reported per result and never consume
// budget. Duplicate request ids within the batch or an empty batch reject the
// whole batch before any state change.
func (b *CommissionBoardReroll) RerollBatch(reqs []RerollRequest) ([]RerollResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(reqs) == 0 {
		return nil, ErrInvalidRequest
	}

	ordered := make([]RerollRequest, len(reqs))
	copy(ordered, reqs)
	withinBatch := make(map[string]struct{}, len(ordered))
	for _, req := range ordered {
		if req.RequestID == "" {
			return nil, ErrInvalidRequest
		}
		if _, duplicated := withinBatch[req.RequestID]; duplicated {
			return nil, ErrInvalidRequest
		}
		withinBatch[req.RequestID] = struct{}{}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].RequestID < ordered[j].RequestID
	})

	results := make([]RerollResult, 0, len(ordered))
	for _, req := range ordered {
		if cached, ok := b.seen[req.RequestID]; ok {
			results = append(results, cloneRerollResult(cached))
			continue
		}
		if b.rerollsLeft <= 0 {
			results = append(results, RerollResult{
				RequestID:   req.RequestID,
				Day:         b.day,
				Generation:  b.generation,
				RerollsLeft: b.rerollsLeft,
				Rerolled:    nil,
				Rejected:    true,
			})
			continue
		}
		results = append(results, b.settleRerollLocked(req.RequestID))
	}
	return results, nil
}

// Stats reports the day, generation, locks and reroll counters.
func (b *CommissionBoardReroll) Stats() BoardStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return BoardStats{
		Day:          b.day,
		Generation:   b.generation,
		Locked:       b.lockedCount,
		RerollsLeft:  b.rerollsLeft,
		RerollsUsed:  b.rerollsUsed,
		DaysAdvanced: b.daysAdvanced,
	}
}

// SaveState exports the day, generation, entries, locks and reroll counters.
func (b *CommissionBoardReroll) SaveState() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snap := snapshotEnvelope{
		Version:      snapshotVersion,
		Config:       b.cfg,
		Day:          b.day,
		Generation:   b.generation,
		RerollsLeft:  b.rerollsLeft,
		RerollsUsed:  b.rerollsUsed,
		DaysAdvanced: b.daysAdvanced,
		IDSequence:   b.idSequence,
		Entries:      cloneBoardEntries(b.entries),
		Seen:         make([]snapshotSeen, 0, len(b.seen)),
	}
	for requestID, result := range b.seen {
		snap.Seen = append(snap.Seen, snapshotSeen{
			RequestID: requestID,
			Result:    cloneRerollResult(result),
		})
	}
	sort.Slice(snap.Seen, func(i, j int) bool {
		return snap.Seen[i].RequestID < snap.Seen[j].RequestID
	})

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// LoadState replaces the whole board state from a snapshot. Any unrecognised or
// inconsistent payload yields ErrBadSnapshot and leaves the current board
// untouched.
func (b *CommissionBoardReroll) LoadState(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap snapshotEnvelope
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snap, b.cfg); err != nil {
		return ErrBadSnapshot
	}

	seen := make(map[string]RerollResult, len(snap.Seen))
	for _, item := range snap.Seen {
		seen[item.RequestID] = cloneRerollResult(item.Result)
	}

	b.day = snap.Day
	b.generation = snap.Generation
	b.entries = cloneBoardEntries(snap.Entries)
	b.lockedCount = countLockedEntries(b.entries)
	b.rerollsLeft = snap.RerollsLeft
	b.rerollsUsed = snap.RerollsUsed
	b.daysAdvanced = snap.DaysAdvanced
	b.idSequence = snap.IDSequence
	b.seen = seen
	return nil
}

// settleRerollLocked performs one budget-consuming reroll. The caller must hold
// b.mu and have already validated the request id, the idempotency ledger and
// the remaining budget. Every unlocked entry is redrawn together in the new
// generation; locked entries are carried over untouched.
func (b *CommissionBoardReroll) settleRerollLocked(requestID string) RerollResult {
	nextGeneration := b.generation + 1
	nextEntries := cloneBoardEntries(b.entries)
	rerolled := make([]BoardEntry, 0, len(nextEntries))

	for i := range nextEntries {
		entry := &nextEntries[i]
		if entry.Locked {
			continue
		}
		entry.EntryID = b.nextEntryID()
		entry.Generation = nextGeneration
		rerolled = append(rerolled, *entry)
	}

	b.generation = nextGeneration
	b.entries = nextEntries
	b.rerollsLeft--
	b.rerollsUsed++

	result := RerollResult{
		RequestID:   requestID,
		Day:         b.day,
		Generation:  b.generation,
		RerollsLeft: b.rerollsLeft,
		Rerolled:    rerolled,
		Rejected:    false,
	}
	b.seen[requestID] = cloneRerollResult(result)
	return result
}

// nextEntryID returns a board-unique identifier from the monotonic sequence.
// It must be called with b.mu held or before the board is shared.
func (b *CommissionBoardReroll) nextEntryID() string {
	b.idSequence++
	return fmt.Sprintf("C%04d", b.idSequence)
}

func cloneBoardEntries(entries []BoardEntry) []BoardEntry {
	cloned := make([]BoardEntry, len(entries))
	copy(cloned, entries)
	return cloned
}

func cloneRerollResult(result RerollResult) RerollResult {
	cloned := result
	if result.Rerolled != nil {
		cloned.Rerolled = cloneBoardEntries(result.Rerolled)
	}
	return cloned
}

func countLockedEntries(entries []BoardEntry) int {
	locked := 0
	for _, entry := range entries {
		if entry.Locked {
			locked++
		}
	}
	return locked
}

// validateSnapshot checks that a decoded snapshot is structurally consistent
// with the board configuration and the invariants maintained by this type.
func validateSnapshot(snap snapshotEnvelope, cfg BoardConfig) error {
	if snap.Version != snapshotVersion {
		return errors.New("unsupported snapshot version")
	}
	if snap.Config != cfg {
		return errors.New("snapshot configuration does not match the board")
	}
	if snap.Day < 1 || snap.Generation < 1 {
		return errors.New("snapshot day and generation must be positive")
	}
	if snap.Day != snap.DaysAdvanced+1 {
		return errors.New("snapshot day does not match the advanced-day counter")
	}
	if snap.RerollsLeft < 0 || snap.RerollsLeft > cfg.DailyRerolls {
		return errors.New("snapshot reroll budget is out of range")
	}
	if snap.RerollsUsed < 0 || snap.DaysAdvanced < 0 || snap.IDSequence < 0 {
		return errors.New("snapshot counters are negative")
	}
	if len(snap.Entries) != cfg.EntryCount {
		return errors.New("snapshot entry count does not match the configuration")
	}

	seenIDs := make(map[string]struct{}, len(snap.Entries))
	locked := 0
	for i, entry := range snap.Entries {
		if entry.Slot != i+1 {
			return errors.New("snapshot slots must be consecutive from one")
		}
		if entry.EntryID == "" {
			return errors.New("snapshot entry has an empty identifier")
		}
		if _, exists := seenIDs[entry.EntryID]; exists {
			return errors.New("snapshot entry identifiers must be unique")
		}
		seenIDs[entry.EntryID] = struct{}{}
		if entry.Generation < 1 {
			return errors.New("snapshot entry generation must be positive")
		}
		if entry.Locked {
			locked++
			if locked > cfg.MaxLocked {
				return errors.New("snapshot lock count exceeds the lock limit")
			}
		}
	}

	for _, item := range snap.Seen {
		if item.RequestID == "" || item.Result.RequestID != item.RequestID {
			return errors.New("snapshot request ledger entry is inconsistent")
		}
		if item.Result.Rejected {
			return errors.New("snapshot request ledger only stores settlements")
		}
	}
	return nil
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// CommissionBoardReroll owns the daily commission board, its lock markers and
// the reroll budget.
type CommissionBoardReroll struct {
	cfg BoardConfig
	mu  sync.Mutex
}

// NewCommissionBoardReroll builds a board with the given configuration.
func NewCommissionBoardReroll(cfg BoardConfig) (*CommissionBoardReroll, error) {
	return &CommissionBoardReroll{cfg: cfg}, nil
}

// Config returns the limits the board was built with.
func (b *CommissionBoardReroll) Config() BoardConfig {
	return b.cfg
}

// Day returns the current day number.
func (b *CommissionBoardReroll) Day() int {
	return 0
}

// AdvanceDay moves to the next day and refreshes the whole board.
func (b *CommissionBoardReroll) AdvanceDay() (BoardState, error) {
	return BoardState{}, errNotImplemented
}

// Entry returns one entry by slot.
func (b *CommissionBoardReroll) Entry(slot int) (BoardEntry, bool) {
	return BoardEntry{}, false
}

// Entries returns the whole board in slot order.
func (b *CommissionBoardReroll) Entries() []BoardEntry {
	return nil
}

// Lock marks one entry as locked against rerolls.
func (b *CommissionBoardReroll) Lock(slot int) (BoardEntry, error) {
	return BoardEntry{}, errNotImplemented
}

// Unlock removes the lock marker of one entry.
func (b *CommissionBoardReroll) Unlock(slot int) (BoardEntry, error) {
	return BoardEntry{}, errNotImplemented
}

// Reroll replaces every unlocked entry and consumes one reroll.
func (b *CommissionBoardReroll) Reroll(req RerollRequest) (RerollResult, error) {
	return RerollResult{}, errNotImplemented
}

// RerollBatch settles several reroll requests of the same frame in ascending
// request ID order.
func (b *CommissionBoardReroll) RerollBatch(reqs []RerollRequest) ([]RerollResult, error) {
	return nil, errNotImplemented
}

// Stats reports the day, generation, locks and reroll counters.
func (b *CommissionBoardReroll) Stats() BoardStats {
	return BoardStats{}
}

// SaveState exports the day, generation, entries, locks and reroll counters.
func (b *CommissionBoardReroll) SaveState() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadState replaces the whole board state from a snapshot.
func (b *CommissionBoardReroll) LoadState(data []byte) error {
	return errNotImplemented
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while summoning, advancing frames and restoring state.
var (
	ErrInvalidConfig   = errors.New("invalid summon configuration")
	ErrInvalidRequest  = errors.New("invalid summon request")
	ErrInvalidFrame    = errors.New("invalid frame count")
	ErrNoSlot          = errors.New("no free summon slot")
	ErrSummonExists    = errors.New("summon identity already in use")
	ErrSummonRetired   = errors.New("summon identity already retired")
	ErrSummonNotFound  = errors.New("summon not found")
	ErrSummonNotActive = errors.New("summon not active")
	ErrBadSnapshot     = errors.New("malformed summon snapshot")
)

// SummonConfig carries the summon slot budget, the per-summon lifetime cap and
// the restore window used while a summon is suspended.
type SummonConfig struct {
	SlotBudget          int
	LifetimeFrames      int
	RestoreWindowFrames int
}

// SummonState is the lifecycle phase of one summon contract.
type SummonState int

const (
	SummonPending SummonState = iota
	SummonActive
	SummonSuspended
	SummonReclaimed
	SummonDismissed
)

// SummonRequest asks to place one summon on the field.
type SummonRequest struct {
	RequestID      string
	SummonerID     string
	SummonID       string
	LifetimeFrames int
}

// SummonContract is one occupied summon slot and its remaining lifetime.
type SummonContract struct {
	RequestID       string
	SummonerID      string
	SummonID        string
	Slot            int
	State           SummonState
	RemainingFrames int
	SummonedFrame   int
	SuspendedFrame  int
	SuspendedFrames int
}

// SummonOutcome is the per-request verdict returned by a batch summon.
type SummonOutcome struct {
	RequestID string
	Contract  SummonContract
	Rejected  bool
}

// SummonEventKind classifies a frame event emitted while advancing.
type SummonEventKind int

const (
	SummonEventReclaimed SummonEventKind = iota + 1
)

// SummonEvent is one reclaim record produced by Advance.
type SummonEvent struct {
	Frame    int
	SummonID string
	Slot     int
	Kind     SummonEventKind
}

// SummonStats summarises the current occupancy of the arbiter.
type SummonStats struct {
	Active    int
	Suspended int
	FreeSlots int
	Reclaimed int
	Dismissed int
	Requests  int
}

// SummonSlotArbiter owns summon slots, contracts, their remaining lifetime and
// the suspended contracts of summoners that left the battle area.
type SummonSlotArbiter struct {
	cfg   SummonConfig
	frame int
	mu    sync.Mutex
}

// NewSummonSlotArbiter builds an arbiter with the given configuration.
func NewSummonSlotArbiter(cfg SummonConfig) (*SummonSlotArbiter, error) {
	return &SummonSlotArbiter{cfg: cfg}, nil
}

// Config returns the limits the arbiter was built with.
func (a *SummonSlotArbiter) Config() SummonConfig {
	return a.cfg
}

// SetFrame moves the logical frame counter used for summon and suspend stamps.
func (a *SummonSlotArbiter) SetFrame(frame int) {
}

// Frame returns the current logical frame.
func (a *SummonSlotArbiter) Frame() int {
	return 0
}

// Summon occupies one summon slot and starts the contract lifetime.
func (a *SummonSlotArbiter) Summon(req SummonRequest) (SummonContract, error) {
	return SummonContract{}, errNotImplemented
}

// SummonBatch adjudicates several summon requests of the same frame in
// ascending request ID order.
func (a *SummonSlotArbiter) SummonBatch(reqs []SummonRequest) ([]SummonOutcome, error) {
	return nil, errNotImplemented
}

// Advance moves the frame counter and decrements active lifetimes.
func (a *SummonSlotArbiter) Advance(frames int) ([]SummonEvent, error) {
	return nil, errNotImplemented
}

// LeaveArea suspends every active contract of one summoner.
func (a *SummonSlotArbiter) LeaveArea(summonerID string) (int, error) {
	return 0, errNotImplemented
}

// ReturnToArea restores suspended contracts that are still inside the restore
// window.
func (a *SummonSlotArbiter) ReturnToArea(summonerID string) (int, error) {
	return 0, errNotImplemented
}

// Dismiss reclaims one active or suspended contract.
func (a *SummonSlotArbiter) Dismiss(summonID string) error {
	return errNotImplemented
}

// Lookup returns the current contract of one summon identity.
func (a *SummonSlotArbiter) Lookup(summonID string) (SummonContract, bool) {
	return SummonContract{}, false
}

// Active returns the active contracts of one summoner ordered by slot.
func (a *SummonSlotArbiter) Active(summonerID string) []SummonContract {
	return nil
}

// Stats reports active, suspended, free slot, reclaimed and dismissed counts.
func (a *SummonSlotArbiter) Stats() SummonStats {
	return SummonStats{}
}

// Snapshot exports the configuration, frame, slots, request records and
// counters.
func (a *SummonSlotArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *SummonSlotArbiter) Restore(data []byte) error {
	return errNotImplemented
}

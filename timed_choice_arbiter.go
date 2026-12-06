package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported by the timed choice arbiter.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrSegmentExists   = errors.New("segment already exists")
	ErrSegmentNotFound = errors.New("segment not found")
	ErrOptionExists    = errors.New("option already exists")
	ErrOptionNotFound  = errors.New("option not found")
	ErrOptionsBudget   = errors.New("timed option budget exhausted")
	ErrCountdownBudget = errors.New("countdown frame budget exceeded")
	ErrPauseBudget     = errors.New("pause frame budget exhausted")
	ErrNotInteractive  = errors.New("segment is not interactive")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// TimedChoiceConfig carries the bounds applied to every dialogue segment.
type TimedChoiceConfig struct {
	MaxCountdownFrames   int
	MaxOptionsPerSegment int
	MaxPauseFrames       int
}

// ChoiceStatus is the lifecycle marker of one timed choice segment.
type ChoiceStatus string

const (
	ChoicePending   ChoiceStatus = "pending"
	ChoiceCountdown ChoiceStatus = "countdown"
	ChoiceFrozen    ChoiceStatus = "frozen"
	ChoiceSelected  ChoiceStatus = "selected"
	ChoiceDefaulted ChoiceStatus = "defaulted"
	ChoiceEnded     ChoiceStatus = "ended"
)

// TimedOption is one selectable answer of a timed choice.
type TimedOption struct {
	OptionID string
	Label    string
}

// ChoiceOutcome is the settled result of one timed choice segment.
type ChoiceOutcome struct {
	SegmentID      string
	Status         ChoiceStatus
	ChosenOptionID string
	DefaultBranch  string
	ByDefault      bool
	RequestID      string
}

// TimedSegmentState is a read-only view of one segment.
type TimedSegmentState struct {
	SegmentID       string
	Status          ChoiceStatus
	RemainingFrames int
	PauseFramesUsed int
	OptionCount     int
	DefaultBranch   string
}

// TimedChoiceStats aggregates the arbiter occupancy.
type TimedChoiceStats struct {
	Segments        int
	Active          int
	PlayerChoices   int
	DefaultBranches int
	PauseFramesUsed int
}

type timedSegment struct {
	id             string
	status         ChoiceStatus
	declaredFrames int
	remaining      int
	defaultBranch  string
	options        []TimedOption
	optionIndex    map[string]bool
	pauseUsed      int
	outcome        ChoiceOutcome
}

// TimedChoiceArbiter owns dialogue segments, their countdown frames and the
// settled outcomes of timed choices.
type TimedChoiceArbiter struct {
	cfg             TimedChoiceConfig
	mu              sync.Mutex
	segments        map[string]*timedSegment
	requests        map[string]ChoiceOutcome
	pauseFramesUsed int
}

// NewTimedChoiceArbiter builds an empty arbiter with the given bounds.
func NewTimedChoiceArbiter(cfg TimedChoiceConfig) *TimedChoiceArbiter {
	return &TimedChoiceArbiter{
		cfg:      cfg,
		segments: make(map[string]*timedSegment),
		requests: make(map[string]ChoiceOutcome),
	}
}

// Config returns the bounds the arbiter was built with.
func (a *TimedChoiceArbiter) Config() TimedChoiceConfig {
	return a.cfg
}

// BeginSegment registers a pending dialogue segment with its declared
// countdown length and default branch.
func (a *TimedChoiceArbiter) BeginSegment(segmentID string, countdownFrames int, defaultBranch string) error {
	return errNotImplemented
}

// AddOption appends one selectable answer to a pending segment.
func (a *TimedChoiceArbiter) AddOption(segmentID, optionID, label string) error {
	return errNotImplemented
}

// Options returns the options currently held by a segment.
func (a *TimedChoiceArbiter) Options(segmentID string) ([]TimedOption, error) {
	return nil, errNotImplemented
}

// StartCountdown moves a pending segment into the countdown state.
func (a *TimedChoiceArbiter) StartCountdown(segmentID string) error {
	return errNotImplemented
}

// Pause freezes a countdown segment for the declared pause span.
func (a *TimedChoiceArbiter) Pause(segmentID string, frames int) error {
	return errNotImplemented
}

// Resume returns a frozen segment to the countdown state.
func (a *TimedChoiceArbiter) Resume(segmentID string) error {
	return errNotImplemented
}

// SubmitChoice settles a countdown segment with the player's answer.
func (a *TimedChoiceArbiter) SubmitChoice(segmentID, optionID, requestID string) (ChoiceOutcome, error) {
	return ChoiceOutcome{}, errNotImplemented
}

// AdvanceFrames advances the countdown of one segment by logical frames.
func (a *TimedChoiceArbiter) AdvanceFrames(segmentID string, frames int) error {
	return errNotImplemented
}

// Outcome returns the settled outcome of a segment.
func (a *TimedChoiceArbiter) Outcome(segmentID string) (ChoiceOutcome, bool) {
	return ChoiceOutcome{}, false
}

// SegmentState returns the current state of a segment.
func (a *TimedChoiceArbiter) SegmentState(segmentID string) (TimedSegmentState, error) {
	return TimedSegmentState{}, errNotImplemented
}

// EndSegment closes a segment and clears its unresolved options.
func (a *TimedChoiceArbiter) EndSegment(segmentID string) error {
	return errNotImplemented
}

// Stats reports segment, choice and pause frame counters.
func (a *TimedChoiceArbiter) Stats() TimedChoiceStats {
	return TimedChoiceStats{}
}

// Snapshot exports every segment, request record and counter.
func (a *TimedChoiceArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *TimedChoiceArbiter) Restore(data []byte) error {
	return errNotImplemented
}

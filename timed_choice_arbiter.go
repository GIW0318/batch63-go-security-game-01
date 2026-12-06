package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb-batch63-go-game-dev-06/timed-choice-arbiter"
	snapshotVersion = 1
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
	optionIndex    map[string]struct{}
	pauseUsed      int
	settled        bool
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
	playerChoices   int
	defaultBranches int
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

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validStatus(status ChoiceStatus) bool {
	switch status {
	case ChoicePending, ChoiceCountdown, ChoiceFrozen, ChoiceSelected, ChoiceDefaulted, ChoiceEnded:
		return true
	default:
		return false
	}
}

// BeginSegment registers a pending dialogue segment with its declared
// countdown length and default branch.
func (a *TimedChoiceArbiter) BeginSegment(segmentID string, countdownFrames int, defaultBranch string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(segmentID) || isBlank(defaultBranch) || countdownFrames <= 0 {
		return ErrInvalidRequest
	}
	if countdownFrames > a.cfg.MaxCountdownFrames {
		return ErrCountdownBudget
	}
	if _, exists := a.segments[segmentID]; exists {
		return ErrSegmentExists
	}

	a.segments[segmentID] = &timedSegment{
		id:             segmentID,
		status:         ChoicePending,
		declaredFrames: countdownFrames,
		remaining:      countdownFrames,
		defaultBranch:  defaultBranch,
		optionIndex:    make(map[string]struct{}),
	}
	return nil
}

// AddOption appends one selectable answer to a pending segment.
func (a *TimedChoiceArbiter) AddOption(segmentID, optionID, label string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(segmentID) {
		return ErrInvalidRequest
	}
	segment, ok := a.segments[segmentID]
	if !ok {
		return ErrSegmentNotFound
	}
	if isBlank(optionID) || isBlank(label) {
		return ErrInvalidRequest
	}
	if segment.status != ChoicePending {
		return ErrNotInteractive
	}
	if _, exists := segment.optionIndex[optionID]; exists {
		return ErrOptionExists
	}
	if len(segment.options) >= a.cfg.MaxOptionsPerSegment {
		return ErrOptionsBudget
	}

	segment.options = append(segment.options, TimedOption{OptionID: optionID, Label: label})
	segment.optionIndex[optionID] = struct{}{}
	return nil
}

// Options returns the options currently held by a segment.
func (a *TimedChoiceArbiter) Options(segmentID string) ([]TimedOption, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(segmentID) {
		return nil, ErrInvalidRequest
	}
	segment, ok := a.segments[segmentID]
	if !ok {
		return nil, ErrSegmentNotFound
	}

	options := make([]TimedOption, len(segment.options))
	copy(options, segment.options)
	return options, nil
}

// StartCountdown moves a pending segment into the countdown state.
func (a *TimedChoiceArbiter) StartCountdown(segmentID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(segmentID) {
		return ErrInvalidRequest
	}
	segment, ok := a.segments[segmentID]
	if !ok {
		return ErrSegmentNotFound
	}
	if segment.status != ChoicePending {
		return ErrNotInteractive
	}
	if len(segment.options) == 0 {
		return ErrInvalidRequest
	}

	segment.status = ChoiceCountdown
	segment.remaining = segment.declaredFrames
	return nil
}

// Pause freezes a countdown segment and charges the pause span against the
// cumulative pause budget of the segment.
func (a *TimedChoiceArbiter) Pause(segmentID string, frames int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(segmentID) {
		return ErrInvalidRequest
	}
	segment, ok := a.segments[segmentID]
	if !ok {
		return ErrSegmentNotFound
	}
	if frames <= 0 {
		return ErrInvalidRequest
	}
	if segment.status != ChoiceCountdown {
		return ErrNotInteractive
	}
	if segment.pauseUsed+frames > a.cfg.MaxPauseFrames {
		return ErrPauseBudget
	}

	segment.status = ChoiceFrozen
	segment.pauseUsed += frames
	a.pauseFramesUsed += frames
	return nil
}

// Resume returns a frozen segment to the countdown state without restarting
// the remaining frames that were frozen.
func (a *TimedChoiceArbiter) Resume(segmentID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(segmentID) {
		return ErrInvalidRequest
	}
	segment, ok := a.segments[segmentID]
	if !ok {
		return ErrSegmentNotFound
	}
	if segment.status != ChoiceFrozen {
		return ErrNotInteractive
	}

	segment.status = ChoiceCountdown
	return nil
}

// SubmitChoice settles a countdown segment with the player's answer. A
// request id is settled at most once; a repeated submission returns the
// first outcome without touching the segment again.
func (a *TimedChoiceArbiter) SubmitChoice(segmentID, optionID, requestID string) (ChoiceOutcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(segmentID) || isBlank(requestID) {
		return ChoiceOutcome{}, ErrInvalidRequest
	}
	if prior, ok := a.requests[requestID]; ok {
		return prior, nil
	}

	segment, ok := a.segments[segmentID]
	if !ok {
		return ChoiceOutcome{}, ErrSegmentNotFound
	}
	if segment.status != ChoiceCountdown {
		return ChoiceOutcome{}, ErrNotInteractive
	}
	if _, exists := segment.optionIndex[optionID]; !exists {
		return ChoiceOutcome{}, ErrOptionNotFound
	}

	outcome := ChoiceOutcome{
		SegmentID:      segment.id,
		Status:         ChoiceSelected,
		ChosenOptionID: optionID,
		DefaultBranch:  segment.defaultBranch,
		ByDefault:      false,
		RequestID:      requestID,
	}
	segment.status = ChoiceSelected
	segment.settled = true
	segment.outcome = outcome
	a.requests[requestID] = outcome
	a.playerChoices++
	return outcome, nil
}

// AdvanceFrames advances the countdown of one segment by logical frames.
// A frozen segment acknowledges the tick without moving its remaining
// frames; reaching zero settles the declared default branch.
func (a *TimedChoiceArbiter) AdvanceFrames(segmentID string, frames int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(segmentID) {
		return ErrInvalidRequest
	}
	segment, ok := a.segments[segmentID]
	if !ok {
		return ErrSegmentNotFound
	}
	if frames <= 0 {
		return ErrInvalidRequest
	}

	switch segment.status {
	case ChoiceCountdown:
		segment.remaining -= frames
		if segment.remaining > 0 {
			return nil
		}
		segment.remaining = 0
		a.settleDefaultLocked(segment)
		return nil
	case ChoiceFrozen:
		return nil
	default:
		return ErrNotInteractive
	}
}

// settleDefaultLocked records the default-branch settlement. The caller
// must hold a.mu.
func (a *TimedChoiceArbiter) settleDefaultLocked(segment *timedSegment) {
	outcome := ChoiceOutcome{
		SegmentID:     segment.id,
		Status:        ChoiceDefaulted,
		DefaultBranch: segment.defaultBranch,
		ByDefault:     true,
	}
	segment.status = ChoiceDefaulted
	segment.settled = true
	segment.outcome = outcome
	a.defaultBranches++
}

// Outcome returns the settled outcome of a segment.
func (a *TimedChoiceArbiter) Outcome(segmentID string) (ChoiceOutcome, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	segment, ok := a.segments[segmentID]
	if !ok || !segment.settled {
		return ChoiceOutcome{}, false
	}
	return segment.outcome, true
}

// SegmentState returns the current state of a segment.
func (a *TimedChoiceArbiter) SegmentState(segmentID string) (TimedSegmentState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(segmentID) {
		return TimedSegmentState{}, ErrInvalidRequest
	}
	segment, ok := a.segments[segmentID]
	if !ok {
		return TimedSegmentState{}, ErrSegmentNotFound
	}

	return TimedSegmentState{
		SegmentID:       segment.id,
		Status:          segment.status,
		RemainingFrames: segment.remaining,
		PauseFramesUsed: segment.pauseUsed,
		OptionCount:     len(segment.options),
		DefaultBranch:   segment.defaultBranch,
	}, nil
}

// EndSegment closes a segment and clears its unresolved options.
func (a *TimedChoiceArbiter) EndSegment(segmentID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(segmentID) {
		return ErrInvalidRequest
	}
	segment, ok := a.segments[segmentID]
	if !ok {
		return ErrSegmentNotFound
	}
	if segment.status == ChoiceEnded {
		return ErrNotInteractive
	}

	segment.status = ChoiceEnded
	segment.options = nil
	segment.optionIndex = make(map[string]struct{})
	return nil
}

// Stats reports segment, active segment, player choice, default branch and
// cumulative pause frame counters.
func (a *TimedChoiceArbiter) Stats() TimedChoiceStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := TimedChoiceStats{
		Segments:        len(a.segments),
		PlayerChoices:   a.playerChoices,
		DefaultBranches: a.defaultBranches,
		PauseFramesUsed: a.pauseFramesUsed,
	}
	for _, segment := range a.segments {
		switch segment.status {
		case ChoicePending, ChoiceCountdown, ChoiceFrozen:
			stats.Active++
		}
	}
	return stats
}

type snapshotPayload struct {
	Magic           string                   `json:"magic"`
	Version         int                      `json:"version"`
	PauseFramesUsed int                      `json:"pause_frames_used"`
	PlayerChoices   int                      `json:"player_choices"`
	DefaultBranches int                      `json:"default_branches"`
	Segments        []snapshotSegment        `json:"segments"`
	Requests        map[string]ChoiceOutcome `json:"requests"`
}

type snapshotSegment struct {
	ID             string        `json:"id"`
	Status         ChoiceStatus  `json:"status"`
	DeclaredFrames int           `json:"declared_frames"`
	Remaining      int           `json:"remaining"`
	DefaultBranch  string        `json:"default_branch"`
	Options        []TimedOption `json:"options"`
	PauseUsed      int           `json:"pause_used"`
	Settled        bool          `json:"settled"`
	Outcome        ChoiceOutcome `json:"outcome"`
}

// Snapshot exports every segment, request record and counter.
func (a *TimedChoiceArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := snapshotPayload{
		Magic:           snapshotMagic,
		Version:         snapshotVersion,
		PauseFramesUsed: a.pauseFramesUsed,
		PlayerChoices:   a.playerChoices,
		DefaultBranches: a.defaultBranches,
		Segments:        make([]snapshotSegment, 0, len(a.segments)),
		Requests:        make(map[string]ChoiceOutcome, len(a.requests)),
	}
	for requestID, outcome := range a.requests {
		payload.Requests[requestID] = outcome
	}
	for _, segment := range a.segments {
		options := make([]TimedOption, len(segment.options))
		copy(options, segment.options)
		payload.Segments = append(payload.Segments, snapshotSegment{
			ID:             segment.id,
			Status:         segment.status,
			DeclaredFrames: segment.declaredFrames,
			Remaining:      segment.remaining,
			DefaultBranch:  segment.defaultBranch,
			Options:        options,
			PauseUsed:      segment.pauseUsed,
			Settled:        segment.settled,
			Outcome:        segment.outcome,
		})
	}
	sort.Slice(payload.Segments, func(i, j int) bool {
		return payload.Segments[i].ID < payload.Segments[j].ID
	})

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot. A rejected
// payload (empty or unrecognized) returns ErrBadSnapshot and leaves the
// current arbiter content unchanged.
func (a *TimedChoiceArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	segments := make(map[string]*timedSegment, len(payload.Segments))
	for _, recorded := range payload.Segments {
		if isBlank(recorded.ID) || !validStatus(recorded.Status) || recorded.DeclaredFrames <= 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := segments[recorded.ID]; duplicate {
			return ErrBadSnapshot
		}
		if isBlank(recorded.DefaultBranch) {
			return ErrBadSnapshot
		}

		optionIndex := make(map[string]struct{}, len(recorded.Options))
		for _, option := range recorded.Options {
			if isBlank(option.OptionID) || isBlank(option.Label) {
				return ErrBadSnapshot
			}
			if _, exists := optionIndex[option.OptionID]; exists {
				return ErrBadSnapshot
			}
			optionIndex[option.OptionID] = struct{}{}
		}

		if recorded.Settled {
			outcome := recorded.Outcome
			if outcome.SegmentID != recorded.ID || !validStatus(outcome.Status) {
				return ErrBadSnapshot
			}
			switch outcome.Status {
			case ChoiceSelected:
				if outcome.ByDefault || outcome.ChosenOptionID == "" || isBlank(outcome.RequestID) {
					return ErrBadSnapshot
				}
			case ChoiceDefaulted:
				if !outcome.ByDefault || outcome.ChosenOptionID != "" || outcome.RequestID != "" {
					return ErrBadSnapshot
				}
			default:
				return ErrBadSnapshot
			}
			if recorded.Status != outcome.Status && recorded.Status != ChoiceEnded {
				return ErrBadSnapshot
			}
		}

		segments[recorded.ID] = &timedSegment{
			id:             recorded.ID,
			status:         recorded.Status,
			declaredFrames: recorded.DeclaredFrames,
			remaining:      recorded.Remaining,
			defaultBranch:  recorded.DefaultBranch,
			options:        recorded.Options,
			optionIndex:    optionIndex,
			pauseUsed:      recorded.PauseUsed,
			settled:        recorded.Settled,
			outcome:        recorded.Outcome,
		}
	}

	requests := make(map[string]ChoiceOutcome, len(payload.Requests))
	for requestID, outcome := range payload.Requests {
		if isBlank(requestID) || outcome.RequestID != requestID || !validStatus(outcome.Status) {
			return ErrBadSnapshot
		}
		requests[requestID] = outcome
	}

	a.mu.Lock()
	a.segments = segments
	a.requests = requests
	a.pauseFramesUsed = payload.PauseFramesUsed
	a.playerChoices = payload.PlayerChoices
	a.defaultBranches = payload.DefaultBranches
	a.mu.Unlock()
	return nil
}

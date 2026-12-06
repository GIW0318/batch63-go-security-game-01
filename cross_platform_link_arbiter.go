package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while binding external accounts, releasing bindings and
// merging game progress.
var (
	ErrInvalidConfig       = errors.New("invalid link config")
	ErrInvalidRequest      = errors.New("invalid request")
	ErrRequestConflict     = errors.New("request id conflict")
	ErrExternalTaken       = errors.New("external account already bound")
	ErrChannelTaken        = errors.New("channel already bound")
	ErrSubjectChannelLimit = errors.New("channel budget exhausted")
	ErrCooldown            = errors.New("binding cooldown active")
	ErrBindingNotFound     = errors.New("binding not found")
	ErrNotBound            = errors.New("subject not bound")
	ErrAlreadyMerged       = errors.New("subject already merged")
	ErrBadSnapshot         = errors.New("malformed link snapshot")
)

// LinkConfig carries the per-subject channel budget and the unbind cooldown.
type LinkConfig struct {
	MaxChannelsPerSubject int
	CooldownFrames        int
}

// Binding is one external account bound to one game subject on one channel.
type Binding struct {
	SubjectID  string
	Channel    string
	ExternalID string
	BoundFrame int
}

// BindIntent is one pending binding request.
type BindIntent struct {
	ReqID      string
	SubjectID  string
	Channel    string
	ExternalID string
}

// LinkOutcome is the settlement result of one pending binding request.
type LinkOutcome struct {
	ReqID    string
	Binding  Binding
	Accepted bool
	Err      error
}

// MergeResult is the merged progress of a target and a source subject.
type MergeResult struct {
	TargetID string
	SourceID string
	Fields   map[string]string
	Carried  []string
}

// LinkStats reports bindings, pending requests and merged subjects.
type LinkStats struct {
	Subjects  int
	Bindings  int
	Pending   int
	Cooldowns int
	Merged    int
	Channels  int
}

// CrossPlatformLinkArbiter owns the binding table, the unbind cooldowns and
// the merged progress records.
type CrossPlatformLinkArbiter struct {
	cfg        LinkConfig
	bindings   map[string]Binding
	bySubject  map[string]map[string]string
	cooldowns  map[string]int
	pending    map[string]BindIntent
	bindReqs   map[string]BindIntent
	unbindReqs map[string]bool
	progress   map[string]map[string]string
	merged     map[string]bool
	merges     map[string]MergeResult
	mu         sync.Mutex
}

// NewCrossPlatformLinkArbiter builds an empty arbiter with the given limits.
func NewCrossPlatformLinkArbiter(cfg LinkConfig) *CrossPlatformLinkArbiter {
	return &CrossPlatformLinkArbiter{
		cfg:        cfg,
		bindings:   make(map[string]Binding),
		bySubject:  make(map[string]map[string]string),
		cooldowns:  make(map[string]int),
		pending:    make(map[string]BindIntent),
		bindReqs:   make(map[string]BindIntent),
		unbindReqs: make(map[string]bool),
		progress:   make(map[string]map[string]string),
		merged:     make(map[string]bool),
		merges:     make(map[string]MergeResult),
	}
}

// Config returns the limits the arbiter was built with.
func (a *CrossPlatformLinkArbiter) Config() LinkConfig {
	return a.cfg
}

// SubmitBind records one binding request to be settled by SettleFrame.
func (a *CrossPlatformLinkArbiter) SubmitBind(reqID, subjectID, channel, externalID string) error {
	return errNotImplemented
}

// SettleFrame settles every pending binding request in request-number order.
func (a *CrossPlatformLinkArbiter) SettleFrame(frame int) ([]LinkOutcome, error) {
	return nil, errNotImplemented
}

// Unbind releases one bound channel and starts the external account cooldown.
func (a *CrossPlatformLinkArbiter) Unbind(reqID, subjectID, channel string, frame int) error {
	return errNotImplemented
}

// Resolve returns the binding of one external account on one channel.
func (a *CrossPlatformLinkArbiter) Resolve(channel, externalID string) (Binding, bool) {
	return Binding{}, false
}

// SubjectLinks returns all bindings of one subject in channel order.
func (a *CrossPlatformLinkArbiter) SubjectLinks(subjectID string) []Binding {
	return nil
}

// CooldownRemaining reports how many frames still block one external account.
func (a *CrossPlatformLinkArbiter) CooldownRemaining(externalID string, frame int) int {
	return 0
}

// SetProgress replaces the progress fields of one subject.
func (a *CrossPlatformLinkArbiter) SetProgress(subjectID string, fields map[string]string) error {
	return errNotImplemented
}

// ProgressOf returns a copy of the stored progress fields of one subject.
func (a *CrossPlatformLinkArbiter) ProgressOf(subjectID string) (map[string]string, bool) {
	return nil, false
}

// MergeProgress merges a source subject into a target subject once.
func (a *CrossPlatformLinkArbiter) MergeProgress(reqID, targetSubjectID, sourceSubjectID string) (MergeResult, error) {
	return MergeResult{}, errNotImplemented
}

// Stats reports bindings, pending requests and merged subjects.
func (a *CrossPlatformLinkArbiter) Stats() LinkStats {
	return LinkStats{}
}

// Snapshot exports bindings, cooldowns, progress and merge records.
func (a *CrossPlatformLinkArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *CrossPlatformLinkArbiter) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors returned while negotiating explicit congestion notification and
// while validating feedback.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrPathExists      = errors.New("path already open")
	ErrPathNotFound    = errors.New("path not found")
	ErrPathBudget      = errors.New("path budget exhausted")
	ErrNotNegotiated   = errors.New("path has not negotiated congestion notification")
	ErrFeedbackInvalid = errors.New("feedback counter invalid")
	ErrStaleGeneration = errors.New("stale path generation")
	ErrBadSnapshot     = errors.New("malformed congestion snapshot")
)

// EcnConfig carries the per connection bound on paths. A non-positive value
// means no bound.
type EcnConfig struct {
	MaxPathsPerConnection int
}

// EcnPathState is the congestion notification state of one path.
type EcnPathState struct {
	ConnID        string
	PathID        string
	LocalSupport  bool
	PeerSupport   bool
	Enabled       bool
	SentMarks     int
	FeedbackMarks int
	UnackedBytes  int
	Generation    int
}

// EcnFeedback is one feedback report offered for validation.
type EcnFeedback struct {
	ConnID       string
	PathID       string
	Marks        int
	CoveredBytes int
	Generation   int
}

// EcnStats reports the current negotiation occupancy.
type EcnStats struct {
	Paths            int
	EnabledPaths     int
	AcceptedFeedback int
	RejectedFeedback int
}

// EcnFeedbackArbiter owns the per path negotiation state, the mark counters
// and the unacknowledged byte baseline.
type EcnFeedbackArbiter struct {
	cfg EcnConfig
	mu  sync.Mutex
}

// NewEcnFeedbackArbiter builds an empty arbiter with the given bound.
func NewEcnFeedbackArbiter(cfg EcnConfig) *EcnFeedbackArbiter {
	return &EcnFeedbackArbiter{cfg: cfg}
}

// Config returns the bound the arbiter was built with.
func (e *EcnFeedbackArbiter) Config() EcnConfig {
	return e.cfg
}

// OpenPath registers one path of one connection.
func (e *EcnFeedbackArbiter) OpenPath(connID, pathID string) error {
	return errNotImplemented
}

// SetLocalSupport records whether the local side declares support.
func (e *EcnFeedbackArbiter) SetLocalSupport(connID, pathID string, supported bool) error {
	return errNotImplemented
}

// SetPeerSupport records whether the peer side declares support.
func (e *EcnFeedbackArbiter) SetPeerSupport(connID, pathID string, supported bool) error {
	return errNotImplemented
}

// MarkSent records marks and bytes sent on an enabled path.
func (e *EcnFeedbackArbiter) MarkSent(connID, pathID string, marks, bytes int) (EcnPathState, error) {
	return EcnPathState{}, errNotImplemented
}

// AcceptFeedback validates and applies one feedback report.
func (e *EcnFeedbackArbiter) AcceptFeedback(fb EcnFeedback) (EcnPathState, error) {
	return EcnPathState{}, errNotImplemented
}

// ResetPath advances the path generation and restarts the counters.
func (e *EcnFeedbackArbiter) ResetPath(connID, pathID string) (EcnPathState, error) {
	return EcnPathState{}, errNotImplemented
}

// PathState returns one path state.
func (e *EcnFeedbackArbiter) PathState(connID, pathID string) (EcnPathState, bool) {
	return EcnPathState{}, false
}

// Stats reports paths, enabled paths and accepted or rejected feedback.
func (e *EcnFeedbackArbiter) Stats() EcnStats {
	return EcnStats{}
}

// Snapshot exports path states, counters, baselines and generations.
func (e *EcnFeedbackArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (e *EcnFeedbackArbiter) Restore(data []byte) error {
	return errNotImplemented
}

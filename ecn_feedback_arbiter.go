package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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

// pathState is the internal, lock-protected view of one path.
type pathState struct {
	connID        string
	pathID        string
	localSupport  bool
	peerSupport   bool
	enabled       bool
	sentMarks     int
	feedbackMarks int
	unackedBytes  int
	generation    int
}

func (p *pathState) snapshot() EcnPathState {
	return EcnPathState{
		ConnID:        p.connID,
		PathID:        p.pathID,
		LocalSupport:  p.localSupport,
		PeerSupport:   p.peerSupport,
		Enabled:       p.enabled,
		SentMarks:     p.sentMarks,
		FeedbackMarks: p.feedbackMarks,
		UnackedBytes:  p.unackedBytes,
		Generation:    p.generation,
	}
}

// ecnSnapshot is the serialized form of an arbiter.
type ecnSnapshot struct {
	Config           EcnConfig      `json:"config"`
	Paths            []EcnPathState `json:"paths"`
	AcceptedFeedback int            `json:"accepted_feedback"`
	RejectedFeedback int            `json:"rejected_feedback"`
}

// EcnFeedbackArbiter owns the per path negotiation state, the mark counters
// and the unacknowledged byte baseline.
type EcnFeedbackArbiter struct {
	mu               sync.Mutex
	cfg              EcnConfig
	conns            map[string]map[string]*pathState
	acceptedFeedback int
	rejectedFeedback int
}

// NewEcnFeedbackArbiter builds an empty arbiter with the given bound.
func NewEcnFeedbackArbiter(cfg EcnConfig) *EcnFeedbackArbiter {
	return &EcnFeedbackArbiter{
		cfg:   cfg,
		conns: make(map[string]map[string]*pathState),
	}
}

// Config returns the bound the arbiter was built with.
func (e *EcnFeedbackArbiter) Config() EcnConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

func validID(id string) bool {
	return strings.TrimSpace(id) != ""
}

// lookup must be called with e.mu held.
func (e *EcnFeedbackArbiter) lookup(connID, pathID string) (*pathState, bool) {
	paths, ok := e.conns[connID]
	if !ok {
		return nil, false
	}
	p, ok := paths[pathID]
	return p, ok
}

// OpenPath registers one path of one connection.
func (e *EcnFeedbackArbiter) OpenPath(connID, pathID string) error {
	if !validID(connID) || !validID(pathID) {
		return ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	paths, ok := e.conns[connID]
	if !ok {
		paths = make(map[string]*pathState)
		e.conns[connID] = paths
	}
	if _, exists := paths[pathID]; exists {
		return ErrPathExists
	}
	if e.cfg.MaxPathsPerConnection > 0 && len(paths) >= e.cfg.MaxPathsPerConnection {
		return ErrPathBudget
	}

	paths[pathID] = &pathState{
		connID:     connID,
		pathID:     pathID,
		generation: 1,
	}
	return nil
}

// SetLocalSupport records whether the local side declares support.
func (e *EcnFeedbackArbiter) SetLocalSupport(connID, pathID string, supported bool) error {
	if !validID(connID) || !validID(pathID) {
		return ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	p, ok := e.lookup(connID, pathID)
	if !ok {
		return ErrPathNotFound
	}
	p.localSupport = supported
	p.enabled = p.localSupport && p.peerSupport
	return nil
}

// SetPeerSupport records whether the peer side declares support.
func (e *EcnFeedbackArbiter) SetPeerSupport(connID, pathID string, supported bool) error {
	if !validID(connID) || !validID(pathID) {
		return ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	p, ok := e.lookup(connID, pathID)
	if !ok {
		return ErrPathNotFound
	}
	p.peerSupport = supported
	p.enabled = p.localSupport && p.peerSupport
	return nil
}

// MarkSent records marks and bytes sent on an enabled path.
func (e *EcnFeedbackArbiter) MarkSent(connID, pathID string, marks, bytes int) (EcnPathState, error) {
	if !validID(connID) || !validID(pathID) {
		return EcnPathState{}, ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	p, ok := e.lookup(connID, pathID)
	if !ok {
		return EcnPathState{}, ErrPathNotFound
	}
	if !p.enabled {
		return EcnPathState{}, ErrNotNegotiated
	}
	if marks < 0 || bytes <= 0 {
		return EcnPathState{}, ErrInvalidRequest
	}

	p.sentMarks += marks
	p.unackedBytes += bytes
	return p.snapshot(), nil
}

// AcceptFeedback validates and applies one feedback report.
func (e *EcnFeedbackArbiter) AcceptFeedback(fb EcnFeedback) (EcnPathState, error) {
	if !validID(fb.ConnID) || !validID(fb.PathID) {
		return EcnPathState{}, ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	p, ok := e.lookup(fb.ConnID, fb.PathID)
	if !ok {
		return EcnPathState{}, ErrPathNotFound
	}

	if fb.Generation != p.generation {
		e.rejectedFeedback++
		return EcnPathState{}, ErrStaleGeneration
	}
	if fb.Marks < p.feedbackMarks ||
		fb.Marks > p.sentMarks ||
		fb.CoveredBytes <= 0 ||
		fb.CoveredBytes > p.unackedBytes {
		e.rejectedFeedback++
		return EcnPathState{}, ErrFeedbackInvalid
	}

	p.feedbackMarks = fb.Marks
	p.unackedBytes -= fb.CoveredBytes
	e.acceptedFeedback++
	return p.snapshot(), nil
}

// ResetPath advances the path generation and restarts the counters.
func (e *EcnFeedbackArbiter) ResetPath(connID, pathID string) (EcnPathState, error) {
	if !validID(connID) || !validID(pathID) {
		return EcnPathState{}, ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	p, ok := e.lookup(connID, pathID)
	if !ok {
		return EcnPathState{}, ErrPathNotFound
	}

	p.generation++
	p.sentMarks = 0
	p.feedbackMarks = 0
	p.unackedBytes = 0
	return p.snapshot(), nil
}

// PathState returns one path state.
func (e *EcnFeedbackArbiter) PathState(connID, pathID string) (EcnPathState, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	p, ok := e.lookup(connID, pathID)
	if !ok {
		return EcnPathState{}, false
	}
	return p.snapshot(), true
}

// Stats reports paths, enabled paths and accepted or rejected feedback.
func (e *EcnFeedbackArbiter) Stats() EcnStats {
	e.mu.Lock()
	defer e.mu.Unlock()

	stats := EcnStats{
		AcceptedFeedback: e.acceptedFeedback,
		RejectedFeedback: e.rejectedFeedback,
	}
	for _, paths := range e.conns {
		for _, p := range paths {
			stats.Paths++
			if p.enabled {
				stats.EnabledPaths++
			}
		}
	}
	return stats
}

// Snapshot exports path states, counters, baselines and generations.
func (e *EcnFeedbackArbiter) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	snap := ecnSnapshot{
		Config:           e.cfg,
		AcceptedFeedback: e.acceptedFeedback,
		RejectedFeedback: e.rejectedFeedback,
	}
	for _, paths := range e.conns {
		for _, p := range paths {
			snap.Paths = append(snap.Paths, p.snapshot())
		}
	}

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (e *EcnFeedbackArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap ecnSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	conns := make(map[string]map[string]*pathState)
	for _, st := range snap.Paths {
		if !validID(st.ConnID) || !validID(st.PathID) {
			return ErrBadSnapshot
		}
		paths, ok := conns[st.ConnID]
		if !ok {
			paths = make(map[string]*pathState)
			conns[st.ConnID] = paths
		}
		if _, exists := paths[st.PathID]; exists {
			return ErrBadSnapshot
		}
		if snap.Config.MaxPathsPerConnection > 0 && len(paths) >= snap.Config.MaxPathsPerConnection {
			return ErrBadSnapshot
		}
		paths[st.PathID] = &pathState{
			connID:        st.ConnID,
			pathID:        st.PathID,
			localSupport:  st.LocalSupport,
			peerSupport:   st.PeerSupport,
			enabled:       st.Enabled,
			sentMarks:     st.SentMarks,
			feedbackMarks: st.FeedbackMarks,
			unackedBytes:  st.UnackedBytes,
			generation:    st.Generation,
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg = snap.Config
	e.conns = conns
	e.acceptedFeedback = snap.AcceptedFeedback
	e.rejectedFeedback = snap.RejectedFeedback
	return nil
}

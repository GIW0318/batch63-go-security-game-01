package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while reserving names, activating tunnel sessions and
// routing inbound connections.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrInvalidConfig       = errors.New("invalid configuration")
	ErrAssertionRejected   = errors.New("assertion rejected")
	ErrNameReserved        = errors.New("reservation unavailable")
	ErrNameLimit           = errors.New("reserved name limit reached")
	ErrReservationNotFound = errors.New("reservation not found")
	ErrReservationExpired  = errors.New("reservation expired")
	ErrNotOwner            = errors.New("reservation belongs to another peer")
	ErrCredentialNotFound  = errors.New("credential not found")
	ErrCredentialExpired   = errors.New("credential expired")
	ErrSessionLimit        = errors.New("session limit reached")
	ErrSessionNotFound     = errors.New("session not found")
	ErrNoActiveSession     = errors.New("reservation has no active session")
	ErrBadSnapshot         = errors.New("malformed snapshot")
)

// AssertionVerifier checks the signed assertion presented by a tunnel
// initiator.
type AssertionVerifier interface {
	VerifyAssertion(peerID, name, assertion string) bool
}

// TunnelConfig carries the per-peer bounds and the reservation TTL. Non-positive
// bounds mean no bound.
type TunnelConfig struct {
	MaxNamesPerPeer    int
	MaxSessionsPerPeer int
	ReservationTTL     time.Duration
	MaxNameLength      int
	Verifier           AssertionVerifier
}

// ReservationState is the lifecycle state of one reserved name.
type ReservationState int

const (
	ReservationReserved ReservationState = iota
	ReservationActive
	ReservationExpired
	ReservationReleased
)

// SessionState is the lifecycle state of one tunnel session.
type SessionState int

const (
	SessionActive SessionState = iota
	SessionClosed
	SessionTakenOver
)

// Credential is the one-time registration credential issued for a reserved
// name.
type Credential struct {
	Token      string
	PeerID     string
	Name       string
	Generation int
	ExpiresAt  time.Time
}

// Reservation is the registry record of one name.
type Reservation struct {
	Name       string
	PeerID     string
	State      ReservationState
	Generation int
	ExpiresAt  time.Time
	SessionID  string
}

// SessionInfo describes one tunnel session.
type SessionInfo struct {
	SessionID  string
	Name       string
	PeerID     string
	State      SessionState
	Generation int
}

// TunnelStats reports reservation and session occupancy.
type TunnelStats struct {
	Reservations   int
	ActiveSessions int
	Expired        int
	Released       int
	Takeovers      int
	Rejections     int
}

// ReverseTunnelReservationGuard owns name reservations, one-time credentials
// and the tunnel sessions bound to them.
type ReverseTunnelReservationGuard struct {
	cfg TunnelConfig
	now time.Time
	mu  sync.Mutex
}

// NewReverseTunnelReservationGuard builds an empty guard with the given bounds.
func NewReverseTunnelReservationGuard(cfg TunnelConfig) *ReverseTunnelReservationGuard {
	return &ReverseTunnelReservationGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *ReverseTunnelReservationGuard) Config() TunnelConfig {
	return g.cfg
}

// SetNow moves the module clock used for reservation expiry.
func (g *ReverseTunnelReservationGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// RequestReservation verifies an assertion and issues a registration
// credential for one name.
func (g *ReverseTunnelReservationGuard) RequestReservation(peerID, name, assertion string) (Credential, error) {
	return Credential{}, errNotImplemented
}

// ActivateSession consumes one credential and makes its tunnel session
// active.
func (g *ReverseTunnelReservationGuard) ActivateSession(token string) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// CloseSession ends one active session without releasing its reservation.
func (g *ReverseTunnelReservationGuard) CloseSession(peerID, sessionID string) error {
	return errNotImplemented
}

// ReleaseReservation releases one reserved name and ends its active session.
func (g *ReverseTunnelReservationGuard) ReleaseReservation(peerID, name string) error {
	return errNotImplemented
}

// Route resolves one inbound connection to the active session of a name.
func (g *ReverseTunnelReservationGuard) Route(name string) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// LookupReservation returns the registry record of one name.
func (g *ReverseTunnelReservationGuard) LookupReservation(name string) (Reservation, bool) {
	return Reservation{}, false
}

// Stats reports reservations, sessions and rejection counters.
func (g *ReverseTunnelReservationGuard) Stats() TunnelStats {
	return TunnelStats{}
}

// Snapshot exports reservations, credentials, sessions and name generations.
func (g *ReverseTunnelReservationGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *ReverseTunnelReservationGuard) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while pairing two devices through a one-time tunnel.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrCodeExists           = errors.New("tunnel code already issued")
	ErrTunnelNotFound       = errors.New("tunnel not found")
	ErrTunnelAlreadyScanned = errors.New("tunnel already scanned")
	ErrTunnelExpired        = errors.New("tunnel expired")
	ErrNotScanned           = errors.New("scanner has not joined")
	ErrKeyMismatch          = errors.New("key confirmation mismatch")
	ErrNotConfirmed         = errors.New("both sides have not confirmed")
	ErrTunnelNotOpen        = errors.New("tunnel is not open")
	ErrTunnelClosed         = errors.New("tunnel is closed")
	ErrBadSnapshot          = errors.New("malformed tunnel snapshot")
)

// TunnelConfig carries the longest lifetime a tunnel may be issued for, in
// logical steps. A non-positive value means no bound.
type TunnelConfig struct {
	MaxTTLSteps int
}

// TunnelPhase is one stage of a pairing session.
type TunnelPhase int

// Pairing stages in the order they are reached.
const (
	PhaseIssued TunnelPhase = iota + 1
	PhaseScanned
	PhaseConfirmed
	PhaseOpen
	PhaseClosed
	PhaseVoid
)

// TunnelSide names the two peers of a pairing session.
type TunnelSide int

// The two sides of a pairing session.
const (
	SidePresenter TunnelSide = iota + 1
	SideScanner
)

// TunnelSession is one pairing session carried by a QR tunnel credential.
type TunnelSession struct {
	TunnelID     string
	PresenterKey string
	ScannerKey   string
	Phase        TunnelPhase
	ExpiresAt    int
}

// TunnelStats reports session counts and delivered assertion bytes.
type TunnelStats struct {
	Sessions int
	Open     int
	Closed   int
	Void     int
	Bytes    int
}

// CablePairingTunnel owns the one-time pairing sessions of a logical clock.
type CablePairingTunnel struct {
	cfg  TunnelConfig
	step int
	mu   sync.Mutex
}

// NewCablePairingTunnel builds an empty tunnel store at step zero.
func NewCablePairingTunnel(cfg TunnelConfig) *CablePairingTunnel {
	return &CablePairingTunnel{cfg: cfg}
}

// Config returns the lifetime bound the store was built with.
func (t *CablePairingTunnel) Config() TunnelConfig {
	return t.cfg
}

// SetStep moves the logical clock.
func (t *CablePairingTunnel) SetStep(step int) {
	t.step = step
}

// Create issues one tunnel credential together with the presenter public key.
func (t *CablePairingTunnel) Create(code, presenterKey string, ttlSteps int) (TunnelSession, error) {
	return TunnelSession{}, errNotImplemented
}

// Scan attaches the scanner public key to an issued tunnel credential.
func (t *CablePairingTunnel) Scan(code, scannerKey string) (TunnelSession, error) {
	return TunnelSession{}, errNotImplemented
}

// Confirm records one side's confirmation of the peer public key.
func (t *CablePairingTunnel) Confirm(tunnelID string, side TunnelSide, peerKey string) error {
	return errNotImplemented
}

// Open makes a fully confirmed tunnel usable.
func (t *CablePairingTunnel) Open(tunnelID string) (TunnelSession, error) {
	return TunnelSession{}, errNotImplemented
}

// Exchange delivers one assertion payload through an open tunnel.
func (t *CablePairingTunnel) Exchange(tunnelID string, payload []byte) (int, error) {
	return 0, errNotImplemented
}

// Close permanently closes one tunnel.
func (t *CablePairingTunnel) Close(tunnelID string) error {
	return errNotImplemented
}

// Inspect returns one session without exposing internal state.
func (t *CablePairingTunnel) Inspect(tunnelID string) (TunnelSession, bool) {
	return TunnelSession{}, false
}

// Sweep voids expired sessions and reports how many it voided.
func (t *CablePairingTunnel) Sweep() int {
	return 0
}

// Stats reports session phases and delivered bytes.
func (t *CablePairingTunnel) Stats() TunnelStats {
	return TunnelStats{}
}

// Snapshot exports sessions, phases, confirmations, expiry and byte counts.
func (t *CablePairingTunnel) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole tunnel store from a snapshot.
func (t *CablePairingTunnel) Restore(data []byte) error {
	return errNotImplemented
}

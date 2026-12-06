package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

const (
	cableSnapshotMagic   = "cable-pairing-tunnel/v1"
	cableSnapshotVersion = 1

	cableVoidReasonExpired     = "expired"
	cableVoidReasonKeyMismatch = "key_mismatch"
)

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

type cableSession struct {
	TunnelID           string      `json:"tunnel_id"`
	PresenterKey       string      `json:"presenter_key"`
	ScannerKey         string      `json:"scanner_key,omitempty"`
	Phase              TunnelPhase `json:"phase"`
	ExpiresAt          int         `json:"expires_at"`
	Bytes              int         `json:"bytes"`
	PresenterConfirmed bool        `json:"presenter_confirmed"`
	ScannerConfirmed   bool        `json:"scanner_confirmed"`
	VoidReason         string      `json:"void_reason,omitempty"`
}

type cableSnapshot struct {
	Magic       string                  `json:"magic"`
	Version     int                     `json:"version"`
	MaxTTLSteps int                     `json:"max_ttl_steps"`
	Step        int                     `json:"step"`
	Sessions    map[string]cableSession `json:"sessions"`
}

// CablePairingTunnel owns the one-time pairing sessions of a logical clock.
type CablePairingTunnel struct {
	cfg      TunnelConfig
	step     int
	mu       sync.Mutex
	sessions map[string]*cableSession
}

// NewCablePairingTunnel builds an empty tunnel store at step zero.
func NewCablePairingTunnel(cfg TunnelConfig) *CablePairingTunnel {
	return &CablePairingTunnel{
		cfg:      cfg,
		sessions: make(map[string]*cableSession),
	}
}

// Config returns the lifetime bound the store was built with.
func (t *CablePairingTunnel) Config() TunnelConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// SetStep moves the logical clock.
func (t *CablePairingTunnel) SetStep(step int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.step = step
}

func cableBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func cableValidSide(side TunnelSide) bool {
	return side == SidePresenter || side == SideScanner
}

func (t *CablePairingTunnel) ensureSessionsLocked() {
	if t.sessions == nil {
		t.sessions = make(map[string]*cableSession)
	}
}

func (s *cableSession) view() TunnelSession {
	return TunnelSession{
		TunnelID:     s.TunnelID,
		PresenterKey: s.PresenterKey,
		ScannerKey:   s.ScannerKey,
		Phase:        s.Phase,
		ExpiresAt:    s.ExpiresAt,
	}
}

func (s *cableSession) markKeyMismatch() {
	s.Phase = PhaseVoid
	s.VoidReason = cableVoidReasonKeyMismatch
}

func (s *cableSession) terminalVoidError() error {
	if s.VoidReason == cableVoidReasonKeyMismatch {
		return ErrKeyMismatch
	}
	return ErrTunnelExpired
}

// Create issues one tunnel credential together with the presenter public key.
func (t *CablePairingTunnel) Create(code, presenterKey string, ttlSteps int) (TunnelSession, error) {
	if cableBlank(code) || cableBlank(presenterKey) || ttlSteps <= 0 {
		return TunnelSession{}, ErrInvalidRequest
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.cfg.MaxTTLSteps > 0 && ttlSteps > t.cfg.MaxTTLSteps {
		return TunnelSession{}, ErrInvalidRequest
	}

	t.ensureSessionsLocked()
	if _, exists := t.sessions[code]; exists {
		return TunnelSession{}, ErrCodeExists
	}

	session := &cableSession{
		TunnelID:     code,
		PresenterKey: presenterKey,
		Phase:        PhaseIssued,
		ExpiresAt:    t.step + ttlSteps,
	}
	t.sessions[code] = session
	return session.view(), nil
}

// Scan attaches the scanner public key to an issued tunnel credential.
func (t *CablePairingTunnel) Scan(code, scannerKey string) (TunnelSession, error) {
	if cableBlank(code) || cableBlank(scannerKey) {
		return TunnelSession{}, ErrInvalidRequest
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	session, ok := t.sessions[code]
	if !ok {
		return TunnelSession{}, ErrTunnelNotFound
	}
	if t.step >= session.ExpiresAt {
		return TunnelSession{}, ErrTunnelExpired
	}

	switch session.Phase {
	case PhaseIssued:
		session.ScannerKey = scannerKey
		session.Phase = PhaseScanned
		return session.view(), nil
	case PhaseScanned, PhaseConfirmed, PhaseOpen:
		return TunnelSession{}, ErrTunnelAlreadyScanned
	case PhaseClosed:
		if session.ScannerKey != "" {
			return TunnelSession{}, ErrTunnelAlreadyScanned
		}
		return TunnelSession{}, ErrTunnelClosed
	case PhaseVoid:
		return TunnelSession{}, session.terminalVoidError()
	default:
		return TunnelSession{}, ErrTunnelAlreadyScanned
	}
}

// Confirm records one side's confirmation of the peer public key.
func (t *CablePairingTunnel) Confirm(tunnelID string, side TunnelSide, peerKey string) error {
	if !cableValidSide(side) {
		return ErrInvalidRequest
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureSessionsLocked()

	session, ok := t.sessions[tunnelID]
	if !ok {
		return ErrTunnelNotFound
	}
	if t.step >= session.ExpiresAt {
		return ErrTunnelExpired
	}
	if session.Phase == PhaseClosed {
		return ErrTunnelClosed
	}
	if session.Phase == PhaseVoid {
		return session.terminalVoidError()
	}
	if session.ScannerKey == "" {
		return ErrNotScanned
	}

	switch side {
	case SidePresenter:
		if peerKey != session.ScannerKey {
			session.markKeyMismatch()
			return ErrKeyMismatch
		}
		session.PresenterConfirmed = true
	case SideScanner:
		if peerKey != session.PresenterKey {
			session.markKeyMismatch()
			return ErrKeyMismatch
		}
		session.ScannerConfirmed = true
	}

	if session.Phase == PhaseScanned && session.PresenterConfirmed && session.ScannerConfirmed {
		session.Phase = PhaseConfirmed
	}
	return nil
}

// Open makes a fully confirmed tunnel usable.
func (t *CablePairingTunnel) Open(tunnelID string) (TunnelSession, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureSessionsLocked()

	session, ok := t.sessions[tunnelID]
	if !ok {
		return TunnelSession{}, ErrTunnelNotFound
	}
	if t.step >= session.ExpiresAt {
		return TunnelSession{}, ErrTunnelExpired
	}

	switch session.Phase {
	case PhaseConfirmed:
		session.Phase = PhaseOpen
		return session.view(), nil
	case PhaseOpen:
		return session.view(), nil
	case PhaseClosed:
		return TunnelSession{}, ErrTunnelClosed
	case PhaseVoid:
		return TunnelSession{}, session.terminalVoidError()
	default:
		return TunnelSession{}, ErrNotConfirmed
	}
}

// Exchange delivers one assertion payload through an open tunnel.
func (t *CablePairingTunnel) Exchange(tunnelID string, payload []byte) (int, error) {
	if len(payload) == 0 {
		return 0, ErrInvalidRequest
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureSessionsLocked()

	session, ok := t.sessions[tunnelID]
	if !ok {
		return 0, ErrTunnelNotFound
	}
	if t.step >= session.ExpiresAt {
		return 0, ErrTunnelExpired
	}
	if session.Phase != PhaseOpen {
		return 0, ErrTunnelNotOpen
	}

	delivered := len(payload)
	session.Bytes += delivered
	return delivered, nil
}

// Close permanently closes one tunnel.
func (t *CablePairingTunnel) Close(tunnelID string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureSessionsLocked()

	session, ok := t.sessions[tunnelID]
	if !ok {
		return ErrTunnelNotFound
	}
	if session.Phase == PhaseClosed {
		return nil
	}
	if session.Phase == PhaseVoid {
		return session.terminalVoidError()
	}

	session.Phase = PhaseClosed
	return nil
}

// Inspect returns one session without exposing internal state.
func (t *CablePairingTunnel) Inspect(tunnelID string) (TunnelSession, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	session, ok := t.sessions[tunnelID]
	if !ok {
		return TunnelSession{}, false
	}
	return session.view(), true
}

// Sweep voids expired sessions and reports how many it voided.
func (t *CablePairingTunnel) Sweep() int {
	t.mu.Lock()
	defer t.mu.Unlock()

	swept := 0
	for _, session := range t.sessions {
		if session.Phase == PhaseClosed || session.Phase == PhaseVoid {
			continue
		}
		if t.step >= session.ExpiresAt {
			session.Phase = PhaseVoid
			session.VoidReason = cableVoidReasonExpired
			swept++
		}
	}
	return swept
}

// Stats reports session phases and delivered bytes.
func (t *CablePairingTunnel) Stats() TunnelStats {
	t.mu.Lock()
	defer t.mu.Unlock()

	stats := TunnelStats{Sessions: len(t.sessions)}
	for _, session := range t.sessions {
		stats.Bytes += session.Bytes
		switch session.Phase {
		case PhaseOpen:
			stats.Open++
		case PhaseClosed:
			stats.Closed++
		case PhaseVoid:
			stats.Void++
		}
	}
	return stats
}

// Snapshot exports sessions, phases, confirmations, expiry and byte counts.
func (t *CablePairingTunnel) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	snapshot := cableSnapshot{
		Magic:       cableSnapshotMagic,
		Version:     cableSnapshotVersion,
		MaxTTLSteps: t.cfg.MaxTTLSteps,
		Step:        t.step,
		Sessions:    make(map[string]cableSession, len(t.sessions)),
	}
	for tunnelID, session := range t.sessions {
		snapshot.Sessions[tunnelID] = *session
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole tunnel store from a snapshot.
func (t *CablePairingTunnel) Restore(data []byte) error {
	if cableBlank(string(data)) {
		return ErrBadSnapshot
	}

	var snapshot cableSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != cableSnapshotMagic || snapshot.Version != cableSnapshotVersion || snapshot.Sessions == nil {
		return ErrBadSnapshot
	}

	restored := make(map[string]*cableSession, len(snapshot.Sessions))
	for tunnelID, record := range snapshot.Sessions {
		if cableBlank(tunnelID) || cableBlank(record.TunnelID) || record.TunnelID != tunnelID {
			return ErrBadSnapshot
		}
		if cableBlank(record.PresenterKey) {
			return ErrBadSnapshot
		}
		if record.Phase < PhaseIssued || record.Phase > PhaseVoid {
			return ErrBadSnapshot
		}
		if record.Bytes < 0 {
			return ErrBadSnapshot
		}

		session := record
		session.TunnelID = tunnelID
		restored[tunnelID] = &session
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.cfg = TunnelConfig{MaxTTLSteps: snapshot.MaxTTLSteps}
	t.step = snapshot.Step
	t.sessions = restored
	return nil
}

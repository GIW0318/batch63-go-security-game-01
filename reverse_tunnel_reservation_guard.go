package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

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

type reservationRecord struct {
	Reservation
}

type credentialRecord struct {
	Credential
	Consumed       bool
	FirstSessionID string
}

type sessionRecord struct {
	SessionInfo
}

// ReverseTunnelReservationGuard owns name reservations, one-time credentials
// and the tunnel sessions bound to them.
type ReverseTunnelReservationGuard struct {
	cfg TunnelConfig
	now time.Time
	mu  sync.Mutex

	reservations map[string]*reservationRecord
	credentials  map[string]*credentialRecord
	sessions     map[string]*sessionRecord
	generations  map[string]int

	seq uint64

	expiredCount   int
	releasedCount  int
	takeoverCount  int
	rejectionCount int
}

// NewReverseTunnelReservationGuard builds an empty guard with the given bounds.
func NewReverseTunnelReservationGuard(cfg TunnelConfig) *ReverseTunnelReservationGuard {
	return &ReverseTunnelReservationGuard{
		cfg:          cfg,
		now:          time.Now(),
		reservations: make(map[string]*reservationRecord),
		credentials:  make(map[string]*credentialRecord),
		sessions:     make(map[string]*sessionRecord),
		generations:  make(map[string]int),
	}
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

func normalizeTunnelName(name string) string {
	name = strings.TrimRight(name, ".")
	return strings.ToLower(name)
}

func tunnelExpired(now, at time.Time) bool {
	return !now.Before(at)
}

func (g *ReverseTunnelReservationGuard) refreshExpiriesLocked() {
	now := g.now
	for _, record := range g.reservations {
		if record.State != ReservationReserved && record.State != ReservationActive {
			continue
		}
		if !tunnelExpired(now, record.ExpiresAt) {
			continue
		}
		record.State = ReservationExpired
		if record.SessionID != "" {
			if session := g.sessions[record.SessionID]; session != nil && session.State == SessionActive {
				session.State = SessionClosed
			}
			record.SessionID = ""
		}
		g.expiredCount++
	}
}

func (g *ReverseTunnelReservationGuard) verifyAssertionLocked(peerID, rawName, name, assertion string) bool {
	if g.cfg.Verifier.VerifyAssertion(peerID, name, assertion) {
		return true
	}
	if rawName != name {
		return g.cfg.Verifier.VerifyAssertion(peerID, rawName, assertion)
	}
	return false
}

func (g *ReverseTunnelReservationGuard) peerReservationCountLocked(peerID string) int {
	count := 0
	for _, record := range g.reservations {
		if record.PeerID == peerID && (record.State == ReservationReserved || record.State == ReservationActive) {
			count++
		}
	}
	return count
}

func (g *ReverseTunnelReservationGuard) activeSessionCountLocked(peerID string) int {
	count := 0
	for _, session := range g.sessions {
		if session.PeerID == peerID && session.State == SessionActive {
			count++
		}
	}
	return count
}

func (g *ReverseTunnelReservationGuard) issueTokenLocked() string {
	for {
		token := g.randomIdentifierLocked("rt-credential-")
		if _, exists := g.credentials[token]; !exists {
			return token
		}
	}
}

func (g *ReverseTunnelReservationGuard) issueSessionIDLocked() string {
	for {
		sessionID := g.randomIdentifierLocked("rt-session-")
		if _, exists := g.sessions[sessionID]; !exists {
			return sessionID
		}
	}
}

func (g *ReverseTunnelReservationGuard) randomIdentifierLocked(prefix string) string {
	entropy := make([]byte, 16)
	if _, err := rand.Read(entropy); err == nil {
		return prefix + hex.EncodeToString(entropy)
	}
	g.seq++
	return fmt.Sprintf("%s%d", prefix, g.seq)
}

// RequestReservation verifies an assertion and issues a registration
// credential for one name.
func (g *ReverseTunnelReservationGuard) RequestReservation(peerID, name, assertion string) (Credential, error) {
	rawName := name
	name = normalizeTunnelName(name)

	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(peerID) == "" || strings.TrimSpace(name) == "" || strings.TrimSpace(assertion) == "" {
		return Credential{}, ErrInvalidRequest
	}
	if g.cfg.MaxNameLength > 0 && utf8.RuneCountInString(name) > g.cfg.MaxNameLength {
		return Credential{}, ErrInvalidRequest
	}
	if g.cfg.ReservationTTL <= 0 || g.cfg.Verifier == nil {
		return Credential{}, ErrInvalidConfig
	}

	g.refreshExpiriesLocked()

	if !g.verifyAssertionLocked(peerID, rawName, name, assertion) {
		g.rejectionCount++
		return Credential{}, ErrAssertionRejected
	}

	existing, exists := g.reservations[name]
	acquiring := !exists || existing.State == ReservationExpired || existing.State == ReservationReleased
	if !acquiring {
		if existing.PeerID != peerID {
			// Keep the sentinel text deliberately free of the owner's identity.
			return Credential{}, ErrNameReserved
		}
	} else if g.cfg.MaxNamesPerPeer > 0 && g.peerReservationCountLocked(peerID) >= g.cfg.MaxNamesPerPeer {
		return Credential{}, ErrNameLimit
	}

	g.generations[name]++
	generation := g.generations[name]
	expiresAt := g.now.Add(g.cfg.ReservationTTL)

	if !acquiring {
		existing.Generation = generation
		existing.ExpiresAt = expiresAt
		if existing.State != ReservationActive {
			existing.State = ReservationReserved
			existing.SessionID = ""
		}
	} else {
		existing = &reservationRecord{Reservation: Reservation{
			Name:       name,
			PeerID:     peerID,
			State:      ReservationReserved,
			Generation: generation,
			ExpiresAt:  expiresAt,
		}}
		g.reservations[name] = existing
	}

	credential := Credential{
		Token:      g.issueTokenLocked(),
		PeerID:     peerID,
		Name:       name,
		Generation: generation,
		ExpiresAt:  expiresAt,
	}
	g.credentials[credential.Token] = &credentialRecord{Credential: credential}
	return credential, nil
}

// ActivateSession consumes one credential and makes its tunnel session
// active.
func (g *ReverseTunnelReservationGuard) ActivateSession(token string) (SessionInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.refreshExpiriesLocked()

	record, exists := g.credentials[token]
	if !exists {
		return SessionInfo{}, ErrCredentialNotFound
	}
	if tunnelExpired(g.now, record.ExpiresAt) {
		return SessionInfo{}, ErrCredentialExpired
	}
	if record.Consumed {
		if session := g.sessions[record.FirstSessionID]; session != nil {
			return session.SessionInfo, nil
		}
		return SessionInfo{}, ErrCredentialNotFound
	}

	reservation, exists := g.reservations[record.Name]
	if !exists {
		return SessionInfo{}, ErrReservationNotFound
	}
	if reservation.State == ReservationExpired || tunnelExpired(g.now, reservation.ExpiresAt) {
		return SessionInfo{}, ErrReservationExpired
	}
	if reservation.State == ReservationReleased {
		return SessionInfo{}, ErrReservationNotFound
	}
	if reservation.PeerID != record.PeerID || reservation.Generation != record.Generation {
		return SessionInfo{}, ErrCredentialExpired
	}

	previousID := ""
	if reservation.State == ReservationActive && reservation.SessionID != "" {
		if session := g.sessions[reservation.SessionID]; session != nil && session.State == SessionActive {
			previousID = session.SessionID
		}
	}

	projected := g.activeSessionCountLocked(record.PeerID)
	if previousID != "" {
		projected--
	}
	if g.cfg.MaxSessionsPerPeer > 0 && projected+1 > g.cfg.MaxSessionsPerPeer {
		return SessionInfo{}, ErrSessionLimit
	}

	// Everything below is committed under the same lock as the ownership,
	// credential-consumption and routing checks above.
	if previousID != "" {
		g.sessions[previousID].State = SessionTakenOver
		g.takeoverCount++
	}

	sessionID := g.issueSessionIDLocked()
	session := &sessionRecord{SessionInfo: SessionInfo{
		SessionID:  sessionID,
		Name:       record.Name,
		PeerID:     record.PeerID,
		State:      SessionActive,
		Generation: record.Generation,
	}}
	g.sessions[sessionID] = session

	reservation.State = ReservationActive
	reservation.SessionID = sessionID
	reservation.Generation = record.Generation

	record.Consumed = true
	record.FirstSessionID = sessionID

	return session.SessionInfo, nil
}

// CloseSession ends one active session without releasing its reservation.
func (g *ReverseTunnelReservationGuard) CloseSession(peerID, sessionID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.refreshExpiriesLocked()

	session, exists := g.sessions[sessionID]
	if !exists {
		return ErrSessionNotFound
	}
	if session.PeerID != peerID {
		return ErrNotOwner
	}
	if session.State != SessionActive {
		return nil
	}

	session.State = SessionClosed
	if reservation := g.reservations[session.Name]; reservation != nil && reservation.State == ReservationActive && reservation.SessionID == sessionID {
		reservation.State = ReservationReserved
		reservation.SessionID = ""
	}
	return nil
}

// ReleaseReservation releases one reserved name and ends its active session.
func (g *ReverseTunnelReservationGuard) ReleaseReservation(peerID, name string) error {
	name = normalizeTunnelName(name)

	g.mu.Lock()
	defer g.mu.Unlock()

	g.refreshExpiriesLocked()

	reservation, exists := g.reservations[name]
	if !exists || reservation.State == ReservationReleased {
		return ErrReservationNotFound
	}
	if reservation.PeerID != peerID {
		return ErrNotOwner
	}

	if reservation.SessionID != "" {
		if session := g.sessions[reservation.SessionID]; session != nil && session.State == SessionActive {
			session.State = SessionClosed
		}
	}

	for token, credential := range g.credentials {
		if credential.Name == name {
			delete(g.credentials, token)
		}
	}

	delete(g.reservations, name)
	g.releasedCount++
	return nil
}

// Route resolves one inbound connection to the active session of a name.
func (g *ReverseTunnelReservationGuard) Route(name string) (SessionInfo, error) {
	name = normalizeTunnelName(name)

	g.mu.Lock()
	defer g.mu.Unlock()

	g.refreshExpiriesLocked()

	reservation, exists := g.reservations[name]
	if !exists || reservation.State == ReservationReleased {
		return SessionInfo{}, ErrReservationNotFound
	}
	if reservation.State == ReservationExpired {
		return SessionInfo{}, ErrReservationExpired
	}
	if reservation.State != ReservationActive || reservation.SessionID == "" {
		return SessionInfo{}, ErrNoActiveSession
	}

	session := g.sessions[reservation.SessionID]
	if session == nil || session.State != SessionActive {
		return SessionInfo{}, ErrNoActiveSession
	}
	return session.SessionInfo, nil
}

// LookupReservation returns the registry record of one name.
func (g *ReverseTunnelReservationGuard) LookupReservation(name string) (Reservation, bool) {
	name = normalizeTunnelName(name)

	g.mu.Lock()
	defer g.mu.Unlock()

	g.refreshExpiriesLocked()

	reservation, exists := g.reservations[name]
	if !exists || reservation.State == ReservationReleased {
		return Reservation{}, false
	}
	return reservation.Reservation, true
}

// Stats reports reservations, sessions and rejection counters.
func (g *ReverseTunnelReservationGuard) Stats() TunnelStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.refreshExpiriesLocked()

	stats := TunnelStats{
		Expired:    g.expiredCount,
		Released:   g.releasedCount,
		Takeovers:  g.takeoverCount,
		Rejections: g.rejectionCount,
	}
	for _, reservation := range g.reservations {
		if reservation.State == ReservationReserved || reservation.State == ReservationActive {
			stats.Reservations++
		}
	}
	for _, session := range g.sessions {
		if session.State == SessionActive {
			stats.ActiveSessions++
		}
	}
	return stats
}

type snapshotReservation struct {
	Reservation
}

type snapshotCredential struct {
	Credential
	Consumed       bool   `json:"consumed"`
	FirstSessionID string `json:"firstSessionId"`
}

type snapshotCounters struct {
	Expired    int `json:"expired"`
	Released   int `json:"released"`
	Takeovers  int `json:"takeovers"`
	Rejections int `json:"rejections"`
}

type tunnelSnapshot struct {
	Version      int                            `json:"version"`
	Reservations map[string]snapshotReservation `json:"reservations"`
	Credentials  map[string]snapshotCredential  `json:"credentials"`
	Sessions     map[string]SessionInfo         `json:"sessions"`
	Generations  map[string]int                 `json:"generations"`
	Counters     snapshotCounters               `json:"counters"`
	Seq          uint64                         `json:"seq"`
}

const tunnelSnapshotVersion = 1

// Snapshot exports reservations, credentials, sessions and name generations.
func (g *ReverseTunnelReservationGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.refreshExpiriesLocked()

	snapshot := tunnelSnapshot{
		Version:      tunnelSnapshotVersion,
		Reservations: make(map[string]snapshotReservation, len(g.reservations)),
		Credentials:  make(map[string]snapshotCredential, len(g.credentials)),
		Sessions:     make(map[string]SessionInfo, len(g.sessions)),
		Generations:  make(map[string]int, len(g.generations)),
		Counters: snapshotCounters{
			Expired:    g.expiredCount,
			Released:   g.releasedCount,
			Takeovers:  g.takeoverCount,
			Rejections: g.rejectionCount,
		},
		Seq: g.seq,
	}
	for name, reservation := range g.reservations {
		snapshot.Reservations[name] = snapshotReservation{Reservation: reservation.Reservation}
	}
	for token, credential := range g.credentials {
		snapshot.Credentials[token] = snapshotCredential{
			Credential:     credential.Credential,
			Consumed:       credential.Consumed,
			FirstSessionID: credential.FirstSessionID,
		}
	}
	for sessionID, session := range g.sessions {
		snapshot.Sessions[sessionID] = session.SessionInfo
	}
	for name, generation := range g.generations {
		snapshot.Generations[name] = generation
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func validReservationState(state ReservationState) bool {
	switch state {
	case ReservationReserved, ReservationActive, ReservationExpired, ReservationReleased:
		return true
	default:
		return false
	}
}

func validSessionState(state SessionState) bool {
	switch state {
	case SessionActive, SessionClosed, SessionTakenOver:
		return true
	default:
		return false
	}
}

// Restore replaces the whole guard state from a snapshot.
func (g *ReverseTunnelReservationGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot tunnelSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Version != tunnelSnapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Counters.Expired < 0 || snapshot.Counters.Released < 0 ||
		snapshot.Counters.Takeovers < 0 || snapshot.Counters.Rejections < 0 {
		return ErrBadSnapshot
	}

	reservations := make(map[string]*reservationRecord, len(snapshot.Reservations))
	credentials := make(map[string]*credentialRecord, len(snapshot.Credentials))
	sessions := make(map[string]*sessionRecord, len(snapshot.Sessions))
	generations := make(map[string]int, len(snapshot.Generations))

	for name, stored := range snapshot.Reservations {
		if name == "" || normalizeTunnelName(stored.Name) != name || stored.Name != name ||
			strings.TrimSpace(stored.PeerID) == "" || stored.Generation < 1 ||
			!validReservationState(stored.State) {
			return ErrBadSnapshot
		}
		if stored.State == ReservationActive && stored.SessionID == "" {
			return ErrBadSnapshot
		}
		if (stored.State == ReservationReserved || stored.State == ReservationExpired) && stored.SessionID != "" {
			return ErrBadSnapshot
		}
		reservations[name] = &reservationRecord{Reservation: stored.Reservation}
	}

	for sessionID, stored := range snapshot.Sessions {
		if sessionID == "" || stored.SessionID != sessionID ||
			normalizeTunnelName(stored.Name) != stored.Name || strings.TrimSpace(stored.PeerID) == "" ||
			stored.Generation < 1 || !validSessionState(stored.State) {
			return ErrBadSnapshot
		}
		sessions[sessionID] = &sessionRecord{SessionInfo: stored}
	}

	for token, stored := range snapshot.Credentials {
		if token == "" || stored.Token != token ||
			normalizeTunnelName(stored.Name) != stored.Name || stored.Generation < 1 ||
			(stored.Consumed && stored.FirstSessionID == "") ||
			(!stored.Consumed && stored.FirstSessionID != "") {
			return ErrBadSnapshot
		}
		if stored.Consumed {
			if _, exists := sessions[stored.FirstSessionID]; !exists {
				return ErrBadSnapshot
			}
		}
		credentials[token] = &credentialRecord{
			Credential:     stored.Credential,
			Consumed:       stored.Consumed,
			FirstSessionID: stored.FirstSessionID,
		}
	}

	for name, generation := range snapshot.Generations {
		if name == "" || normalizeTunnelName(name) != name || generation < 1 {
			return ErrBadSnapshot
		}
		generations[name] = generation
	}

	// A snapshot made by this guard always leaves the active route pointing at
	// an active session.
	for _, reservation := range reservations {
		if reservation.State != ReservationActive {
			continue
		}
		session, exists := sessions[reservation.SessionID]
		if !exists || session.State != SessionActive ||
			session.Name != reservation.Name || session.PeerID != reservation.PeerID {
			return ErrBadSnapshot
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.reservations = reservations
	g.credentials = credentials
	g.sessions = sessions
	g.generations = generations
	g.seq = snapshot.Seq
	g.expiredCount = snapshot.Counters.Expired
	g.releasedCount = snapshot.Counters.Released
	g.takeoverCount = snapshot.Counters.Takeovers
	g.rejectionCount = snapshot.Counters.Rejections
	return nil
}

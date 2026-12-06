package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
	"unicode"
)

// Errors reported while registering trust material and while driving one
// mobile document reader authentication session.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrSessionExists       = errors.New("session already exists")
	ErrSessionNotFound     = errors.New("session not found")
	ErrSessionClosed       = errors.New("session closed")
	ErrReaderNotVerified   = errors.New("reader not verified")
	ErrCertificateRejected = errors.New("reader certificate rejected")
	ErrUnknownTrustAnchor  = errors.New("unknown trust anchor")
	ErrReceiptExists       = errors.New("receipt already issued")
	ErrBadSnapshot         = errors.New("malformed reader auth snapshot")
)

// Session stages reported by Lookup.
const (
	StageRequestReceived = "request-received"
	StageReaderVerified  = "reader-verified"
	StageReceiptIssued   = "receipt-issued"
)

const (
	snapshotMagic   = "gsb-batch63-go-safety-auth-17-mdl-reader-auth"
	snapshotVersion = 1

	// requiredPurpose is the exact certificate purpose required for a
	// mobile document read session. Purpose matching is case-sensitive.
	requiredPurpose = "document-read"
)

// ReaderAuthConfig carries the bound on concurrently open sessions. A
// non-positive value means no bound.
type ReaderAuthConfig struct {
	MaxSessions int
}

// DeviceRequest is the raw request the mobile device sends to the reader.
type DeviceRequest struct {
	RequestID string
	Raw       []byte
}

// ReaderCertificate is the reader authentication certificate presented for one
// session.
type ReaderCertificate struct {
	Subject string
	Issuer  string
	Anchor  string
	Purpose []string
	Raw     []byte
}

// ReaderReceipt is the receipt generated after a successful verification.
type ReaderReceipt struct {
	SessionID        string
	RequestID        string
	ReaderSubject    string
	TranscriptDigest string
	IssuedAt         time.Time
}

// ReaderSession is the current state of one session.
type ReaderSession struct {
	SessionID     string
	RequestID     string
	ReaderSubject string
	Stage         string
	ReceiptIssued bool
}

// ReaderAuthStats reports registration and session counters.
type ReaderAuthStats struct {
	TrustAnchors int
	Readers      int
	Sessions     int
	Receipts     int
	Rejected     int
}

// readerSession is the internal mutable state of one authentication session.
type readerSession struct {
	id         string
	requestID  string
	requestRaw []byte
	stage      string

	bound      bool
	cert       ReaderCertificate
	certDigest string

	transcript string
	receipt    *ReaderReceipt
}

// snapshotData is the versioned, self-contained on-disk/export format.
type snapshotData struct {
	Magic    string            `json:"magic"`
	Version  int               `json:"version"`
	Anchors  []string          `json:"anchors"`
	Readers  []string          `json:"readers"`
	Rejected int               `json:"rejected"`
	Receipts int               `json:"receipt_count"`
	Sessions []sessionSnapshot `json:"sessions"`
}

type sessionSnapshot struct {
	ID          string         `json:"id"`
	RequestID   string         `json:"request_id"`
	RequestRaw  []byte         `json:"request_raw"`
	Stage       string         `json:"stage"`
	Bound       bool           `json:"bound"`
	CertSubject string         `json:"cert_subject"`
	CertIssuer  string         `json:"cert_issuer"`
	CertAnchor  string         `json:"cert_anchor"`
	CertPurpose []string       `json:"cert_purpose"`
	CertRaw     []byte         `json:"cert_raw"`
	CertDigest  string         `json:"cert_digest"`
	Transcript  string         `json:"transcript_digest"`
	Receipt     *ReaderReceipt `json:"receipt,omitempty"`
}

// MdlReaderAuthSession drives the reader authentication exchange for mobile
// document reading sessions.
type MdlReaderAuthSession struct {
	cfg ReaderAuthConfig
	now time.Time

	mu sync.Mutex

	anchors      map[string]struct{}
	readers      map[string]struct{}
	sessions     map[string]*readerSession
	rejected     int
	receiptCount int
}

// NewMdlReaderAuthSession builds an empty session driver with the given bound.
func NewMdlReaderAuthSession(cfg ReaderAuthConfig) *MdlReaderAuthSession {
	return &MdlReaderAuthSession{
		cfg:      cfg,
		anchors:  make(map[string]struct{}),
		readers:  make(map[string]struct{}),
		sessions: make(map[string]*readerSession),
	}
}

// Config returns the bound the driver was built with.
func (m *MdlReaderAuthSession) Config() ReaderAuthConfig {
	return m.cfg
}

// SetNow moves the module clock used for receipt timestamps.
func (m *MdlReaderAuthSession) SetNow(now time.Time) {
	m.mu.Lock()
	m.now = now
	m.mu.Unlock()
}

func (m *MdlReaderAuthSession) clockLocked() time.Time {
	if m.now.IsZero() {
		return time.Now()
	}
	return m.now
}

// validRegistryValue enforces the registration rule: non-empty and without
// any whitespace character.
func validRegistryValue(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

// digestHex computes the SHA-256 hex digest over the given byte segments in
// their fixed argument order.
func digestHex(segments ...[]byte) string {
	h := sha256.New()
	for _, segment := range segments {
		_, _ = h.Write(segment)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func containsExactPurpose(purposes []string, wanted string) bool {
	for _, purpose := range purposes {
		if purpose == wanted {
			return true
		}
	}
	return false
}

func cloneBytes(in []byte) []byte {
	if len(in) == 0 {
		return nil
	}
	out := make([]byte, len(in))
	copy(out, in)
	return out
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// RegisterTrustAnchor adds one trust anchor to the registry. Re-registering
// the same anchor is a successful no-op.
func (m *MdlReaderAuthSession) RegisterTrustAnchor(anchor string) error {
	if !validRegistryValue(anchor) {
		return ErrInvalidRequest
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.anchors == nil {
		m.anchors = make(map[string]struct{})
	}
	m.anchors[anchor] = struct{}{}
	return nil
}

// RegisterReader adds one registered reader subject. Re-registering the same
// subject is a successful no-op.
func (m *MdlReaderAuthSession) RegisterReader(subject string) error {
	if !validRegistryValue(subject) {
		return ErrInvalidRequest
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readers == nil {
		m.readers = make(map[string]struct{})
	}
	m.readers[subject] = struct{}{}
	return nil
}

// BeginSession records the device request and opens a session in the
// request-received stage.
func (m *MdlReaderAuthSession) BeginSession(sessionID string, req DeviceRequest) error {
	if sessionID == "" || req.RequestID == "" || len(req.Raw) == 0 {
		return ErrInvalidRequest
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions == nil {
		m.sessions = make(map[string]*readerSession)
	}
	if _, exists := m.sessions[sessionID]; exists {
		return ErrSessionExists
	}
	m.sessions[sessionID] = &readerSession{
		id:         sessionID,
		requestID:  req.RequestID,
		requestRaw: cloneBytes(req.Raw),
		stage:      StageRequestReceived,
	}
	return nil
}

// BindReader binds exactly one reader certificate to an open session and
// computes the transcript digest from the fixed-order raw byte pair
// (device request raw, then certificate raw).
func (m *MdlReaderAuthSession) BindReader(sessionID string, cert ReaderCertificate) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	session, ok := m.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	if session.stage == StageReceiptIssued {
		return ErrSessionClosed
	}
	if session.bound {
		return ErrInvalidRequest
	}
	if cert.Subject == "" || cert.Anchor == "" || len(cert.Raw) == 0 || len(cert.Purpose) == 0 {
		return ErrInvalidRequest
	}

	boundCert := ReaderCertificate{
		Subject: cert.Subject,
		Issuer:  cert.Issuer,
		Anchor:  cert.Anchor,
		Purpose: cloneStrings(cert.Purpose),
		Raw:     cloneBytes(cert.Raw),
	}
	session.cert = boundCert
	session.bound = true
	session.certDigest = digestHex(boundCert.Raw)
	session.transcript = digestHex(session.requestRaw, boundCert.Raw)
	return nil
}

// Verify checks the bound certificate against the registered trust anchors,
// the required exact document-read purpose and the registered reader subject.
// Failed verifications are counted and leave the session unverified so the
// missing registration can be added and verification retried.
func (m *MdlReaderAuthSession) Verify(sessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	session, ok := m.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	if session.stage == StageReceiptIssued {
		return ErrSessionClosed
	}
	if !session.bound {
		m.rejected++
		return ErrCertificateRejected
	}
	if _, registered := m.anchors[session.cert.Anchor]; !registered {
		m.rejected++
		return ErrUnknownTrustAnchor
	}
	if !containsExactPurpose(session.cert.Purpose, requiredPurpose) {
		m.rejected++
		return ErrCertificateRejected
	}
	if _, registered := m.readers[session.cert.Subject]; !registered {
		m.rejected++
		return ErrCertificateRejected
	}

	session.stage = StageReaderVerified
	return nil
}

// TranscriptDigest returns the fixed-order raw-byte transcript digest of a
// bound session.
func (m *MdlReaderAuthSession) TranscriptDigest(sessionID string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.sessions[sessionID]
	if !ok || !session.bound {
		return "", false
	}
	return session.transcript, true
}

// IssueReceipt generates the single receipt of a verified session and closes
// the session. Concurrent callers are serialized so exactly one receipt is
// ever produced.
func (m *MdlReaderAuthSession) IssueReceipt(sessionID string) (ReaderReceipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	session, ok := m.sessions[sessionID]
	if !ok {
		return ReaderReceipt{}, ErrSessionNotFound
	}
	if session.receipt != nil || session.stage == StageReceiptIssued {
		return ReaderReceipt{}, ErrReceiptExists
	}
	if session.stage != StageReaderVerified {
		return ReaderReceipt{}, ErrReaderNotVerified
	}

	receipt := ReaderReceipt{
		SessionID:        session.id,
		RequestID:        session.requestID,
		ReaderSubject:    session.cert.Subject,
		TranscriptDigest: session.transcript,
		IssuedAt:         m.clockLocked(),
	}
	saved := receipt
	session.receipt = &saved
	session.stage = StageReceiptIssued
	m.receiptCount++
	return receipt, nil
}

// Lookup returns the current state of one session.
func (m *MdlReaderAuthSession) Lookup(sessionID string) (ReaderSession, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	session, ok := m.sessions[sessionID]
	if !ok {
		return ReaderSession{}, false
	}
	return ReaderSession{
		SessionID:     session.id,
		RequestID:     session.requestID,
		ReaderSubject: session.cert.Subject,
		Stage:         session.stage,
		ReceiptIssued: session.receipt != nil || session.stage == StageReceiptIssued,
	}, true
}

// Stats reports anchors, readers, sessions, receipts and rejected
// verifications.
func (m *MdlReaderAuthSession) Stats() ReaderAuthStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return ReaderAuthStats{
		TrustAnchors: len(m.anchors),
		Readers:      len(m.readers),
		Sessions:     len(m.sessions),
		Receipts:     m.receiptCount,
		Rejected:     m.rejected,
	}
}

// Snapshot exports the complete driver state as a versioned JSON payload.
func (m *MdlReaderAuthSession) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snap := snapshotData{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Anchors:  sortedKeys(m.anchors),
		Readers:  sortedKeys(m.readers),
		Rejected: m.rejected,
		Receipts: m.receiptCount,
		Sessions: make([]sessionSnapshot, 0, len(m.sessions)),
	}
	for _, session := range m.sessions {
		snap.Sessions = append(snap.Sessions, sessionSnapshot{
			ID:          session.id,
			RequestID:   session.requestID,
			RequestRaw:  cloneBytes(session.requestRaw),
			Stage:       session.stage,
			Bound:       session.bound,
			CertSubject: session.cert.Subject,
			CertIssuer:  session.cert.Issuer,
			CertAnchor:  session.cert.Anchor,
			CertPurpose: cloneStrings(session.cert.Purpose),
			CertRaw:     cloneBytes(session.cert.Raw),
			CertDigest:  session.certDigest,
			Transcript:  session.transcript,
			Receipt:     session.receipt,
		})
	}
	sort.Slice(snap.Sessions, func(i, j int) bool {
		return snap.Sessions[i].ID < snap.Sessions[j].ID
	})
	return json.MarshalIndent(snap, "", "  ")
}

// Restore replaces the whole runtime state from a snapshot. Any unrecognized
// or malformed payload returns ErrBadSnapshot and leaves the current state
// untouched. The construction config and module clock are retained.
func (m *MdlReaderAuthSession) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	anchors := make(map[string]struct{}, len(snap.Anchors))
	for _, anchor := range snap.Anchors {
		if anchor == "" {
			return ErrBadSnapshot
		}
		anchors[anchor] = struct{}{}
	}
	readers := make(map[string]struct{}, len(snap.Readers))
	for _, subject := range snap.Readers {
		if subject == "" {
			return ErrBadSnapshot
		}
		readers[subject] = struct{}{}
	}

	sessions := make(map[string]*readerSession, len(snap.Sessions))
	restoredReceipts := 0
	for _, item := range snap.Sessions {
		if item.ID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := sessions[item.ID]; duplicate {
			return ErrBadSnapshot
		}
		switch item.Stage {
		case StageRequestReceived, StageReaderVerified, StageReceiptIssued:
		default:
			return ErrBadSnapshot
		}
		if item.Bound && (item.CertSubject == "" || item.CertAnchor == "" ||
			len(item.CertRaw) == 0 || len(item.CertPurpose) == 0) {
			return ErrBadSnapshot
		}
		if item.Stage == StageReceiptIssued && item.Receipt == nil {
			return ErrBadSnapshot
		}
		if item.Receipt != nil && item.Receipt.SessionID != item.ID {
			return ErrBadSnapshot
		}

		session := &readerSession{
			id:         item.ID,
			requestID:  item.RequestID,
			requestRaw: cloneBytes(item.RequestRaw),
			stage:      item.Stage,
			bound:      item.Bound,
			cert: ReaderCertificate{
				Subject: item.CertSubject,
				Issuer:  item.CertIssuer,
				Anchor:  item.CertAnchor,
				Purpose: cloneStrings(item.CertPurpose),
				Raw:     cloneBytes(item.CertRaw),
			},
			certDigest: item.CertDigest,
			transcript: item.Transcript,
			receipt:    item.Receipt,
		}
		if session.bound {
			// Re-derive the summaries from the preserved raw bytes so the
			// digest invariant holds after the round trip.
			session.certDigest = digestHex(session.cert.Raw)
			session.transcript = digestHex(session.requestRaw, session.cert.Raw)
		}
		if session.receipt != nil {
			restoredReceipts++
		}
		sessions[session.id] = session
	}

	m.mu.Lock()
	m.anchors = anchors
	m.readers = readers
	m.sessions = sessions
	m.rejected = snap.Rejected
	m.receiptCount = snap.Receipts
	if m.receiptCount < restoredReceipts {
		m.receiptCount = restoredReceipts
	}
	m.mu.Unlock()
	return nil
}

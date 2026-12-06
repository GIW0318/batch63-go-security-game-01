package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// MdlReaderAuthSession drives the reader authentication exchange for mobile
// document reading sessions.
type MdlReaderAuthSession struct {
	cfg ReaderAuthConfig
	now time.Time
	mu  sync.Mutex
}

// NewMdlReaderAuthSession builds an empty session driver with the given bound.
func NewMdlReaderAuthSession(cfg ReaderAuthConfig) *MdlReaderAuthSession {
	return &MdlReaderAuthSession{cfg: cfg}
}

// Config returns the bound the driver was built with.
func (m *MdlReaderAuthSession) Config() ReaderAuthConfig {
	return m.cfg
}

// SetNow moves the module clock used for receipt timestamps.
func (m *MdlReaderAuthSession) SetNow(now time.Time) {
	m.now = now
}

// RegisterTrustAnchor adds one trust anchor to the registry.
func (m *MdlReaderAuthSession) RegisterTrustAnchor(anchor string) error {
	return errNotImplemented
}

// RegisterReader adds one registered reader subject.
func (m *MdlReaderAuthSession) RegisterReader(subject string) error {
	return errNotImplemented
}

// BeginSession records the device request and opens a session.
func (m *MdlReaderAuthSession) BeginSession(sessionID string, req DeviceRequest) error {
	return errNotImplemented
}

// BindReader binds exactly one reader certificate to an open session and
// computes the transcript digest from the raw bytes.
func (m *MdlReaderAuthSession) BindReader(sessionID string, cert ReaderCertificate) error {
	return errNotImplemented
}

// Verify checks the bound certificate against the registered anchors, reader
// subjects and required purpose.
func (m *MdlReaderAuthSession) Verify(sessionID string) error {
	return errNotImplemented
}

// TranscriptDigest returns the transcript digest of a bound session.
func (m *MdlReaderAuthSession) TranscriptDigest(sessionID string) (string, bool) {
	return "", false
}

// IssueReceipt generates the one receipt of a verified session.
func (m *MdlReaderAuthSession) IssueReceipt(sessionID string) (ReaderReceipt, error) {
	return ReaderReceipt{}, errNotImplemented
}

// Lookup returns the current state of one session.
func (m *MdlReaderAuthSession) Lookup(sessionID string) (ReaderSession, bool) {
	return ReaderSession{}, false
}

// Stats reports anchors, readers, sessions, receipts and rejected
// verifications.
func (m *MdlReaderAuthSession) Stats() ReaderAuthStats {
	return ReaderAuthStats{}
}

// Snapshot exports anchors, readers, sessions, certificates and receipts.
func (m *MdlReaderAuthSession) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole driver state from a snapshot.
func (m *MdlReaderAuthSession) Restore(data []byte) error {
	return errNotImplemented
}

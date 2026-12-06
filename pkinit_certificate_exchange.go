package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering anchors and certificates, while mapping
// certificate subjects and while issuing grants for certificate based initial
// authentication.
var (
	ErrInvalidRequest         = errors.New("invalid request")
	ErrAnchorExists           = errors.New("trust anchor already exists")
	ErrCertificateExists      = errors.New("certificate already registered")
	ErrCertificateUnknown     = errors.New("certificate not registered")
	ErrChainUntrusted         = errors.New("certificate chain is not anchored")
	ErrChainExpired           = errors.New("certificate chain contains an expired certificate")
	ErrSubjectMappingConflict = errors.New("certificate subject maps to more than one identity")
	ErrSubjectUnmapped        = errors.New("certificate subject has no mapping")
	ErrSubjectMismatch        = errors.New("declared subject does not match the certificate subject")
	ErrUnsupportedGroup       = errors.New("key agreement group is not allowed")
	ErrWeakKey                = errors.New("key agreement material is shorter than the minimum")
	ErrKeyUsageMissing        = errors.New("certificate key usage does not allow initiator authentication")
	ErrKeyReplayed            = errors.New("key agreement material already used inside the window")
	ErrRequestConflict        = errors.New("request id reused with a different payload")
	ErrGrantNotFound          = errors.New("grant not found")
	ErrGrantRevoked           = errors.New("grant already revoked")
	ErrBadSnapshot            = errors.New("malformed exchange snapshot")
)

// PkinitConfig carries the replay window, the weakest accepted key agreement
// material and the grant lifetime.
type PkinitConfig struct {
	ReplayWindow  time.Duration
	MinKeyBytes   int
	AllowedGroups []string
	GrantTTL      time.Duration
}

// TrustAnchor is one configured trust anchor.
type TrustAnchor struct {
	AnchorID string
	Subject  string
}

// Certificate describes one certificate of a request chain. AnchorID is set on
// the certificate that is directly signed by a registered anchor.
type Certificate struct {
	Fingerprint string
	Subject     string
	Issuer      string
	AnchorID    string
	NotBefore   time.Time
	NotAfter    time.Time
	KeyUsage    []string
}

// SubjectRule maps one certificate subject to one identity.
type SubjectRule struct {
	CertSubject string
	Identity    string
}

// PkinitRequest is one initial authentication request. The chain lists
// certificate fingerprints from the leaf certificate to the anchor certificate.
type PkinitRequest struct {
	RequestID       string
	DeclaredSubject string
	CertChain       []string
	Group           string
	KeyMaterial     string
}

// PkinitGrant is one issued credential.
type PkinitGrant struct {
	GrantID   string
	RequestID string
	Subject   string
	IssuedAt  time.Time
	ExpiresAt time.Time
	Usable    bool
}

// PkinitStats reports the current exchange occupancy.
type PkinitStats struct {
	Anchors      int
	Certificates int
	Rules        int
	Grants       int
	UsableGrants int
	Revoked      int
	Requests     int
	ReplayKeys   int
	Rejected     int
}

// PkinitCertificateExchange owns trust anchors, certificates, subject rules,
// the replay window and the issued grants.
type PkinitCertificateExchange struct {
	cfg PkinitConfig
	now time.Time
	mu  sync.Mutex
}

// NewPkinitCertificateExchange builds an empty exchange with the given limits.
func NewPkinitCertificateExchange(cfg PkinitConfig) *PkinitCertificateExchange {
	return &PkinitCertificateExchange{cfg: cfg}
}

// Config returns the limits the exchange was built with.
func (e *PkinitCertificateExchange) Config() PkinitConfig {
	return e.cfg
}

// SetNow moves the module clock used for validity and replay decisions.
func (e *PkinitCertificateExchange) SetNow(now time.Time) {
	e.now = now
}

// RegisterTrustAnchor registers one trust anchor.
func (e *PkinitCertificateExchange) RegisterTrustAnchor(anchor TrustAnchor) error {
	return errNotImplemented
}

// RegisterCertificate registers one certificate that may appear in a request
// chain.
func (e *PkinitCertificateExchange) RegisterCertificate(cert Certificate) error {
	return errNotImplemented
}

// AddSubjectRule registers one certificate subject mapping.
func (e *PkinitCertificateExchange) AddSubjectRule(rule SubjectRule) error {
	return errNotImplemented
}

// ResolveSubject returns the identity registered for a certificate subject.
func (e *PkinitCertificateExchange) ResolveSubject(certSubject string) (string, error) {
	return "", errNotImplemented
}

// Submit validates one initial authentication request and issues a grant when
// every check passes.
func (e *PkinitCertificateExchange) Submit(req PkinitRequest) (PkinitGrant, error) {
	return PkinitGrant{}, errNotImplemented
}

// Lookup returns the grant issued for one request id.
func (e *PkinitCertificateExchange) Lookup(requestID string) (PkinitGrant, bool) {
	return PkinitGrant{}, false
}

// Revoke marks one issued grant as unusable.
func (e *PkinitCertificateExchange) Revoke(grantID string) error {
	return errNotImplemented
}

// Stats reports anchors, certificates, rules, grants, replay keys and
// rejections.
func (e *PkinitCertificateExchange) Stats() PkinitStats {
	return PkinitStats{}
}

// Snapshot exports anchors, certificates, rules, replay window entries and
// grants.
func (e *PkinitCertificateExchange) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole exchange state from a snapshot.
func (e *PkinitCertificateExchange) Restore(data []byte) error {
	return errNotImplemented
}

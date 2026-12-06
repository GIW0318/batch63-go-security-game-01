package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while authorizing issuers, issuing trust marks and
// verifying them.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrGrantExists        = errors.New("issuer authorization already present")
	ErrGrantNotFound      = errors.New("issuer authorization not found")
	ErrMarkExists         = errors.New("trust mark already issued")
	ErrMarkNotFound       = errors.New("trust mark not found")
	ErrIssuerUnauthorized = errors.New("issuer not authorized for this mark")
	ErrMarkRevoked        = errors.New("trust mark revoked")
	ErrMarkExpired        = errors.New("trust mark expired")
	ErrStatusUnavailable  = errors.New("trust mark status unavailable")
	ErrSubjectMismatch    = errors.New("trust mark subject mismatch")
	ErrMarkBudget         = errors.New("per issuer trust mark budget exhausted")
	ErrBadSnapshot        = errors.New("malformed trust mark snapshot")
)

// RegistryConfig carries the per issuer mark budget. A non-positive value
// means no budget.
type RegistryConfig struct {
	MaxMarksPerIssuer int
}

// IssuerGrant is one authorization that lets an issuer issue marks covered by
// a segment prefix.
type IssuerGrant struct {
	Issuer     string
	MarkPrefix string
}

// TrustMark is one issued trust mark record.
type TrustMark struct {
	MarkID        string
	Issuer        string
	Subject       string
	Scope         string
	StatusURL     string
	IssuedAtStep  int
	ExpiresAtStep int
}

// RegistryStats reports authorization, mark and verification counters.
type RegistryStats struct {
	Grants        int
	Marks         int
	Verifications int
	Accepted      int
	Rejected      int
}

// FederationTrustMarkRegistry owns issuer authorizations, issued trust marks
// and the status records addressed per mark and issuer.
type FederationTrustMarkRegistry struct {
	cfg RegistryConfig
	mu  sync.Mutex
}

// NewFederationTrustMarkRegistry builds an empty registry with the given
// budget.
func NewFederationTrustMarkRegistry(cfg RegistryConfig) *FederationTrustMarkRegistry {
	return &FederationTrustMarkRegistry{cfg: cfg}
}

// Config returns the budget the registry was built with.
func (r *FederationTrustMarkRegistry) Config() RegistryConfig {
	return r.cfg
}

// AuthorizeIssuer records that an issuer may issue marks under one segment
// prefix.
func (r *FederationTrustMarkRegistry) AuthorizeIssuer(issuer, markPrefix string) error {
	return errNotImplemented
}

// WithdrawIssuerGrant removes one issuer authorization.
func (r *FederationTrustMarkRegistry) WithdrawIssuerGrant(issuer, markPrefix string) error {
	return errNotImplemented
}

// Issue records one trust mark after checking the issuer authorization, the
// fields and the per issuer budget.
func (r *FederationTrustMarkRegistry) Issue(mark TrustMark, atStep int) error {
	return errNotImplemented
}

// Verify checks a mark record, the current issuer authorization, its status,
// its expiry and the subject.
func (r *FederationTrustMarkRegistry) Verify(markID, issuer, subject string, atStep int) (TrustMark, error) {
	return TrustMark{}, errNotImplemented
}

// PublishStatus records the status served for one mark and issuer pair.
func (r *FederationTrustMarkRegistry) PublishStatus(markID, issuer, state string) error {
	return errNotImplemented
}

// Status returns the status recorded for one mark and issuer pair.
func (r *FederationTrustMarkRegistry) Status(markID, issuer string) (string, bool) {
	return "", false
}

// Stats reports authorization, mark and verification counters.
func (r *FederationTrustMarkRegistry) Stats() RegistryStats {
	return RegistryStats{}
}

// Snapshot exports authorizations, marks, status records and counters.
func (r *FederationTrustMarkRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *FederationTrustMarkRegistry) Restore(data []byte) error {
	return errNotImplemented
}

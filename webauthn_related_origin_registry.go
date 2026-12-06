package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while publishing related origin statements and while
// checking a cross-origin authentication request.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrInvalidOrigin     = errors.New("invalid origin")
	ErrDuplicateOrigin   = errors.New("duplicate origin")
	ErrStatementTooLarge = errors.New("statement exceeds origin budget")
	ErrInvalidStatement  = errors.New("invalid statement window")
	ErrStatementMissing  = errors.New("statement not published")
	ErrStatementExpired  = errors.New("statement expired")
	ErrOriginNotListed   = errors.New("origin not listed")
	ErrBadSnapshot       = errors.New("malformed statement snapshot")
)

// RelatedOriginConfig carries the per-statement origin budget. A non-positive
// value means no bound.
type RelatedOriginConfig struct {
	MaxOriginsPerStatement int
}

// OriginStatement is one versioned related origin statement published for a
// registrable domain.
type OriginStatement struct {
	RegistrableDomain string
	Origins           []string
	Version           int
	IssuedAt          time.Time
	ExpiresAt         time.Time
}

// RelatedOriginStats reports published statements and their origins.
type RelatedOriginStats struct {
	Domains int
	Origins int
	Expired int
}

// WebauthnRelatedOriginRegistry holds one versioned statement per registrable
// domain and answers cross-origin checks from the module clock.
type WebauthnRelatedOriginRegistry struct {
	cfg RelatedOriginConfig
	now time.Time
	mu  sync.Mutex
}

// NewWebauthnRelatedOriginRegistry builds an empty registry.
func NewWebauthnRelatedOriginRegistry(cfg RelatedOriginConfig) *WebauthnRelatedOriginRegistry {
	return &WebauthnRelatedOriginRegistry{cfg: cfg}
}

// Config returns the origin budget the registry was built with.
func (r *WebauthnRelatedOriginRegistry) Config() RelatedOriginConfig {
	return r.cfg
}

// SetNow moves the module clock used for statement validity.
func (r *WebauthnRelatedOriginRegistry) SetNow(now time.Time) {
	r.now = now
}

// Publish registers a new version of the statement of one registrable domain
// and returns the new version.
func (r *WebauthnRelatedOriginRegistry) Publish(domain string, origins []string, expiresAt time.Time) (int, error) {
	return 0, errNotImplemented
}

// Withdraw removes the statement of one registrable domain.
func (r *WebauthnRelatedOriginRegistry) Withdraw(domain string) error {
	return errNotImplemented
}

// Version returns the current statement version of one registrable domain.
func (r *WebauthnRelatedOriginRegistry) Version(domain string) (int, bool) {
	return 0, false
}

// Statement returns the current statement of one registrable domain.
func (r *WebauthnRelatedOriginRegistry) Statement(domain string) (OriginStatement, bool) {
	return OriginStatement{}, false
}

// Check accepts or rejects one origin for one registrable domain.
func (r *WebauthnRelatedOriginRegistry) Check(domain, origin string) error {
	return errNotImplemented
}

// Allows reports whether one origin is listed for one registrable domain.
func (r *WebauthnRelatedOriginRegistry) Allows(domain, origin string) (bool, error) {
	return false, errNotImplemented
}

// Stats reports published domains, listed origins and expired statements.
func (r *WebauthnRelatedOriginRegistry) Stats() RelatedOriginStats {
	return RelatedOriginStats{}
}

// Snapshot exports statements, versions, windows and the origin budget.
func (r *WebauthnRelatedOriginRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry from a snapshot.
func (r *WebauthnRelatedOriginRegistry) Restore(data []byte) error {
	return errNotImplemented
}

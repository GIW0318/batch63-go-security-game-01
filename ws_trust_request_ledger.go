package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering target services and while issuing,
// renewing, cancelling and validating security token grants.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrServiceExists    = errors.New("target service already registered")
	ErrServiceNotFound  = errors.New("target service not registered")
	ErrEntropyReused    = errors.New("entropy proof already consumed")
	ErrRequestConflict  = errors.New("request id reused with a different payload")
	ErrRequestNotFound  = errors.New("token request not found")
	ErrRequestCancelled = errors.New("token request already cancelled")
	ErrScopeExpanded    = errors.New("renewal expands the original grant scope")
	ErrRenewalBudget    = errors.New("renewal budget exhausted")
	ErrGrantNotFound    = errors.New("token grant not found")
	ErrGrantRevoked     = errors.New("token grant is no longer usable")
	ErrGrantExpired     = errors.New("token grant expired")
	ErrBadSnapshot      = errors.New("malformed request snapshot")
)

// TrustConfig carries the token lifetime and the renewal bound. A
// non-positive renewal bound means no bound.
type TrustConfig struct {
	TokenTTL    time.Duration
	MaxRenewals int
}

// TokenRequest is one initial security token request.
type TokenRequest struct {
	RequestID     string
	Subject       string
	TargetService string
	EntropyProof  string
}

// RenewRequest is one renewal of an existing request. TargetService and
// Subject must repeat the original grant scope.
type RenewRequest struct {
	Subject       string
	TargetService string
	EntropyProof  string
}

// TokenGrant is one issued security token.
type TokenGrant struct {
	GrantID       string
	RequestID     string
	Subject       string
	TargetService string
	Generation    int
	IssuedAt      time.Time
	ExpiresAt     time.Time
	Usable        bool
}

// RequestRecord is the ledger record of one token request chain.
type RequestRecord struct {
	RequestID     string
	Subject       string
	TargetService string
	Generation    int
	State         string
	GrantID       string
}

// TrustStats reports the current ledger occupancy.
type TrustStats struct {
	Services       int
	Requests       int
	ActiveRequests int
	Grants         int
	UsableGrants   int
	Revoked        int
	EntropyProofs  int
	Renewals       int
	Rejected       int
}

// WsTrustRequestLedger owns target services, request chains, entropy proofs and
// issued grants.
type WsTrustRequestLedger struct {
	cfg TrustConfig
	now time.Time
	mu  sync.Mutex
}

// NewWsTrustRequestLedger builds an empty ledger with the given limits.
func NewWsTrustRequestLedger(cfg TrustConfig) *WsTrustRequestLedger {
	return &WsTrustRequestLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *WsTrustRequestLedger) Config() TrustConfig {
	return l.cfg
}

// SetNow moves the module clock used for token lifetime.
func (l *WsTrustRequestLedger) SetNow(now time.Time) {
	l.now = now
}

// RegisterService registers one target service.
func (l *WsTrustRequestLedger) RegisterService(serviceID string) error {
	return errNotImplemented
}

// RequestToken validates one initial request and issues its first grant.
func (l *WsTrustRequestLedger) RequestToken(req TokenRequest) (TokenGrant, error) {
	return TokenGrant{}, errNotImplemented
}

// Renew issues the next generation of an existing request chain.
func (l *WsTrustRequestLedger) Renew(requestID string, req RenewRequest) (TokenGrant, error) {
	return TokenGrant{}, errNotImplemented
}

// Cancel invalidates every grant of one request chain and returns the chain
// size.
func (l *WsTrustRequestLedger) Cancel(requestID string) (int, error) {
	return 0, errNotImplemented
}

// ValidateToken reports whether one grant is still usable.
func (l *WsTrustRequestLedger) ValidateToken(grantID string) (TokenGrant, error) {
	return TokenGrant{}, errNotImplemented
}

// Lookup returns the request chain record of one request id.
func (l *WsTrustRequestLedger) Lookup(requestID string) (RequestRecord, bool) {
	return RequestRecord{}, false
}

// Stats reports services, requests, grants, entropy proofs and renewals.
func (l *WsTrustRequestLedger) Stats() TrustStats {
	return TrustStats{}
}

// Snapshot exports services, request chains, grants and consumed entropy
// proofs.
func (l *WsTrustRequestLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *WsTrustRequestLedger) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering audiences, admitting assertions and
// forwarding them between services.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrAudienceExists     = errors.New("audience already registered")
	ErrAudienceNotFound   = errors.New("audience not registered")
	ErrAssertionExists    = errors.New("assertion already admitted")
	ErrAssertionNotFound  = errors.New("assertion not found")
	ErrAssertionRevoked   = errors.New("assertion already revoked")
	ErrProxyExhausted     = errors.New("proxy count is exhausted")
	ErrAudienceOutOfScope = errors.New("next hop is outside the allowed audience set")
	ErrProxyCycle         = errors.New("next hop already appears in the forwarding chain")
	ErrDepthBudget        = errors.New("forwarding chain reached the depth budget")
	ErrBadSnapshot        = errors.New("malformed restriction snapshot")
)

// ProxyConfig carries the bound on the length of one forwarding chain. A
// non-positive bound means no bound.
type ProxyConfig struct {
	MaxForwardDepth int
}

// Assertion is one received assertion with its proxy restriction. CountSet
// distinguishes a missing proxy count from an explicit zero.
type Assertion struct {
	AssertionID string
	Issuer      string
	ProxyCount  int
	CountSet    bool
	Audiences   []string
}

// ProxyPermit is the forwarding state of one admitted assertion.
type ProxyPermit struct {
	AssertionID string
	Issuer      string
	Remaining   int
	Audiences   []string
	Hops        []string
	Revoked     bool
}

// ProxyStats reports the current ledger occupancy.
type ProxyStats struct {
	Assertions  int
	Forwardable int
	Exhausted   int
	Revoked     int
	Forwards    int
	Rejected    int
}

// SamlProxyRestrictionLedger owns admitted assertions, their remaining proxy
// count, allowed audiences and forwarding chains.
type SamlProxyRestrictionLedger struct {
	cfg ProxyConfig
	mu  sync.Mutex
}

// NewSamlProxyRestrictionLedger builds an empty ledger with the given depth
// bound.
func NewSamlProxyRestrictionLedger(cfg ProxyConfig) *SamlProxyRestrictionLedger {
	return &SamlProxyRestrictionLedger{cfg: cfg}
}

// Config returns the depth bound the ledger was built with.
func (l *SamlProxyRestrictionLedger) Config() ProxyConfig {
	return l.cfg
}

// RegisterAudience registers one known audience.
func (l *SamlProxyRestrictionLedger) RegisterAudience(audienceID string) error {
	return errNotImplemented
}

// Admit records one received assertion and returns its forwarding state.
func (l *SamlProxyRestrictionLedger) Admit(assertion Assertion) (ProxyPermit, error) {
	return ProxyPermit{}, errNotImplemented
}

// Forward moves one admitted assertion to the next audience and decrements the
// remaining proxy count.
func (l *SamlProxyRestrictionLedger) Forward(assertionID, nextAudience string) (ProxyPermit, error) {
	return ProxyPermit{}, errNotImplemented
}

// Permit returns the forwarding state of one admitted assertion.
func (l *SamlProxyRestrictionLedger) Permit(assertionID string) (ProxyPermit, bool) {
	return ProxyPermit{}, false
}

// Chain returns the issuer followed by every recorded forwarding hop.
func (l *SamlProxyRestrictionLedger) Chain(assertionID string) ([]string, error) {
	return nil, errNotImplemented
}

// Revoke marks one admitted assertion as no longer forwardable.
func (l *SamlProxyRestrictionLedger) Revoke(assertionID string) error {
	return errNotImplemented
}

// Stats reports assertions, forwardable assertions, exhausted assertions,
// revoked assertions, forwards and rejections.
func (l *SamlProxyRestrictionLedger) Stats() ProxyStats {
	return ProxyStats{}
}

// Snapshot exports assertions, remaining counts, audiences, chains and
// revocations.
func (l *SamlProxyRestrictionLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger state from a snapshot.
func (l *SamlProxyRestrictionLedger) Restore(data []byte) error {
	return errNotImplemented
}

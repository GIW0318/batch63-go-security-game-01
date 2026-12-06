package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering bearer credentials and while running the
// SASL bearer exchange.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrCredentialExists   = errors.New("bearer credential already registered")
	ErrCredentialNotFound = errors.New("bearer credential not found")
	ErrAuthRejected       = errors.New("authentication rejected")
	ErrBadSnapshot        = errors.New("malformed sasl exchange snapshot")
)

// SaslConfig carries the replay window. A non-positive window behaves like a
// window of one exchange.
type SaslConfig struct {
	ReplayWindow int
}

// CredentialBinding is the registration record of one bearer credential. Only
// the digest of the bearer credential is kept.
type CredentialBinding struct {
	Subject  string
	Digest   string
	Host     string
	Port     int
	Services []string
	Revoked  bool
}

// ExchangeRequest is one client initial response together with the target
// host, port and service name it claims.
type ExchangeRequest struct {
	InitialResponse string
	Host            string
	Port            int
	Service         string
}

// ChallengeField is one name/value pair of the challenge returned on failure.
type ChallengeField struct {
	Name  string
	Value string
}

// Challenge is the uniform server challenge returned for every rejected
// exchange.
type Challenge struct {
	Mechanism string
	Status    string
	Fields    []ChallengeField
}

// Approval is the outcome of an accepted exchange.
type Approval struct {
	Subject string
	Host    string
	Port    int
	Service string
	Digest  string
}

// ExchangeStats reports exchange and registration counters.
type ExchangeStats struct {
	Exchanges   int
	Approvals   int
	Rejections  int
	Replays     int
	Credentials int
}

// SaslBearerExchange owns bearer credential registrations, their host, port
// and service bindings and the replay window of initial responses.
type SaslBearerExchange struct {
	cfg SaslConfig
	mu  sync.Mutex
}

// NewSaslBearerExchange builds an empty exchange with the given window.
func NewSaslBearerExchange(cfg SaslConfig) *SaslBearerExchange {
	return &SaslBearerExchange{cfg: cfg}
}

// Config returns the window the exchange was built with.
func (e *SaslBearerExchange) Config() SaslConfig {
	return e.cfg
}

// Digest returns the hexadecimal digest of one bearer credential.
func (e *SaslBearerExchange) Digest(token string) string {
	return ""
}

// RegisterCredential registers one bearer credential for a subject and binds
// it to a host, a port and a set of service names.
func (e *SaslBearerExchange) RegisterCredential(subject, token, host string, port int, services []string) error {
	return errNotImplemented
}

// RevokeCredential revokes a registered bearer credential. Revoking an
// already revoked credential succeeds.
func (e *SaslBearerExchange) RevokeCredential(token string) error {
	return errNotImplemented
}

// Lookup returns the binding of one bearer credential. The returned service
// names are a copy.
func (e *SaslBearerExchange) Lookup(token string) (CredentialBinding, bool) {
	return CredentialBinding{}, false
}

// Begin runs one exchange: it advances the exchange sequence, checks the
// replay window, resolves the credential and verifies the host, port and
// service binding.
func (e *SaslBearerExchange) Begin(req ExchangeRequest) (Approval, Challenge, error) {
	return Approval{}, Challenge{}, errNotImplemented
}

// Stats reports exchange, approval, rejection, replay and credential counts.
func (e *SaslBearerExchange) Stats() ExchangeStats {
	return ExchangeStats{}
}

// Snapshot exports credentials, bindings, revocations and the replay window.
func (e *SaslBearerExchange) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole exchange state from a snapshot.
func (e *SaslBearerExchange) Restore(data []byte) error {
	return errNotImplemented
}

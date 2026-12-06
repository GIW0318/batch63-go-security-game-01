package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering bearer credentials and while running the
// SASL bearer exchange.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrCredentialExists   = errors.New("bearer credential already registered")
	ErrCredentialNotFound = errors.New("bearer credential not found")
	ErrAuthRejected       = errors.New("authentication rejected")
	ErrBadSnapshot        = errors.New("malformed sasl exchange snapshot")
)

const (
	snapshotFormat  = "batch63-go-safety-auth-11/sasl-bearer-exchange"
	snapshotVersion = 1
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

	sequence    int64
	credentials map[string]*CredentialBinding
	replays     map[string]int64

	exchanges  int
	approvals  int
	rejections int
	replaysN   int
}

// NewSaslBearerExchange builds an empty exchange with the given window.
func NewSaslBearerExchange(cfg SaslConfig) *SaslBearerExchange {
	return &SaslBearerExchange{
		cfg:         cfg,
		credentials: make(map[string]*CredentialBinding),
		replays:     make(map[string]int64),
	}
}

// Config returns the window the exchange was built with.
func (e *SaslBearerExchange) Config() SaslConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// Digest returns the hexadecimal digest of one bearer credential.
func (e *SaslBearerExchange) Digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// RegisterCredential registers one bearer credential for a subject and binds
// it to a host, a port and a set of service names.
func (e *SaslBearerExchange) RegisterCredential(subject, token, host string, port int, services []string) error {
	if blank(subject) || blank(token) || blank(host) || port < 1 || port > 65535 || len(services) == 0 {
		return ErrInvalidRequest
	}
	for _, service := range services {
		if blank(service) {
			return ErrInvalidRequest
		}
	}

	digest := e.Digest(token)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureMapsLocked()
	if _, exists := e.credentials[digest]; exists {
		return ErrCredentialExists
	}

	e.credentials[digest] = &CredentialBinding{
		Subject:  subject,
		Digest:   digest,
		Host:     host,
		Port:     port,
		Services: append([]string(nil), services...),
	}
	return nil
}

// RevokeCredential revokes a registered bearer credential. Revoking an
// already revoked credential succeeds.
func (e *SaslBearerExchange) RevokeCredential(token string) error {
	digest := e.Digest(token)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureMapsLocked()
	binding, ok := e.credentials[digest]
	if !ok {
		return ErrCredentialNotFound
	}
	binding.Revoked = true
	return nil
}

// Lookup returns the binding of one bearer credential. The returned service
// names are a copy.
func (e *SaslBearerExchange) Lookup(token string) (CredentialBinding, bool) {
	digest := e.Digest(token)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureMapsLocked()
	binding, ok := e.credentials[digest]
	if !ok {
		return CredentialBinding{}, false
	}
	result := *binding
	result.Services = append([]string(nil), binding.Services...)
	return result, true
}

// Begin runs one exchange: it advances the exchange sequence, checks the
// replay window, resolves the credential and verifies the host, port and
// service binding.
func (e *SaslBearerExchange) Begin(req ExchangeRequest) (Approval, Challenge, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureMapsLocked()

	e.sequence++
	e.exchanges++

	if blank(req.Host) || req.Port < 1 || req.Port > 65535 || blank(req.Service) {
		return Approval{}, Challenge{}, ErrInvalidRequest
	}

	digest := e.Digest(req.InitialResponse)
	window := e.replayWindowLocked()
	if last, ok := e.replays[digest]; ok && e.sequence >= last && e.sequence-last <= window {
		// A repeated appearance refreshes the sliding window. This keeps a
		// burst of concurrent retries classified as replays even when the
		// burst is longer than the numeric window.
		e.replays[digest] = e.sequence
		e.rejections++
		e.replaysN++
		return Approval{}, rejectionChallenge(), ErrAuthRejected
	}

	binding, ok := e.credentials[digest]
	if !ok || binding.Revoked {
		e.rejections++
		return Approval{}, rejectionChallenge(), ErrAuthRejected
	}
	if req.Host != binding.Host || req.Port != binding.Port || !containsService(binding.Services, req.Service) {
		e.rejections++
		return Approval{}, rejectionChallenge(), ErrAuthRejected
	}

	// Only a fully accepted exchange consumes a replay-window slot. A failed
	// binding must not affect later exchanges that use the same response.
	e.replays[digest] = e.sequence
	e.pruneReplaysLocked(window)
	e.approvals++

	return Approval{
		Subject: binding.Subject,
		Host:    binding.Host,
		Port:    binding.Port,
		Service: req.Service,
		Digest:  binding.Digest,
	}, Challenge{}, nil
}

// Stats reports exchange, approval, rejection, replay and credential counts.
func (e *SaslBearerExchange) Stats() ExchangeStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureMapsLocked()
	return ExchangeStats{
		Exchanges:   e.exchanges,
		Approvals:   e.approvals,
		Rejections:  e.rejections,
		Replays:     e.replaysN,
		Credentials: len(e.credentials),
	}
}

type snapshotCredential struct {
	Subject  string   `json:"subject"`
	Digest   string   `json:"digest"`
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	Services []string `json:"services"`
	Revoked  bool     `json:"revoked"`
}

type snapshotDocument struct {
	Format      string               `json:"format"`
	Version     int                  `json:"version"`
	Config      SaslConfig           `json:"config"`
	Sequence    int64                `json:"sequence"`
	Credentials []snapshotCredential `json:"credentials"`
	Replays     map[string]int64     `json:"replays"`
	Stats       ExchangeStats        `json:"stats"`
}

// Snapshot exports credentials, bindings, revocations and the replay window.
func (e *SaslBearerExchange) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ensureMapsLocked()

	doc := snapshotDocument{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Config:      e.cfg,
		Sequence:    e.sequence,
		Credentials: make([]snapshotCredential, 0, len(e.credentials)),
		Replays:     make(map[string]int64),
		Stats: ExchangeStats{
			Exchanges:   e.exchanges,
			Approvals:   e.approvals,
			Rejections:  e.rejections,
			Replays:     e.replaysN,
			Credentials: len(e.credentials),
		},
	}

	for digest, binding := range e.credentials {
		doc.Credentials = append(doc.Credentials, snapshotCredential{
			Subject:  binding.Subject,
			Digest:   digest,
			Host:     binding.Host,
			Port:     binding.Port,
			Services: append([]string(nil), binding.Services...),
			Revoked:  binding.Revoked,
		})
	}
	sort.Slice(doc.Credentials, func(i, j int) bool {
		return doc.Credentials[i].Digest < doc.Credentials[j].Digest
	})

	window := e.replayWindowLocked()
	for digest, last := range e.replays {
		if last <= e.sequence && e.sequence-last <= window {
			doc.Replays[digest] = last
		}
	}

	return json.Marshal(doc)
}

// Restore replaces the whole exchange state from a snapshot.
func (e *SaslBearerExchange) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&doc); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&doc); err != nil {
		return ErrBadSnapshot
	}

	credentials := make(map[string]*CredentialBinding, len(doc.Credentials))
	for _, item := range doc.Credentials {
		credentials[item.Digest] = &CredentialBinding{
			Subject:  item.Subject,
			Digest:   item.Digest,
			Host:     item.Host,
			Port:     item.Port,
			Services: append([]string(nil), item.Services...),
			Revoked:  item.Revoked,
		}
	}
	replays := make(map[string]int64, len(doc.Replays))
	for digest, last := range doc.Replays {
		replays[digest] = last
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg = doc.Config
	e.sequence = doc.Sequence
	e.credentials = credentials
	e.replays = replays
	e.exchanges = doc.Stats.Exchanges
	e.approvals = doc.Stats.Approvals
	e.rejections = doc.Stats.Rejections
	e.replaysN = doc.Stats.Replays
	return nil
}

func validateSnapshot(doc *snapshotDocument) error {
	if doc.Format != snapshotFormat || doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if doc.Sequence < 0 {
		return ErrBadSnapshot
	}
	if doc.Stats.Exchanges < 0 || doc.Stats.Approvals < 0 || doc.Stats.Rejections < 0 || doc.Stats.Replays < 0 {
		return ErrBadSnapshot
	}
	if doc.Stats.Approvals > doc.Stats.Exchanges || doc.Stats.Rejections > doc.Stats.Exchanges {
		return ErrBadSnapshot
	}
	if doc.Stats.Approvals+doc.Stats.Rejections > doc.Stats.Exchanges {
		return ErrBadSnapshot
	}
	if doc.Stats.Replays > doc.Stats.Rejections || doc.Stats.Credentials != len(doc.Credentials) {
		return ErrBadSnapshot
	}

	seenCredentials := make(map[string]struct{}, len(doc.Credentials))
	for _, item := range doc.Credentials {
		if !validDigest(item.Digest) || blank(item.Subject) || blank(item.Host) || item.Port < 1 || item.Port > 65535 || len(item.Services) == 0 {
			return ErrBadSnapshot
		}
		for _, service := range item.Services {
			if blank(service) {
				return ErrBadSnapshot
			}
		}
		if _, exists := seenCredentials[item.Digest]; exists {
			return ErrBadSnapshot
		}
		seenCredentials[item.Digest] = struct{}{}
	}

	for digest, last := range doc.Replays {
		if !validDigest(digest) || last <= 0 || last > doc.Sequence {
			return ErrBadSnapshot
		}
		if _, exists := seenCredentials[digest]; !exists {
			return ErrBadSnapshot
		}
	}
	return nil
}

func (e *SaslBearerExchange) ensureMapsLocked() {
	if e.credentials == nil {
		e.credentials = make(map[string]*CredentialBinding)
	}
	if e.replays == nil {
		e.replays = make(map[string]int64)
	}
}

func (e *SaslBearerExchange) replayWindowLocked() int64 {
	if e.cfg.ReplayWindow <= 0 {
		return 1
	}
	return int64(e.cfg.ReplayWindow)
}

func (e *SaslBearerExchange) pruneReplaysLocked(window int64) {
	for digest, last := range e.replays {
		if last > e.sequence || e.sequence-last > window {
			delete(e.replays, digest)
		}
	}
}

func rejectionChallenge() Challenge {
	return Challenge{
		Mechanism: "XOAUTH2",
		Status:    "challenge",
		Fields: []ChallengeField{
			{Name: "error", Value: "invalid_credentials"},
		},
	}
}

func containsService(services []string, target string) bool {
	for _, service := range services {
		if service == target {
			return true
		}
	}
	return false
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

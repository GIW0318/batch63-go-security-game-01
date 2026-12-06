package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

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

type assertionRecord struct {
	assertionID string
	issuer      string
	remaining   int
	audiences   []string
	hops        []string
	revoked     bool
}

// SamlProxyRestrictionLedger owns admitted assertions, their remaining proxy
// count, allowed audiences and forwarding chains.
type SamlProxyRestrictionLedger struct {
	cfg ProxyConfig

	mu         sync.Mutex
	audiences  map[string]struct{}
	assertions map[string]*assertionRecord
	forwards   int
	rejected   int
}

// NewSamlProxyRestrictionLedger builds an empty ledger with the given depth
// bound.
func NewSamlProxyRestrictionLedger(cfg ProxyConfig) *SamlProxyRestrictionLedger {
	return &SamlProxyRestrictionLedger{
		cfg:        cfg,
		audiences:  make(map[string]struct{}),
		assertions: make(map[string]*assertionRecord),
	}
}

// Config returns the depth bound the ledger was built with.
func (l *SamlProxyRestrictionLedger) Config() ProxyConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// RegisterAudience registers one known audience.
func (l *SamlProxyRestrictionLedger) RegisterAudience(audienceID string) error {
	if strings.TrimSpace(audienceID) == "" {
		return ErrInvalidRequest
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()
	if _, exists := l.audiences[audienceID]; exists {
		return ErrAudienceExists
	}
	l.audiences[audienceID] = struct{}{}
	return nil
}

// Admit records one received assertion and returns its forwarding state.
func (l *SamlProxyRestrictionLedger) Admit(assertion Assertion) (ProxyPermit, error) {
	if strings.TrimSpace(assertion.AssertionID) == "" || strings.TrimSpace(assertion.Issuer) == "" {
		return ProxyPermit{}, ErrInvalidRequest
	}

	audienceSet := make(map[string]struct{}, len(assertion.Audiences))
	for _, audience := range assertion.Audiences {
		if _, exists := audienceSet[audience]; exists {
			return ProxyPermit{}, ErrInvalidRequest
		}
		audienceSet[audience] = struct{}{}
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()
	if _, exists := l.assertions[assertion.AssertionID]; exists {
		return ProxyPermit{}, ErrAssertionExists
	}
	for audience := range audienceSet {
		if _, exists := l.audiences[audience]; !exists {
			return ProxyPermit{}, ErrAudienceNotFound
		}
	}

	remaining := 0
	if assertion.CountSet && assertion.ProxyCount > 0 && len(assertion.Audiences) > 0 {
		remaining = assertion.ProxyCount
	}
	record := &assertionRecord{
		assertionID: assertion.AssertionID,
		issuer:      assertion.Issuer,
		remaining:   remaining,
		audiences:   cloneStrings(assertion.Audiences),
		hops:        []string{},
	}
	l.assertions[assertion.AssertionID] = record
	return permitFor(record), nil
}

// Forward moves one admitted assertion to the next audience and decrements the
// remaining proxy count.
func (l *SamlProxyRestrictionLedger) Forward(assertionID, nextAudience string) (ProxyPermit, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	reject := func(err error) (ProxyPermit, error) {
		l.rejected++
		return ProxyPermit{}, err
	}

	record, exists := l.assertions[assertionID]
	if !exists {
		return reject(ErrAssertionNotFound)
	}
	if record.revoked {
		return reject(ErrAssertionRevoked)
	}
	if !containsString(record.audiences, nextAudience) {
		return reject(ErrAudienceOutOfScope)
	}
	if containsString(record.hops, nextAudience) || nextAudience == record.issuer {
		return reject(ErrProxyCycle)
	}
	if l.cfg.MaxForwardDepth > 0 && len(record.hops)+1 > l.cfg.MaxForwardDepth {
		return reject(ErrDepthBudget)
	}
	if record.remaining <= 0 {
		return reject(ErrProxyExhausted)
	}

	record.remaining--
	record.hops = append(record.hops, nextAudience)
	l.forwards++
	return permitFor(record), nil
}

// Permit returns the forwarding state of one admitted assertion.
func (l *SamlProxyRestrictionLedger) Permit(assertionID string) (ProxyPermit, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.assertions[assertionID]
	if !exists {
		return ProxyPermit{}, false
	}
	return permitFor(record), true
}

// Chain returns the issuer followed by every recorded forwarding hop.
func (l *SamlProxyRestrictionLedger) Chain(assertionID string) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.assertions[assertionID]
	if !exists {
		return nil, ErrAssertionNotFound
	}
	chain := make([]string, 1, len(record.hops)+1)
	chain[0] = record.issuer
	chain = append(chain, record.hops...)
	return chain, nil
}

// Revoke marks one admitted assertion as no longer forwardable.
func (l *SamlProxyRestrictionLedger) Revoke(assertionID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, exists := l.assertions[assertionID]
	if !exists {
		return ErrAssertionNotFound
	}
	if record.revoked {
		return ErrAssertionRevoked
	}
	record.revoked = true
	return nil
}

// Stats reports assertions, forwardable assertions, exhausted assertions,
// revoked assertions, forwards and rejections.
func (l *SamlProxyRestrictionLedger) Stats() ProxyStats {
	l.mu.Lock()
	defer l.mu.Unlock()

	stats := ProxyStats{
		Assertions: len(l.assertions),
		Forwards:   l.forwards,
		Rejected:   l.rejected,
	}
	for _, record := range l.assertions {
		switch {
		case record.revoked:
			stats.Revoked++
		case record.remaining <= 0:
			stats.Exhausted++
		default:
			stats.Forwardable++
		}
	}
	return stats
}

const snapshotFormat = "gsb.saml-proxy-restriction-ledger.v1"

type snapshotEnvelope struct {
	Format     string              `json:"format"`
	Audiences  []string            `json:"audiences"`
	Assertions []snapshotAssertion `json:"assertions"`
	Forwards   int                 `json:"forwards"`
	Rejected   int                 `json:"rejected"`
}

type snapshotAssertion struct {
	AssertionID string   `json:"assertion_id"`
	Issuer      string   `json:"issuer"`
	Remaining   int      `json:"remaining"`
	Audiences   []string `json:"audiences"`
	Hops        []string `json:"hops"`
	Revoked     bool     `json:"revoked"`
}

// Snapshot exports assertions, remaining counts, audiences, chains and
// revocations.
func (l *SamlProxyRestrictionLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	audiences := make([]string, 0, len(l.audiences))
	for audience := range l.audiences {
		audiences = append(audiences, audience)
	}
	sort.Strings(audiences)

	ids := make([]string, 0, len(l.assertions))
	for assertionID := range l.assertions {
		ids = append(ids, assertionID)
	}
	sort.Strings(ids)

	snapshot := snapshotEnvelope{
		Format:     snapshotFormat,
		Audiences:  audiences,
		Assertions: make([]snapshotAssertion, 0, len(ids)),
		Forwards:   l.forwards,
		Rejected:   l.rejected,
	}
	for _, assertionID := range ids {
		record := l.assertions[assertionID]
		snapshot.Assertions = append(snapshot.Assertions, snapshotAssertion{
			AssertionID: record.assertionID,
			Issuer:      record.issuer,
			Remaining:   record.remaining,
			Audiences:   cloneStrings(record.audiences),
			Hops:        cloneStrings(record.hops),
			Revoked:     record.revoked,
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole ledger state from a snapshot.
func (l *SamlProxyRestrictionLedger) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotEnvelope
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Forwards < 0 || snapshot.Rejected < 0 {
		return ErrBadSnapshot
	}

	audiences := make(map[string]struct{}, len(snapshot.Audiences))
	for _, audience := range snapshot.Audiences {
		if strings.TrimSpace(audience) == "" {
			return ErrBadSnapshot
		}
		if _, exists := audiences[audience]; exists {
			return ErrBadSnapshot
		}
		audiences[audience] = struct{}{}
	}

	assertions := make(map[string]*assertionRecord, len(snapshot.Assertions))
	for _, item := range snapshot.Assertions {
		if strings.TrimSpace(item.AssertionID) == "" || strings.TrimSpace(item.Issuer) == "" || item.Remaining < 0 {
			return ErrBadSnapshot
		}
		if _, exists := assertions[item.AssertionID]; exists {
			return ErrBadSnapshot
		}
		if l.cfg.MaxForwardDepth > 0 && len(item.Hops) > l.cfg.MaxForwardDepth {
			return ErrBadSnapshot
		}
		if !uniqueStrings(item.Audiences) || !uniqueStrings(item.Hops) {
			return ErrBadSnapshot
		}
		if containsString(item.Hops, item.Issuer) {
			return ErrBadSnapshot
		}
		for _, audience := range item.Audiences {
			if _, exists := audiences[audience]; !exists {
				return ErrBadSnapshot
			}
		}
		for _, hop := range item.Hops {
			if !containsString(item.Audiences, hop) {
				return ErrBadSnapshot
			}
		}
		assertions[item.AssertionID] = &assertionRecord{
			assertionID: item.AssertionID,
			issuer:      item.Issuer,
			remaining:   item.Remaining,
			audiences:   cloneStrings(item.Audiences),
			hops:        cloneStrings(item.Hops),
			revoked:     item.Revoked,
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.audiences = audiences
	l.assertions = assertions
	l.forwards = snapshot.Forwards
	l.rejected = snapshot.Rejected
	return nil
}

func (l *SamlProxyRestrictionLedger) ensureInitializedLocked() {
	if l.audiences == nil {
		l.audiences = make(map[string]struct{})
	}
	if l.assertions == nil {
		l.assertions = make(map[string]*assertionRecord)
	}
}

func permitFor(record *assertionRecord) ProxyPermit {
	return ProxyPermit{
		AssertionID: record.assertionID,
		Issuer:      record.issuer,
		Remaining:   record.remaining,
		Audiences:   cloneStrings(record.audiences),
		Hops:        cloneStrings(record.hops),
		Revoked:     record.revoked,
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func uniqueStrings(values []string) bool {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, exists := seen[value]; exists {
			return false
		}
		seen[value] = struct{}{}
	}
	return true
}

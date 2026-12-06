package task

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const (
	snapshotKind          = "gsb/batch63-go-safety-auth-03/webauthn-related-origin-registry"
	snapshotFormatVersion = 1
)

// statementRecord is the immutable current version kept for one registrable
// domain. Its origins are stored in normalized canonical form.
type statementRecord struct {
	domain    string
	origins   []string
	version   int
	issuedAt  time.Time
	expiresAt time.Time
}

// snapshotFile is the self-describing envelope written by Snapshot.
type snapshotFile struct {
	Kind                   string              `json:"kind"`
	FormatVersion          int                 `json:"format_version"`
	MaxOriginsPerStatement int                 `json:"max_origins_per_statement"`
	Statements             []snapshotStatement `json:"statements"`
}

// snapshotStatement is one persisted statement, including the per-statement
// origin budget in effect when the snapshot was taken.
type snapshotStatement struct {
	Domain     string    `json:"domain"`
	Origins    []string  `json:"origins"`
	Version    int       `json:"version"`
	IssuedAt   time.Time `json:"issued_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	MaxOrigins int       `json:"max_origins_per_statement"`
}

// WebauthnRelatedOriginRegistry holds one versioned statement per registrable
// domain and answers cross-origin checks from the module clock.
type WebauthnRelatedOriginRegistry struct {
	cfg   RelatedOriginConfig
	now   time.Time
	mu    sync.Mutex
	stmts map[string]*statementRecord
}

// NewWebauthnRelatedOriginRegistry builds an empty registry.
func NewWebauthnRelatedOriginRegistry(cfg RelatedOriginConfig) *WebauthnRelatedOriginRegistry {
	return &WebauthnRelatedOriginRegistry{
		cfg:   cfg,
		now:   time.Now(),
		stmts: make(map[string]*statementRecord),
	}
}

// Config returns the origin budget the registry was built with.
func (r *WebauthnRelatedOriginRegistry) Config() RelatedOriginConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// SetNow moves the module clock used for statement validity.
func (r *WebauthnRelatedOriginRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// cleanDomainKey trims surrounding whitespace from a registrable domain used
// as a map lookup key. The domain spelling itself is otherwise preserved.
func cleanDomainKey(domain string) string {
	return strings.TrimSpace(domain)
}

// validateRegistrableDomain applies the publish-time domain rule: after
// trimming it must be non-empty and must not carry a protocol, port or any
// path/query/fragment/user-info component.
func validateRegistrableDomain(domain string) (string, error) {
	trimmed := strings.TrimSpace(domain)
	if trimmed == "" {
		return "", ErrInvalidRequest
	}
	if strings.ContainsAny(trimmed, "/\\?#@: \t\n\r") {
		return "", ErrInvalidRequest
	}
	return trimmed, nil
}

// defaultPort reports whether port is the canonical default port of scheme.
func defaultPort(scheme, port string) bool {
	switch scheme {
	case "http":
		return port == "80"
	case "https":
		return port == "443"
	default:
		return false
	}
}

// normalizeOrigin canonicalizes one origin so comparison is exact and
// scheme/host case and default ports do not cause false mismatches. It rejects
// strings that do not parse with both scheme and host or that carry a path,
// query, fragment or user information.
func normalizeOrigin(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", ErrInvalidOrigin
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return "", ErrInvalidOrigin
	}
	if parsed.User != nil {
		return "", ErrInvalidOrigin
	}
	if parsed.Path != "" || parsed.RawPath != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", ErrInvalidOrigin
	}
	// url.Parse leaves a bare query/fragment delimiter without a value
	// invisible in some fields; reject the delimiters directly.
	if strings.ContainsAny(raw, "?#@") {
		return "", ErrInvalidOrigin
	}

	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if port != "" && defaultPort(scheme, port) {
		port = ""
	}

	hostPart := host
	switch {
	case port != "":
		hostPart = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		// Bare IPv6 literal; bracket it for the canonical origin form.
		hostPart = "[" + host + "]"
	}
	return scheme + "://" + hostPart, nil
}

// Publish registers a new version of the statement of one registrable domain
// and returns the new version. Every accepted call appends one monotonically
// increasing version; validation failures leave the registry untouched.
func (r *WebauthnRelatedOriginRegistry) Publish(domain string, origins []string, expiresAt time.Time) (int, error) {
	canonicalDomain, err := validateRegistrableDomain(domain)
	if err != nil {
		return 0, err
	}
	if len(origins) == 0 {
		return 0, ErrInvalidRequest
	}

	canonicalOrigins := make([]string, 0, len(origins))
	seen := make(map[string]struct{}, len(origins))
	for _, rawOrigin := range origins {
		normalized, err := normalizeOrigin(rawOrigin)
		if err != nil {
			return 0, err
		}
		if _, duplicated := seen[normalized]; duplicated {
			return 0, ErrDuplicateOrigin
		}
		seen[normalized] = struct{}{}
		canonicalOrigins = append(canonicalOrigins, normalized)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stmts == nil {
		r.stmts = make(map[string]*statementRecord)
	}

	if r.cfg.MaxOriginsPerStatement > 0 && len(canonicalOrigins) > r.cfg.MaxOriginsPerStatement {
		return 0, ErrStatementTooLarge
	}

	now := r.now
	if !expiresAt.After(now) {
		return 0, ErrInvalidStatement
	}

	version := 1
	if current, ok := r.stmts[canonicalDomain]; ok {
		version = current.version + 1
	}

	r.stmts[canonicalDomain] = &statementRecord{
		domain:    canonicalDomain,
		origins:   canonicalOrigins,
		version:   version,
		issuedAt:  now,
		expiresAt: expiresAt,
	}
	return version, nil
}

// Withdraw removes the statement of one registrable domain.
func (r *WebauthnRelatedOriginRegistry) Withdraw(domain string) error {
	key := cleanDomainKey(domain)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.stmts[key]; !ok {
		return ErrStatementMissing
	}
	delete(r.stmts, key)
	return nil
}

// Version returns the current statement version of one registrable domain.
func (r *WebauthnRelatedOriginRegistry) Version(domain string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	statement, ok := r.stmts[cleanDomainKey(domain)]
	if !ok {
		return 0, false
	}
	return statement.version, true
}

// Statement returns the current statement of one registrable domain. The
// returned origin slice is an independent copy.
func (r *WebauthnRelatedOriginRegistry) Statement(domain string) (OriginStatement, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, ok := r.stmts[cleanDomainKey(domain)]
	if !ok {
		return OriginStatement{}, false
	}
	return OriginStatement{
		RegistrableDomain: record.domain,
		Origins:           append([]string(nil), record.origins...),
		Version:           record.version,
		IssuedAt:          record.issuedAt,
		ExpiresAt:         record.expiresAt,
	}, true
}

// Check accepts or rejects one origin for one registrable domain. Comparison
// is exact equality of normalized origins only; suffix, wildcard and
// subdomain inference are never applied.
func (r *WebauthnRelatedOriginRegistry) Check(domain, origin string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	record, ok := r.stmts[cleanDomainKey(domain)]
	if !ok {
		return ErrStatementMissing
	}
	if !record.expiresAt.After(r.now) {
		return ErrStatementExpired
	}

	normalized, err := normalizeOrigin(origin)
	if err != nil {
		return err
	}
	for _, listed := range record.origins {
		if listed == normalized {
			return nil
		}
	}
	return ErrOriginNotListed
}

// Allows reports whether one origin is listed for one registrable domain and
// is exactly consistent with Check.
func (r *WebauthnRelatedOriginRegistry) Allows(domain, origin string) (bool, error) {
	if err := r.Check(domain, origin); err != nil {
		return false, err
	}
	return true, nil
}

// Stats reports published domains, listed origins and expired statements.
// Expired statements remain counted as domains until withdrawn.
func (r *WebauthnRelatedOriginRegistry) Stats() RelatedOriginStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := RelatedOriginStats{Domains: len(r.stmts)}
	for _, record := range r.stmts {
		stats.Origins += len(record.origins)
		if !record.expiresAt.After(r.now) {
			stats.Expired++
		}
	}
	return stats
}

// Snapshot exports statements, versions, windows and the origin budget.
func (r *WebauthnRelatedOriginRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	domains := make([]string, 0, len(r.stmts))
	for domain := range r.stmts {
		domains = append(domains, domain)
	}
	sort.Strings(domains)

	snapshot := snapshotFile{
		Kind:                   snapshotKind,
		FormatVersion:          snapshotFormatVersion,
		MaxOriginsPerStatement: r.cfg.MaxOriginsPerStatement,
		Statements:             make([]snapshotStatement, 0, len(domains)),
	}
	for _, domain := range domains {
		record := r.stmts[domain]
		snapshot.Statements = append(snapshot.Statements, snapshotStatement{
			Domain:     record.domain,
			Origins:    append([]string(nil), record.origins...),
			Version:    record.version,
			IssuedAt:   record.issuedAt,
			ExpiresAt:  record.expiresAt,
			MaxOrigins: r.cfg.MaxOriginsPerStatement,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole registry from a snapshot. Any unrecognized or
// malformed payload returns ErrBadSnapshot and leaves the current registry
// untouched.
func (r *WebauthnRelatedOriginRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Kind != snapshotKind || snapshot.FormatVersion != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	restored := make(map[string]*statementRecord, len(snapshot.Statements))
	for _, item := range snapshot.Statements {
		domain, err := validateRegistrableDomain(item.Domain)
		if err != nil {
			return ErrBadSnapshot
		}
		if item.Version < 1 || item.IssuedAt.IsZero() || item.ExpiresAt.IsZero() || len(item.Origins) == 0 {
			return ErrBadSnapshot
		}
		if snapshot.MaxOriginsPerStatement > 0 && len(item.Origins) > snapshot.MaxOriginsPerStatement {
			return ErrBadSnapshot
		}

		origins := make([]string, 0, len(item.Origins))
		seen := make(map[string]struct{}, len(item.Origins))
		for _, rawOrigin := range item.Origins {
			normalized, err := normalizeOrigin(rawOrigin)
			if err != nil {
				return ErrBadSnapshot
			}
			if _, duplicated := seen[normalized]; duplicated {
				return ErrBadSnapshot
			}
			seen[normalized] = struct{}{}
			origins = append(origins, normalized)
		}
		if _, exists := restored[domain]; exists {
			return ErrBadSnapshot
		}

		restored[domain] = &statementRecord{
			domain:    domain,
			origins:   origins,
			version:   item.Version,
			issuedAt:  item.IssuedAt,
			expiresAt: item.ExpiresAt,
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.stmts = restored
	r.cfg = RelatedOriginConfig{MaxOriginsPerStatement: snapshot.MaxOriginsPerStatement}
	return nil
}

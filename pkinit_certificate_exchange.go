package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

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

const snapshotFormat = "pkinit-certificate-exchange-v1"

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

type grantRecord struct {
	grant       PkinitGrant
	keyMaterial string
	revoked     bool
}

type replayEntry struct {
	Material string    `json:"material"`
	UsedAt   time.Time `json:"used_at"`
}

type snapshotGrant struct {
	GrantID     string    `json:"grant_id"`
	RequestID   string    `json:"request_id"`
	Subject     string    `json:"subject"`
	KeyMaterial string    `json:"key_material"`
	IssuedAt    time.Time `json:"issued_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	Revoked     bool      `json:"revoked"`
}

type snapshotState struct {
	Format       string          `json:"format"`
	Anchors      []TrustAnchor   `json:"anchors"`
	Certificates []Certificate   `json:"certificates"`
	Rules        []SubjectRule   `json:"rules"`
	Replay       []replayEntry   `json:"replay"`
	Grants       []snapshotGrant `json:"grants"`
	NextGrantSeq uint64          `json:"next_grant_seq"`
	Rejected     int             `json:"rejected"`
}

// PkinitCertificateExchange owns trust anchors, certificates, subject rules,
// the replay window and the issued grants.
type PkinitCertificateExchange struct {
	cfg PkinitConfig
	now time.Time
	mu  sync.Mutex

	anchors         map[string]TrustAnchor
	certificates    map[string]Certificate
	rules           map[string]string
	grantsByRequest map[string]*grantRecord
	grantsByID      map[string]*grantRecord
	replay          map[string]time.Time
	nextGrantSeq    uint64
	rejected        int
}

// NewPkinitCertificateExchange builds an empty exchange with the given limits.
func NewPkinitCertificateExchange(cfg PkinitConfig) *PkinitCertificateExchange {
	cfg.AllowedGroups = append([]string(nil), cfg.AllowedGroups...)
	return &PkinitCertificateExchange{
		cfg:             cfg,
		now:             time.Now(),
		anchors:         make(map[string]TrustAnchor),
		certificates:    make(map[string]Certificate),
		rules:           make(map[string]string),
		grantsByRequest: make(map[string]*grantRecord),
		grantsByID:      make(map[string]*grantRecord),
		replay:          make(map[string]time.Time),
		nextGrantSeq:    1,
	}
}

// Config returns the limits the exchange was built with.
func (e *PkinitCertificateExchange) Config() PkinitConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	cfg := e.cfg
	cfg.AllowedGroups = append([]string(nil), e.cfg.AllowedGroups...)
	return cfg
}

// SetNow moves the module clock used for validity and replay decisions.
func (e *PkinitCertificateExchange) SetNow(now time.Time) {
	e.mu.Lock()
	e.now = now
	e.mu.Unlock()
}

// RegisterTrustAnchor registers one trust anchor.
func (e *PkinitCertificateExchange) RegisterTrustAnchor(anchor TrustAnchor) error {
	if blank(anchor.AnchorID) || blank(anchor.Subject) {
		return ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.anchors[anchor.AnchorID]; exists {
		return ErrAnchorExists
	}
	e.anchors[anchor.AnchorID] = anchor
	return nil
}

// RegisterCertificate registers one certificate that may appear in a request
// chain.
func (e *PkinitCertificateExchange) RegisterCertificate(cert Certificate) error {
	if blank(cert.Fingerprint) || blank(cert.Subject) || blank(cert.Issuer) ||
		cert.NotBefore.IsZero() || cert.NotAfter.IsZero() ||
		cert.NotAfter.Before(cert.NotBefore) {
		return ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.certificates[cert.Fingerprint]; exists {
		return ErrCertificateExists
	}
	cert.KeyUsage = append([]string(nil), cert.KeyUsage...)
	e.certificates[cert.Fingerprint] = cert
	return nil
}

// AddSubjectRule registers one certificate subject mapping.
func (e *PkinitCertificateExchange) AddSubjectRule(rule SubjectRule) error {
	if blank(rule.CertSubject) || blank(rule.Identity) {
		return ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if identity, exists := e.rules[rule.CertSubject]; exists {
		if identity != rule.Identity {
			return ErrSubjectMappingConflict
		}
		return nil
	}
	e.rules[rule.CertSubject] = rule.Identity
	return nil
}

// ResolveSubject returns the identity registered for a certificate subject.
func (e *PkinitCertificateExchange) ResolveSubject(certSubject string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	identity, exists := e.rules[certSubject]
	if !exists {
		return "", ErrSubjectUnmapped
	}
	return identity, nil
}

// Submit validates one initial authentication request and issues a grant when
// every check passes.
func (e *PkinitCertificateExchange) Submit(req PkinitRequest) (PkinitGrant, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneReplayLocked()

	if blank(req.RequestID) || blank(req.DeclaredSubject) || len(req.CertChain) == 0 || blank(req.KeyMaterial) {
		return e.rejectLocked(ErrInvalidRequest)
	}

	// A repeated request id is idempotent only when the declared identity and
	// agreement material match. It must win over replay checks for its own key.
	if record, exists := e.grantsByRequest[req.RequestID]; exists {
		if req.DeclaredSubject == record.grant.Subject && req.KeyMaterial == record.keyMaterial {
			return e.publicGrantLocked(record), nil
		}
		return e.rejectLocked(ErrRequestConflict)
	}

	if blank(req.Group) || !e.groupAllowedLocked(req.Group) {
		return e.rejectLocked(ErrUnsupportedGroup)
	}
	if len(req.KeyMaterial) < e.cfg.MinKeyBytes {
		return e.rejectLocked(ErrWeakKey)
	}

	leaf, err := e.validateChainLocked(req.CertChain)
	if err != nil {
		return e.rejectLocked(err)
	}
	if !hasInitiatorAuth(leaf.KeyUsage) {
		return e.rejectLocked(ErrKeyUsageMissing)
	}

	identity, exists := e.rules[leaf.Subject]
	if !exists {
		return e.rejectLocked(ErrSubjectUnmapped)
	}
	if req.DeclaredSubject != identity {
		return e.rejectLocked(ErrSubjectMismatch)
	}

	if _, replayed := e.replay[req.KeyMaterial]; replayed {
		return e.rejectLocked(ErrKeyReplayed)
	}

	seq := e.nextGrantSeq
	if seq == 0 {
		seq = 1
	}
	grantID := "grant-" + strconv.FormatUint(seq, 10)
	for {
		if _, exists := e.grantsByID[grantID]; !exists {
			break
		}
		seq++
		grantID = "grant-" + strconv.FormatUint(seq, 10)
	}
	e.nextGrantSeq = seq + 1

	record := &grantRecord{
		grant: PkinitGrant{
			GrantID:   grantID,
			RequestID: req.RequestID,
			Subject:   identity,
			IssuedAt:  e.now,
			ExpiresAt: e.now.Add(e.cfg.GrantTTL),
			Usable:    true,
		},
		keyMaterial: req.KeyMaterial,
	}
	e.grantsByRequest[req.RequestID] = record
	e.grantsByID[grantID] = record
	e.replay[req.KeyMaterial] = e.now
	return e.publicGrantLocked(record), nil
}

// Lookup returns the grant issued for one request id.
func (e *PkinitCertificateExchange) Lookup(requestID string) (PkinitGrant, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	record, exists := e.grantsByRequest[requestID]
	if !exists {
		return PkinitGrant{}, false
	}
	return e.publicGrantLocked(record), true
}

// Revoke marks one issued grant as unusable.
func (e *PkinitCertificateExchange) Revoke(grantID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	record, exists := e.grantsByID[grantID]
	if !exists {
		return ErrGrantNotFound
	}
	if record.revoked {
		return ErrGrantRevoked
	}
	record.revoked = true
	return nil
}

// Stats reports anchors, certificates, rules, grants, replay keys and
// rejections.
func (e *PkinitCertificateExchange) Stats() PkinitStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneReplayLocked()

	stats := PkinitStats{
		Anchors:      len(e.anchors),
		Certificates: len(e.certificates),
		Rules:        len(e.rules),
		Grants:       len(e.grantsByID),
		Requests:     len(e.grantsByRequest),
		ReplayKeys:   len(e.replay),
		Rejected:     e.rejected,
	}
	for _, record := range e.grantsByID {
		if record.revoked {
			stats.Revoked++
		} else if e.grantUsableLocked(record) {
			stats.UsableGrants++
		}
	}
	return stats
}

// Snapshot exports anchors, certificates, rules, replay window entries and
// grants.
func (e *PkinitCertificateExchange) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneReplayLocked()

	state := snapshotState{
		Format:       snapshotFormat,
		Anchors:      make([]TrustAnchor, 0, len(e.anchors)),
		Certificates: make([]Certificate, 0, len(e.certificates)),
		Rules:        make([]SubjectRule, 0, len(e.rules)),
		Replay:       make([]replayEntry, 0, len(e.replay)),
		Grants:       make([]snapshotGrant, 0, len(e.grantsByID)),
		NextGrantSeq: e.nextGrantSeq,
		Rejected:     e.rejected,
	}
	for _, anchor := range e.anchors {
		state.Anchors = append(state.Anchors, anchor)
	}
	for _, cert := range e.certificates {
		cert.KeyUsage = append([]string(nil), cert.KeyUsage...)
		state.Certificates = append(state.Certificates, cert)
	}
	for certSubject, identity := range e.rules {
		state.Rules = append(state.Rules, SubjectRule{CertSubject: certSubject, Identity: identity})
	}
	for material, usedAt := range e.replay {
		state.Replay = append(state.Replay, replayEntry{Material: material, UsedAt: usedAt})
	}
	for _, record := range e.grantsByID {
		state.Grants = append(state.Grants, snapshotGrant{
			GrantID:     record.grant.GrantID,
			RequestID:   record.grant.RequestID,
			Subject:     record.grant.Subject,
			KeyMaterial: record.keyMaterial,
			IssuedAt:    record.grant.IssuedAt,
			ExpiresAt:   record.grant.ExpiresAt,
			Revoked:     record.revoked,
		})
	}

	sort.Slice(state.Anchors, func(i, j int) bool { return state.Anchors[i].AnchorID < state.Anchors[j].AnchorID })
	sort.Slice(state.Certificates, func(i, j int) bool {
		return state.Certificates[i].Fingerprint < state.Certificates[j].Fingerprint
	})
	sort.Slice(state.Rules, func(i, j int) bool { return state.Rules[i].CertSubject < state.Rules[j].CertSubject })
	sort.Slice(state.Replay, func(i, j int) bool { return state.Replay[i].Material < state.Replay[j].Material })
	sort.Slice(state.Grants, func(i, j int) bool { return state.Grants[i].GrantID < state.Grants[j].GrantID })

	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole exchange state from a snapshot.
func (e *PkinitCertificateExchange) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil || state.Format != snapshotFormat {
		return ErrBadSnapshot
	}

	anchors := make(map[string]TrustAnchor, len(state.Anchors))
	for _, anchor := range state.Anchors {
		if blank(anchor.AnchorID) || blank(anchor.Subject) {
			return ErrBadSnapshot
		}
		if _, exists := anchors[anchor.AnchorID]; exists {
			return ErrBadSnapshot
		}
		anchors[anchor.AnchorID] = anchor
	}

	certificates := make(map[string]Certificate, len(state.Certificates))
	for _, cert := range state.Certificates {
		if !validCertificate(cert) {
			return ErrBadSnapshot
		}
		if _, exists := certificates[cert.Fingerprint]; exists {
			return ErrBadSnapshot
		}
		cert.KeyUsage = append([]string(nil), cert.KeyUsage...)
		certificates[cert.Fingerprint] = cert
	}

	rules := make(map[string]string, len(state.Rules))
	for _, rule := range state.Rules {
		if blank(rule.CertSubject) || blank(rule.Identity) {
			return ErrBadSnapshot
		}
		if identity, exists := rules[rule.CertSubject]; exists && identity != rule.Identity {
			return ErrBadSnapshot
		}
		rules[rule.CertSubject] = rule.Identity
	}

	replay := make(map[string]time.Time, len(state.Replay))
	for _, entry := range state.Replay {
		if blank(entry.Material) || entry.UsedAt.IsZero() {
			return ErrBadSnapshot
		}
		if _, exists := replay[entry.Material]; exists {
			return ErrBadSnapshot
		}
		replay[entry.Material] = entry.UsedAt
	}

	grantsByRequest := make(map[string]*grantRecord, len(state.Grants))
	grantsByID := make(map[string]*grantRecord, len(state.Grants))
	nextGrantSeq := state.NextGrantSeq
	if nextGrantSeq == 0 {
		nextGrantSeq = 1
	}
	for _, snapshotGrant := range state.Grants {
		if blank(snapshotGrant.GrantID) || blank(snapshotGrant.RequestID) ||
			blank(snapshotGrant.Subject) || blank(snapshotGrant.KeyMaterial) ||
			snapshotGrant.IssuedAt.IsZero() || snapshotGrant.ExpiresAt.IsZero() {
			return ErrBadSnapshot
		}
		if _, exists := grantsByID[snapshotGrant.GrantID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := grantsByRequest[snapshotGrant.RequestID]; exists {
			return ErrBadSnapshot
		}

		record := &grantRecord{
			grant: PkinitGrant{
				GrantID:   snapshotGrant.GrantID,
				RequestID: snapshotGrant.RequestID,
				Subject:   snapshotGrant.Subject,
				IssuedAt:  snapshotGrant.IssuedAt,
				ExpiresAt: snapshotGrant.ExpiresAt,
				Usable:    !snapshotGrant.Revoked,
			},
			keyMaterial: snapshotGrant.KeyMaterial,
			revoked:     snapshotGrant.Revoked,
		}
		grantsByID[record.grant.GrantID] = record
		grantsByRequest[record.grant.RequestID] = record

		if seq, ok := grantSequence(record.grant.GrantID); ok && seq >= nextGrantSeq {
			nextGrantSeq = seq + 1
		}
	}
	if state.Rejected < 0 {
		return ErrBadSnapshot
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.anchors = anchors
	e.certificates = certificates
	e.rules = rules
	e.grantsByRequest = grantsByRequest
	e.grantsByID = grantsByID
	e.replay = replay
	e.nextGrantSeq = nextGrantSeq
	e.rejected = state.Rejected
	return nil
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validCertificate(cert Certificate) bool {
	return !blank(cert.Fingerprint) && !blank(cert.Subject) && !blank(cert.Issuer) &&
		!cert.NotBefore.IsZero() && !cert.NotAfter.IsZero() && !cert.NotAfter.Before(cert.NotBefore)
}

func (e *PkinitCertificateExchange) groupAllowedLocked(group string) bool {
	for _, allowed := range e.cfg.AllowedGroups {
		if group == allowed {
			return true
		}
	}
	return false
}

func hasInitiatorAuth(keyUsage []string) bool {
	for _, usage := range keyUsage {
		if strings.TrimSpace(usage) == "initiator-auth" {
			return true
		}
	}
	return false
}

func (e *PkinitCertificateExchange) validateChainLocked(chain []string) (Certificate, error) {
	certificates := make([]Certificate, len(chain))
	for i, fingerprint := range chain {
		cert, exists := e.certificates[fingerprint]
		if !exists {
			return Certificate{}, ErrCertificateUnknown
		}
		certificates[i] = cert
	}

	for _, cert := range certificates {
		if e.now.Before(cert.NotBefore) || e.now.After(cert.NotAfter) {
			return Certificate{}, ErrChainExpired
		}
	}

	for i, cert := range certificates {
		if i+1 < len(certificates) {
			if cert.Issuer != certificates[i+1].Subject {
				return Certificate{}, ErrChainUntrusted
			}
			continue
		}

		anchor, exists := e.anchors[cert.AnchorID]
		if !exists || cert.Issuer != anchor.Subject {
			return Certificate{}, ErrChainUntrusted
		}
	}
	return certificates[0], nil
}

func (e *PkinitCertificateExchange) pruneReplayLocked() {
	for material, usedAt := range e.replay {
		if !replayActive(e.now, usedAt, e.cfg.ReplayWindow) {
			delete(e.replay, material)
		}
	}
}

func replayActive(now, usedAt time.Time, window time.Duration) bool {
	return now.Sub(usedAt) < window
}

func (e *PkinitCertificateExchange) grantUsableLocked(record *grantRecord) bool {
	return !record.revoked && e.now.Before(record.grant.ExpiresAt)
}

func (e *PkinitCertificateExchange) publicGrantLocked(record *grantRecord) PkinitGrant {
	grant := record.grant
	grant.Usable = e.grantUsableLocked(record)
	return grant
}

func (e *PkinitCertificateExchange) rejectLocked(err error) (PkinitGrant, error) {
	e.rejected++
	return PkinitGrant{}, err
}

func grantSequence(grantID string) (uint64, bool) {
	const prefix = "grant-"
	if !strings.HasPrefix(grantID, prefix) {
		return 0, false
	}
	seq, err := strconv.ParseUint(strings.TrimPrefix(grantID, prefix), 10, 64)
	if err != nil || seq == 0 {
		return 0, false
	}
	return seq, true
}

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

const (
	registrySnapshotMagic   = "gsb-federation-trust-mark-registry"
	registrySnapshotVersion = 1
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

type grantKey struct {
	issuer string
	prefix string
}

type markKey struct {
	markID string
	issuer string
}

type statusSnapshot struct {
	MarkID string `json:"mark_id"`
	Issuer string `json:"issuer"`
	State  string `json:"state"`
}

type registrySnapshot struct {
	Magic    string           `json:"magic"`
	Version  int              `json:"version"`
	Config   RegistryConfig   `json:"config"`
	Grants   []IssuerGrant    `json:"grants"`
	Marks    []TrustMark      `json:"marks"`
	Statuses []statusSnapshot `json:"statuses"`
	Stats    RegistryStats    `json:"stats"`
}

// FederationTrustMarkRegistry owns issuer authorizations, issued trust marks
// and the status records addressed per mark and issuer.
type FederationTrustMarkRegistry struct {
	cfg RegistryConfig
	mu  sync.Mutex

	grants        map[grantKey]struct{}
	marks         map[markKey]TrustMark
	marksByIssuer map[string]int
	statuses      map[markKey]string

	verifications int
	accepted      int
	rejected      int
}

// NewFederationTrustMarkRegistry builds an empty registry with the given
// budget.
func NewFederationTrustMarkRegistry(cfg RegistryConfig) *FederationTrustMarkRegistry {
	return &FederationTrustMarkRegistry{
		cfg:           cfg,
		grants:        make(map[grantKey]struct{}),
		marks:         make(map[markKey]TrustMark),
		marksByIssuer: make(map[string]int),
		statuses:      make(map[markKey]string),
	}
}

// Config returns the budget the registry was built with.
func (r *FederationTrustMarkRegistry) Config() RegistryConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// AuthorizeIssuer records that an issuer may issue marks under one segment
// prefix.
func (r *FederationTrustMarkRegistry) AuthorizeIssuer(issuer, markPrefix string) error {
	if isBlank(issuer) || isBlank(markPrefix) {
		return ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.initLocked()

	key := grantKey{issuer: issuer, prefix: markPrefix}
	if _, exists := r.grants[key]; exists {
		return ErrGrantExists
	}
	r.grants[key] = struct{}{}
	return nil
}

// WithdrawIssuerGrant removes one issuer authorization.
func (r *FederationTrustMarkRegistry) WithdrawIssuerGrant(issuer, markPrefix string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.initLocked()

	key := grantKey{issuer: issuer, prefix: markPrefix}
	if _, exists := r.grants[key]; !exists {
		return ErrGrantNotFound
	}
	delete(r.grants, key)
	return nil
}

// Issue records one trust mark after checking the issuer authorization, the
// fields and the per issuer budget.
func (r *FederationTrustMarkRegistry) Issue(mark TrustMark, atStep int) error {
	if isBlank(mark.MarkID) || isBlank(mark.Issuer) || isBlank(mark.Subject) || isBlank(mark.StatusURL) {
		return ErrInvalidRequest
	}
	if mark.ExpiresAtStep <= atStep || mark.ExpiresAtStep <= mark.IssuedAtStep {
		return ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.initLocked()

	if !r.issuerHasCoverageLocked(mark.Issuer, mark.MarkID) {
		return ErrIssuerUnauthorized
	}

	key := markKey{markID: mark.MarkID, issuer: mark.Issuer}
	if _, exists := r.marks[key]; exists {
		return ErrMarkExists
	}
	if r.cfg.MaxMarksPerIssuer > 0 && r.marksByIssuer[mark.Issuer] >= r.cfg.MaxMarksPerIssuer {
		return ErrMarkBudget
	}

	r.marks[key] = mark
	r.marksByIssuer[mark.Issuer]++
	return nil
}

// Verify checks a mark record, the current issuer authorization, its status,
// its expiry and the subject.
func (r *FederationTrustMarkRegistry) Verify(markID, issuer, subject string, atStep int) (TrustMark, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.initLocked()

	r.verifications++
	reject := func(err error) (TrustMark, error) {
		r.rejected++
		return TrustMark{}, err
	}

	key := markKey{markID: markID, issuer: issuer}
	mark, exists := r.marks[key]
	if !exists {
		return reject(ErrMarkNotFound)
	}
	if !r.issuerHasCoverageLocked(issuer, markID) {
		return reject(ErrIssuerUnauthorized)
	}

	state, exists := r.statuses[key]
	if !exists || state != "valid" {
		if state == "revoked" {
			return reject(ErrMarkRevoked)
		}
		return reject(ErrStatusUnavailable)
	}
	if atStep > mark.ExpiresAtStep {
		return reject(ErrMarkExpired)
	}
	if subject != mark.Subject {
		return reject(ErrSubjectMismatch)
	}

	r.accepted++
	return mark, nil
}

// PublishStatus records the status served for one mark and issuer pair.
func (r *FederationTrustMarkRegistry) PublishStatus(markID, issuer, state string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.initLocked()

	key := markKey{markID: markID, issuer: issuer}
	if _, exists := r.marks[key]; !exists {
		return ErrMarkNotFound
	}
	if state != "valid" && state != "revoked" {
		return ErrInvalidRequest
	}
	r.statuses[key] = state
	return nil
}

// Status returns the status recorded for one mark and issuer pair.
func (r *FederationTrustMarkRegistry) Status(markID, issuer string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.initLocked()

	state, ok := r.statuses[markKey{markID: markID, issuer: issuer}]
	return state, ok
}

// Stats reports authorization, mark and verification counters.
func (r *FederationTrustMarkRegistry) Stats() RegistryStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.initLocked()
	return r.statsLocked()
}

// Snapshot exports authorizations, marks, status records and counters.
func (r *FederationTrustMarkRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.initLocked()

	grants := make([]IssuerGrant, 0, len(r.grants))
	for key := range r.grants {
		grants = append(grants, IssuerGrant{Issuer: key.issuer, MarkPrefix: key.prefix})
	}
	sort.Slice(grants, func(i, j int) bool {
		if grants[i].Issuer != grants[j].Issuer {
			return grants[i].Issuer < grants[j].Issuer
		}
		return grants[i].MarkPrefix < grants[j].MarkPrefix
	})

	marks := make([]TrustMark, 0, len(r.marks))
	for _, mark := range r.marks {
		marks = append(marks, mark)
	}
	sort.Slice(marks, func(i, j int) bool {
		if marks[i].MarkID != marks[j].MarkID {
			return marks[i].MarkID < marks[j].MarkID
		}
		return marks[i].Issuer < marks[j].Issuer
	})

	statuses := make([]statusSnapshot, 0, len(r.statuses))
	for key, state := range r.statuses {
		statuses = append(statuses, statusSnapshot{MarkID: key.markID, Issuer: key.issuer, State: state})
	}
	sort.Slice(statuses, func(i, j int) bool {
		if statuses[i].MarkID != statuses[j].MarkID {
			return statuses[i].MarkID < statuses[j].MarkID
		}
		return statuses[i].Issuer < statuses[j].Issuer
	})

	snap := registrySnapshot{
		Magic:    registrySnapshotMagic,
		Version:  registrySnapshotVersion,
		Config:   r.cfg,
		Grants:   grants,
		Marks:    marks,
		Statuses: statuses,
		Stats:    r.statsLocked(),
	}
	return json.Marshal(snap)
}

// Restore replaces the whole registry state from a snapshot.
func (r *FederationTrustMarkRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap registrySnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snap.Magic != registrySnapshotMagic || snap.Version != registrySnapshotVersion {
		return ErrBadSnapshot
	}

	grants := make(map[grantKey]struct{}, len(snap.Grants))
	for _, grant := range snap.Grants {
		if isBlank(grant.Issuer) || isBlank(grant.MarkPrefix) {
			return ErrBadSnapshot
		}
		key := grantKey{issuer: grant.Issuer, prefix: grant.MarkPrefix}
		if _, exists := grants[key]; exists {
			return ErrBadSnapshot
		}
		grants[key] = struct{}{}
	}

	marks := make(map[markKey]TrustMark, len(snap.Marks))
	marksByIssuer := make(map[string]int, len(snap.Marks))
	for _, mark := range snap.Marks {
		if !validMarkFields(mark) || mark.ExpiresAtStep <= mark.IssuedAtStep {
			return ErrBadSnapshot
		}
		key := markKey{markID: mark.MarkID, issuer: mark.Issuer}
		if _, exists := marks[key]; exists {
			return ErrBadSnapshot
		}
		marks[key] = mark
		marksByIssuer[mark.Issuer]++
	}

	statuses := make(map[markKey]string, len(snap.Statuses))
	for _, status := range snap.Statuses {
		if isBlank(status.MarkID) || isBlank(status.Issuer) {
			return ErrBadSnapshot
		}
		if status.State != "valid" && status.State != "revoked" {
			return ErrBadSnapshot
		}
		key := markKey{markID: status.MarkID, issuer: status.Issuer}
		if _, exists := statuses[key]; exists {
			return ErrBadSnapshot
		}
		if _, exists := marks[key]; !exists {
			return ErrBadSnapshot
		}
		statuses[key] = status.State
	}

	if snap.Stats.Grants != len(grants) || snap.Stats.Marks != len(marks) {
		return ErrBadSnapshot
	}
	if snap.Stats.Verifications < 0 || snap.Stats.Accepted < 0 || snap.Stats.Rejected < 0 {
		return ErrBadSnapshot
	}
	if snap.Stats.Accepted+snap.Stats.Rejected != snap.Stats.Verifications {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = snap.Config
	r.grants = grants
	r.marks = marks
	r.marksByIssuer = marksByIssuer
	r.statuses = statuses
	r.verifications = snap.Stats.Verifications
	r.accepted = snap.Stats.Accepted
	r.rejected = snap.Stats.Rejected
	return nil
}

func (r *FederationTrustMarkRegistry) initLocked() {
	if r.grants == nil {
		r.grants = make(map[grantKey]struct{})
	}
	if r.marks == nil {
		r.marks = make(map[markKey]TrustMark)
	}
	if r.marksByIssuer == nil {
		r.marksByIssuer = make(map[string]int)
		for key := range r.marks {
			r.marksByIssuer[key.issuer]++
		}
	}
	if r.statuses == nil {
		r.statuses = make(map[markKey]string)
	}
}

func (r *FederationTrustMarkRegistry) issuerHasCoverageLocked(issuer, markID string) bool {
	for grant := range r.grants {
		if grant.issuer != issuer {
			continue
		}
		if markID == grant.prefix || strings.HasPrefix(markID, grant.prefix+".") {
			return true
		}
	}
	return false
}

func (r *FederationTrustMarkRegistry) statsLocked() RegistryStats {
	return RegistryStats{
		Grants:        len(r.grants),
		Marks:         len(r.marks),
		Verifications: r.verifications,
		Accepted:      r.accepted,
		Rejected:      r.rejected,
	}
}

func validMarkFields(mark TrustMark) bool {
	return !isBlank(mark.MarkID) &&
		!isBlank(mark.Issuer) &&
		!isBlank(mark.Subject) &&
		!isBlank(mark.StatusURL)
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

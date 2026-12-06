package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const (
	requestStateActive    = "active"
	requestStateCancelled = "cancelled"

	trustSnapshotMagic   = "ws-trust-request-ledger"
	trustSnapshotVersion = 1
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

type requestChain struct {
	requestID     string
	subject       string
	targetService string
	proofs        []string
	initialGrant  string
	grantIDs      []string
	generation    int
	renewals      int
	state         string
}

// WsTrustRequestLedger owns target services, request chains, entropy proofs and
// issued grants.
type WsTrustRequestLedger struct {
	cfg TrustConfig
	now time.Time
	mu  sync.Mutex

	services  map[string]struct{}
	requests  map[string]*requestChain
	grants    map[string]*TokenGrant
	entropy   map[string]struct{}
	nextGrant uint64
	rejected  int
}

// NewWsTrustRequestLedger builds an empty ledger with the given limits.
func NewWsTrustRequestLedger(cfg TrustConfig) *WsTrustRequestLedger {
	return &WsTrustRequestLedger{
		cfg:       cfg,
		now:       time.Now(),
		services:  make(map[string]struct{}),
		requests:  make(map[string]*requestChain),
		grants:    make(map[string]*TokenGrant),
		entropy:   make(map[string]struct{}),
		nextGrant: 1,
	}
}

// Config returns the limits the ledger was built with.
func (l *WsTrustRequestLedger) Config() TrustConfig {
	return l.cfg
}

// SetNow moves the module clock used for token lifetime.
func (l *WsTrustRequestLedger) SetNow(now time.Time) {
	l.mu.Lock()
	l.now = now
	l.mu.Unlock()
}

// ensureInitializedLocked makes the zero value usable in addition to values
// returned by NewWsTrustRequestLedger.
func (l *WsTrustRequestLedger) ensureInitializedLocked() {
	if l.services == nil {
		l.services = make(map[string]struct{})
	}
	if l.requests == nil {
		l.requests = make(map[string]*requestChain)
	}
	if l.grants == nil {
		l.grants = make(map[string]*TokenGrant)
	}
	if l.entropy == nil {
		l.entropy = make(map[string]struct{})
	}
	if l.nextGrant == 0 {
		l.nextGrant = 1
	}
}

// RegisterService registers one target service.
func (l *WsTrustRequestLedger) RegisterService(serviceID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()

	if strings.TrimSpace(serviceID) == "" {
		l.rejected++
		return ErrInvalidRequest
	}
	if _, exists := l.services[serviceID]; exists {
		l.rejected++
		return ErrServiceExists
	}
	l.services[serviceID] = struct{}{}
	return nil
}

// RequestToken validates one initial request and issues its first grant.
func (l *WsTrustRequestLedger) RequestToken(req TokenRequest) (TokenGrant, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()

	if strings.TrimSpace(req.RequestID) == "" ||
		strings.TrimSpace(req.Subject) == "" ||
		strings.TrimSpace(req.TargetService) == "" ||
		strings.TrimSpace(req.EntropyProof) == "" {
		l.rejected++
		return TokenGrant{}, ErrInvalidRequest
	}

	if chain, exists := l.requests[req.RequestID]; exists {
		if chain.subject == req.Subject &&
			chain.targetService == req.TargetService &&
			chain.proofs[0] == req.EntropyProof {
			grant := l.grants[chain.initialGrant]
			if grant == nil {
				l.rejected++
				return TokenGrant{}, ErrRequestConflict
			}
			return *grant, nil
		}
		l.rejected++
		return TokenGrant{}, ErrRequestConflict
	}

	if _, exists := l.services[req.TargetService]; !exists {
		l.rejected++
		return TokenGrant{}, ErrServiceNotFound
	}
	if _, used := l.entropy[req.EntropyProof]; used {
		l.rejected++
		return TokenGrant{}, ErrEntropyReused
	}

	grant := l.issueFirstGrantLocked(req)
	return grant, nil
}

func (l *WsTrustRequestLedger) issueFirstGrantLocked(req TokenRequest) TokenGrant {
	grant := l.newGrantLocked(req.RequestID, req.Subject, req.TargetService, 1)
	l.grants[grant.GrantID] = &grant
	l.entropy[req.EntropyProof] = struct{}{}

	chain := &requestChain{
		requestID:     req.RequestID,
		subject:       req.Subject,
		targetService: req.TargetService,
		proofs:        []string{req.EntropyProof},
		initialGrant:  grant.GrantID,
		grantIDs:      []string{grant.GrantID},
		generation:    1,
		state:         requestStateActive,
	}
	l.requests[req.RequestID] = chain
	return grant
}

// Renew issues the next generation of an existing request chain.
func (l *WsTrustRequestLedger) Renew(requestID string, req RenewRequest) (TokenGrant, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()

	chain, exists := l.requests[requestID]
	if !exists {
		l.rejected++
		return TokenGrant{}, ErrRequestNotFound
	}
	if chain.state == requestStateCancelled {
		l.rejected++
		return TokenGrant{}, ErrRequestCancelled
	}
	if req.Subject != chain.subject || req.TargetService != chain.targetService {
		l.rejected++
		return TokenGrant{}, ErrScopeExpanded
	}
	if strings.TrimSpace(req.EntropyProof) == "" {
		l.rejected++
		return TokenGrant{}, ErrInvalidRequest
	}
	if _, used := l.entropy[req.EntropyProof]; used {
		l.rejected++
		return TokenGrant{}, ErrEntropyReused
	}
	if l.cfg.MaxRenewals > 0 && chain.renewals >= l.cfg.MaxRenewals {
		l.rejected++
		return TokenGrant{}, ErrRenewalBudget
	}

	previous := l.grants[chain.grantIDs[len(chain.grantIDs)-1]]
	if previous == nil {
		l.rejected++
		return TokenGrant{}, ErrGrantNotFound
	}

	generation := chain.generation + 1
	grant := l.newGrantLocked(chain.requestID, chain.subject, chain.targetService, generation)

	// Revocation of the previous generation and publication of the next one
	// happen under the same lock, so no caller can observe two usable grants.
	previous.Usable = false
	l.grants[grant.GrantID] = &grant
	l.entropy[req.EntropyProof] = struct{}{}
	chain.grantIDs = append(chain.grantIDs, grant.GrantID)
	chain.proofs = append(chain.proofs, req.EntropyProof)
	chain.generation = generation
	chain.renewals++
	return grant, nil
}

func (l *WsTrustRequestLedger) newGrantLocked(requestID, subject, target string, generation int) TokenGrant {
	var grantID string
	for {
		grantID = fmt.Sprintf("grant-%d", l.nextGrant)
		l.nextGrant++
		if _, exists := l.grants[grantID]; !exists {
			break
		}
	}
	return TokenGrant{
		GrantID:       grantID,
		RequestID:     requestID,
		Subject:       subject,
		TargetService: target,
		Generation:    generation,
		IssuedAt:      l.now,
		ExpiresAt:     l.now.Add(l.cfg.TokenTTL),
		Usable:        true,
	}
}

// Cancel invalidates every grant of one request chain and returns the chain
// size.
func (l *WsTrustRequestLedger) Cancel(requestID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()

	chain, exists := l.requests[requestID]
	if !exists {
		l.rejected++
		return 0, ErrRequestNotFound
	}
	if chain.state == requestStateCancelled {
		return 0, nil
	}

	for _, grantID := range chain.grantIDs {
		if grant := l.grants[grantID]; grant != nil {
			grant.Usable = false
		}
	}
	chain.state = requestStateCancelled
	return len(chain.grantIDs), nil
}

// ValidateToken reports whether one grant is still usable.
func (l *WsTrustRequestLedger) ValidateToken(grantID string) (TokenGrant, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()

	grant, exists := l.grants[grantID]
	if !exists {
		return TokenGrant{}, ErrGrantNotFound
	}
	if !grant.Usable {
		return TokenGrant{}, ErrGrantRevoked
	}
	if !l.now.Before(grant.ExpiresAt) {
		return TokenGrant{}, ErrGrantExpired
	}
	return *grant, nil
}

// Lookup returns the request chain record of one request id.
func (l *WsTrustRequestLedger) Lookup(requestID string) (RequestRecord, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()

	chain, exists := l.requests[requestID]
	if !exists {
		return RequestRecord{}, false
	}
	grantID := ""
	if len(chain.grantIDs) > 0 {
		grantID = chain.grantIDs[len(chain.grantIDs)-1]
	}
	return RequestRecord{
		RequestID:     chain.requestID,
		Subject:       chain.subject,
		TargetService: chain.targetService,
		Generation:    chain.generation,
		State:         chain.state,
		GrantID:       grantID,
	}, true
}

// Stats reports services, requests, grants, entropy proofs and renewals.
func (l *WsTrustRequestLedger) Stats() TrustStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()

	stats := TrustStats{
		Services:      len(l.services),
		Requests:      len(l.requests),
		Grants:        len(l.grants),
		EntropyProofs: len(l.entropy),
		Rejected:      l.rejected,
	}
	for _, chain := range l.requests {
		stats.Renewals += chain.renewals
		if chain.state == requestStateActive {
			stats.ActiveRequests++
		}
	}
	for _, grant := range l.grants {
		if !grant.Usable {
			stats.Revoked++
			continue
		}
		if l.now.Before(grant.ExpiresAt) {
			stats.UsableGrants++
		}
	}
	return stats
}

type ledgerSnapshot struct {
	Magic         string            `json:"magic"`
	Version       int               `json:"version"`
	Now           time.Time         `json:"now"`
	NextGrant     uint64            `json:"next_grant"`
	Rejected      int               `json:"rejected"`
	Services      []string          `json:"services"`
	EntropyProofs []string          `json:"entropy_proofs"`
	Requests      []snapshotRequest `json:"requests"`
	Grants        []TokenGrant      `json:"grants"`
}

type snapshotRequest struct {
	RequestID     string   `json:"request_id"`
	Subject       string   `json:"subject"`
	TargetService string   `json:"target_service"`
	EntropyProofs []string `json:"entropy_proofs"`
	InitialGrant  string   `json:"initial_grant"`
	GrantIDs      []string `json:"grant_ids"`
	Generation    int      `json:"generation"`
	Renewals      int      `json:"renewals"`
	State         string   `json:"state"`
}

// Snapshot exports services, request chains, grants and consumed entropy
// proofs.
func (l *WsTrustRequestLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureInitializedLocked()

	services := make([]string, 0, len(l.services))
	for serviceID := range l.services {
		services = append(services, serviceID)
	}
	sort.Strings(services)

	proofs := make([]string, 0, len(l.entropy))
	for proof := range l.entropy {
		proofs = append(proofs, proof)
	}
	sort.Strings(proofs)

	requestIDs := make([]string, 0, len(l.requests))
	for requestID := range l.requests {
		requestIDs = append(requestIDs, requestID)
	}
	sort.Strings(requestIDs)

	snapRequests := make([]snapshotRequest, 0, len(requestIDs))
	snapGrants := make([]TokenGrant, 0, len(l.grants))
	for _, requestID := range requestIDs {
		chain := l.requests[requestID]
		entropyProofs := append([]string(nil), chain.proofs...)
		grantIDs := append([]string(nil), chain.grantIDs...)
		snapRequests = append(snapRequests, snapshotRequest{
			RequestID:     chain.requestID,
			Subject:       chain.subject,
			TargetService: chain.targetService,
			EntropyProofs: entropyProofs,
			InitialGrant:  chain.initialGrant,
			GrantIDs:      grantIDs,
			Generation:    chain.generation,
			Renewals:      chain.renewals,
			State:         chain.state,
		})
		for _, grantID := range chain.grantIDs {
			if grant := l.grants[grantID]; grant != nil {
				snapGrants = append(snapGrants, *grant)
			}
		}
	}

	data, err := json.Marshal(ledgerSnapshot{
		Magic:         trustSnapshotMagic,
		Version:       trustSnapshotVersion,
		Now:           l.now,
		NextGrant:     l.nextGrant,
		Rejected:      l.rejected,
		Services:      services,
		EntropyProofs: proofs,
		Requests:      snapRequests,
		Grants:        snapGrants,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole ledger state from a snapshot.
func (l *WsTrustRequestLedger) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap ledgerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != trustSnapshotMagic || snap.Version != trustSnapshotVersion {
		return ErrBadSnapshot
	}
	if snap.NextGrant == 0 {
		return ErrBadSnapshot
	}

	services := make(map[string]struct{}, len(snap.Services))
	for _, serviceID := range snap.Services {
		if strings.TrimSpace(serviceID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := services[serviceID]; exists {
			return ErrBadSnapshot
		}
		services[serviceID] = struct{}{}
	}

	entropy := make(map[string]struct{}, len(snap.EntropyProofs))
	for _, proof := range snap.EntropyProofs {
		if strings.TrimSpace(proof) == "" {
			return ErrBadSnapshot
		}
		if _, exists := entropy[proof]; exists {
			return ErrBadSnapshot
		}
		entropy[proof] = struct{}{}
	}

	grants := make(map[string]*TokenGrant, len(snap.Grants))
	for i := range snap.Grants {
		grant := snap.Grants[i]
		if strings.TrimSpace(grant.GrantID) == "" ||
			strings.TrimSpace(grant.RequestID) == "" ||
			strings.TrimSpace(grant.Subject) == "" ||
			strings.TrimSpace(grant.TargetService) == "" ||
			grant.Generation <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := grants[grant.GrantID]; exists {
			return ErrBadSnapshot
		}
		grants[grant.GrantID] = &grant
	}

	if len(grants) != len(snap.Grants) {
		return ErrBadSnapshot
	}

	requests := make(map[string]*requestChain, len(snap.Requests))
	referencedGrants := make(map[string]struct{}, len(grants))
	seenProofs := make(map[string]struct{}, len(entropy))
	for _, src := range snap.Requests {
		if strings.TrimSpace(src.RequestID) == "" ||
			strings.TrimSpace(src.Subject) == "" ||
			strings.TrimSpace(src.TargetService) == "" ||
			len(src.EntropyProofs) == 0 ||
			len(src.GrantIDs) == 0 ||
			len(src.EntropyProofs) != len(src.GrantIDs) ||
			len(src.GrantIDs) != src.Generation ||
			src.Renewals != src.Generation-1 ||
			(src.State != requestStateActive && src.State != requestStateCancelled) {
			return ErrBadSnapshot
		}
		if _, exists := requests[src.RequestID]; exists {
			return ErrBadSnapshot
		}

		chain := &requestChain{
			requestID:     src.RequestID,
			subject:       src.Subject,
			targetService: src.TargetService,
			proofs:        append([]string(nil), src.EntropyProofs...),
			initialGrant:  src.InitialGrant,
			grantIDs:      append([]string(nil), src.GrantIDs...),
			generation:    src.Generation,
			renewals:      src.Renewals,
			state:         src.State,
		}
		if _, exists := services[chain.targetService]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := requests[chain.requestID]; exists {
			return ErrBadSnapshot
		}
		if chain.initialGrant != chain.grantIDs[0] {
			return ErrBadSnapshot
		}

		proofSet := make(map[string]struct{}, len(chain.proofs))
		for _, proof := range chain.proofs {
			if strings.TrimSpace(proof) == "" {
				return ErrBadSnapshot
			}
			if _, exists := proofSet[proof]; exists {
				return ErrBadSnapshot
			}
			proofSet[proof] = struct{}{}
			if _, exists := entropy[proof]; !exists {
				return ErrBadSnapshot
			}
			if _, exists := seenProofs[proof]; exists {
				return ErrBadSnapshot
			}
			seenProofs[proof] = struct{}{}
		}

		for index, grantID := range chain.grantIDs {
			if _, exists := referencedGrants[grantID]; exists {
				return ErrBadSnapshot
			}
			grant, exists := grants[grantID]
			if !exists {
				return ErrBadSnapshot
			}
			if grant.RequestID != chain.requestID ||
				grant.Subject != chain.subject ||
				grant.TargetService != chain.targetService ||
				grant.Generation != index+1 {
				return ErrBadSnapshot
			}
			referencedGrants[grantID] = struct{}{}

			if chain.state == requestStateCancelled || index != len(chain.grantIDs)-1 {
				if grant.Usable {
					return ErrBadSnapshot
				}
			} else if !grant.Usable {
				return ErrBadSnapshot
			}
		}
		requests[chain.requestID] = chain
	}

	if len(referencedGrants) != len(grants) {
		return ErrBadSnapshot
	}
	if len(seenProofs) != len(entropy) {
		return ErrBadSnapshot
	}

	// A snapshot may have been produced by an older sequence counter. Make
	// sure newly issued ids cannot collide with any restored grant id.
	for grantID := range grants {
		var number uint64
		if _, err := fmt.Sscanf(grantID, "grant-%d", &number); err == nil && number >= snap.NextGrant {
			snap.NextGrant = number + 1
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.services == nil {
		l.services = make(map[string]struct{})
	}
	l.now = snap.Now
	l.services = services
	l.requests = requests
	l.grants = grants
	l.entropy = entropy
	l.nextGrant = snap.NextGrant
	l.rejected = snap.Rejected
	return nil
}

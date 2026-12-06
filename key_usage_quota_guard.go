package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors reported while issuing keys, checking usage and restoring state.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrKeyExists        = errors.New("key already issued")
	ErrKeyNotFound      = errors.New("key not found")
	ErrKeyNotActive     = errors.New("key is not active")
	ErrKeyRetired       = errors.New("key is retired")
	ErrInvalidExtension = errors.New("invalid key extension")
	ErrBadSnapshot      = errors.New("malformed key quota snapshot")
)

// KeyQuotaConfig carries the bounds applied to one guard. A non-positive bound
// means that the corresponding dimension is unlimited.
type KeyQuotaConfig struct {
	MaxPurposesPerKey int
	MaxQuota          int
	MaxHistoryEntries int
}

// KeySpec describes one key that is being issued. Quota is the cumulative
// call budget of the key.
type KeySpec struct {
	KeyID     string
	Purposes  []string
	Algorithm string
	Quota     int
}

// KeyStatus reports the current state of one key. State is "active",
// "readonly", "exhausted" or "retired". Remaining is Quota minus Used.
// Generation starts at 1 for an issued key and increases when the key is
// reissued through Extend.
type KeyStatus struct {
	KeyID      string
	Purposes   []string
	Algorithm  string
	Quota      int
	Used       int
	Remaining  int
	State      string
	Generation int
}

// UseRequest asks to consume Quota units of one key for one purpose.
type UseRequest struct {
	KeyID     string
	Purpose   string
	Algorithm string
	Units     int
}

// UseDecision is the outcome of one use. Reason is "ok", "purpose",
// "algorithm", "quota", "readonly" or "retired". Consumed is the cumulative
// consumed amount after the decision and Remaining is the leftover quota.
type UseDecision struct {
	Allowed    bool
	Reason     string
	Remaining  int
	Consumed   int
	Generation int
}

// KeyAuditEntry is one audited use, either allowed or denied. Seq starts at 1
// for each key and increases by one per audited decision.
type KeyAuditEntry struct {
	Seq       int
	KeyID     string
	Purpose   string
	Algorithm string
	Units     int
	Allowed   bool
	Reason    string
}

// KeyQuotaStats is the cumulative accounting kept by the guard.
type KeyQuotaStats struct {
	Keys      int
	Active    int
	ReadOnly  int
	Exhausted int
	Retired   int
	Used      int
}

const (
	stateActive    = "active"
	stateReadOnly  = "readonly"
	stateExhausted = "exhausted"
	stateRetired   = "retired"

	reasonOK        = "ok"
	reasonPurpose   = "purpose"
	reasonAlgorithm = "algorithm"
	reasonQuota     = "quota"
	reasonReadOnly  = "readonly"
	reasonRetired   = "retired"

	snapshotVersion = 1
)

// keyRecord is the mutable state of one issued key. All fields are accessed
// only while holding KeyUsageQuotaGuard.mu.
type keyRecord struct {
	keyID      string
	purposes   []string
	algorithm  string
	quota      int
	used       int
	sequence   int
	state      string
	generation int
	audit      []KeyAuditEntry
}

// snapshotEnvelope is the versioned on-disk/byte representation of a guard.
type snapshotEnvelope struct {
	Version int            `json:"version"`
	Config  KeyQuotaConfig `json:"config"`
	Keys    []snapshotKey  `json:"keys"`
}

type snapshotKey struct {
	KeyID      string          `json:"key_id"`
	Purposes   []string        `json:"purposes"`
	Algorithm  string          `json:"algorithm"`
	Quota      int             `json:"quota"`
	Used       int             `json:"used"`
	State      string          `json:"state"`
	Generation int             `json:"generation"`
	Sequence   int             `json:"sequence"`
	Audit      []KeyAuditEntry `json:"audit"`
}

// KeyUsageQuotaGuard binds every key to an allowed purpose set, one algorithm
// and a cumulative call quota. A use first checks purpose and algorithm and
// then deducts the requested units, all inside one critical section. A
// purpose or algorithm mismatch never deducts quota. A use whose units exceed
// the remaining quota is denied without a partial deduction. Extending the
// purpose set means issuing a new key with the old purposes as a subset and
// the same algorithm; the old key becomes read-only and keeps its counters and
// audit history.
type KeyUsageQuotaGuard struct {
	cfg  KeyQuotaConfig
	mu   sync.Mutex
	keys map[string]*keyRecord
}

// NewKeyUsageQuotaGuard builds an empty guard with the given bounds.
func NewKeyUsageQuotaGuard(cfg KeyQuotaConfig) *KeyUsageQuotaGuard {
	return &KeyUsageQuotaGuard{cfg: cfg, keys: make(map[string]*keyRecord)}
}

// Config returns the bounds the guard was built with.
func (g *KeyUsageQuotaGuard) Config() KeyQuotaConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// validateKeySpec applies the issuance bounds: identity, purpose set and
// algorithm must be non-empty, purposes must be unique and within the per-key
// cap, and the positive quota must not exceed the global ceiling.
func validateKeySpec(spec KeySpec, cfg KeyQuotaConfig) error {
	if strings.TrimSpace(spec.KeyID) == "" {
		return fmt.Errorf("%w: key id must not be blank", ErrInvalidRequest)
	}
	if len(spec.Purposes) == 0 {
		return fmt.Errorf("%w: at least one purpose is required", ErrInvalidRequest)
	}
	seen := make(map[string]struct{}, len(spec.Purposes))
	for _, purpose := range spec.Purposes {
		if strings.TrimSpace(purpose) == "" {
			return fmt.Errorf("%w: purpose must not be blank", ErrInvalidRequest)
		}
		if _, duplicate := seen[purpose]; duplicate {
			return fmt.Errorf("%w: duplicate purpose %q", ErrInvalidRequest, purpose)
		}
		seen[purpose] = struct{}{}
	}
	if cfg.MaxPurposesPerKey > 0 && len(spec.Purposes) > cfg.MaxPurposesPerKey {
		return fmt.Errorf("%w: %d purposes exceed MaxPurposesPerKey=%d",
			ErrInvalidRequest, len(spec.Purposes), cfg.MaxPurposesPerKey)
	}
	if strings.TrimSpace(spec.Algorithm) == "" {
		return fmt.Errorf("%w: algorithm must not be blank", ErrInvalidRequest)
	}
	if spec.Quota <= 0 {
		return fmt.Errorf("%w: quota must be positive", ErrInvalidRequest)
	}
	if cfg.MaxQuota > 0 && spec.Quota > cfg.MaxQuota {
		return fmt.Errorf("%w: quota %d exceeds MaxQuota=%d",
			ErrInvalidRequest, spec.Quota, cfg.MaxQuota)
	}
	return nil
}

func purposeAllowed(purposes []string, want string) bool {
	for _, purpose := range purposes {
		if purpose == want {
			return true
		}
	}
	return false
}

// toStatus returns a value copy whose slices are independent of the record.
// The caller must hold g.mu.
func (r *keyRecord) toStatus() KeyStatus {
	return KeyStatus{
		KeyID:      r.keyID,
		Purposes:   append([]string(nil), r.purposes...),
		Algorithm:  r.algorithm,
		Quota:      r.quota,
		Used:       r.used,
		Remaining:  r.quota - r.used,
		State:      r.state,
		Generation: r.generation,
	}
}

// appendAudit records one decision, advances the per-key sequence and keeps only
// the most recent MaxHistoryEntries entries. The caller must hold g.mu.
func (r *keyRecord) appendAudit(maxHistory int, req UseRequest, allowed bool, reason string) {
	r.sequence++
	r.audit = append(r.audit, KeyAuditEntry{
		Seq:       r.sequence,
		KeyID:     r.keyID,
		Purpose:   req.Purpose,
		Algorithm: req.Algorithm,
		Units:     req.Units,
		Allowed:   allowed,
		Reason:    reason,
	})
	if maxHistory > 0 && len(r.audit) > maxHistory {
		drop := len(r.audit) - maxHistory
		kept := make([]KeyAuditEntry, maxHistory)
		copy(kept, r.audit[drop:])
		r.audit = kept
	}
}

// Issue registers one key in active state with its quota fully remaining.
func (g *KeyUsageQuotaGuard) Issue(spec KeySpec) (KeyStatus, error) {
	if err := validateKeySpec(spec, g.Config()); err != nil {
		return KeyStatus{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.keys[spec.KeyID]; exists {
		return KeyStatus{}, fmt.Errorf("%w: key %q is already issued", ErrKeyExists, spec.KeyID)
	}
	record := &keyRecord{
		keyID:      spec.KeyID,
		purposes:   append([]string(nil), spec.Purposes...),
		algorithm:  spec.Algorithm,
		quota:      spec.Quota,
		state:      stateActive,
		generation: 1,
	}
	g.keys[spec.KeyID] = record
	return record.toStatus(), nil
}

// Extend issues a new key and turns the old key read-only. The new purpose set
// must contain every old purpose and the algorithm must match. The new key
// keeps the lineage generation: it is one more than the old key. All checks
// and the commit happen in one critical section, so a failed extension leaves
// the old key untouched and no replacement key behind.
func (g *KeyUsageQuotaGuard) Extend(oldKeyID string, spec KeySpec) (KeyStatus, error) {
	if err := validateKeySpec(spec, g.Config()); err != nil {
		return KeyStatus{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	old, ok := g.keys[oldKeyID]
	if !ok {
		return KeyStatus{}, fmt.Errorf("%w: key %q", ErrKeyNotFound, oldKeyID)
	}
	if old.state == stateRetired {
		return KeyStatus{}, fmt.Errorf("%w: key %q is retired and cannot be extended",
			ErrKeyNotActive, oldKeyID)
	}
	if spec.Algorithm != old.algorithm {
		return KeyStatus{}, fmt.Errorf("%w: new algorithm %q does not match issued %q",
			ErrInvalidExtension, spec.Algorithm, old.algorithm)
	}
	for _, purpose := range old.purposes {
		if !purposeAllowed(spec.Purposes, purpose) {
			return KeyStatus{}, fmt.Errorf("%w: new purpose set is missing %q",
				ErrInvalidExtension, purpose)
		}
	}
	if _, exists := g.keys[spec.KeyID]; exists {
		return KeyStatus{}, fmt.Errorf("%w: key %q is already issued", ErrKeyExists, spec.KeyID)
	}

	// Atomic commit: insert the replacement and retire the old key's write
	// role together. No error path remains between the checks above and here.
	next := &keyRecord{
		keyID:      spec.KeyID,
		purposes:   append([]string(nil), spec.Purposes...),
		algorithm:  spec.Algorithm,
		quota:      spec.Quota,
		state:      stateActive,
		generation: old.generation + 1,
	}
	g.keys[spec.KeyID] = next
	old.state = stateReadOnly
	return next.toStatus(), nil
}

// Use checks the request and deducts the requested units when allowed.
// Purpose/algorithm validation and the quota deduction run in the same
// critical section; denied decisions never move the counters.
func (g *KeyUsageQuotaGuard) Use(req UseRequest) (UseDecision, error) {
	if strings.TrimSpace(req.Purpose) == "" {
		return UseDecision{}, fmt.Errorf("%w: purpose must not be blank", ErrInvalidRequest)
	}
	if req.Units <= 0 {
		return UseDecision{}, fmt.Errorf("%w: units must be positive", ErrInvalidRequest)
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.keys[req.KeyID]
	if !ok {
		return UseDecision{}, fmt.Errorf("%w: key %q", ErrKeyNotFound, req.KeyID)
	}

	deny := func(reason string) UseDecision {
		record.appendAudit(g.cfg.MaxHistoryEntries, req, false, reason)
		return UseDecision{
			Allowed:    false,
			Reason:     reason,
			Remaining:  record.quota - record.used,
			Consumed:   record.used,
			Generation: record.generation,
		}
	}

	// Lifecycle hard stops take precedence over purpose/algorithm matching so
	// an exhausted, read-only or retired key cannot be released by swapping
	// in another purpose or algorithm.
	switch record.state {
	case stateRetired:
		return deny(reasonRetired), nil
	case stateReadOnly:
		return deny(reasonReadOnly), nil
	case stateExhausted:
		return deny(reasonQuota), nil
	}
	if record.used >= record.quota {
		return deny(reasonQuota), nil
	}

	// Active key: validate purpose and algorithm before touching the quota.
	if !purposeAllowed(record.purposes, req.Purpose) {
		return deny(reasonPurpose), nil
	}
	if record.algorithm != req.Algorithm {
		return deny(reasonAlgorithm), nil
	}
	if req.Units > record.quota-record.used {
		// Whole-request rejection: no partial deduction.
		return deny(reasonQuota), nil
	}

	record.used += req.Units
	if record.used == record.quota {
		record.state = stateExhausted
	}
	record.appendAudit(g.cfg.MaxHistoryEntries, req, true, reasonOK)

	return UseDecision{
		Allowed:    true,
		Reason:     reasonOK,
		Remaining:  record.quota - record.used,
		Consumed:   record.used,
		Generation: record.generation,
	}, nil
}

// Status returns the current status of one key.
func (g *KeyUsageQuotaGuard) Status(keyID string) (KeyStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.keys[keyID]
	if !ok {
		return KeyStatus{}, fmt.Errorf("%w: key %q", ErrKeyNotFound, keyID)
	}
	return record.toStatus(), nil
}

// Audit returns the kept audit entries of one key, oldest first.
func (g *KeyUsageQuotaGuard) Audit(keyID string) ([]KeyAuditEntry, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.keys[keyID]
	if !ok {
		return nil, fmt.Errorf("%w: key %q", ErrKeyNotFound, keyID)
	}
	entries := make([]KeyAuditEntry, 0, len(record.audit))
	return append(entries, record.audit...), nil
}

// Retire turns one key into retired state. The counters and history stay
// readable.
func (g *KeyUsageQuotaGuard) Retire(keyID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.keys[keyID]
	if !ok {
		return fmt.Errorf("%w: key %q", ErrKeyNotFound, keyID)
	}
	if record.state == stateRetired {
		return fmt.Errorf("%w: key %q", ErrKeyRetired, keyID)
	}
	record.state = stateRetired
	return nil
}

// Stats returns the cumulative accounting derived from the current key states.
func (g *KeyUsageQuotaGuard) Stats() KeyQuotaStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := KeyQuotaStats{}
	for _, record := range g.keys {
		stats.Keys++
		switch record.state {
		case stateActive:
			stats.Active++
		case stateReadOnly:
			stats.ReadOnly++
		case stateExhausted:
			stats.Exhausted++
		case stateRetired:
			stats.Retired++
		}
		stats.Used += record.used
	}
	return stats
}

// Snapshot exports the bounds, key states, audit history and accounting. The
// consumed counters are part of the payload and are never reset by a restore.
func (g *KeyUsageQuotaGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	snapshot := snapshotEnvelope{
		Version: snapshotVersion,
		Config:  g.cfg,
		Keys:    make([]snapshotKey, 0, len(g.keys)),
	}
	ids := make([]string, 0, len(g.keys))
	for keyID := range g.keys {
		ids = append(ids, keyID)
	}
	sort.Strings(ids)
	for _, keyID := range ids {
		record := g.keys[keyID]
		snapshot.Keys = append(snapshot.Keys, snapshotKey{
			KeyID:      record.keyID,
			Purposes:   append([]string(nil), record.purposes...),
			Algorithm:  record.algorithm,
			Quota:      record.quota,
			Used:       record.used,
			State:      record.state,
			Generation: record.generation,
			Sequence:   record.sequence,
			Audit:      append([]KeyAuditEntry(nil), record.audit...),
		})
	}
	g.mu.Unlock()

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal key quota snapshot: %w", err)
	}
	return data, nil
}

// validateSnapshot checks every invariant the writer guarantees. A violation
// means the payload is malformed and Restore must reject it without touching
// the live guard.
func validateSnapshot(snapshot *snapshotEnvelope) error {
	if snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, snapshot.Version)
	}
	seenIDs := make(map[string]struct{}, len(snapshot.Keys))
	for index := range snapshot.Keys {
		key := &snapshot.Keys[index]
		if strings.TrimSpace(key.KeyID) == "" {
			return fmt.Errorf("%w: key %d has an empty id", ErrBadSnapshot, index)
		}
		if _, duplicate := seenIDs[key.KeyID]; duplicate {
			return fmt.Errorf("%w: duplicate key id %q", ErrBadSnapshot, key.KeyID)
		}
		seenIDs[key.KeyID] = struct{}{}
		if len(key.Purposes) == 0 || strings.TrimSpace(key.Algorithm) == "" {
			return fmt.Errorf("%w: key %q is missing purposes or algorithm", ErrBadSnapshot, key.KeyID)
		}
		if key.Quota <= 0 || key.Used < 0 || key.Used > key.Quota {
			return fmt.Errorf("%w: key %q has invalid quota/used", ErrBadSnapshot, key.KeyID)
		}
		if key.Generation < 1 || key.Sequence < 0 || key.Sequence < len(key.Audit) {
			return fmt.Errorf("%w: key %q has invalid lineage/sequence", ErrBadSnapshot, key.KeyID)
		}
		switch key.State {
		case stateActive:
			if key.Used >= key.Quota {
				return fmt.Errorf("%w: active key %q is already at quota", ErrBadSnapshot, key.KeyID)
			}
		case stateExhausted:
			if key.Used != key.Quota {
				return fmt.Errorf("%w: exhausted key %q is not at quota", ErrBadSnapshot, key.KeyID)
			}
		case stateReadOnly, stateRetired:
			// Counters may be anywhere within the quota for these states.
		default:
			return fmt.Errorf("%w: key %q has unknown state %q", ErrBadSnapshot, key.KeyID, key.State)
		}
		previousSeq := 0
		for _, entry := range key.Audit {
			if entry.Seq <= previousSeq || entry.Seq > key.Sequence {
				return fmt.Errorf("%w: key %q has an invalid audit sequence", ErrBadSnapshot, key.KeyID)
			}
			previousSeq = entry.Seq
			if entry.KeyID != key.KeyID {
				return fmt.Errorf("%w: audit entry belongs to another key", ErrBadSnapshot)
			}
			switch entry.Reason {
			case reasonOK, reasonPurpose, reasonAlgorithm, reasonQuota, reasonReadOnly, reasonRetired:
			default:
				return fmt.Errorf("%w: key %q has unknown audit reason %q", ErrBadSnapshot, key.KeyID, entry.Reason)
			}
			if entry.Reason == reasonOK && !entry.Allowed {
				return fmt.Errorf("%w: key %q has an allowed flag mismatch", ErrBadSnapshot, key.KeyID)
			}
			if entry.Reason != reasonOK && entry.Allowed {
				return fmt.Errorf("%w: key %q has a denied reason with allowed flag", ErrBadSnapshot, key.KeyID)
			}
		}
	}
	return nil
}

// Restore replaces the bounds, key states, audit history and accounting from a
// snapshot. A consumed quota is never refilled by a restore. Malformed
// payloads return ErrBadSnapshot and leave the guard's current state intact.
func (g *KeyUsageQuotaGuard) Restore(data []byte) error {
	snapshot := snapshotEnvelope{}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	keys := make(map[string]*keyRecord, len(snapshot.Keys))
	for index := range snapshot.Keys {
		key := snapshot.Keys[index]
		keys[key.KeyID] = &keyRecord{
			keyID:      key.KeyID,
			purposes:   append([]string(nil), key.Purposes...),
			algorithm:  key.Algorithm,
			quota:      key.Quota,
			used:       key.Used,
			sequence:   key.Sequence,
			state:      key.State,
			generation: key.Generation,
			audit:      append([]KeyAuditEntry(nil), key.Audit...),
		}
	}

	g.mu.Lock()
	g.cfg = snapshot.Config
	g.keys = keys
	g.mu.Unlock()
	return nil
}

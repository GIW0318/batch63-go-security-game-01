package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// KeyQuotaConfig carries the bounds applied to one guard. A non-positive
// bound means that the corresponding dimension is unlimited.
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

// KeyUsageQuotaGuard binds every key to an allowed purpose set, one algorithm
// and a cumulative call quota. A use first checks purpose and algorithm and
// then deducts the requested units, all inside one critical section. A
// purpose or algorithm mismatch never deducts quota. A use whose units exceed
// the remaining quota is denied without a partial deduction. Extending the
// purpose set means issuing a new key with the old purposes as a subset and
// the same algorithm; the old key becomes read-only and keeps its counters and
// audit history.
type KeyUsageQuotaGuard struct {
	cfg   KeyQuotaConfig
	mu    sync.Mutex
	stats KeyQuotaStats
}

// NewKeyUsageQuotaGuard builds an empty guard with the given bounds.
func NewKeyUsageQuotaGuard(cfg KeyQuotaConfig) *KeyUsageQuotaGuard {
	return &KeyUsageQuotaGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *KeyUsageQuotaGuard) Config() KeyQuotaConfig {
	return g.cfg
}

// Issue registers one key in active state with its quota fully remaining.
func (g *KeyUsageQuotaGuard) Issue(spec KeySpec) (KeyStatus, error) {
	return KeyStatus{}, errNotImplemented
}

// Extend issues a new key and turns the old key read-only. The new purpose set
// must contain every old purpose and the algorithm must match. The new key
// keeps the lineage generation: it is one more than the old key.
func (g *KeyUsageQuotaGuard) Extend(oldKeyID string, spec KeySpec) (KeyStatus, error) {
	return KeyStatus{}, errNotImplemented
}

// Use checks the request and deducts the requested units when allowed.
func (g *KeyUsageQuotaGuard) Use(req UseRequest) (UseDecision, error) {
	return UseDecision{}, errNotImplemented
}

// Status returns the current status of one key.
func (g *KeyUsageQuotaGuard) Status(keyID string) (KeyStatus, error) {
	return KeyStatus{}, errNotImplemented
}

// Audit returns the kept audit entries of one key, oldest first.
func (g *KeyUsageQuotaGuard) Audit(keyID string) ([]KeyAuditEntry, error) {
	return nil, errNotImplemented
}

// Retire turns one key into retired state. The counters and history stay
// readable.
func (g *KeyUsageQuotaGuard) Retire(keyID string) error {
	return errNotImplemented
}

// Stats returns the cumulative accounting.
func (g *KeyUsageQuotaGuard) Stats() KeyQuotaStats {
	return KeyQuotaStats{}
}

// Snapshot exports the bounds, key states, audit history and accounting.
func (g *KeyUsageQuotaGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the bounds, key states, audit history and accounting from a
// snapshot. A consumed quota is never refilled by a restore.
func (g *KeyUsageQuotaGuard) Restore(data []byte) error {
	return errNotImplemented
}

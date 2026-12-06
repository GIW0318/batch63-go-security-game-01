package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while creating grants and applying management requests.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrGrantExists     = errors.New("grant already created")
	ErrGrantNotFound   = errors.New("grant not found")
	ErrGrantRevoked    = errors.New("grant revoked")
	ErrVersionConflict = errors.New("baseline version mismatch")
	ErrDetailExists    = errors.New("detail already present")
	ErrDetailBudget    = errors.New("detail budget exhausted")
	ErrScopeViolation  = errors.New("detail outside grant scope")
	ErrBadSnapshot     = errors.New("malformed grant journal snapshot")
)

// Management actions accepted by Apply.
const (
	ActionMerge   = "merge"
	ActionReplace = "replace"
)

// GrantJournalConfig carries the detail budget of one grant. A non-positive
// value means no budget.
type GrantJournalConfig struct {
	MaxDetails int
}

// GrantScope is the range a grant was created with: a resource prefix and the
// actions allowed inside it.
type GrantScope struct {
	ResourcePrefix string
	Actions        []string
}

// GrantDetail is one concrete capability inside a grant scope.
type GrantDetail struct {
	DetailID string
	Resource string
	Action   string
}

// GrantRecord is one grant together with its current detail set and version.
type GrantRecord struct {
	GrantID string
	Scope   GrantScope
	Details []GrantDetail
	Version int
	Revoked bool
}

// ManageRequest is one management operation against an existing grant.
type ManageRequest struct {
	GrantID     string
	BaseVersion int
	Action      string
	Details     []GrantDetail
}

// ManageRecord is one attempt recorded in the management history of a grant.
type ManageRecord struct {
	GrantID     string
	Action      string
	FromVersion int
	ToVersion   int
	Accepted    bool
	DetailIDs   []string
}

// GrantJournalStats reports grant and management attempt counters.
type GrantJournalStats struct {
	Grants   int
	Revoked  int
	Accepted int
	Rejected int
	Merges   int
	Replaces int
}

// GrantManagementJournal owns grants, their detail sets, versions and the
// management history.
type GrantManagementJournal struct {
	cfg GrantJournalConfig
	mu  sync.Mutex
}

// NewGrantManagementJournal builds an empty journal with the given budget.
func NewGrantManagementJournal(cfg GrantJournalConfig) *GrantManagementJournal {
	return &GrantManagementJournal{cfg: cfg}
}

// Config returns the detail budget the journal was built with.
func (j *GrantManagementJournal) Config() GrantJournalConfig {
	return j.cfg
}

// CreateGrant creates one grant with an initial detail set at version 1.
func (j *GrantManagementJournal) CreateGrant(grantID string, scope GrantScope, details []GrantDetail) (GrantRecord, error) {
	return GrantRecord{}, errNotImplemented
}

// Apply applies one merge or replace request at the given baseline version.
func (j *GrantManagementJournal) Apply(req ManageRequest) (GrantRecord, error) {
	return GrantRecord{}, errNotImplemented
}

// Revoke revokes one grant at the given baseline version.
func (j *GrantManagementJournal) Revoke(grantID string, baseVersion int) (GrantRecord, error) {
	return GrantRecord{}, errNotImplemented
}

// Lookup returns one grant record as a copy.
func (j *GrantManagementJournal) Lookup(grantID string) (GrantRecord, bool) {
	return GrantRecord{}, false
}

// History returns the management attempts of one grant in order.
func (j *GrantManagementJournal) History(grantID string) []ManageRecord {
	return nil
}

// Stats reports grant and management attempt counters.
func (j *GrantManagementJournal) Stats() GrantJournalStats {
	return GrantJournalStats{}
}

// Snapshot exports grants, their versions, revocations and history.
func (j *GrantManagementJournal) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole journal state from a snapshot.
func (j *GrantManagementJournal) Restore(data []byte) error {
	return errNotImplemented
}

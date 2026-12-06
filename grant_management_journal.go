package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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

// revokeAction labels revoke attempts inside the management history.
const revokeAction = "revoke"

// snapshotMagic identifies payloads produced by Snapshot.
const snapshotMagic = "grant-journal-snapshot/v1"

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

// grantState is the mutable per-grant state guarded by the journal mutex.
type grantState struct {
	record  GrantRecord
	history []ManageRecord
}

// GrantManagementJournal owns grants, their detail sets, versions and the
// management history.
type GrantManagementJournal struct {
	cfg      GrantJournalConfig
	mu       sync.Mutex
	grants   map[string]*grantState
	accepted int
	rejected int
	merges   int
	replaces int
}

// NewGrantManagementJournal builds an empty journal with the given budget.
func NewGrantManagementJournal(cfg GrantJournalConfig) *GrantManagementJournal {
	return &GrantManagementJournal{cfg: cfg, grants: make(map[string]*grantState)}
}

// Config returns the detail budget the journal was built with.
func (j *GrantManagementJournal) Config() GrantJournalConfig {
	return j.cfg
}

// CreateGrant creates one grant with an initial detail set at version 1.
func (j *GrantManagementJournal) CreateGrant(grantID string, scope GrantScope, details []GrantDetail) (GrantRecord, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if grantID == "" || scope.ResourcePrefix == "" || len(scope.Actions) == 0 {
		return GrantRecord{}, ErrInvalidRequest
	}
	seenActions := make(map[string]bool, len(scope.Actions))
	for _, action := range scope.Actions {
		if action == "" || seenActions[action] {
			return GrantRecord{}, ErrInvalidRequest
		}
		seenActions[action] = true
	}
	if err := validateDetails(details, scope); err != nil {
		return GrantRecord{}, err
	}
	if j.cfg.MaxDetails > 0 && len(details) > j.cfg.MaxDetails {
		return GrantRecord{}, ErrDetailBudget
	}
	if _, ok := j.grants[grantID]; ok {
		return GrantRecord{}, ErrGrantExists
	}

	record := GrantRecord{
		GrantID: grantID,
		Scope:   cloneScope(scope),
		Details: cloneDetails(details),
		Version: 1,
	}
	j.grants[grantID] = &grantState{record: record}
	return cloneRecord(record), nil
}

// Apply applies one merge or replace request at the given baseline version.
func (j *GrantManagementJournal) Apply(req ManageRequest) (GrantRecord, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if req.GrantID == "" || (req.Action != ActionMerge && req.Action != ActionReplace) {
		j.rejected++
		return GrantRecord{}, ErrInvalidRequest
	}
	state, ok := j.grants[req.GrantID]
	if !ok {
		j.rejected++
		return GrantRecord{}, ErrGrantNotFound
	}
	reject := func(err error) (GrantRecord, error) {
		j.rejected++
		state.history = append(state.history, ManageRecord{
			GrantID:     req.GrantID,
			Action:      req.Action,
			FromVersion: req.BaseVersion,
			ToVersion:   state.record.Version,
			Accepted:    false,
			DetailIDs:   detailIDs(req.Details),
		})
		return GrantRecord{}, err
	}

	if state.record.Revoked {
		return reject(ErrGrantRevoked)
	}
	if req.BaseVersion != state.record.Version {
		return reject(ErrVersionConflict)
	}
	if err := validateDetails(req.Details, state.record.Scope); err != nil {
		return reject(err)
	}

	var next []GrantDetail
	switch req.Action {
	case ActionMerge:
		existing := make(map[string]bool, len(state.record.Details))
		for _, detail := range state.record.Details {
			existing[detail.DetailID] = true
		}
		for _, detail := range req.Details {
			if existing[detail.DetailID] {
				return reject(ErrDetailExists)
			}
		}
		next = append(cloneDetails(state.record.Details), cloneDetails(req.Details)...)
	case ActionReplace:
		next = cloneDetails(req.Details)
	}
	if j.cfg.MaxDetails > 0 && len(next) > j.cfg.MaxDetails {
		return reject(ErrDetailBudget)
	}

	state.record.Details = next
	state.record.Version++
	j.accepted++
	if req.Action == ActionMerge {
		j.merges++
	} else {
		j.replaces++
	}
	state.history = append(state.history, ManageRecord{
		GrantID:     req.GrantID,
		Action:      req.Action,
		FromVersion: req.BaseVersion,
		ToVersion:   state.record.Version,
		Accepted:    true,
		DetailIDs:   detailIDs(req.Details),
	})
	return cloneRecord(state.record), nil
}

// Revoke revokes one grant at the given baseline version.
func (j *GrantManagementJournal) Revoke(grantID string, baseVersion int) (GrantRecord, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if grantID == "" {
		j.rejected++
		return GrantRecord{}, ErrInvalidRequest
	}
	state, ok := j.grants[grantID]
	if !ok {
		j.rejected++
		return GrantRecord{}, ErrGrantNotFound
	}
	reject := func(err error) (GrantRecord, error) {
		j.rejected++
		state.history = append(state.history, ManageRecord{
			GrantID:     grantID,
			Action:      revokeAction,
			FromVersion: baseVersion,
			ToVersion:   state.record.Version,
			Accepted:    false,
		})
		return GrantRecord{}, err
	}

	if state.record.Revoked {
		return reject(ErrGrantRevoked)
	}
	if baseVersion != state.record.Version {
		return reject(ErrVersionConflict)
	}

	state.record.Revoked = true
	state.record.Version++
	j.accepted++
	state.history = append(state.history, ManageRecord{
		GrantID:     grantID,
		Action:      revokeAction,
		FromVersion: baseVersion,
		ToVersion:   state.record.Version,
		Accepted:    true,
	})
	return cloneRecord(state.record), nil
}

// Lookup returns one grant record as a copy.
func (j *GrantManagementJournal) Lookup(grantID string) (GrantRecord, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()

	state, ok := j.grants[grantID]
	if !ok {
		return GrantRecord{}, false
	}
	return cloneRecord(state.record), true
}

// History returns the management attempts of one grant in order.
func (j *GrantManagementJournal) History(grantID string) []ManageRecord {
	j.mu.Lock()
	defer j.mu.Unlock()

	state, ok := j.grants[grantID]
	if !ok || len(state.history) == 0 {
		return nil
	}
	out := make([]ManageRecord, len(state.history))
	for i, record := range state.history {
		record.DetailIDs = append([]string(nil), record.DetailIDs...)
		out[i] = record
	}
	return out
}

// Stats reports grant and management attempt counters.
func (j *GrantManagementJournal) Stats() GrantJournalStats {
	j.mu.Lock()
	defer j.mu.Unlock()

	stats := GrantJournalStats{
		Grants:   len(j.grants),
		Accepted: j.accepted,
		Rejected: j.rejected,
		Merges:   j.merges,
		Replaces: j.replaces,
	}
	for _, state := range j.grants {
		if state.record.Revoked {
			stats.Revoked++
		}
	}
	return stats
}

// snapshotGrant is one grant with its history inside a snapshot.
type snapshotGrant struct {
	Record  GrantRecord    `json:"record"`
	History []ManageRecord `json:"history"`
}

// snapshotPayload is the serialized form of the whole journal.
type snapshotPayload struct {
	Magic    string             `json:"magic"`
	Config   GrantJournalConfig `json:"config"`
	Grants   []snapshotGrant    `json:"grants"`
	Accepted int                `json:"accepted"`
	Rejected int                `json:"rejected"`
	Merges   int                `json:"merges"`
	Replaces int                `json:"replaces"`
}

// Snapshot exports grants, their versions, revocations and history.
func (j *GrantManagementJournal) Snapshot() ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	payload := snapshotPayload{
		Magic:    snapshotMagic,
		Config:   j.cfg,
		Grants:   make([]snapshotGrant, 0, len(j.grants)),
		Accepted: j.accepted,
		Rejected: j.rejected,
		Merges:   j.merges,
		Replaces: j.replaces,
	}
	for _, state := range j.grants {
		history := make([]ManageRecord, len(state.history))
		for i, record := range state.history {
			record.DetailIDs = append([]string(nil), record.DetailIDs...)
			history[i] = record
		}
		payload.Grants = append(payload.Grants, snapshotGrant{
			Record:  cloneRecord(state.record),
			History: history,
		})
	}
	return json.Marshal(payload)
}

// Restore replaces the whole journal state from a snapshot.
func (j *GrantManagementJournal) Restore(data []byte) error {
	var payload snapshotPayload
	if len(data) == 0 || json.Unmarshal(data, &payload) != nil || payload.Magic != snapshotMagic {
		return ErrBadSnapshot
	}

	grants := make(map[string]*grantState, len(payload.Grants))
	for _, grant := range payload.Grants {
		if grant.Record.GrantID == "" {
			return ErrBadSnapshot
		}
		history := make([]ManageRecord, len(grant.History))
		for i, record := range grant.History {
			record.DetailIDs = append([]string(nil), record.DetailIDs...)
			history[i] = record
		}
		grants[grant.Record.GrantID] = &grantState{
			record:  cloneRecord(grant.Record),
			history: history,
		}
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	j.cfg = payload.Config
	j.grants = grants
	j.accepted = payload.Accepted
	j.rejected = payload.Rejected
	j.merges = payload.Merges
	j.replaces = payload.Replaces
	return nil
}

// validateDetails checks field presence, in-request uniqueness and scope.
func validateDetails(details []GrantDetail, scope GrantScope) error {
	seen := make(map[string]bool, len(details))
	for _, detail := range details {
		if detail.DetailID == "" || detail.Resource == "" || detail.Action == "" {
			return ErrInvalidRequest
		}
		if seen[detail.DetailID] {
			return ErrInvalidRequest
		}
		seen[detail.DetailID] = true
	}
	for _, detail := range details {
		if !withinScope(detail, scope) {
			return ErrScopeViolation
		}
	}
	return nil
}

// withinScope reports whether one detail stays inside the grant scope.
func withinScope(detail GrantDetail, scope GrantScope) bool {
	if detail.Resource != scope.ResourcePrefix &&
		!strings.HasPrefix(detail.Resource, scope.ResourcePrefix+"/") {
		return false
	}
	for _, action := range scope.Actions {
		if detail.Action == action {
			return true
		}
	}
	return false
}

// detailIDs extracts the detail identifiers of one request.
func detailIDs(details []GrantDetail) []string {
	if len(details) == 0 {
		return nil
	}
	ids := make([]string, len(details))
	for i, detail := range details {
		ids[i] = detail.DetailID
	}
	return ids
}

// cloneScope copies a scope so callers cannot mutate journal state.
func cloneScope(scope GrantScope) GrantScope {
	return GrantScope{
		ResourcePrefix: scope.ResourcePrefix,
		Actions:        append([]string(nil), scope.Actions...),
	}
}

// cloneDetails copies a detail slice so callers cannot mutate journal state.
func cloneDetails(details []GrantDetail) []GrantDetail {
	return append([]GrantDetail(nil), details...)
}

// cloneRecord copies a grant record with its scope and details.
func cloneRecord(record GrantRecord) GrantRecord {
	record.Scope = cloneScope(record.Scope)
	record.Details = cloneDetails(record.Details)
	return record
}

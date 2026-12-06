package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering inodes, changing ownership and handling
// explicit set-id requests.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidMode     = errors.New("invalid mode")
	ErrInodeExists     = errors.New("inode already exists")
	ErrInodeNotFound   = errors.New("inode not found")
	ErrStaleGeneration = errors.New("stale owner generation")
	ErrReadOnly        = errors.New("inode is on a read-only mount")
	ErrPendingBudget   = errors.New("pending set budget exhausted")
	ErrBadSnapshot     = errors.New("malformed inode snapshot")
)

// Mode bits tracked by the sanitizer.
const (
	ModeSetuid  uint32 = 0o4000
	ModeSetgid  uint32 = 0o2000
	ModeAllBits uint32 = 0o7777

	setidMask       uint32 = ModeSetuid | ModeSetgid
	snapshotVersion        = 1
)

// SanitizerConfig carries the audit field and pending set bounds.
type SanitizerConfig struct {
	MaxAuditEntries int
	MaxPendingSets  int
}

// InodeInfo is the current mode and ownership generation of one inode.
type InodeInfo struct {
	ID              string
	Owner           string
	Group           string
	Mode            uint32
	OwnerGeneration int
	ReadOnly        bool
	PendingSets     int
}

// ModeChange describes one operation that may clear or set set-id bits.
type ModeChange struct {
	InodeID       string
	Before        uint32
	After         uint32
	ClearedSetuid bool
	ClearedSetgid bool
	Generation    int
	Reason        string
}

// PendingSet is one explicit privileged set request captured against an owner
// generation.
type PendingSet struct {
	ID         int
	InodeID    string
	Bit        uint32
	Generation int
}

// SanitizerStats aggregates inodes, set-id bits and audit fields.
type SanitizerStats struct {
	Inodes       int
	Setuid       int
	Setgid       int
	Generations  int
	PendingSets  int
	AuditEntries int
}

// inodeRecord is the mutable per-inode state guarded by SetidBitSanitizer.mu.
type inodeRecord struct {
	id         string
	owner      string
	group      string
	mode       uint32
	generation int
	readOnly   bool
	audit      []string
	pending    []PendingSet
}

// snapshotInode is the persisted per-inode shape.
type snapshotInode struct {
	ID              string       `json:"id"`
	Owner           string       `json:"owner"`
	Group           string       `json:"group"`
	Mode            uint32       `json:"mode"`
	OwnerGeneration int          `json:"owner_generation"`
	ReadOnly        bool         `json:"read_only"`
	Audit           []string     `json:"audit"`
	PendingSets     []PendingSet `json:"pending_sets"`
}

// snapshotEnvelope is the versioned Snapshot payload.
type snapshotEnvelope struct {
	Version int             `json:"version"`
	NextID  int             `json:"next_request_id"`
	Inodes  []snapshotInode `json:"inodes"`
}

// SetidBitSanitizer owns inode modes, ownership generations and the pending
// explicit set-id requests.
type SetidBitSanitizer struct {
	mu      sync.Mutex
	cfg     SanitizerConfig
	inodes  map[string]*inodeRecord
	nextReq int
}

// NewSetidBitSanitizer builds an empty sanitizer with the given bounds.
func NewSetidBitSanitizer(cfg SanitizerConfig) *SetidBitSanitizer {
	return &SetidBitSanitizer{
		cfg:     cfg,
		inodes:  make(map[string]*inodeRecord),
		nextReq: 1,
	}
}

// Config returns the bounds the sanitizer was built with.
func (s *SetidBitSanitizer) Config() SanitizerConfig {
	return s.cfg
}

// AddInode registers one inode with its initial mode and mount state.
func (s *SetidBitSanitizer) AddInode(id, owner, group string, mode uint32, readOnly bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if isBlank(id) || isBlank(owner) || isBlank(group) {
		return ErrInvalidRequest
	}
	if mode > ModeAllBits {
		return ErrInvalidMode
	}
	if _, exists := s.inodes[id]; exists {
		return ErrInodeExists
	}

	s.inodes[id] = &inodeRecord{
		id:         id,
		owner:      owner,
		group:      group,
		mode:       mode,
		generation: 0,
		readOnly:   readOnly,
	}
	return nil
}

// Inode returns the current state of one inode.
func (s *SetidBitSanitizer) Inode(id string) (InodeInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	in, ok := s.inodes[id]
	if !ok {
		return InodeInfo{}, false
	}
	return InodeInfo{
		ID:              in.id,
		Owner:           in.owner,
		Group:           in.group,
		Mode:            in.mode,
		OwnerGeneration: in.generation,
		ReadOnly:        in.readOnly,
		PendingSets:     len(in.pending),
	}, true
}

// ChangeOwner changes the owner, clears both set-id bits and advances the
// ownership generation in one critical section. Equal owners are a no-op.
func (s *SetidBitSanitizer) ChangeOwner(id, newOwner string, expectedGeneration int) (ModeChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	in, ok := s.inodes[id]
	if !ok {
		return ModeChange{}, ErrInodeNotFound
	}
	if in.generation != expectedGeneration {
		return ModeChange{}, ErrStaleGeneration
	}
	if isBlank(newOwner) {
		return ModeChange{}, ErrInvalidRequest
	}
	if newOwner == in.owner {
		return modeChange(in.id, in.mode, in.mode, in.generation, "owner unchanged"), nil
	}

	oldOwner := in.owner
	before := in.mode
	in.mode = before &^ setidMask
	in.owner = newOwner
	in.generation++

	s.recordAudit(in, fmt.Sprintf(
		"change-owner %s: %s -> %s; mode %04o -> %04o; owner generation %d; %d queued request(s) now carry a stale generation",
		id, oldOwner, newOwner, before, in.mode, in.generation, len(in.pending),
	))
	return modeChange(in.id, before, in.mode, in.generation, "owner changed"), nil
}

// ChangeGroup changes the group, clears both set-id bits and advances the
// ownership generation in one critical section. Equal groups are a no-op.
func (s *SetidBitSanitizer) ChangeGroup(id, newGroup string, expectedGeneration int) (ModeChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	in, ok := s.inodes[id]
	if !ok {
		return ModeChange{}, ErrInodeNotFound
	}
	if in.generation != expectedGeneration {
		return ModeChange{}, ErrStaleGeneration
	}
	if isBlank(newGroup) {
		return ModeChange{}, ErrInvalidRequest
	}
	if newGroup == in.group {
		return modeChange(in.id, in.mode, in.mode, in.generation, "group unchanged"), nil
	}

	oldGroup := in.group
	before := in.mode
	in.mode = before &^ setidMask
	in.group = newGroup
	in.generation++

	s.recordAudit(in, fmt.Sprintf(
		"change-group %s: %s -> %s; mode %04o -> %04o; owner generation %d; %d queued request(s) now carry a stale generation",
		id, oldGroup, newGroup, before, in.mode, in.generation, len(in.pending),
	))
	return modeChange(in.id, before, in.mode, in.generation, "group changed"), nil
}

// Write records one write after verifying the generation inside the same
// critical section. A non-privileged write clears setuid only; a privileged
// write keeps both set-id bits.
func (s *SetidBitSanitizer) Write(id string, privileged bool, expectedGeneration int) (ModeChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	in, ok := s.inodes[id]
	if !ok {
		return ModeChange{}, ErrInodeNotFound
	}
	if in.generation != expectedGeneration {
		return ModeChange{}, ErrStaleGeneration
	}

	before := in.mode
	if privileged {
		return modeChange(in.id, before, before, in.generation, "privileged write preserves set-id bits"), nil
	}

	after := before &^ ModeSetuid
	in.mode = after
	if after != before {
		s.recordAudit(in, fmt.Sprintf(
			"write %s: non-privileged write cleared setuid; mode %04o -> %04o; setgid retained; generation %d",
			id, before, after, in.generation,
		))
	}
	return modeChange(in.id, before, after, in.generation, "non-privileged write cleared setuid"), nil
}

// SetReadOnly switches the mount state. Entering read-only freezes the
// in-memory pending set: new requests are rejected and ApplyPending refuses
// to apply anything until the mount becomes writable again, so queued
// requests are never partially applied.
func (s *SetidBitSanitizer) SetReadOnly(id string, readOnly bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	in, ok := s.inodes[id]
	if !ok {
		return ErrInodeNotFound
	}
	if in.readOnly == readOnly {
		return nil
	}
	in.readOnly = readOnly
	if readOnly {
		s.recordAudit(in, fmt.Sprintf(
			"set-read-only %s: mount switched to read-only; %d pending set request(s) frozen and cannot be applied",
			id, len(in.pending),
		))
	} else {
		s.recordAudit(in, fmt.Sprintf(
			"set-read-only %s: mount switched to writable; %d pending set request(s) resume eligibility",
			id, len(in.pending),
		))
	}
	return nil
}

// RequestSetuid records one explicit privileged setuid request and returns its
// request identifier.
func (s *SetidBitSanitizer) RequestSetuid(id string, expectedGeneration int) (int, error) {
	return s.requestSet(id, ModeSetuid, "setuid", expectedGeneration)
}

// RequestSetgid records one explicit privileged setgid request and returns its
// request identifier.
func (s *SetidBitSanitizer) RequestSetgid(id string, expectedGeneration int) (int, error) {
	return s.requestSet(id, ModeSetgid, "setgid", expectedGeneration)
}

func (s *SetidBitSanitizer) requestSet(id string, bit uint32, bitName string, expectedGeneration int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	in, ok := s.inodes[id]
	if !ok {
		return 0, ErrInodeNotFound
	}
	if in.generation != expectedGeneration {
		return 0, ErrStaleGeneration
	}
	if in.readOnly {
		return 0, ErrReadOnly
	}
	if s.cfg.MaxPendingSets > 0 && len(in.pending) >= s.cfg.MaxPendingSets {
		return 0, ErrPendingBudget
	}

	req := PendingSet{
		ID:         s.nextReq,
		InodeID:    id,
		Bit:        bit,
		Generation: in.generation,
	}
	s.nextReq++
	in.pending = append(in.pending, req)

	s.recordAudit(in, fmt.Sprintf(
		"request-%s %s: queued request #%d bit=%04o against generation %d; pending %d",
		bitName, id, req.ID, bit, req.Generation, len(in.pending),
	))
	return req.ID, nil
}

// ApplyPending applies the requests whose generation is still current and
// voids every stale-generation request. The whole queue is resolved in one
// critical section; on a read-only mount the operation is rejected without
// touching the mode or the queue.
func (s *SetidBitSanitizer) ApplyPending(id string) (ModeChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	in, ok := s.inodes[id]
	if !ok {
		return ModeChange{}, ErrInodeNotFound
	}
	if in.readOnly {
		return ModeChange{}, ErrReadOnly
	}

	before := in.mode
	after := before
	applied := 0
	voided := 0
	for _, req := range in.pending {
		if req.Generation != in.generation {
			voided++
			continue
		}
		after |= req.Bit
		applied++
	}
	in.mode = after
	in.pending = nil

	if applied > 0 || voided > 0 {
		s.recordAudit(in, fmt.Sprintf(
			"apply-pending %s: applied %d current request(s), voided %d stale request(s); mode %04o -> %04o; generation %d",
			id, applied, voided, before, after, in.generation,
		))
	}
	return modeChange(in.id, before, after, in.generation, "apply pending set requests"), nil
}

// CancelPending drops every pending set request of one inode and returns how
// many were dropped. A second call on an empty queue returns zero.
func (s *SetidBitSanitizer) CancelPending(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	in, ok := s.inodes[id]
	if !ok {
		return 0
	}
	dropped := len(in.pending)
	if dropped == 0 {
		return 0
	}
	in.pending = nil
	s.recordAudit(in, fmt.Sprintf("cancel-pending %s: dropped %d queued set request(s)", id, dropped))
	return dropped
}

// Audit returns a copy of the bounded audit field of one inode, newest last.
func (s *SetidBitSanitizer) Audit(id string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	in, ok := s.inodes[id]
	if !ok || len(in.audit) == 0 {
		return nil
	}
	entries := make([]string, len(in.audit))
	copy(entries, in.audit)
	return entries
}

// Stats reports inode, set-id and audit totals.
func (s *SetidBitSanitizer) Stats() SanitizerStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := SanitizerStats{Inodes: len(s.inodes)}
	for _, in := range s.inodes {
		if in.mode&ModeSetuid != 0 {
			stats.Setuid++
		}
		if in.mode&ModeSetgid != 0 {
			stats.Setgid++
		}
		stats.Generations += in.generation
		stats.PendingSets += len(in.pending)
		stats.AuditEntries += len(in.audit)
	}
	return stats
}

// Snapshot exports inodes, generations, pending requests and audit fields.
func (s *SetidBitSanitizer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]string, 0, len(s.inodes))
	for id := range s.inodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	envelope := snapshotEnvelope{
		Version: snapshotVersion,
		NextID:  s.nextReq,
		Inodes:  make([]snapshotInode, 0, len(ids)),
	}
	for _, id := range ids {
		in := s.inodes[id]
		envelope.Inodes = append(envelope.Inodes, snapshotInode{
			ID:              in.id,
			Owner:           in.owner,
			Group:           in.group,
			Mode:            in.mode,
			OwnerGeneration: in.generation,
			ReadOnly:        in.readOnly,
			Audit:           append([]string(nil), in.audit...),
			PendingSets:     append([]PendingSet(nil), in.pending...),
		})
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole sanitizer state from a snapshot. Malformed
// payloads are rejected with ErrBadSnapshot and leave the current state
// untouched.
func (s *SetidBitSanitizer) Restore(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return fmt.Errorf("%w: empty snapshot", ErrBadSnapshot)
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if envelope.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, envelope.Version)
	}

	restored := make(map[string]*inodeRecord, len(envelope.Inodes))
	for _, dto := range envelope.Inodes {
		if isBlank(dto.ID) || isBlank(dto.Owner) || isBlank(dto.Group) {
			return fmt.Errorf("%w: blank identity field", ErrBadSnapshot)
		}
		if dto.Mode > ModeAllBits {
			return fmt.Errorf("%w: mode %04o out of range", ErrBadSnapshot, dto.Mode)
		}
		if dto.OwnerGeneration < 0 {
			return fmt.Errorf("%w: negative owner generation", ErrBadSnapshot)
		}
		if _, duplicate := restored[dto.ID]; duplicate {
			return fmt.Errorf("%w: duplicate inode %q", ErrBadSnapshot, dto.ID)
		}

		pending := make([]PendingSet, 0, len(dto.PendingSets))
		for _, req := range dto.PendingSets {
			if req.Bit != ModeSetuid && req.Bit != ModeSetgid {
				return fmt.Errorf("%w: unsupported pending bit %04o", ErrBadSnapshot, req.Bit)
			}
			if req.Generation < 0 {
				return fmt.Errorf("%w: negative pending generation", ErrBadSnapshot)
			}
			req.InodeID = dto.ID
			pending = append(pending, req)
		}

		restored[dto.ID] = &inodeRecord{
			id:         dto.ID,
			owner:      dto.Owner,
			group:      dto.Group,
			mode:       dto.Mode,
			generation: dto.OwnerGeneration,
			readOnly:   dto.ReadOnly,
			audit:      append([]string(nil), dto.Audit...),
			pending:    pending,
		}
	}

	s.mu.Lock()
	s.inodes = restored
	if envelope.NextID >= 1 {
		s.nextReq = envelope.NextID
	} else {
		s.nextReq = 1
	}
	s.mu.Unlock()
	return nil
}

// recordAudit appends one entry and keeps only the newest MaxAuditEntries.
// Callers must hold s.mu.
func (s *SetidBitSanitizer) recordAudit(in *inodeRecord, entry string) {
	in.audit = append(in.audit, entry)
	maxEntries := s.cfg.MaxAuditEntries
	if maxEntries > 0 && len(in.audit) > maxEntries {
		trimmed := in.audit[len(in.audit)-maxEntries:]
		in.audit = append([]string(nil), trimmed...)
	}
}

// modeChange builds a ModeChange with clearing flags derived from before and
// after so the flags always describe the actual bit transition.
func modeChange(id string, before, after uint32, generation int, reason string) ModeChange {
	return ModeChange{
		InodeID:       id,
		Before:        before,
		After:         after,
		ClearedSetuid: before&ModeSetuid != 0 && after&ModeSetuid == 0,
		ClearedSetgid: before&ModeSetgid != 0 && after&ModeSetgid == 0,
		Generation:    generation,
		Reason:        reason,
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

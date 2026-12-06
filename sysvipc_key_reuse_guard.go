package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
)

// Errors reported while allocating keys, resolving generations, attaching
// peers and checking permissions.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrKeySpaceExhausted  = errors.New("key space exhausted")
	ErrKeyInUse           = errors.New("key already in use")
	ErrObjectNotFound     = errors.New("ipc object not found")
	ErrGenerationMismatch = errors.New("generation mismatch")
	ErrObjectDeleted      = errors.New("ipc object marked deleted")
	ErrObjectLimit        = errors.New("object generation limit reached")
	ErrPermissionDenied   = errors.New("permission denied")
	ErrAttachmentLimit    = errors.New("attachment limit reached")
	ErrAttachmentNotFound = errors.New("attachment not found")
	ErrBadSnapshot        = errors.New("malformed sysvipc snapshot")
)

// SysvipcPerm holds the read and write bits of one permission class.
type SysvipcPerm struct {
	Read  bool
	Write bool
}

// SysvipcMode groups the owner, group and other permission classes.
type SysvipcMode struct {
	Owner SysvipcPerm
	Group SysvipcPerm
	Other SysvipcPerm
}

// SysvipcOp names an operation checked against the permission bits.
type SysvipcOp string

// Operations understood by Check and Operate.
const (
	SysvipcOpRead  SysvipcOp = "read"
	SysvipcOpWrite SysvipcOp = "write"
)

// SysvipcConfig carries the key space and object bounds.
type SysvipcConfig struct {
	MaxKeys                 int
	MaxObjectsPerKey        int
	MaxAttachmentsPerObject int
}

// SysvipcObject is one generation of an object allocated on a key.
type SysvipcObject struct {
	Key         int
	Generation  int
	Owner       string
	Group       string
	Mode        SysvipcMode
	Deleted     bool
	Attachments int
}

// SysvipcAttachment is one peer attachment to a concrete object generation.
type SysvipcAttachment struct {
	ID         uint64
	Key        int
	Generation int
	Peer       string
	Group      string
}

// SysvipcStats reports the current guard occupancy.
type SysvipcStats struct {
	Keys        int
	Objects     int
	Deleted     int
	Attachments int
	Released    int
}

// SysvipcKeyReuseGuard owns the key to generation mapping, deletion marks,
// attachment accounting and permission decisions.
type SysvipcKeyReuseGuard struct {
	cfg SysvipcConfig
	mu  sync.Mutex

	keys             map[int]*sysvipcKeyState
	attachments      map[uint64]SysvipcAttachment
	nextAttachmentID uint64
	released         int
}

type sysvipcKeyState struct {
	lastGeneration int
	generations    []int
	current        *sysvipcObjectState
}

type sysvipcObjectState struct {
	generation  int
	owner       string
	group       string
	mode        SysvipcMode
	deleted     bool
	attachments map[uint64]struct{}
}

// NewSysvipcKeyReuseGuard builds an empty guard with the given bounds.
func NewSysvipcKeyReuseGuard(cfg SysvipcConfig) *SysvipcKeyReuseGuard {
	return &SysvipcKeyReuseGuard{
		cfg:              cfg,
		keys:             make(map[int]*sysvipcKeyState),
		attachments:      make(map[uint64]SysvipcAttachment),
		nextAttachmentID: 1,
	}
}

// Config returns the bounds the guard was built with.
func (g *SysvipcKeyReuseGuard) Config() SysvipcConfig {
	return g.cfg
}

// Create allocates the next generation of an object on key.
func (g *SysvipcKeyReuseGuard) Create(key int, ownerID, groupID string, mode SysvipcMode) (SysvipcObject, error) {
	if key < 0 || key >= g.cfg.MaxKeys || strings.TrimSpace(ownerID) == "" {
		return SysvipcObject{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state, exists := g.keys[key]
	if exists && state.current != nil {
		return SysvipcObject{}, ErrKeyInUse
	}
	if !exists && len(g.keys) >= g.cfg.MaxKeys {
		return SysvipcObject{}, ErrKeySpaceExhausted
	}
	if g.cfg.MaxObjectsPerKey <= 0 {
		return SysvipcObject{}, ErrObjectLimit
	}
	if !exists {
		state = &sysvipcKeyState{}
		g.keys[key] = state
	}
	if err := g.makeHistoryRoomLocked(state, 1); err != nil {
		if !exists {
			delete(g.keys, key)
		}
		return SysvipcObject{}, err
	}
	if state.lastGeneration == math.MaxInt {
		if !exists {
			delete(g.keys, key)
		}
		return SysvipcObject{}, ErrObjectLimit
	}

	generation := state.lastGeneration + 1
	if generation <= 0 {
		generation = 1
	}
	state.lastGeneration = generation
	state.generations = append(state.generations, generation)
	state.current = &sysvipcObjectState{
		generation:  generation,
		owner:       ownerID,
		group:       groupID,
		mode:        mode,
		attachments: make(map[uint64]struct{}),
	}
	return g.objectView(state.current, key), nil
}

// MarkDeleted marks one object generation as deleted.
func (g *SysvipcKeyReuseGuard) MarkDeleted(key, generation int) error {
	if key < 0 {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.keys[key]
	if state == nil || state.current == nil {
		return ErrObjectNotFound
	}
	if state.current.generation != generation {
		return ErrGenerationMismatch
	}
	if state.current.deleted {
		return ErrObjectDeleted
	}

	state.current.deleted = true
	if len(state.current.attachments) == 0 {
		g.releaseCurrentLocked(state)
	}
	return nil
}

// Attach binds a peer to one object generation after a read permission check.
func (g *SysvipcKeyReuseGuard) Attach(key, generation int, peerID, groupID string) (SysvipcAttachment, error) {
	if key < 0 || key >= g.cfg.MaxKeys {
		return SysvipcAttachment{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.keys[key]
	if state == nil || state.current == nil {
		return SysvipcAttachment{}, ErrObjectNotFound
	}
	object := state.current
	if object.generation != generation {
		return SysvipcAttachment{}, ErrGenerationMismatch
	}
	if object.deleted {
		return SysvipcAttachment{}, ErrObjectDeleted
	}
	if !g.hasReadPermission(object, peerID, groupID) {
		return SysvipcAttachment{}, ErrPermissionDenied
	}
	if len(object.attachments) >= g.cfg.MaxAttachmentsPerObject {
		return SysvipcAttachment{}, ErrAttachmentLimit
	}

	id := g.allocateAttachmentIDLocked()
	attachment := SysvipcAttachment{
		ID:         id,
		Key:        key,
		Generation: generation,
		Peer:       peerID,
		Group:      groupID,
	}
	object.attachments[id] = struct{}{}
	g.attachments[id] = attachment
	return attachment, nil
}

// Detach releases an attachment and frees the object when it was deleted.
func (g *SysvipcKeyReuseGuard) Detach(attachmentID uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	attachment, ok := g.attachments[attachmentID]
	if !ok {
		return ErrAttachmentNotFound
	}
	state := g.keys[attachment.Key]
	if state == nil || state.current == nil || state.current.generation != attachment.Generation {
		return ErrAttachmentNotFound
	}
	object := state.current
	if _, ok := object.attachments[attachmentID]; !ok {
		return ErrAttachmentNotFound
	}

	delete(object.attachments, attachmentID)
	delete(g.attachments, attachmentID)
	if object.deleted && len(object.attachments) == 0 {
		g.releaseCurrentLocked(state)
	}
	return nil
}

// Operate checks an operation against the permission of an existing
// attachment.
func (g *SysvipcKeyReuseGuard) Operate(attachmentID uint64, op SysvipcOp) error {
	if !validSysvipcOp(op) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	attachment, ok := g.attachments[attachmentID]
	if !ok {
		return ErrAttachmentNotFound
	}
	state := g.keys[attachment.Key]
	if state == nil || state.current == nil || state.current.generation != attachment.Generation {
		return ErrAttachmentNotFound
	}
	if !g.hasOperationPermission(state.current, attachment.Peer, attachment.Group, op) {
		return ErrPermissionDenied
	}
	return nil
}

// Check checks an operation for a peer without creating an attachment.
func (g *SysvipcKeyReuseGuard) Check(key, generation int, peerID, groupID string, op SysvipcOp) error {
	if key < 0 || key >= g.cfg.MaxKeys || !validSysvipcOp(op) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.keys[key]
	if state == nil || state.current == nil {
		return ErrObjectNotFound
	}
	if state.current.generation != generation {
		return ErrGenerationMismatch
	}
	if !g.hasOperationPermission(state.current, peerID, groupID, op) {
		return ErrPermissionDenied
	}
	return nil
}

// Chown changes the owner of one object generation.
func (g *SysvipcKeyReuseGuard) Chown(key, generation int, ownerID string) error {
	if key < 0 || key >= g.cfg.MaxKeys || strings.TrimSpace(ownerID) == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.keys[key]
	if state == nil || state.current == nil {
		return ErrObjectNotFound
	}
	if state.current.generation != generation {
		return ErrGenerationMismatch
	}
	state.current.owner = ownerID
	return nil
}

// Lookup returns the current object of a key.
func (g *SysvipcKeyReuseGuard) Lookup(key int) (SysvipcObject, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.keys[key]
	if state == nil || state.current == nil {
		return SysvipcObject{}, false
	}
	return g.objectView(state.current, key), true
}

// Generations returns the generation records retained for a key.
func (g *SysvipcKeyReuseGuard) Generations(key int) []int {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.keys[key]
	if state == nil {
		return nil
	}
	result := make([]int, len(state.generations))
	copy(result, state.generations)
	return result
}

// Attachment returns one attachment record by identifier.
func (g *SysvipcKeyReuseGuard) Attachment(attachmentID uint64) (SysvipcAttachment, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	attachment, ok := g.attachments[attachmentID]
	return attachment, ok
}

// Stats reports keys, objects, deleted objects, attachments and releases.
func (g *SysvipcKeyReuseGuard) Stats() SysvipcStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := SysvipcStats{
		Keys:        len(g.keys),
		Attachments: len(g.attachments),
		Released:    g.released,
	}
	for _, state := range g.keys {
		if state.current == nil {
			continue
		}
		stats.Objects++
		if state.current.deleted {
			stats.Deleted++
		}
	}
	return stats
}

// Snapshot exports keys, objects, generations, attachments and counters.
func (g *SysvipcKeyReuseGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	state := g.snapshotStateLocked()
	g.mu.Unlock()

	encodedState, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(encodedState)
	envelope := sysvipcSnapshotEnvelope{
		Format:   sysvipcSnapshotFormat,
		Version:  sysvipcSnapshotVersion,
		Checksum: hex.EncodeToString(digest[:]),
		State:    encodedState,
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole guard state from a snapshot.
func (g *SysvipcKeyReuseGuard) Restore(data []byte) error {
	restored, err := g.decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.keys = restored.keys
	g.attachments = restored.attachments
	g.nextAttachmentID = restored.nextAttachmentID
	g.released = restored.released
	return nil
}

const (
	sysvipcSnapshotFormat  = "sysvipc-key-reuse-guard"
	sysvipcSnapshotVersion = 1
)

type sysvipcSnapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

type sysvipcSnapshotState struct {
	Keys             []sysvipcSnapshotKey `json:"keys"`
	NextAttachmentID uint64               `json:"next_attachment_id"`
	Released         int                  `json:"released"`
}

type sysvipcSnapshotKey struct {
	Key            int                    `json:"key"`
	LastGeneration int                    `json:"last_generation"`
	Generations    []int                  `json:"generations"`
	Current        *sysvipcSnapshotObject `json:"current,omitempty"`
}

type sysvipcSnapshotObject struct {
	Generation  int                 `json:"generation"`
	Owner       string              `json:"owner"`
	Group       string              `json:"group"`
	Mode        SysvipcMode         `json:"mode"`
	Deleted     bool                `json:"deleted"`
	Attachments []SysvipcAttachment `json:"attachments"`
}

type decodedSysvipcSnapshot struct {
	keys             map[int]*sysvipcKeyState
	attachments      map[uint64]SysvipcAttachment
	nextAttachmentID uint64
	released         int
}

func (g *SysvipcKeyReuseGuard) objectView(object *sysvipcObjectState, key int) SysvipcObject {
	return SysvipcObject{
		Key:         key,
		Generation:  object.generation,
		Owner:       object.owner,
		Group:       object.group,
		Mode:        object.mode,
		Deleted:     object.deleted,
		Attachments: len(object.attachments),
	}
}

func (g *SysvipcKeyReuseGuard) releaseCurrentLocked(state *sysvipcKeyState) {
	if state == nil || state.current == nil {
		return
	}
	state.current = nil
	g.released++
}

func (g *SysvipcKeyReuseGuard) makeHistoryRoomLocked(state *sysvipcKeyState, required int) error {
	limit := g.cfg.MaxObjectsPerKey
	if limit <= 0 {
		return ErrObjectLimit
	}
	for len(state.generations)+required > limit {
		evict := -1
		for i, generation := range state.generations {
			if g.generationEvictableLocked(state, generation) {
				evict = i
				break
			}
		}
		if evict < 0 {
			return ErrObjectLimit
		}
		state.generations = append(state.generations[:evict], state.generations[evict+1:]...)
	}
	return nil
}

func (g *SysvipcKeyReuseGuard) generationEvictableLocked(state *sysvipcKeyState, generation int) bool {
	if state == nil || state.current == nil || state.current.generation != generation {
		return true
	}
	if state.current.deleted && len(state.current.attachments) > 0 {
		return false
	}
	return false
}

func (g *SysvipcKeyReuseGuard) hasReadPermission(object *sysvipcObjectState, peerID, groupID string) bool {
	return permissionClass(object, peerID, groupID).Read
}

func (g *SysvipcKeyReuseGuard) hasOperationPermission(object *sysvipcObjectState, peerID, groupID string, op SysvipcOp) bool {
	perm := permissionClass(object, peerID, groupID)
	switch op {
	case SysvipcOpRead:
		return perm.Read
	case SysvipcOpWrite:
		return perm.Write
	default:
		return false
	}
}

func permissionClass(object *sysvipcObjectState, peerID, groupID string) SysvipcPerm {
	switch {
	case peerID == object.owner:
		return object.mode.Owner
	case groupID == object.group:
		return object.mode.Group
	default:
		return object.mode.Other
	}
}

func validSysvipcOp(op SysvipcOp) bool {
	return op == SysvipcOpRead || op == SysvipcOpWrite
}

func (g *SysvipcKeyReuseGuard) allocateAttachmentIDLocked() uint64 {
	id := g.nextAttachmentID
	if id == 0 {
		id = 1
	}
	for {
		if _, exists := g.attachments[id]; !exists {
			if id == math.MaxUint64 {
				g.nextAttachmentID = 1
			} else {
				g.nextAttachmentID = id + 1
			}
			return id
		}
		if id == math.MaxUint64 {
			id = 1
		} else {
			id++
		}
	}
}

func (g *SysvipcKeyReuseGuard) snapshotStateLocked() sysvipcSnapshotState {
	keys := make([]sysvipcSnapshotKey, 0, len(g.keys))
	keyValues := make([]int, 0, len(g.keys))
	for key := range g.keys {
		keyValues = append(keyValues, key)
	}
	sort.Ints(keyValues)
	for _, key := range keyValues {
		state := g.keys[key]
		keySnapshot := sysvipcSnapshotKey{
			Key:            key,
			LastGeneration: state.lastGeneration,
			Generations:    make([]int, len(state.generations)),
		}
		copy(keySnapshot.Generations, state.generations)
		if state.current != nil {
			object := &sysvipcSnapshotObject{
				Generation:  state.current.generation,
				Owner:       state.current.owner,
				Group:       state.current.group,
				Mode:        state.current.mode,
				Deleted:     state.current.deleted,
				Attachments: make([]SysvipcAttachment, 0, len(state.current.attachments)),
			}
			for id := range state.current.attachments {
				object.Attachments = append(object.Attachments, g.attachments[id])
			}
			sort.Slice(object.Attachments, func(i, j int) bool {
				return object.Attachments[i].ID < object.Attachments[j].ID
			})
			keySnapshot.Current = object
		}
		keys = append(keys, keySnapshot)
	}
	return sysvipcSnapshotState{
		Keys:             keys,
		NextAttachmentID: g.nextAttachmentID,
		Released:         g.released,
	}
}

func (g *SysvipcKeyReuseGuard) decodeSnapshot(data []byte) (*decodedSysvipcSnapshot, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}
	var envelope sysvipcSnapshotEnvelope
	if err := decodeStrictJSON(data, &envelope); err != nil {
		return nil, ErrBadSnapshot
	}
	if envelope.Format != sysvipcSnapshotFormat || envelope.Version != sysvipcSnapshotVersion || len(envelope.State) == 0 {
		return nil, ErrBadSnapshot
	}
	digest := sha256.Sum256(envelope.State)
	if envelope.Checksum != hex.EncodeToString(digest[:]) {
		return nil, ErrBadSnapshot
	}

	var state sysvipcSnapshotState
	if err := decodeStrictJSON(envelope.State, &state); err != nil {
		return nil, ErrBadSnapshot
	}
	if state.Keys == nil || state.NextAttachmentID == 0 || state.Released < 0 {
		return nil, ErrBadSnapshot
	}
	return g.validateSnapshotState(state)
}

func (g *SysvipcKeyReuseGuard) validateSnapshotState(state sysvipcSnapshotState) (*decodedSysvipcSnapshot, error) {
	if len(state.Keys) > g.cfg.MaxKeys {
		return nil, ErrBadSnapshot
	}
	result := &decodedSysvipcSnapshot{
		keys:             make(map[int]*sysvipcKeyState, len(state.Keys)),
		attachments:      make(map[uint64]SysvipcAttachment),
		nextAttachmentID: state.NextAttachmentID,
		released:         state.Released,
	}
	var highestAttachmentID uint64
	for _, keySnapshot := range state.Keys {
		if keySnapshot.Key < 0 || keySnapshot.Key >= g.cfg.MaxKeys {
			return nil, ErrBadSnapshot
		}
		if _, exists := result.keys[keySnapshot.Key]; exists {
			return nil, ErrBadSnapshot
		}
		if keySnapshot.LastGeneration <= 0 || len(keySnapshot.Generations) == 0 {
			return nil, ErrBadSnapshot
		}
		if g.cfg.MaxObjectsPerKey <= 0 || len(keySnapshot.Generations) > g.cfg.MaxObjectsPerKey {
			return nil, ErrBadSnapshot
		}
		generations := make([]int, len(keySnapshot.Generations))
		copy(generations, keySnapshot.Generations)
		for i, generation := range generations {
			if generation <= 0 || generation > keySnapshot.LastGeneration {
				return nil, ErrBadSnapshot
			}
			if i > 0 && generations[i-1] >= generation {
				return nil, ErrBadSnapshot
			}
		}

		keyState := &sysvipcKeyState{
			lastGeneration: keySnapshot.LastGeneration,
			generations:    generations,
		}
		if keySnapshot.Current != nil {
			current := keySnapshot.Current
			if current.Generation != keySnapshot.LastGeneration {
				return nil, ErrBadSnapshot
			}
			if !containsGeneration(generations, current.Generation) {
				return nil, ErrBadSnapshot
			}
			if strings.TrimSpace(current.Owner) == "" || current.Attachments == nil {
				return nil, ErrBadSnapshot
			}
			if len(current.Attachments) > g.cfg.MaxAttachmentsPerObject {
				return nil, ErrBadSnapshot
			}
			if current.Deleted && len(current.Attachments) == 0 {
				return nil, ErrBadSnapshot
			}
			object := &sysvipcObjectState{
				generation:  current.Generation,
				owner:       current.Owner,
				group:       current.Group,
				mode:        current.Mode,
				deleted:     current.Deleted,
				attachments: make(map[uint64]struct{}, len(current.Attachments)),
			}
			for _, attachment := range current.Attachments {
				if attachment.ID == 0 || attachment.Key != keySnapshot.Key || attachment.Generation != current.Generation {
					return nil, ErrBadSnapshot
				}
				if _, exists := result.attachments[attachment.ID]; exists {
					return nil, ErrBadSnapshot
				}
				result.attachments[attachment.ID] = attachment
				object.attachments[attachment.ID] = struct{}{}
				if attachment.ID > highestAttachmentID {
					highestAttachmentID = attachment.ID
				}
			}
			keyState.current = object
		}
		result.keys[keySnapshot.Key] = keyState
	}
	if state.NextAttachmentID <= highestAttachmentID {
		return nil, ErrBadSnapshot
	}
	return result, nil
}

func containsGeneration(generations []int, generation int) bool {
	index := sort.SearchInts(generations, generation)
	return index < len(generations) && generations[index] == generation
}

func decodeStrictJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("trailing JSON value")
		}
		return err
	}
	return nil
}

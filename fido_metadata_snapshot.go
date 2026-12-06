package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors reported while verifying and applying authenticator metadata
// snapshots and while reading their entries.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrSignatureInvalid   = errors.New("snapshot signature invalid")
	ErrStaleGeneration    = errors.New("snapshot generation is stale")
	ErrGenerationConflict = errors.New("snapshot generation conflict")
	ErrIssuedTooFar       = errors.New("snapshot issued outside allowed window")
	ErrDuplicateEntry     = errors.New("duplicate metadata entry")
	ErrBadSnapshot        = errors.New("malformed metadata snapshot")
)

const (
	snapshotFormat  = "fido-metadata-snapshot"
	snapshotVersion = 1
)

// MetadataConfig carries the allowed distance between the logical clock and
// the issue step of an incoming snapshot.
type MetadataConfig struct {
	MaxIssuedSkewSteps int
}

// MetadataStatus is the state of one metadata entry.
type MetadataStatus int

// The two entry states.
const (
	StatusActive MetadataStatus = iota + 1
	StatusRevoked
)

// MetadataEntry is one authenticator entry of a metadata snapshot.
type MetadataEntry struct {
	AAGUID      string
	Description string
	Status      MetadataStatus
}

// MetadataPayload is one whole signed metadata package.
type MetadataPayload struct {
	Generation      int
	Digest          string
	SignatureValid  bool
	IssuedAtStep    int
	NextRefreshStep int
	Entries         []MetadataEntry
}

// SnapshotInfo summarises the snapshot that is currently in force.
type SnapshotInfo struct {
	Generation int
	Digest     string
	Entries    int
	Revoked    int
}

// MetadataStats reports the current snapshot and its entry states.
type MetadataStats struct {
	Generation int
	Entries    int
	Revoked    int
	Stale      bool
}

// FidoMetadataSnapshot holds the verified metadata package currently in force.
type FidoMetadataSnapshot struct {
	cfg         MetadataConfig
	step        int
	mu          sync.Mutex
	generation  int
	digest      string
	refreshStep int
	stale       bool

	entries map[string]MetadataEntry
	revoked map[string]struct{}
}

// NewFidoMetadataSnapshot builds an empty snapshot store.
func NewFidoMetadataSnapshot(cfg MetadataConfig) *FidoMetadataSnapshot {
	return &FidoMetadataSnapshot{
		cfg:     cfg,
		entries: make(map[string]MetadataEntry),
		revoked: make(map[string]struct{}),
	}
}

// Config returns the issue window the store was built with.
func (f *FidoMetadataSnapshot) Config() MetadataConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

// SetStep moves the logical clock.
func (f *FidoMetadataSnapshot) SetStep(step int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step = step
}

// Apply verifies one whole package and, when accepted, replaces the snapshot
// in force.
func (f *FidoMetadataSnapshot) Apply(payload MetadataPayload) (SnapshotInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if payload.Generation <= 0 || payload.Digest == "" || len(payload.Entries) == 0 || payload.NextRefreshStep <= 0 {
		return SnapshotInfo{}, ErrInvalidRequest
	}

	seen := make(map[string]struct{}, len(payload.Entries))
	for _, entry := range payload.Entries {
		if entry.Status != StatusActive && entry.Status != StatusRevoked {
			return SnapshotInfo{}, ErrInvalidRequest
		}
		if _, duplicate := seen[entry.AAGUID]; duplicate {
			return SnapshotInfo{}, ErrDuplicateEntry
		}
		seen[entry.AAGUID] = struct{}{}
	}

	if !payload.SignatureValid {
		f.stale = true
		return SnapshotInfo{}, ErrSignatureInvalid
	}

	distance := payload.IssuedAtStep - f.step
	if distance < 0 {
		distance = -distance
	}
	if distance > f.cfg.MaxIssuedSkewSteps {
		return SnapshotInfo{}, ErrIssuedTooFar
	}

	if payload.Generation < f.generation {
		return SnapshotInfo{}, ErrStaleGeneration
	}
	if payload.Generation == f.generation {
		if payload.Digest == f.digest {
			return f.snapshotInfoLocked(), nil
		}
		return SnapshotInfo{}, ErrGenerationConflict
	}

	nextEntries := make(map[string]MetadataEntry, len(payload.Entries)+len(f.entries))
	nextRevoked := make(map[string]struct{}, len(f.revoked)+len(payload.Entries))
	for aaguid := range f.revoked {
		nextRevoked[aaguid] = struct{}{}
	}

	for _, entry := range payload.Entries {
		effective := entry
		if entry.Status == StatusRevoked {
			nextRevoked[entry.AAGUID] = struct{}{}
		}
		if _, revoked := nextRevoked[entry.AAGUID]; revoked {
			effective.Status = StatusRevoked
		}
		nextEntries[entry.AAGUID] = effective
	}

	for aaguid, previous := range f.entries {
		if _, present := nextEntries[aaguid]; present {
			continue
		}
		nextRevoked[aaguid] = struct{}{}
		nextEntries[aaguid] = MetadataEntry{
			AAGUID:      aaguid,
			Description: previous.Description,
			Status:      StatusRevoked,
		}
	}

	f.entries = nextEntries
	f.revoked = nextRevoked
	f.generation = payload.Generation
	f.digest = payload.Digest
	f.refreshStep = payload.NextRefreshStep
	f.stale = false

	return f.snapshotInfoLocked(), nil
}

func (f *FidoMetadataSnapshot) snapshotInfoLocked() SnapshotInfo {
	return SnapshotInfo{
		Generation: f.generation,
		Digest:     f.digest,
		Entries:    len(f.entries),
		Revoked:    f.revokedCountLocked(),
	}
}

func (f *FidoMetadataSnapshot) revokedCountLocked() int {
	count := 0
	for _, entry := range f.entries {
		if entry.Status == StatusRevoked {
			count++
		}
	}
	return count
}

// Entry returns one entry as of one snapshot generation.
func (f *FidoMetadataSnapshot) Entry(aaguid string, generation int) (MetadataEntry, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if generation != f.generation {
		return MetadataEntry{}, false
	}
	entry, ok := f.entries[aaguid]
	return entry, ok
}

// Status returns the state of one entry as of one snapshot generation.
func (f *FidoMetadataSnapshot) Status(aaguid string, generation int) (MetadataStatus, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if generation != f.generation {
		return 0, false
	}
	entry, ok := f.entries[aaguid]
	if !ok {
		return 0, false
	}
	return entry.Status, true
}

// Generation returns the generation of the snapshot in force, zero when none.
func (f *FidoMetadataSnapshot) Generation() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.generation
}

// Entries returns the number of entries in the snapshot in force.
func (f *FidoMetadataSnapshot) Entries() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.entries)
}

// RefreshDue reports whether the next refresh step has been reached.
func (f *FidoMetadataSnapshot) RefreshDue() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.generation == 0 {
		return false
	}
	return f.step >= f.refreshStep
}

// Stale reports whether the last incoming package failed verification.
func (f *FidoMetadataSnapshot) Stale() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stale
}

// Stats reports the snapshot generation, entry counts and stale state.
func (f *FidoMetadataSnapshot) Stats() MetadataStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return MetadataStats{
		Generation: f.generation,
		Entries:    len(f.entries),
		Revoked:    f.revokedCountLocked(),
		Stale:      f.stale,
	}
}

type metadataSnapshotDocument struct {
	Format      string                   `json:"format"`
	Version     int                      `json:"version"`
	Config      MetadataConfig           `json:"config"`
	Generation  int                      `json:"generation"`
	Digest      string                   `json:"digest"`
	RefreshStep int                      `json:"refresh_step"`
	Stale       bool                     `json:"stale"`
	Entries     map[string]MetadataEntry `json:"entries"`
	Revoked     []string                 `json:"revoked"`
}

// Snapshot exports the snapshot in force, entry states and configuration.
func (f *FidoMetadataSnapshot) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	entries := make(map[string]MetadataEntry, len(f.entries))
	for aaguid, entry := range f.entries {
		entries[aaguid] = entry
	}
	revoked := make([]string, 0, len(f.revoked))
	for aaguid := range f.revoked {
		revoked = append(revoked, aaguid)
	}
	sort.Strings(revoked)

	document := metadataSnapshotDocument{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Config:      f.cfg,
		Generation:  f.generation,
		Digest:      f.digest,
		RefreshStep: f.refreshStep,
		Stale:       f.stale,
		Entries:     entries,
		Revoked:     revoked,
	}
	return json.Marshal(document)
}

// Restore replaces the whole store from a snapshot.
func (f *FidoMetadataSnapshot) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var document metadataSnapshotDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return ErrBadSnapshot
	}
	var trailing struct{}
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}

	if document.Format != snapshotFormat || document.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if document.Generation < 0 || document.RefreshStep < 0 {
		return ErrBadSnapshot
	}
	if document.Generation > 0 && (document.Digest == "" || document.RefreshStep <= 0 || len(document.Entries) == 0) {
		return ErrBadSnapshot
	}

	entries := make(map[string]MetadataEntry, len(document.Entries))
	for aaguid, entry := range document.Entries {
		if entry.Status != StatusActive && entry.Status != StatusRevoked {
			return ErrBadSnapshot
		}
		entry.AAGUID = aaguid
		entries[aaguid] = entry
	}

	revoked := make(map[string]struct{}, len(document.Revoked)+len(entries))
	for _, aaguid := range document.Revoked {
		if aaguid == "" {
			return ErrBadSnapshot
		}
		revoked[aaguid] = struct{}{}
	}
	for aaguid, entry := range entries {
		if entry.Status == StatusRevoked {
			revoked[aaguid] = struct{}{}
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.cfg = document.Config
	f.generation = document.Generation
	f.digest = document.Digest
	f.refreshStep = document.RefreshStep
	f.stale = document.Stale
	f.entries = entries
	f.revoked = revoked
	return nil
}

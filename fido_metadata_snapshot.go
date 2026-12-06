package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg  MetadataConfig
	step int
	mu   sync.Mutex
}

// NewFidoMetadataSnapshot builds an empty snapshot store.
func NewFidoMetadataSnapshot(cfg MetadataConfig) *FidoMetadataSnapshot {
	return &FidoMetadataSnapshot{cfg: cfg}
}

// Config returns the issue window the store was built with.
func (f *FidoMetadataSnapshot) Config() MetadataConfig {
	return f.cfg
}

// SetStep moves the logical clock.
func (f *FidoMetadataSnapshot) SetStep(step int) {
	f.step = step
}

// Apply verifies one whole package and, when accepted, replaces the snapshot
// in force.
func (f *FidoMetadataSnapshot) Apply(payload MetadataPayload) (SnapshotInfo, error) {
	return SnapshotInfo{}, errNotImplemented
}

// Entry returns one entry as of one snapshot generation.
func (f *FidoMetadataSnapshot) Entry(aaguid string, generation int) (MetadataEntry, bool) {
	return MetadataEntry{}, false
}

// Status returns the state of one entry as of one snapshot generation.
func (f *FidoMetadataSnapshot) Status(aaguid string, generation int) (MetadataStatus, bool) {
	return 0, false
}

// Generation returns the generation of the snapshot in force, zero when none.
func (f *FidoMetadataSnapshot) Generation() int {
	return 0
}

// Entries returns the number of entries in the snapshot in force.
func (f *FidoMetadataSnapshot) Entries() int {
	return 0
}

// RefreshDue reports whether the next refresh step has been reached.
func (f *FidoMetadataSnapshot) RefreshDue() bool {
	return false
}

// Stale reports whether the last incoming package failed verification.
func (f *FidoMetadataSnapshot) Stale() bool {
	return false
}

// Stats reports the snapshot generation, entry counts and stale state.
func (f *FidoMetadataSnapshot) Stats() MetadataStats {
	return MetadataStats{}
}

// Snapshot exports the snapshot in force, entry states and configuration.
func (f *FidoMetadataSnapshot) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole store from a snapshot.
func (f *FidoMetadataSnapshot) Restore(data []byte) error {
	return errNotImplemented
}

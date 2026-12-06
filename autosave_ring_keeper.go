package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while staging, committing and recovering checkpoints.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrTooLarge           = errors.New("checkpoint exceeds byte budget")
	ErrRingFull           = errors.New("no writable ring slot")
	ErrStagingNotFound    = errors.New("staging not found")
	ErrDigestMismatch     = errors.New("checkpoint digest mismatch")
	ErrCheckpointNotFound = errors.New("checkpoint not found")
	ErrBadSnapshot        = errors.New("malformed autosave snapshot")
)

// SaveMedia is the deterministic storage medium used by the keeper. Keys are
// plain strings; implementations must not interpret the payload.
type SaveMedia interface {
	Write(key string, data []byte) error
	Read(key string) ([]byte, error)
	Delete(key string) error
}

// MemoryMedia is an in-memory SaveMedia. The zero value is ready for use.
type MemoryMedia struct {
	mu   sync.Mutex
	data map[string][]byte
}

// NewMemoryMedia returns an empty in-memory medium.
func NewMemoryMedia() *MemoryMedia {
	return &MemoryMedia{data: make(map[string][]byte)}
}

// Write stores a copy of data under key.
func (m *MemoryMedia) Write(key string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = make(map[string][]byte)
	}
	m.data[key] = append([]byte(nil), data...)
	return nil
}

// Read returns a copy of the bytes stored under key.
func (m *MemoryMedia) Read(key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	data, ok := m.data[key]
	if !ok {
		return nil, fmt.Errorf("media key %q not found", key)
	}
	return append([]byte(nil), data...), nil
}

// Delete removes key from the medium. Deleting a missing key is a no-op.
func (m *MemoryMedia) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}

// Corrupt flips the first byte stored under key so a later read-back differs
// from the bytes that were written.
func (m *MemoryMedia) Corrupt(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	data, ok := m.data[key]
	if !ok {
		return fmt.Errorf("media key %q not found", key)
	}
	if len(data) == 0 {
		m.data[key] = []byte{0}
		return nil
	}
	data[0] ^= 0xff
	m.data[key] = data
	return nil
}

// Keys returns the stored keys in ascending order.
func (m *MemoryMedia) Keys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]string, 0, len(m.data))
	for key := range m.data {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// AutosaveConfig carries the ring bound and the per-checkpoint byte budget. A
// non-positive RingSlots means one slot; a non-positive byte budget means no
// limit. A nil Media means the keeper allocates an in-memory medium.
type AutosaveConfig struct {
	RingSlots          int
	MaxCheckpointBytes int
	Media              SaveMedia
}

// Checkpoint describes one checkpoint slot of the ring.
type Checkpoint struct {
	Seq       int
	Frame     int64
	Label     string
	Size      int
	Digest    string
	Protected bool
}

// AutosaveStats reports the current ring occupancy.
type AutosaveStats struct {
	Slots      int
	Occupied   int
	Protected  int
	Discarded  int
	CurrentSeq int
}

// AutosaveRingKeeper owns the checkpoint ring, the current pointer and the
// write-time digest of every checkpoint.
type AutosaveRingKeeper struct {
	cfg AutosaveConfig
}

// NewAutosaveRingKeeper builds an empty keeper with the given configuration.
func NewAutosaveRingKeeper(cfg AutosaveConfig) *AutosaveRingKeeper {
	return &AutosaveRingKeeper{}
}

// Config returns the effective configuration.
func (k *AutosaveRingKeeper) Config() AutosaveConfig {
	return k.cfg
}

// Stage writes a temporary copy of payload and returns its staging id. The
// write-time digest and size are recorded for the later commit.
func (k *AutosaveRingKeeper) Stage(frame int64, label string, payload []byte) (int, error) {
	return 0, errNotImplemented
}

// Commit verifies the staged copy against the write-time digest and, only when
// it matches, publishes it as the current checkpoint.
func (k *AutosaveRingKeeper) Commit(stagingID int) (Checkpoint, error) {
	return Checkpoint{}, errNotImplemented
}

// Abort deletes a staged copy without touching the current pointer.
func (k *AutosaveRingKeeper) Abort(stagingID int) error {
	return errNotImplemented
}

// Current returns the checkpoint the current pointer refers to.
func (k *AutosaveRingKeeper) Current() (Checkpoint, bool) {
	return Checkpoint{}, false
}

// List returns all ring checkpoints in ascending sequence order.
func (k *AutosaveRingKeeper) List() []Checkpoint {
	return nil
}

// Protect marks one checkpoint as protected from ring overwrite.
func (k *AutosaveRingKeeper) Protect(seq int) error {
	return errNotImplemented
}

// Unprotect clears the protected mark of one checkpoint.
func (k *AutosaveRingKeeper) Unprotect(seq int) error {
	return errNotImplemented
}

// Recover verifies the current checkpoint through the medium and returns it.
func (k *AutosaveRingKeeper) Recover() (Checkpoint, error) {
	return Checkpoint{}, errNotImplemented
}

// Snapshot exports the ring metadata and the current pointer.
func (k *AutosaveRingKeeper) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ring state from a snapshot raised by Snapshot.
func (k *AutosaveRingKeeper) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports ring occupancy, protections and discarded staging copies.
func (k *AutosaveRingKeeper) Stats() AutosaveStats {
	return AutosaveStats{}
}

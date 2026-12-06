package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

const (
	stagingKeyPrefix    = "staging/"
	checkpointKeyPrefix = "checkpoints/"
)

func stagingKey(id int) string {
	return fmt.Sprintf("%s%d", stagingKeyPrefix, id)
}

func checkpointKey(seq int) string {
	return fmt.Sprintf("%s%d", checkpointKeyPrefix, seq)
}

func digestOf(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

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
	mu        sync.Mutex
	cfg       AutosaveConfig
	media     SaveMedia
	ring      map[int]Checkpoint
	current   int
	nextSeq   int
	staged    map[int]stagedCopy
	nextStage int
	discarded int
}

// stagedCopy records the write-time metadata of one temporary copy.
type stagedCopy struct {
	frame  int64
	label  string
	size   int
	digest string
}

// NewAutosaveRingKeeper builds an empty keeper with the given configuration.
func NewAutosaveRingKeeper(cfg AutosaveConfig) *AutosaveRingKeeper {
	if cfg.RingSlots <= 0 {
		cfg.RingSlots = 1
	}
	if cfg.MaxCheckpointBytes < 0 {
		cfg.MaxCheckpointBytes = 0
	}
	if cfg.Media == nil {
		cfg.Media = NewMemoryMedia()
	}
	return &AutosaveRingKeeper{
		cfg:       cfg,
		media:     cfg.Media,
		ring:      make(map[int]Checkpoint),
		nextSeq:   1,
		staged:    make(map[int]stagedCopy),
		nextStage: 1,
	}
}

// Config returns the effective configuration.
func (k *AutosaveRingKeeper) Config() AutosaveConfig {
	return k.cfg
}

// Stage writes a temporary copy of payload and returns its staging id. The
// write-time digest and size are recorded for the later commit.
func (k *AutosaveRingKeeper) Stage(frame int64, label string, payload []byte) (int, error) {
	if strings.TrimSpace(label) == "" || frame < 0 {
		return 0, ErrInvalidRequest
	}
	if k.cfg.MaxCheckpointBytes > 0 && len(payload) > k.cfg.MaxCheckpointBytes {
		return 0, ErrTooLarge
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	id := k.nextStage
	k.nextStage++
	if err := k.media.Write(stagingKey(id), payload); err != nil {
		return 0, err
	}
	k.staged[id] = stagedCopy{
		frame:  frame,
		label:  label,
		size:   len(payload),
		digest: digestOf(payload),
	}
	return id, nil
}

// Commit verifies the staged copy against the write-time digest and, only when
// it matches, publishes it as the current checkpoint.
func (k *AutosaveRingKeeper) Commit(stagingID int) (Checkpoint, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	staged, ok := k.staged[stagingID]
	if !ok {
		return Checkpoint{}, ErrStagingNotFound
	}
	data, err := k.media.Read(stagingKey(stagingID))
	if err != nil || digestOf(data) != staged.digest {
		k.media.Delete(stagingKey(stagingID))
		delete(k.staged, stagingID)
		k.discarded++
		return Checkpoint{}, ErrDigestMismatch
	}
	if len(k.ring) >= k.cfg.RingSlots {
		oldest, found := k.oldestUnprotected()
		if !found {
			return Checkpoint{}, ErrRingFull
		}
		k.media.Delete(checkpointKey(oldest))
		delete(k.ring, oldest)
	}
	seq := k.nextSeq
	k.nextSeq++
	if err := k.media.Write(checkpointKey(seq), data); err != nil {
		return Checkpoint{}, err
	}
	k.media.Delete(stagingKey(stagingID))
	delete(k.staged, stagingID)
	cp := Checkpoint{
		Seq:    seq,
		Frame:  staged.frame,
		Label:  staged.label,
		Size:   staged.size,
		Digest: staged.digest,
	}
	k.ring[seq] = cp
	k.current = seq
	return cp, nil
}

// oldestUnprotected returns the smallest sequence in the ring that is not
// protected from overwrite.
func (k *AutosaveRingKeeper) oldestUnprotected() (int, bool) {
	oldest := 0
	found := false
	for seq, cp := range k.ring {
		if cp.Protected {
			continue
		}
		if !found || seq < oldest {
			oldest = seq
			found = true
		}
	}
	return oldest, found
}

// Abort deletes a staged copy without touching the current pointer.
func (k *AutosaveRingKeeper) Abort(stagingID int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, ok := k.staged[stagingID]; !ok {
		return ErrStagingNotFound
	}
	k.media.Delete(stagingKey(stagingID))
	delete(k.staged, stagingID)
	k.discarded++
	return nil
}

// Current returns the checkpoint the current pointer refers to.
func (k *AutosaveRingKeeper) Current() (Checkpoint, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.current == 0 {
		return Checkpoint{}, false
	}
	cp, ok := k.ring[k.current]
	return cp, ok
}

// List returns all ring checkpoints in ascending sequence order.
func (k *AutosaveRingKeeper) List() []Checkpoint {
	k.mu.Lock()
	defer k.mu.Unlock()
	seqs := make([]int, 0, len(k.ring))
	for seq := range k.ring {
		seqs = append(seqs, seq)
	}
	sort.Ints(seqs)
	out := make([]Checkpoint, 0, len(seqs))
	for _, seq := range seqs {
		out = append(out, k.ring[seq])
	}
	return out
}

// Protect marks one checkpoint as protected from ring overwrite.
func (k *AutosaveRingKeeper) Protect(seq int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	cp, ok := k.ring[seq]
	if !ok {
		return ErrCheckpointNotFound
	}
	cp.Protected = true
	k.ring[seq] = cp
	return nil
}

// Unprotect clears the protected mark of one checkpoint.
func (k *AutosaveRingKeeper) Unprotect(seq int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	cp, ok := k.ring[seq]
	if !ok {
		return ErrCheckpointNotFound
	}
	cp.Protected = false
	k.ring[seq] = cp
	return nil
}

// Recover verifies the current checkpoint through the medium and returns it.
func (k *AutosaveRingKeeper) Recover() (Checkpoint, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.current == 0 {
		return Checkpoint{}, ErrCheckpointNotFound
	}
	cp, ok := k.ring[k.current]
	if !ok {
		return Checkpoint{}, ErrCheckpointNotFound
	}
	data, err := k.media.Read(checkpointKey(cp.Seq))
	if err != nil {
		return Checkpoint{}, ErrDigestMismatch
	}
	if digestOf(data) != cp.Digest {
		return Checkpoint{}, ErrDigestMismatch
	}
	return cp, nil
}

// snapshotState is the serialized form of the keeper state.
type snapshotState struct {
	Checkpoints []Checkpoint `json:"checkpoints"`
	Current     int          `json:"current"`
	NextSeq     int          `json:"next_seq"`
	NextStage   int          `json:"next_stage"`
	Discarded   int          `json:"discarded"`
}

// Snapshot exports the ring metadata and the current pointer.
func (k *AutosaveRingKeeper) Snapshot() ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	state := snapshotState{
		Checkpoints: make([]Checkpoint, 0, len(k.ring)),
		Current:     k.current,
		NextSeq:     k.nextSeq,
		NextStage:   k.nextStage,
		Discarded:   k.discarded,
	}
	seqs := make([]int, 0, len(k.ring))
	for seq := range k.ring {
		seqs = append(seqs, seq)
	}
	sort.Ints(seqs)
	for _, seq := range seqs {
		state.Checkpoints = append(state.Checkpoints, k.ring[seq])
	}
	return json.Marshal(state)
}

// Restore replaces the ring state from a snapshot raised by Snapshot.
func (k *AutosaveRingKeeper) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	ring := make(map[int]Checkpoint, len(state.Checkpoints))
	maxSeq := 0
	for _, cp := range state.Checkpoints {
		if cp.Seq < 1 {
			return ErrBadSnapshot
		}
		if _, dup := ring[cp.Seq]; dup {
			return ErrBadSnapshot
		}
		ring[cp.Seq] = cp
		if cp.Seq > maxSeq {
			maxSeq = cp.Seq
		}
	}
	if state.Current != 0 {
		if _, ok := ring[state.Current]; !ok {
			return ErrBadSnapshot
		}
	}
	if state.NextSeq <= maxSeq || state.NextStage < 1 || state.Discarded < 0 {
		return ErrBadSnapshot
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.ring = ring
	k.current = state.Current
	k.nextSeq = state.NextSeq
	k.nextStage = state.NextStage
	k.discarded = state.Discarded
	k.staged = make(map[int]stagedCopy)
	return nil
}

// Stats reports ring occupancy, protections and discarded staging copies.
func (k *AutosaveRingKeeper) Stats() AutosaveStats {
	k.mu.Lock()
	defer k.mu.Unlock()
	protected := 0
	for _, cp := range k.ring {
		if cp.Protected {
			protected++
		}
	}
	return AutosaveStats{
		Slots:      k.cfg.RingSlots,
		Occupied:   len(k.ring),
		Protected:  protected,
		Discarded:  k.discarded,
		CurrentSeq: k.current,
	}
}

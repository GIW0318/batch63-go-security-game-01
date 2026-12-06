package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering credentials and while reading or writing
// the large blob slot kept for each credential.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrCredentialExists    = errors.New("credential already registered")
	ErrCredentialNotFound  = errors.New("credential not found")
	ErrSlotEmpty           = errors.New("slot is empty")
	ErrQuotaExceeded       = errors.New("slot quota exceeded")
	ErrLengthMismatch      = errors.New("declared length mismatch")
	ErrCompressionConflict = errors.New("compression marker conflict")
	ErrVersionMismatch     = errors.New("slot version mismatch")
	ErrLengthBeyondSlot    = errors.New("requested length beyond slot")
	ErrBadSnapshot         = errors.New("malformed slot snapshot")
)

// SlotConfig carries the fallback per-credential quota used when a credential
// is registered without an explicit one.
type SlotConfig struct {
	DefaultQuota int
}

// SlotWrite is one whole-slot replacement request. ExpectedVersion must match
// the current slot version; the first write of a slot expects version zero.
type SlotWrite struct {
	CredentialID    string
	Source          string
	ExpectedVersion int
	DeclaredLength  int
	Compressed      bool
	Payload         []byte
}

// SlotRecord describes the currently committed slot of one credential.
type SlotRecord struct {
	CredentialID string `json:"credential_id"`
	Version      int    `json:"version"`
	Length       int    `json:"length"`
	Quota        int    `json:"quota"`
	Compressed   bool   `json:"compressed"`
	Source       string `json:"source"`
}

// SlotStats reports registered credentials, written slots and stored bytes.
type SlotStats struct {
	Credentials int
	Slots       int
	StoredBytes int
}

const (
	snapshotMagic         = "gsb/batch63-go-safety-auth-01:fido-large-blob-slot"
	snapshotFormatVersion = 1
)

// slot is the committed whole-slot state of one credential. The payload is
// owned by the slot and never aliases a caller supplied byte slice.
type slot struct {
	version    int
	compressed bool
	source     string
	payload    []byte
}

// credential holds the hard per-credential quota and its optional slot.
type credential struct {
	id    string
	quota int
	slot  *slot
}

// snapshotEnvelope is the self-describing format exported by Snapshot.
type snapshotEnvelope struct {
	Magic         string               `json:"magic"`
	FormatVersion int                  `json:"format_version"`
	DefaultQuota  int                  `json:"default_quota"`
	Credentials   []snapshotCredential `json:"credentials"`
}

type snapshotCredential struct {
	ID    string        `json:"id"`
	Quota int           `json:"quota"`
	Slot  *snapshotSlot `json:"slot,omitempty"`
}

type snapshotSlot struct {
	Version    int    `json:"version"`
	Compressed bool   `json:"compressed"`
	Source     string `json:"source"`
	Payload    []byte `json:"payload"`
}

// FidoLargeBlobSlot owns one independent large blob slot per credential.
//
// Every mutation is a compare-and-commit serialized by one mutex: a write is
// visible only when its expected version still equals the committed version.
// Concurrent writes to the same credential therefore produce exactly one
// visible result and never splice two payloads together.
type FidoLargeBlobSlot struct {
	cfg   SlotConfig
	mu    sync.Mutex
	creds map[string]*credential
}

// NewFidoLargeBlobSlot builds an empty slot store with the given defaults.
func NewFidoLargeBlobSlot(cfg SlotConfig) *FidoLargeBlobSlot {
	return &FidoLargeBlobSlot{
		cfg:   cfg,
		creds: make(map[string]*credential),
	}
}

// Config returns the defaults the store was built with.
func (s *FidoLargeBlobSlot) Config() SlotConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// normalizeCredentialID applies the whitespace stripping rule for ids.
func normalizeCredentialID(credentialID string) string {
	return strings.TrimSpace(credentialID)
}

// record builds the comparable public record of one credential's slot.
func (c *credential) record() SlotRecord {
	record := SlotRecord{
		CredentialID: c.id,
		Quota:        c.quota,
	}
	if c.slot != nil {
		record.Version = c.slot.version
		record.Length = len(c.slot.payload)
		record.Compressed = c.slot.compressed
		record.Source = c.slot.source
	}
	return record
}

// RegisterCredential registers one credential with its byte quota. A
// non-positive quota falls back to the configured default.
func (s *FidoLargeBlobSlot) RegisterCredential(credentialID string, quota int) error {
	id := normalizeCredentialID(credentialID)
	if id == "" {
		return ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.creds == nil {
		s.creds = make(map[string]*credential)
	}
	if _, exists := s.creds[id]; exists {
		return ErrCredentialExists
	}

	effectiveQuota := quota
	if effectiveQuota <= 0 {
		effectiveQuota = s.cfg.DefaultQuota
	}
	if effectiveQuota <= 0 {
		return ErrInvalidRequest
	}

	s.creds[id] = &credential{id: id, quota: effectiveQuota}
	return nil
}

// DeleteCredential removes a credential together with its slot.
func (s *FidoLargeBlobSlot) DeleteCredential(credentialID string) error {
	id := normalizeCredentialID(credentialID)

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.creds[id]; !ok {
		return ErrCredentialNotFound
	}
	delete(s.creds, id)
	return nil
}

// Write replaces the whole slot of one credential and advances its version.
// All validation and the version compare happen before the single commit, so
// a rejected write leaves the previous slot, version and quota untouched.
func (s *FidoLargeBlobSlot) Write(w SlotWrite) (SlotRecord, error) {
	id := normalizeCredentialID(w.CredentialID)

	s.mu.Lock()
	defer s.mu.Unlock()

	current, ok := s.creds[id]
	if !ok {
		return SlotRecord{}, ErrCredentialNotFound
	}

	if strings.TrimSpace(w.Source) == "" {
		return SlotRecord{}, ErrInvalidRequest
	}

	if w.DeclaredLength < 0 || w.DeclaredLength != len(w.Payload) {
		return SlotRecord{}, ErrLengthMismatch
	}

	currentVersion := 0
	storedBytes := 0
	if current.slot != nil {
		currentVersion = current.slot.version
		storedBytes = len(current.slot.payload)
	}

	// The per-credential quota is a hard budget over the bytes currently
	// occupied by the slot: the incoming whole-slot write is admitted only
	// when the committed size plus the new payload stays within the quota.
	// This check runs before the compare-and-commit, so an over-budget write
	// fails closed and leaves the slot, version and remaining quota intact.
	if storedBytes+len(w.Payload) > current.quota {
		return SlotRecord{}, ErrQuotaExceeded
	}

	if w.ExpectedVersion != currentVersion {
		return SlotRecord{}, ErrVersionMismatch
	}

	if current.slot != nil && w.Compressed != current.slot.compressed {
		return SlotRecord{}, ErrCompressionConflict
	}

	payload := make([]byte, len(w.Payload))
	copy(payload, w.Payload)

	current.slot = &slot{
		version:    currentVersion + 1,
		compressed: w.Compressed,
		source:     w.Source,
		payload:    payload,
	}

	return current.record(), nil
}

// Read returns the requested prefix of the slot bound to one version.
func (s *FidoLargeBlobSlot) Read(credentialID string, version, length int) ([]byte, error) {
	id := normalizeCredentialID(credentialID)

	s.mu.Lock()
	defer s.mu.Unlock()

	current, ok := s.creds[id]
	if !ok {
		return nil, ErrCredentialNotFound
	}
	if current.slot == nil {
		return nil, ErrSlotEmpty
	}
	if version != current.slot.version {
		return nil, ErrVersionMismatch
	}
	if length <= 0 {
		return nil, ErrInvalidRequest
	}
	if length > len(current.slot.payload) {
		return nil, ErrLengthBeyondSlot
	}

	out := make([]byte, length)
	copy(out, current.slot.payload[:length])
	return out, nil
}

// Inspect returns the current slot record of one credential.
func (s *FidoLargeBlobSlot) Inspect(credentialID string) (SlotRecord, bool) {
	id := normalizeCredentialID(credentialID)

	s.mu.Lock()
	defer s.mu.Unlock()

	current, ok := s.creds[id]
	if !ok || current.slot == nil {
		return SlotRecord{}, false
	}
	return current.record(), true
}

// Version returns the current slot version of one credential, zero when the
// credential is unknown or its slot has never been written.
func (s *FidoLargeBlobSlot) Version(credentialID string) int {
	id := normalizeCredentialID(credentialID)

	s.mu.Lock()
	defer s.mu.Unlock()

	current, ok := s.creds[id]
	if !ok || current.slot == nil {
		return 0
	}
	return current.slot.version
}

// RemainingQuota returns the bytes still available to one credential for its
// next whole-slot replacement. The quota is a hard cap on the currently
// stored payload size rather than a cumulative write budget.
func (s *FidoLargeBlobSlot) RemainingQuota(credentialID string) (int, error) {
	id := normalizeCredentialID(credentialID)

	s.mu.Lock()
	defer s.mu.Unlock()

	current, ok := s.creds[id]
	if !ok {
		return 0, ErrCredentialNotFound
	}

	storedBytes := 0
	if current.slot != nil {
		storedBytes = len(current.slot.payload)
	}
	remaining := current.quota - storedBytes
	if remaining < 0 {
		remaining = 0
	}
	return remaining, nil
}

// Stats reports registered credentials, written slots and stored bytes.
func (s *FidoLargeBlobSlot) Stats() SlotStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := SlotStats{Credentials: len(s.creds)}
	for _, current := range s.creds {
		if current.slot != nil {
			stats.Slots++
			stats.StoredBytes += len(current.slot.payload)
		}
	}
	return stats
}

// Snapshot exports the configured default quota and every credential quota,
// slot version, compression marker, source and complete payload as one
// self-contained byte payload.
func (s *FidoLargeBlobSlot) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]string, 0, len(s.creds))
	for id := range s.creds {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	envelope := snapshotEnvelope{
		Magic:         snapshotMagic,
		FormatVersion: snapshotFormatVersion,
		DefaultQuota:  s.cfg.DefaultQuota,
		Credentials:   make([]snapshotCredential, 0, len(ids)),
	}
	for _, id := range ids {
		current := s.creds[id]
		entry := snapshotCredential{ID: current.id, Quota: current.quota}
		if current.slot != nil {
			payload := make([]byte, len(current.slot.payload))
			copy(payload, current.slot.payload)
			entry.Slot = &snapshotSlot{
				Version:    current.slot.version,
				Compressed: current.slot.compressed,
				Source:     current.slot.source,
				Payload:    payload,
			}
		}
		envelope.Credentials = append(envelope.Credentials, entry)
	}

	return json.Marshal(&envelope)
}

// Restore replaces the whole store from a snapshot. The payload is decoded
// and fully validated before live state is touched, so an empty or
// unrecognized snapshot leaves the current store unchanged.
func (s *FidoLargeBlobSlot) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.FormatVersion != snapshotFormatVersion {
		return ErrBadSnapshot
	}
	if envelope.DefaultQuota <= 0 {
		return ErrBadSnapshot
	}

	restoredCreds := make(map[string]*credential, len(envelope.Credentials))
	for _, entry := range envelope.Credentials {
		id := normalizeCredentialID(entry.ID)
		if id == "" || entry.Quota <= 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := restoredCreds[id]; duplicate {
			return ErrBadSnapshot
		}

		restored := &credential{id: id, quota: entry.Quota}
		if entry.Slot != nil {
			slotData := entry.Slot
			if slotData.Version < 1 {
				return ErrBadSnapshot
			}
			payload := make([]byte, len(slotData.Payload))
			copy(payload, slotData.Payload)
			restored.slot = &slot{
				version:    slotData.Version,
				compressed: slotData.Compressed,
				source:     slotData.Source,
				payload:    payload,
			}
		}
		restoredCreds[id] = restored
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = SlotConfig{DefaultQuota: envelope.DefaultQuota}
	s.creds = restoredCreds
	return nil
}

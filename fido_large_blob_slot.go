package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// FidoLargeBlobSlot owns one independent large blob slot per credential.
type FidoLargeBlobSlot struct {
	cfg SlotConfig
	mu  sync.Mutex
}

// NewFidoLargeBlobSlot builds an empty slot store with the given defaults.
func NewFidoLargeBlobSlot(cfg SlotConfig) *FidoLargeBlobSlot {
	return &FidoLargeBlobSlot{cfg: cfg}
}

// Config returns the defaults the store was built with.
func (s *FidoLargeBlobSlot) Config() SlotConfig {
	return s.cfg
}

// RegisterCredential registers one credential with its byte quota. A
// non-positive quota falls back to the configured default.
func (s *FidoLargeBlobSlot) RegisterCredential(credentialID string, quota int) error {
	return errNotImplemented
}

// DeleteCredential removes a credential together with its slot.
func (s *FidoLargeBlobSlot) DeleteCredential(credentialID string) error {
	return errNotImplemented
}

// Write replaces the whole slot of one credential and advances its version.
func (s *FidoLargeBlobSlot) Write(w SlotWrite) (SlotRecord, error) {
	return SlotRecord{}, errNotImplemented
}

// Read returns the requested prefix of the slot bound to one version.
func (s *FidoLargeBlobSlot) Read(credentialID string, version, length int) ([]byte, error) {
	return nil, errNotImplemented
}

// Inspect returns the current slot record of one credential.
func (s *FidoLargeBlobSlot) Inspect(credentialID string) (SlotRecord, bool) {
	return SlotRecord{}, false
}

// Version returns the current slot version of one credential, zero when the
// slot has never been written.
func (s *FidoLargeBlobSlot) Version(credentialID string) int {
	return 0
}

// RemainingQuota returns the bytes still available to one credential.
func (s *FidoLargeBlobSlot) RemainingQuota(credentialID string) (int, error) {
	return 0, errNotImplemented
}

// Stats reports registered credentials, written slots and stored bytes.
func (s *FidoLargeBlobSlot) Stats() SlotStats {
	return SlotStats{}
}

// Snapshot exports credentials, quotas, slots, versions and payload bytes.
func (s *FidoLargeBlobSlot) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole store from a snapshot.
func (s *FidoLargeBlobSlot) Restore(data []byte) error {
	return errNotImplemented
}

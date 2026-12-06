package task

import (
	"crypto/ed25519"
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while negotiating the outer binding and proving possession
// of the server private key.
var (
	ErrInvalidRequest     = errors.New("invalid binding request")
	ErrVersionUnsupported = errors.New("negotiation version is not registered")
	ErrNoBinding          = errors.New("binding has not been computed")
	ErrProofInvalid       = errors.New("private key proof is invalid")
	ErrBindingMismatch    = errors.New("binding value mismatch")
	ErrCredentialBlocked  = errors.New("credential submission is blocked")
	ErrUnexpectedPhase    = errors.New("operation is not valid in the current phase")
	ErrBadSnapshot        = errors.New("malformed binding snapshot")
)

// BindingConfig carries the registered negotiation versions and the nonce
// size bound.
type BindingConfig struct {
	SupportedVersions []int
	MaxNonceBytes     int
}

// BindingProof is the server proof that it holds the private key matching the
// negotiated public key.
type BindingProof struct {
	Version   int
	Binding   []byte
	Signature []byte
}

// BindingStats reports the negotiation attempts and outcomes.
type BindingStats struct {
	Attempts    int
	Verified    int
	Failed      int
	Credentials int
}

// CredsspPublicKeyBinding owns one outer negotiation context.
type CredsspPublicKeyBinding struct {
	cfg BindingConfig
	mu  sync.Mutex
}

// NewCredsspPublicKeyBinding builds an idle binding context.
func NewCredsspPublicKeyBinding(cfg BindingConfig) *CredsspPublicKeyBinding {
	return &CredsspPublicKeyBinding{cfg: cfg}
}

// Config returns the registered versions and nonce bound.
func (b *CredsspPublicKeyBinding) Config() BindingConfig {
	return b.cfg
}

// Start records the negotiated version, server public key and both nonces,
// then computes the binding value.
func (b *CredsspPublicKeyBinding) Start(version int, serverPublicKey, clientNonce, serverNonce []byte) error {
	return errNotImplemented
}

// Binding returns the computed binding value.
func (b *CredsspPublicKeyBinding) Binding() ([]byte, error) {
	return nil, errNotImplemented
}

// Prove signs the binding value with the server private key.
func (b *CredsspPublicKeyBinding) Prove(privateKey ed25519.PrivateKey) (BindingProof, error) {
	return BindingProof{}, errNotImplemented
}

// VerifyProof checks the proof version, binding value and signature.
func (b *CredsspPublicKeyBinding) VerifyProof(proof BindingProof) error {
	return errNotImplemented
}

// SubmitCredential hands over credential material after a verified proof.
func (b *CredsspPublicKeyBinding) SubmitCredential() error {
	return errNotImplemented
}

// Phase returns the current negotiation phase.
func (b *CredsspPublicKeyBinding) Phase() string {
	return ""
}

// Stats returns the negotiation counters.
func (b *CredsspPublicKeyBinding) Stats() BindingStats {
	return BindingStats{}
}

// Snapshot exports the negotiation context.
func (b *CredsspPublicKeyBinding) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the negotiation context from a snapshot.
func (b *CredsspPublicKeyBinding) Restore(data []byte) error {
	return errNotImplemented
}

// Reset clears the binding context and counters.
func (b *CredsspPublicKeyBinding) Reset() error {
	return errNotImplemented
}

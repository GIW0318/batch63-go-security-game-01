package task

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
)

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

// Negotiation phases.
const (
	phaseIdle                = "idle"
	phaseBindingComputed     = "binding_computed"
	phaseProofVerified       = "proof_verified"
	phaseCredentialSubmitted = "credential_submitted"
	phaseTerminated          = "terminated"
)

const bindingSize = 32

var bindingDomain = []byte("credssp-public-key-binding/v1")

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

	mu              sync.Mutex
	phase           string
	version         int
	serverPublicKey []byte
	clientNonce     []byte
	serverNonce     []byte
	binding         []byte
	stats           BindingStats
}

// NewCredsspPublicKeyBinding builds an idle binding context.
func NewCredsspPublicKeyBinding(cfg BindingConfig) *CredsspPublicKeyBinding {
	versions := append([]int(nil), cfg.SupportedVersions...)
	return &CredsspPublicKeyBinding{
		cfg: BindingConfig{
			SupportedVersions: versions,
			MaxNonceBytes:     cfg.MaxNonceBytes,
		},
		phase: phaseIdle,
	}
}

// Config returns the registered versions and nonce bound.
func (b *CredsspPublicKeyBinding) Config() BindingConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return BindingConfig{
		SupportedVersions: append([]int(nil), b.cfg.SupportedVersions...),
		MaxNonceBytes:     b.cfg.MaxNonceBytes,
	}
}

func (b *CredsspPublicKeyBinding) versionSupported(version int) bool {
	for _, supported := range b.cfg.SupportedVersions {
		if supported == version {
			return true
		}
	}
	return false
}

func validNonce(nonce []byte, maxBytes int) bool {
	return len(nonce) > 0 && len(nonce) <= maxBytes
}

// computeBinding derives the 32-byte binding value from the negotiated
// version, the server public key digest and both nonces.
func computeBinding(version int, serverPublicKey, clientNonce, serverNonce []byte) []byte {
	keyDigest := sha256.Sum256(serverPublicKey)
	h := sha256.New()
	h.Write(bindingDomain)
	var versionBytes [8]byte
	binary.BigEndian.PutUint64(versionBytes[:], uint64(version))
	h.Write(versionBytes[:])
	h.Write(keyDigest[:])
	var nonceLen [4]byte
	binary.BigEndian.PutUint32(nonceLen[:], uint32(len(clientNonce)))
	h.Write(nonceLen[:])
	h.Write(clientNonce)
	binary.BigEndian.PutUint32(nonceLen[:], uint32(len(serverNonce)))
	h.Write(nonceLen[:])
	h.Write(serverNonce)
	return h.Sum(nil)
}

// Start records the negotiated version, server public key and both nonces,
// then computes the binding value.
func (b *CredsspPublicKeyBinding) Start(version int, serverPublicKey, clientNonce, serverNonce []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if version <= 0 {
		return ErrInvalidRequest
	}
	if !b.versionSupported(version) {
		return ErrVersionUnsupported
	}
	if len(serverPublicKey) != ed25519.PublicKeySize {
		return ErrInvalidRequest
	}
	if !validNonce(clientNonce, b.cfg.MaxNonceBytes) || !validNonce(serverNonce, b.cfg.MaxNonceBytes) {
		return ErrInvalidRequest
	}
	if bytes.Equal(clientNonce, serverNonce) {
		return ErrInvalidRequest
	}
	if b.phase != phaseIdle {
		return ErrUnexpectedPhase
	}

	b.version = version
	b.serverPublicKey = append([]byte(nil), serverPublicKey...)
	b.clientNonce = append([]byte(nil), clientNonce...)
	b.serverNonce = append([]byte(nil), serverNonce...)
	b.binding = computeBinding(version, b.serverPublicKey, b.clientNonce, b.serverNonce)
	b.phase = phaseBindingComputed
	b.stats.Attempts++
	return nil
}

// Binding returns the computed binding value.
func (b *CredsspPublicKeyBinding) Binding() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.binding == nil {
		return nil, ErrNoBinding
	}
	return append([]byte(nil), b.binding...), nil
}

// Prove signs the binding value with the server private key.
func (b *CredsspPublicKeyBinding) Prove(privateKey ed25519.PrivateKey) (BindingProof, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.binding == nil {
		return BindingProof{}, ErrNoBinding
	}
	if len(privateKey) != ed25519.PrivateKeySize {
		return BindingProof{}, ErrProofInvalid
	}
	publicKey, ok := privateKey.Public().(ed25519.PublicKey)
	if !ok || !bytes.Equal(publicKey, b.serverPublicKey) {
		return BindingProof{}, ErrProofInvalid
	}
	signature := ed25519.Sign(privateKey, b.binding)
	return BindingProof{
		Version:   b.version,
		Binding:   append([]byte(nil), b.binding...),
		Signature: signature,
	}, nil
}

// VerifyProof checks the proof version, binding value and signature.
func (b *CredsspPublicKeyBinding) VerifyProof(proof BindingProof) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.binding == nil {
		return ErrNoBinding
	}
	if b.phase != phaseBindingComputed {
		return ErrUnexpectedPhase
	}
	if proof.Version != b.version || !bytes.Equal(proof.Binding, b.binding) {
		b.phase = phaseTerminated
		b.stats.Failed++
		return ErrBindingMismatch
	}
	if !ed25519.Verify(ed25519.PublicKey(b.serverPublicKey), b.binding, proof.Signature) {
		b.phase = phaseTerminated
		b.stats.Failed++
		return ErrProofInvalid
	}
	b.phase = phaseProofVerified
	b.stats.Verified++
	b.stats.Credentials++
	return nil
}

// SubmitCredential hands over credential material after a verified proof.
func (b *CredsspPublicKeyBinding) SubmitCredential() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.phase != phaseProofVerified {
		return ErrCredentialBlocked
	}
	b.phase = phaseCredentialSubmitted
	return nil
}

// Phase returns the current negotiation phase.
func (b *CredsspPublicKeyBinding) Phase() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.phase
}

// Stats returns the negotiation counters.
func (b *CredsspPublicKeyBinding) Stats() BindingStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

type snapshotState struct {
	Version         int          `json:"version"`
	ServerPublicKey []byte       `json:"server_public_key"`
	ClientNonce     []byte       `json:"client_nonce"`
	ServerNonce     []byte       `json:"server_nonce"`
	Binding         []byte       `json:"binding"`
	Phase           string       `json:"phase"`
	Stats           BindingStats `json:"stats"`
}

// Snapshot exports the negotiation context.
func (b *CredsspPublicKeyBinding) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := snapshotState{
		Version:         b.version,
		ServerPublicKey: append([]byte(nil), b.serverPublicKey...),
		ClientNonce:     append([]byte(nil), b.clientNonce...),
		ServerNonce:     append([]byte(nil), b.serverNonce...),
		Binding:         append([]byte(nil), b.binding...),
		Phase:           b.phase,
		Stats:           b.stats,
	}
	return json.Marshal(state)
}

func validPhase(phase string) bool {
	switch phase {
	case phaseIdle, phaseBindingComputed, phaseProofVerified, phaseCredentialSubmitted, phaseTerminated:
		return true
	}
	return false
}

// Restore replaces the negotiation context from a snapshot.
func (b *CredsspPublicKeyBinding) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if !validPhase(state.Phase) {
		return ErrBadSnapshot
	}
	if state.Phase != phaseIdle {
		if !b.versionSupported(state.Version) {
			return ErrBadSnapshot
		}
		if len(state.ServerPublicKey) != ed25519.PublicKeySize || len(state.Binding) != bindingSize {
			return ErrBadSnapshot
		}
		if !validNonce(state.ClientNonce, b.cfg.MaxNonceBytes) || !validNonce(state.ServerNonce, b.cfg.MaxNonceBytes) {
			return ErrBadSnapshot
		}
		if bytes.Equal(state.ClientNonce, state.ServerNonce) {
			return ErrBadSnapshot
		}
	}

	b.version = state.Version
	b.serverPublicKey = append([]byte(nil), state.ServerPublicKey...)
	b.clientNonce = append([]byte(nil), state.ClientNonce...)
	b.serverNonce = append([]byte(nil), state.ServerNonce...)
	b.binding = append([]byte(nil), state.Binding...)
	b.phase = state.Phase
	b.stats = state.Stats
	return nil
}

// Reset clears the binding context and counters.
func (b *CredsspPublicKeyBinding) Reset() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.phase = phaseIdle
	b.version = 0
	b.serverPublicKey = nil
	b.clientNonce = nil
	b.serverNonce = nil
	b.binding = nil
	b.stats = BindingStats{}
	return nil
}

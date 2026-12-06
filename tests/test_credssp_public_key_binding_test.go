package task

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-net-03"
)

var (
	clientNonce = []byte("client-nonce-01")
	serverNonce = []byte("server-nonce-01")
)

func bindingKeyPair() (ed25519.PublicKey, ed25519.PrivateKey) {
	privateKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x31}, ed25519.SeedSize))
	return privateKey.Public().(ed25519.PublicKey), privateKey
}

func otherKeyPair() (ed25519.PublicKey, ed25519.PrivateKey) {
	privateKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x72}, ed25519.SeedSize))
	return privateKey.Public().(ed25519.PublicKey), privateKey
}

func newBinding() *impl.CredsspPublicKeyBinding {
	return impl.NewCredsspPublicKeyBinding(impl.BindingConfig{
		SupportedVersions: []int{2, 3},
		MaxNonceBytes:     32,
	})
}

func startBinding(t *testing.T, b *impl.CredsspPublicKeyBinding, publicKey ed25519.PublicKey) {
	t.Helper()
	if err := b.Start(3, publicKey, clientNonce, serverNonce); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
}

func verifyBindingProof(t *testing.T, b *impl.CredsspPublicKeyBinding, privateKey ed25519.PrivateKey) impl.BindingProof {
	t.Helper()
	proof, err := b.Prove(privateKey)
	if err != nil {
		t.Fatalf("Prove failed: %v", err)
	}
	if err := b.VerifyProof(proof); err != nil {
		t.Fatalf("VerifyProof failed: %v", err)
	}
	return proof
}

func TestStartValidatesVersion(t *testing.T) {
	publicKey, _ := bindingKeyPair()
	b := newBinding()
	if err := b.Start(1, publicKey, clientNonce, serverNonce); !errors.Is(err, impl.ErrVersionUnsupported) {
		t.Fatalf("low version error = %v, want ErrVersionUnsupported", err)
	}
	if err := b.Start(0, publicKey, clientNonce, serverNonce); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero version error = %v, want ErrInvalidRequest", err)
	}
	if err := b.Start(4, publicKey, clientNonce, serverNonce); !errors.Is(err, impl.ErrVersionUnsupported) {
		t.Fatalf("unknown version error = %v, want ErrVersionUnsupported", err)
	}
	if got := b.Phase(); got != "idle" {
		t.Fatalf("phase after rejected starts = %q, want idle", got)
	}
	if err := b.Start(3, publicKey, clientNonce, serverNonce); err != nil {
		t.Fatalf("supported version failed: %v", err)
	}
	if got := b.Phase(); got != "binding_computed" {
		t.Fatalf("phase = %q, want binding_computed", got)
	}
}

func TestStartValidatesPublicKeyAndNonces(t *testing.T) {
	publicKey, _ := bindingKeyPair()
	b := newBinding()
	if err := b.Start(3, make([]byte, 31), clientNonce, serverNonce); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("short public key error = %v, want ErrInvalidRequest", err)
	}
	if err := b.Start(3, publicKey, nil, serverNonce); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty client nonce error = %v, want ErrInvalidRequest", err)
	}
	if err := b.Start(3, publicKey, clientNonce, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty server nonce error = %v, want ErrInvalidRequest", err)
	}
	if err := b.Start(3, publicKey, clientNonce, clientNonce); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("equal nonces error = %v, want ErrInvalidRequest", err)
	}
	oversized := bytes.Repeat([]byte("x"), 33)
	if err := b.Start(3, publicKey, oversized, serverNonce); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("oversized nonce error = %v, want ErrInvalidRequest", err)
	}
	if err := b.Start(3, publicKey, clientNonce, serverNonce); err != nil {
		t.Fatalf("valid start failed: %v", err)
	}
}

func TestBindingStableAndSized(t *testing.T) {
	publicKey, _ := bindingKeyPair()
	b := newBinding()
	startBinding(t, b, publicKey)
	first, err := b.Binding()
	if err != nil {
		t.Fatalf("Binding failed: %v", err)
	}
	second, err := b.Binding()
	if err != nil {
		t.Fatalf("second Binding failed: %v", err)
	}
	if len(first) != 32 {
		t.Fatalf("binding length = %d, want 32", len(first))
	}
	if !bytes.Equal(first, second) {
		t.Fatal("binding value changed between two calls")
	}
	if stats := b.Stats(); stats.Attempts != 1 {
		t.Fatalf("attempts = %d, want 1", stats.Attempts)
	}
}

func TestBindingBeforeStartFails(t *testing.T) {
	_, privateKey := bindingKeyPair()
	b := newBinding()
	if _, err := b.Binding(); !errors.Is(err, impl.ErrNoBinding) {
		t.Fatalf("Binding before start error = %v, want ErrNoBinding", err)
	}
	if _, err := b.Prove(privateKey); !errors.Is(err, impl.ErrNoBinding) {
		t.Fatalf("Prove before start error = %v, want ErrNoBinding", err)
	}
	if err := b.VerifyProof(impl.BindingProof{}); !errors.Is(err, impl.ErrNoBinding) {
		t.Fatalf("VerifyProof before start error = %v, want ErrNoBinding", err)
	}
	if err := b.SubmitCredential(); !errors.Is(err, impl.ErrCredentialBlocked) {
		t.Fatalf("SubmitCredential before start error = %v, want ErrCredentialBlocked", err)
	}
	if got := b.Phase(); got != "idle" {
		t.Fatalf("phase = %q, want idle", got)
	}
}

func TestProveAndVerifyProofSucceeds(t *testing.T) {
	publicKey, privateKey := bindingKeyPair()
	b := newBinding()
	startBinding(t, b, publicKey)
	binding, err := b.Binding()
	if err != nil {
		t.Fatalf("Binding failed: %v", err)
	}
	proof, err := b.Prove(privateKey)
	if err != nil {
		t.Fatalf("Prove failed: %v", err)
	}
	if proof.Version != 3 {
		t.Fatalf("proof version = %d, want 3", proof.Version)
	}
	if !bytes.Equal(proof.Binding, binding) {
		t.Fatal("proof binding differs from the computed binding")
	}
	if len(proof.Signature) != ed25519.SignatureSize {
		t.Fatalf("signature length = %d, want %d", len(proof.Signature), ed25519.SignatureSize)
	}
	if err := b.VerifyProof(proof); err != nil {
		t.Fatalf("VerifyProof failed: %v", err)
	}
	if got := b.Phase(); got != "proof_verified" {
		t.Fatalf("phase = %q, want proof_verified", got)
	}
	if stats := b.Stats(); stats.Verified != 1 || stats.Failed != 0 {
		t.Fatalf("stats = %+v, want one verified proof", stats)
	}
	if err := b.SubmitCredential(); err != nil {
		t.Fatalf("SubmitCredential failed: %v", err)
	}
	if got := b.Phase(); got != "credential_submitted" {
		t.Fatalf("phase after credential = %q, want credential_submitted", got)
	}
}

func TestVerifyProofRejectsForgedSignature(t *testing.T) {
	publicKey, privateKey := bindingKeyPair()
	b := newBinding()
	startBinding(t, b, publicKey)
	proof, err := b.Prove(privateKey)
	if err != nil {
		t.Fatalf("Prove failed: %v", err)
	}
	proof.Signature[0] ^= 0xff
	if err := b.VerifyProof(proof); !errors.Is(err, impl.ErrProofInvalid) {
		t.Fatalf("forged signature error = %v, want ErrProofInvalid", err)
	}
	if got := b.Phase(); got != "terminated" {
		t.Fatalf("phase = %q, want terminated", got)
	}
	if stats := b.Stats(); stats.Failed != 1 || stats.Verified != 0 {
		t.Fatalf("stats = %+v, want one failure", stats)
	}
}

func TestVerifyProofRejectsForeignBinding(t *testing.T) {
	publicKey, privateKey := bindingKeyPair()
	b := newBinding()
	startBinding(t, b, publicKey)
	proof, err := b.Prove(privateKey)
	if err != nil {
		t.Fatalf("Prove failed: %v", err)
	}
	proof.Binding = append([]byte(nil), proof.Binding...)
	proof.Binding[0] ^= 0xff
	if err := b.VerifyProof(proof); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("foreign binding error = %v, want ErrBindingMismatch", err)
	}
	if got := b.Phase(); got != "terminated" {
		t.Fatalf("phase = %q, want terminated", got)
	}
}

func TestVerifyProofRejectsWrongVersion(t *testing.T) {
	publicKey, privateKey := bindingKeyPair()
	b := newBinding()
	startBinding(t, b, publicKey)
	proof, err := b.Prove(privateKey)
	if err != nil {
		t.Fatalf("Prove failed: %v", err)
	}
	proof.Version = 2
	if err := b.VerifyProof(proof); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("wrong version error = %v, want ErrBindingMismatch", err)
	}
	if got := b.Phase(); got != "terminated" {
		t.Fatalf("phase = %q, want terminated", got)
	}
}

func TestSubmitCredentialRequiresVerifiedProof(t *testing.T) {
	publicKey, privateKey := bindingKeyPair()
	b := newBinding()
	if err := b.SubmitCredential(); !errors.Is(err, impl.ErrCredentialBlocked) {
		t.Fatalf("submit before start error = %v, want ErrCredentialBlocked", err)
	}
	startBinding(t, b, publicKey)
	if err := b.SubmitCredential(); !errors.Is(err, impl.ErrCredentialBlocked) {
		t.Fatalf("submit before proof error = %v, want ErrCredentialBlocked", err)
	}
	verifyBindingProof(t, b, privateKey)
	if err := b.SubmitCredential(); err != nil {
		t.Fatalf("submit after proof failed: %v", err)
	}
	if got := b.Phase(); got != "credential_submitted" {
		t.Fatalf("phase = %q, want credential_submitted", got)
	}
	if stats := b.Stats(); stats.Credentials != 1 {
		t.Fatalf("credentials = %d, want 1", stats.Credentials)
	}
	if err := b.SubmitCredential(); !errors.Is(err, impl.ErrCredentialBlocked) {
		t.Fatalf("second submit error = %v, want ErrCredentialBlocked", err)
	}
}

func TestProveRejectsForeignPrivateKey(t *testing.T) {
	publicKey, _ := bindingKeyPair()
	_, foreignKey := otherKeyPair()
	b := newBinding()
	startBinding(t, b, publicKey)
	if _, err := b.Prove(foreignKey); !errors.Is(err, impl.ErrProofInvalid) {
		t.Fatalf("foreign private key error = %v, want ErrProofInvalid", err)
	}
	if got := b.Phase(); got != "binding_computed" {
		t.Fatalf("phase = %q, want binding_computed", got)
	}
}

func TestProofBindsNonces(t *testing.T) {
	publicKey, _ := bindingKeyPair()
	first := newBinding()
	startBinding(t, first, publicKey)
	second := newBinding()
	startBinding(t, second, publicKey)
	firstBinding, err := first.Binding()
	if err != nil {
		t.Fatalf("first Binding failed: %v", err)
	}
	secondBinding, err := second.Binding()
	if err != nil {
		t.Fatalf("second Binding failed: %v", err)
	}
	if !bytes.Equal(firstBinding, secondBinding) {
		t.Fatal("identical contexts produced different bindings")
	}

	third := newBinding()
	if err := third.Start(3, publicKey, []byte("other-client-nonce"), serverNonce); err != nil {
		t.Fatalf("third Start failed: %v", err)
	}
	thirdBinding, err := third.Binding()
	if err != nil {
		t.Fatalf("third Binding failed: %v", err)
	}
	if bytes.Equal(firstBinding, thirdBinding) {
		t.Fatal("different client nonces produced the same binding")
	}
}

func TestStatsCountsAttemptsAndFailures(t *testing.T) {
	publicKey, privateKey := bindingKeyPair()
	ok := newBinding()
	startBinding(t, ok, publicKey)
	verifyBindingProof(t, ok, privateKey)
	if err := ok.SubmitCredential(); err != nil {
		t.Fatalf("SubmitCredential failed: %v", err)
	}
	stats := ok.Stats()
	if stats.Attempts != 1 || stats.Verified != 1 || stats.Failed != 0 || stats.Credentials != 1 {
		t.Fatalf("successful stats = %+v, want one attempt, one verification and one credential", stats)
	}

	failed := newBinding()
	startBinding(t, failed, publicKey)
	proof, err := failed.Prove(privateKey)
	if err != nil {
		t.Fatalf("Prove failed: %v", err)
	}
	proof.Signature[0] ^= 0xff
	if err := failed.VerifyProof(proof); !errors.Is(err, impl.ErrProofInvalid) {
		t.Fatalf("VerifyProof error = %v, want ErrProofInvalid", err)
	}
	stats = failed.Stats()
	if stats.Attempts != 1 || stats.Verified != 0 || stats.Failed != 1 || stats.Credentials != 0 {
		t.Fatalf("failed stats = %+v, want one attempt and one failure", stats)
	}
}

func TestSnapshotRestoreAfterProofVerified(t *testing.T) {
	publicKey, privateKey := bindingKeyPair()
	b := newBinding()
	startBinding(t, b, publicKey)
	verifyBindingProof(t, b, privateKey)
	binding, err := b.Binding()
	if err != nil {
		t.Fatalf("Binding failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newBinding()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Phase(); got != "proof_verified" {
		t.Fatalf("restored phase = %q, want proof_verified", got)
	}
	restoredBinding, err := restored.Binding()
	if err != nil {
		t.Fatalf("restored Binding failed: %v", err)
	}
	if !bytes.Equal(restoredBinding, binding) {
		t.Fatal("restored binding differs from the original binding")
	}
	if err := restored.SubmitCredential(); err != nil {
		t.Fatalf("restored SubmitCredential failed: %v", err)
	}
	if restored.Stats() != b.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), b.Stats())
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	publicKey, _ := bindingKeyPair()
	b := newBinding()
	startBinding(t, b, publicKey)
	binding, err := b.Binding()
	if err != nil {
		t.Fatalf("Binding failed: %v", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("text restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty object restore error = %v, want ErrBadSnapshot", err)
	}
	if got := b.Phase(); got != "binding_computed" {
		t.Fatalf("phase after failed restore = %q, want binding_computed", got)
	}
	after, err := b.Binding()
	if err != nil {
		t.Fatalf("Binding after failed restore failed: %v", err)
	}
	if !bytes.Equal(after, binding) {
		t.Fatal("binding changed after failed restore")
	}
}

func TestConcurrentVerifyProofSingleTransition(t *testing.T) {
	publicKey, privateKey := bindingKeyPair()
	b := newBinding()
	startBinding(t, b, publicKey)
	proof, err := b.Prove(privateKey)
	if err != nil {
		t.Fatalf("Prove failed: %v", err)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- b.VerifyProof(proof)
		}()
	}
	wg.Wait()
	close(errs)

	verified := 0
	for err := range errs {
		if err == nil {
			verified++
			continue
		}
		if !errors.Is(err, impl.ErrUnexpectedPhase) {
			t.Fatalf("concurrent verify error = %v, want ErrUnexpectedPhase", err)
		}
	}
	if verified != 1 {
		t.Fatalf("successful verifications = %d, want 1", verified)
	}
	if got := b.Phase(); got != "proof_verified" {
		t.Fatalf("phase = %q, want proof_verified", got)
	}
	if stats := b.Stats(); stats.Verified != 1 {
		t.Fatalf("verified count = %d, want 1", stats.Verified)
	}
}

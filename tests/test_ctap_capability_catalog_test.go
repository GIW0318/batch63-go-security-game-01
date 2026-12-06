package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch63-go-safety-auth-02"
)

func newCapabilityCatalog(globalMax int) *impl.CtapCapabilityCatalog {
	return impl.NewCtapCapabilityCatalog(impl.CapabilityConfig{GlobalMaxMessage: globalMax})
}

func mustCapabilityRegister(t *testing.T, c *impl.CtapCapabilityCatalog, authenticatorID string, caps impl.AuthenticatorCapabilities) int {
	t.Helper()
	generation, err := c.Register(authenticatorID, caps)
	if err != nil {
		t.Fatalf("Register(%q) failed: %v", authenticatorID, err)
	}
	return generation
}

func TestRegisterValidation(t *testing.T) {
	c := newCapabilityCatalog(64)
	caps := impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7, -7}, Extensions: []string{"hmac-secret"}, MaxMessageSize: 32}
	if _, err := c.Register("  ", caps); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank authenticator error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Register("auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", MaxMessageSize: 32}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty algorithms error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Register("auth-1", impl.AuthenticatorCapabilities{Version: "", Algorithms: []int{7}, MaxMessageSize: 32}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty version error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Register("auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7}, MaxMessageSize: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero message size error = %v, want ErrInvalidRequest", err)
	}
	generation := mustCapabilityRegister(t, c, "auth-1", caps)
	if generation != 1 {
		t.Fatalf("first generation = %d, want 1", generation)
	}
	if _, err := c.Register("auth-1", caps); !errors.Is(err, impl.ErrAlreadyRegistered) {
		t.Fatalf("duplicate registration error = %v, want ErrAlreadyRegistered", err)
	}
}

func TestUnknownAuthenticatorQueries(t *testing.T) {
	c := newCapabilityCatalog(64)
	if _, err := c.Generation("ghost"); !errors.Is(err, impl.ErrNotRegistered) {
		t.Fatalf("Generation ghost error = %v, want ErrNotRegistered", err)
	}
	if _, err := c.Capabilities("ghost"); !errors.Is(err, impl.ErrNotRegistered) {
		t.Fatalf("Capabilities ghost error = %v, want ErrNotRegistered", err)
	}
	if _, err := c.AdvertisesVersion("ghost", "FIDO_2_1"); !errors.Is(err, impl.ErrNotRegistered) {
		t.Fatalf("AdvertisesVersion ghost error = %v, want ErrNotRegistered", err)
	}
	if _, err := c.MaxMessageSize("ghost"); !errors.Is(err, impl.ErrNotRegistered) {
		t.Fatalf("MaxMessageSize ghost error = %v, want ErrNotRegistered", err)
	}
	if _, err := c.Select("ghost", impl.SelectionRequest{PreferredAlgorithms: []int{7}, MessageLength: 1}); !errors.Is(err, impl.ErrNotRegistered) {
		t.Fatalf("Select ghost error = %v, want ErrNotRegistered", err)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	c := newCapabilityCatalog(128)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_0", Algorithms: []int{7}, Extensions: []string{"hmac-secret"}, MaxMessageSize: 64})
	generation, err := c.Rotate("auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{-7, 8}, Extensions: []string{"largeBlobKey"}, MaxMessageSize: 96})
	if err != nil || generation != 2 {
		t.Fatalf("Rotate = %d/%v, want 2/nil", generation, err)
	}
	caps, err := c.Capabilities("auth-1")
	if err != nil || !reflect.DeepEqual(caps.Algorithms, []int{-7, 8}) || caps.Version != "FIDO_2_1" {
		t.Fatalf("capabilities after rotate = %+v/%v, want FIDO_2_1 with algorithms -7 and 8", caps, err)
	}
	if _, err := c.Rotate("ghost", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7}, MaxMessageSize: 64}); !errors.Is(err, impl.ErrNotRegistered) {
		t.Fatalf("rotate ghost error = %v, want ErrNotRegistered", err)
	}
}

func TestRotateValidatesNewCapabilities(t *testing.T) {
	c := newCapabilityCatalog(128)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7}, Extensions: []string{"hmac-secret"}, MaxMessageSize: 64})
	if _, err := c.Rotate("auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", MaxMessageSize: 64}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid rotation error = %v, want ErrInvalidRequest", err)
	}
	generation, err := c.Generation("auth-1")
	if err != nil || generation != 1 {
		t.Fatalf("generation after rejected rotation = %d/%v, want 1/nil", generation, err)
	}
	caps, err := c.Capabilities("auth-1")
	if err != nil || !reflect.DeepEqual(caps.Algorithms, []int{7}) {
		t.Fatalf("capabilities after rejected rotation = %+v/%v, want algorithm 7", caps, err)
	}
}

func TestSelectPicksFirstPreferredAvailable(t *testing.T) {
	c := newCapabilityCatalog(64)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7, -7}, Extensions: []string{"hmac-secret"}, MaxMessageSize: 64})
	selection, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{-7, 7}, MessageLength: 10})
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	if selection.Algorithm != -7 || selection.AlgorithmIndex != 1 || selection.Generation != 1 {
		t.Fatalf("selection = %+v, want algorithm -7 at index 1 in generation 1", selection)
	}
	second, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{8, 7}, MessageLength: 10})
	if err != nil || second.Algorithm != 7 || second.AlgorithmIndex != 0 {
		t.Fatalf("second selection = %+v/%v, want algorithm 7 at index 0", second, err)
	}
}

func TestSelectFollowsServerPreferenceOrder(t *testing.T) {
	c := newCapabilityCatalog(64)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7, -7, 8}, Extensions: nil, MaxMessageSize: 64})
	selection, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{8, -7}, MessageLength: 5})
	if err != nil || selection.Algorithm != 8 || selection.AlgorithmIndex != 2 {
		t.Fatalf("selection = %+v/%v, want algorithm 8 at index 2", selection, err)
	}
}

func TestSelectRejectsMissingAlgorithm(t *testing.T) {
	c := newCapabilityCatalog(64)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7}, Extensions: nil, MaxMessageSize: 64})
	if _, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{99, -8}, MessageLength: 5}); !errors.Is(err, impl.ErrAlgorithmUnavailable) {
		t.Fatalf("missing algorithm error = %v, want ErrAlgorithmUnavailable", err)
	}
}

func TestSelectRejectsEmptyPreferenceAndBadLength(t *testing.T) {
	c := newCapabilityCatalog(64)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7}, Extensions: nil, MaxMessageSize: 64})
	if _, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: nil, MessageLength: 5}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty preference error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{7}, MessageLength: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero message length error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{7}, MessageLength: -3}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative message length error = %v, want ErrInvalidRequest", err)
	}
}

func TestSelectKeepsRequiredExtensions(t *testing.T) {
	c := newCapabilityCatalog(64)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7}, Extensions: []string{"hmac-secret", "largeBlobKey"}, MaxMessageSize: 64})
	selection, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{7}, RequiredExtensions: []string{"largeBlobKey"}, MessageLength: 5})
	if err != nil || !reflect.DeepEqual(selection.Extensions, []string{"largeBlobKey"}) {
		t.Fatalf("selection extensions = %v/%v, want [largeBlobKey]", selection.Extensions, err)
	}
	plain, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{7}, MessageLength: 5})
	if err != nil || len(plain.Extensions) != 0 {
		t.Fatalf("selection without extensions = %v/%v, want an empty list", plain.Extensions, err)
	}
}

func TestMessageBudgetIsTheSmallerBound(t *testing.T) {
	c := newCapabilityCatalog(64)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7}, Extensions: nil, MaxMessageSize: 128})
	mustCapabilityRegister(t, c, "auth-2", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7}, Extensions: nil, MaxMessageSize: 32})
	if size, err := c.MaxMessageSize("auth-1"); err != nil || size != 64 {
		t.Fatalf("effective size auth-1 = %d/%v, want 64/nil", size, err)
	}
	if _, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{7}, MessageLength: 64}); err != nil {
		t.Fatalf("select at exact budget failed: %v", err)
	}
	if _, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{7}, MessageLength: 65}); !errors.Is(err, impl.ErrMessageTooLong) {
		t.Fatalf("over budget selection error = %v, want ErrMessageTooLong", err)
	}
	if size, err := c.MaxMessageSize("auth-2"); err != nil || size != 32 {
		t.Fatalf("effective size auth-2 = %d/%v, want 32/nil", size, err)
	}
	if _, err := c.Select("auth-2", impl.SelectionRequest{PreferredAlgorithms: []int{7}, MessageLength: 33}); !errors.Is(err, impl.ErrMessageTooLong) {
		t.Fatalf("auth-2 over budget error = %v, want ErrMessageTooLong", err)
	}
}

func TestValidateChecksGenerationAndIdentity(t *testing.T) {
	c := newCapabilityCatalog(64)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7}, Extensions: nil, MaxMessageSize: 64})
	selection, err := c.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{7}, MessageLength: 5})
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	if err := c.Validate(selection); err != nil {
		t.Fatalf("Validate current selection failed: %v", err)
	}
	if _, err := c.Rotate("auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{-7}, Extensions: nil, MaxMessageSize: 64}); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if err := c.Validate(selection); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("Validate old selection error = %v, want ErrGenerationMismatch", err)
	}
	if err := c.Validate(impl.Selection{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("Validate blank selection error = %v, want ErrInvalidRequest", err)
	}
	if err := c.Validate(impl.Selection{AuthenticatorID: "ghost", Generation: 1}); !errors.Is(err, impl.ErrNotRegistered) {
		t.Fatalf("Validate ghost error = %v, want ErrNotRegistered", err)
	}
}

func TestStatsCountsCatalogEntries(t *testing.T) {
	c := newCapabilityCatalog(64)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7, -7}, Extensions: []string{"hmac-secret"}, MaxMessageSize: 64})
	mustCapabilityRegister(t, c, "auth-2", impl.AuthenticatorCapabilities{Version: "FIDO_2_0", Algorithms: []int{8}, Extensions: []string{"hmac-secret", "largeBlobKey"}, MaxMessageSize: 64})
	if _, err := c.Rotate("auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7, -7}, Extensions: []string{"hmac-secret"}, MaxMessageSize: 64}); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	stats := c.Stats()
	if stats.Authenticators != 2 || stats.AlgorithmEntries != 3 || stats.ExtensionEntries != 3 || stats.MaxGeneration != 2 {
		t.Fatalf("stats = %+v, want 2 authenticators, 3 algorithms, 3 extensions and max generation 2", stats)
	}
}

func TestSnapshotRestoreKeepsCatalogGenerations(t *testing.T) {
	c := newCapabilityCatalog(64)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_0", Algorithms: []int{7}, Extensions: []string{"hmac-secret"}, MaxMessageSize: 32})
	if _, err := c.Rotate("auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{8}, Extensions: []string{"largeBlobKey"}, MaxMessageSize: 96}); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCapabilityCatalog(1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().GlobalMaxMessage != 64 {
		t.Fatalf("restored global bound = %d, want 64", restored.Config().GlobalMaxMessage)
	}
	generation, err := restored.Generation("auth-1")
	if err != nil || generation != 2 {
		t.Fatalf("restored generation = %d/%v, want 2/nil", generation, err)
	}
	caps, err := restored.Capabilities("auth-1")
	if err != nil || !reflect.DeepEqual(caps.Algorithms, []int{8}) || !reflect.DeepEqual(caps.Extensions, []string{"largeBlobKey"}) {
		t.Fatalf("restored caps = %+v/%v, want algorithms [8] and extensions [largeBlobKey]", caps, err)
	}
	next, err := restored.Rotate("auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{-7}, Extensions: nil, MaxMessageSize: 96})
	if err != nil || next != 3 {
		t.Fatalf("rotation after restore = %d/%v, want 3/nil", next, err)
	}
	selection, err := restored.Select("auth-1", impl.SelectionRequest{PreferredAlgorithms: []int{-7}, MessageLength: 10})
	if err != nil || selection.Generation != 3 {
		t.Fatalf("selection after restore = %+v/%v, want generation 3", selection, err)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	c := newCapabilityCatalog(64)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7}, Extensions: nil, MaxMessageSize: 64})
	if _, err := c.Rotate("auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{-7}, Extensions: nil, MaxMessageSize: 64}); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore([]byte("not-a-catalog-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	generation, err := c.Generation("auth-1")
	if err != nil || generation != 2 {
		t.Fatalf("generation after bad restore = %d/%v, want 2/nil", generation, err)
	}
	if err := c.Validate(impl.Selection{AuthenticatorID: "auth-1", Algorithm: -7, Generation: 2, MaxMessageSize: 64}); err != nil {
		t.Fatalf("Validate after bad restore failed: %v", err)
	}
}

func TestConfigAndSupportedVersion(t *testing.T) {
	c := newCapabilityCatalog(100)
	mustCapabilityRegister(t, c, "auth-1", impl.AuthenticatorCapabilities{Version: "FIDO_2_1", Algorithms: []int{7}, Extensions: nil, MaxMessageSize: 64})
	ok, err := c.AdvertisesVersion("auth-1", "FIDO_2_1")
	if err != nil || !ok {
		t.Fatalf("AdvertisesVersion exact = %v/%v, want true/nil", ok, err)
	}
	ok, err = c.AdvertisesVersion("auth-1", "fido_2_1")
	if err != nil || ok {
		t.Fatalf("AdvertisesVersion lowercase = %v/%v, want false/nil", ok, err)
	}
	ok, err = c.AdvertisesVersion("auth-1", "FIDO_2_0")
	if err != nil || ok {
		t.Fatalf("AdvertisesVersion other = %v/%v, want false/nil", ok, err)
	}
	if cfg := c.Config(); cfg.GlobalMaxMessage != 100 {
		t.Fatalf("Config = %+v, want global bound 100", cfg)
	}
}

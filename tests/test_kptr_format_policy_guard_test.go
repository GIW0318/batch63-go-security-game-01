package task

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	impl "gsb/batch63-go-safety-sys-13"
)

func newKptrGuard(salt string, maxSalt, maxContext, maxCalls int) *impl.KptrFormatPolicyGuard {
	return impl.NewKptrFormatPolicyGuard(salt, impl.KptrConfig{
		MaxSaltLength:    maxSalt,
		MaxContextLength: maxContext,
		MaxFormatCalls:   maxCalls,
	})
}

func kptrRequest(pointer uint64, privilege int, wantPlaintext bool, context string) impl.FormatRequest {
	return impl.FormatRequest{
		Pointer:       pointer,
		Privilege:     privilege,
		WantPlaintext: wantPlaintext,
		Context:       context,
	}
}

func TestConfigAndInitialStrength(t *testing.T) {
	g := newKptrGuard("boot-salt", 16, 32, 0)
	if cfg := g.Config(); cfg.MaxSaltLength != 16 || cfg.MaxContextLength != 32 || cfg.MaxFormatCalls != 0 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	if g.Strength() != impl.StrengthPermissive {
		t.Fatalf("Strength = %v, want permissive", g.Strength())
	}
	if g.BootSalt() != "boot-salt" {
		t.Fatalf("BootSalt = %q, want boot-salt", g.BootSalt())
	}
	if err := g.Tighten(impl.PolicyStrength(-1)); !errors.Is(err, impl.ErrInvalidStrength) {
		t.Fatalf("negative strength error = %v, want ErrInvalidStrength", err)
	}
	if err := g.Tighten(impl.PolicyStrength(9)); !errors.Is(err, impl.ErrInvalidStrength) {
		t.Fatalf("unknown strength error = %v, want ErrInvalidStrength", err)
	}
	if stats := g.Stats(); stats.Strength != impl.StrengthPermissive || stats.BootSaltLength != 9 {
		t.Fatalf("stats = %+v, want permissive with a nine byte salt", stats)
	}
}

func TestTightenOnlyRaisesStrength(t *testing.T) {
	g := newKptrGuard("salt", 16, 32, 0)
	if err := g.Tighten(impl.StrengthRestricted); err != nil {
		t.Fatalf("tighten to restricted failed: %v", err)
	}
	if err := g.Tighten(impl.StrengthStrict); err != nil {
		t.Fatalf("tighten to strict failed: %v", err)
	}
	if err := g.Tighten(impl.StrengthRestricted); !errors.Is(err, impl.ErrStrengthRelax) {
		t.Fatalf("relax error = %v, want ErrStrengthRelax", err)
	}
	if err := g.Tighten(impl.StrengthPermissive); !errors.Is(err, impl.ErrStrengthRelax) {
		t.Fatalf("relax to permissive error = %v, want ErrStrengthRelax", err)
	}
	if g.Strength() != impl.StrengthStrict {
		t.Fatalf("Strength = %v, want strict", g.Strength())
	}
	if err := g.Tighten(impl.StrengthStrict); err != nil {
		t.Fatalf("same strength tighten failed: %v", err)
	}
}

func TestModeForPlaintextNeedsPermissiveAndPrivilege(t *testing.T) {
	g := newKptrGuard("salt", 16, 32, 0)
	if mode := g.ModeFor(kptrRequest(0x1000, 1, true, "audit")); mode != impl.ModePlaintext {
		t.Fatalf("privileged mode = %q, want plaintext", mode)
	}
	if mode := g.ModeFor(kptrRequest(0x1000, 0, true, "audit")); mode != impl.ModeHashed {
		t.Fatalf("ordinary mode = %q, want hashed", mode)
	}
	if mode := g.ModeFor(kptrRequest(0x1000, 1, false, "audit")); mode != impl.ModeHashed {
		t.Fatalf("unrequested plaintext mode = %q, want hashed", mode)
	}
}

func TestFormatPlaintextIsFixedWidth(t *testing.T) {
	g := newKptrGuard("salt", 16, 32, 0)
	result, err := g.Format(kptrRequest(0xdeadbeef, 1, true, "audit"))
	if err != nil {
		t.Fatalf("Format failed: %v", err)
	}
	if result.Mode != impl.ModePlaintext {
		t.Fatalf("mode = %q, want plaintext", result.Mode)
	}
	if len(result.Rendered) != 16 {
		t.Fatalf("rendered %q has length %d, want 16", result.Rendered, len(result.Rendered))
	}
	if result.Rendered != fmt.Sprintf("%016x", uint64(0xdeadbeef)) {
		t.Fatalf("rendered = %q, want the plain pointer", result.Rendered)
	}
	stats := g.Stats()
	if stats.Formatted != 1 || stats.Plaintext != 1 || stats.Hashed != 0 || stats.Hidden != 0 {
		t.Fatalf("stats = %+v, want one plaintext render", stats)
	}
}

func TestRestrictedRequiresHigherPrivilege(t *testing.T) {
	g := newKptrGuard("salt", 16, 32, 0)
	if err := g.Tighten(impl.StrengthRestricted); err != nil {
		t.Fatalf("tighten failed: %v", err)
	}
	hashed, err := g.Format(kptrRequest(0x2000, 1, true, "audit"))
	if err != nil {
		t.Fatalf("restricted format failed: %v", err)
	}
	if hashed.Mode != impl.ModeHashed || len(hashed.Rendered) != 16 {
		t.Fatalf("restricted format = %+v, want a sixteen character hash", hashed)
	}
	if hashed.Rendered != g.HashOf(0x2000) {
		t.Fatalf("restricted hash = %q, want %q", hashed.Rendered, g.HashOf(0x2000))
	}
	plain, err := g.Format(kptrRequest(0x2000, 2, true, "audit"))
	if err != nil {
		t.Fatalf("audit level format failed: %v", err)
	}
	if plain.Mode != impl.ModePlaintext {
		t.Fatalf("audit level mode = %q, want plaintext", plain.Mode)
	}
	stats := g.Stats()
	if stats.Formatted != 2 || stats.Hashed != 1 || stats.Plaintext != 1 {
		t.Fatalf("stats = %+v, want one hash and one plaintext", stats)
	}
}

func TestStrictAlwaysHashes(t *testing.T) {
	g := newKptrGuard("salt", 16, 32, 0)
	if err := g.Tighten(impl.StrengthStrict); err != nil {
		t.Fatalf("tighten failed: %v", err)
	}
	for _, privilege := range []int{0, 1} {
		result, err := g.Format(kptrRequest(0x3000, privilege, true, "audit"))
		if err != nil {
			t.Fatalf("strict format privilege %d failed: %v", privilege, err)
		}
		if result.Mode != impl.ModeHashed {
			t.Fatalf("strict mode privilege %d = %q, want hashed", privilege, result.Mode)
		}
		if result.Rendered == fmt.Sprintf("%016x", uint64(0x3000)) {
			t.Fatalf("strict format leaked the pointer at privilege %d", privilege)
		}
	}
	stats := g.Stats()
	if stats.Hashed != 2 || stats.Plaintext != 0 {
		t.Fatalf("stats = %+v, want two hashed renders", stats)
	}
}

func TestFormatHashIsStable(t *testing.T) {
	g := newKptrGuard("salt", 16, 32, 0)
	first, err := g.Format(kptrRequest(0x1234, 0, false, "audit"))
	if err != nil {
		t.Fatalf("first format failed: %v", err)
	}
	second, err := g.Format(kptrRequest(0x1234, 0, false, "audit"))
	if err != nil {
		t.Fatalf("second format failed: %v", err)
	}
	if first.Mode != impl.ModeHashed || second.Mode != impl.ModeHashed {
		t.Fatalf("modes = %q/%q, want hashed", first.Mode, second.Mode)
	}
	if first.Rendered != second.Rendered {
		t.Fatalf("hash changed between calls: %q vs %q", first.Rendered, second.Rendered)
	}
	if first.Rendered != g.HashOf(0x1234) {
		t.Fatalf("HashOf = %q, want %q", g.HashOf(0x1234), first.Rendered)
	}
	if len(first.Rendered) != 16 {
		t.Fatalf("hash length = %d, want 16", len(first.Rendered))
	}
}

func TestBootSaltTruncation(t *testing.T) {
	g := newKptrGuard("abcdefgh", 4, 32, 0)
	if g.BootSalt() != "abcd" {
		t.Fatalf("BootSalt = %q, want abcd", g.BootSalt())
	}
	if stats := g.Stats(); stats.BootSaltLength != 4 {
		t.Fatalf("salt length = %d, want 4", stats.BootSaltLength)
	}
	unbounded := newKptrGuard("abcdefgh", 0, 32, 0)
	if unbounded.BootSalt() != "abcdefgh" {
		t.Fatalf("unbounded BootSalt = %q, want the full salt", unbounded.BootSalt())
	}
}

func TestDifferentSaltsProduceDifferentHashes(t *testing.T) {
	first := newKptrGuard("salt-one", 16, 32, 0)
	second := newKptrGuard("salt-two", 16, 32, 0)
	left := first.HashOf(0xabc)
	right := second.HashOf(0xabc)
	if left == "" || right == "" {
		t.Fatalf("hash values are empty: %q/%q", left, right)
	}
	if len(left) != 16 || len(right) != 16 {
		t.Fatalf("hash lengths = %d/%d, want 16", len(left), len(right))
	}
	if left == right {
		t.Fatalf("two boots produced the same hash %q", left)
	}
}

func TestHideOverridesPlaintext(t *testing.T) {
	g := newKptrGuard("salt", 16, 32, 0)
	if err := g.Hide(0x10); err != nil {
		t.Fatalf("Hide failed: %v", err)
	}
	if !g.IsHidden(0x10) || g.IsHidden(0x11) {
		t.Fatalf("IsHidden = %v/%v, want only 0x10", g.IsHidden(0x10), g.IsHidden(0x11))
	}
	result, err := g.Format(kptrRequest(0x10, 2, true, "audit"))
	if err != nil {
		t.Fatalf("hidden format failed: %v", err)
	}
	if result.Mode != impl.ModeHidden {
		t.Fatalf("mode = %q, want hidden", result.Mode)
	}
	if len(result.Rendered) != 16 {
		t.Fatalf("hidden rendering length = %d, want 16", len(result.Rendered))
	}
	if result.Rendered == fmt.Sprintf("%016x", uint64(0x10)) {
		t.Fatal("hidden rendering leaked the pointer")
	}
	if err := g.Hide(0x10); err != nil {
		t.Fatalf("second Hide failed: %v", err)
	}
	stats := g.Stats()
	if stats.HiddenMarks != 1 || stats.Hidden != 1 || stats.Plaintext != 0 {
		t.Fatalf("stats = %+v, want one hidden mark and one hidden render", stats)
	}
}

func TestFormatCallBudgetReturnsHidden(t *testing.T) {
	g := newKptrGuard("salt", 16, 32, 2)
	for i := 0; i < 2; i++ {
		result, err := g.Format(kptrRequest(0x777, 0, false, "audit"))
		if err != nil {
			t.Fatalf("format %d failed: %v", i, err)
		}
		if result.Mode != impl.ModeHashed {
			t.Fatalf("format %d mode = %q, want hashed", i, result.Mode)
		}
	}
	for i := 0; i < 2; i++ {
		result, err := g.Format(kptrRequest(0x777, 0, false, "audit"))
		if err != nil {
			t.Fatalf("refused format %d returned an error: %v", i, err)
		}
		if result.Mode != impl.ModeHidden || len(result.Rendered) != 16 {
			t.Fatalf("refused format %d = %+v, want a hidden placeholder", i, result)
		}
	}
	stats := g.Stats()
	if stats.Formatted != 2 || stats.Refused != 2 || stats.Hidden != 2 {
		t.Fatalf("stats = %+v, want two formatted and two refused renders", stats)
	}
}

func TestFormatValidatesRequest(t *testing.T) {
	g := newKptrGuard("salt", 16, 8, 0)
	for _, req := range []impl.FormatRequest{
		kptrRequest(0x1, 1, true, ""),
		kptrRequest(0x1, -1, true, "audit"),
		kptrRequest(0x1, 1, true, strings.Repeat("c", 9)),
	} {
		result, err := g.Format(req)
		if !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Format(%+v) error = %v, want ErrInvalidRequest", req, err)
		}
		if result.Mode != impl.ModeHidden || len(result.Rendered) != 16 {
			t.Fatalf("invalid request result = %+v, want a fixed width hidden placeholder", result)
		}
	}
	if stats := g.Stats(); stats.Formatted != 0 {
		t.Fatalf("formatted = %d, want 0", stats.Formatted)
	}
}

func TestHashOfDoesNotConsumeBudget(t *testing.T) {
	g := newKptrGuard("salt", 16, 32, 1)
	if left, right := g.HashOf(0x55), g.HashOf(0x66); left == "" || right == "" || left == right {
		t.Fatalf("HashOf values = %q/%q, want two non empty distinct hashes", left, right)
	}
	result, err := g.Format(kptrRequest(0x77, 0, false, "audit"))
	if err != nil || result.Mode != impl.ModeHashed {
		t.Fatalf("first format = %+v/%v, want hashed", result, err)
	}
	exhausted, err := g.Format(kptrRequest(0x77, 0, false, "audit"))
	if err != nil || exhausted.Mode != impl.ModeHidden {
		t.Fatalf("second format = %+v/%v, want hidden", exhausted, err)
	}
	if stats := g.Stats(); stats.Formatted != 1 || stats.Refused != 1 {
		t.Fatalf("stats = %+v, want one formatted and one refused", stats)
	}
}

func TestSnapshotRestorePreservesGuard(t *testing.T) {
	g := newKptrGuard("boot-salt", 16, 32, 0)
	if err := g.Tighten(impl.StrengthRestricted); err != nil {
		t.Fatalf("tighten failed: %v", err)
	}
	if err := g.Hide(0x99); err != nil {
		t.Fatalf("Hide failed: %v", err)
	}
	if _, err := g.Format(kptrRequest(0x99, 0, false, "audit")); err != nil {
		t.Fatalf("hidden format failed: %v", err)
	}
	if _, err := g.Format(kptrRequest(0x42, 2, true, "audit")); err != nil {
		t.Fatalf("plaintext format failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newKptrGuard("other-salt", 1, 1, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.BootSalt() != g.BootSalt() {
		t.Fatalf("restored salt = %q, want %q", restored.BootSalt(), g.BootSalt())
	}
	if restored.Strength() != impl.StrengthRestricted {
		t.Fatalf("restored strength = %v, want restricted", restored.Strength())
	}
	if !restored.IsHidden(0x99) {
		t.Fatal("restored guard lost the hidden pointer")
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	hidden, err := restored.Format(kptrRequest(0x99, 2, true, "audit"))
	if err != nil || hidden.Mode != impl.ModeHidden {
		t.Fatalf("restored hidden format = %+v/%v, want hidden", hidden, err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newKptrGuard("boot-salt", 16, 32, 0)
	if err := g.Hide(0x11); err != nil {
		t.Fatalf("Hide failed: %v", err)
	}
	if _, err := g.Format(kptrRequest(0x22, 0, false, "audit")); err != nil {
		t.Fatalf("format failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	before := g.Stats()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := g.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", after, before)
	}
	strict := newKptrGuard("boot-salt", 16, 32, 0)
	if err := strict.Tighten(impl.StrengthStrict); err != nil {
		t.Fatalf("tighten failed: %v", err)
	}
	if err := strict.Restore(data); !errors.Is(err, impl.ErrStrengthRelax) {
		t.Fatalf("regressing restore error = %v, want ErrStrengthRelax", err)
	}
	if strict.Strength() != impl.StrengthStrict {
		t.Fatalf("strength after regressing restore = %v, want strict", strict.Strength())
	}
}

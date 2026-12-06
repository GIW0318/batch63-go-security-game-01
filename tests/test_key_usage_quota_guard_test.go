package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-other-02"
)

func newKeyGuard(cfg impl.KeyQuotaConfig) *impl.KeyUsageQuotaGuard {
	return impl.NewKeyUsageQuotaGuard(cfg)
}

func issueKey(t *testing.T, g *impl.KeyUsageQuotaGuard, spec impl.KeySpec) impl.KeyStatus {
	t.Helper()
	status, err := g.Issue(spec)
	if err != nil {
		t.Fatalf("Issue(%q) failed: %v", spec.KeyID, err)
	}
	return status
}

func useKey(t *testing.T, g *impl.KeyUsageQuotaGuard, req impl.UseRequest) impl.UseDecision {
	t.Helper()
	decision, err := g.Use(req)
	if err != nil {
		t.Fatalf("Use(%q, %q) failed: %v", req.KeyID, req.Purpose, err)
	}
	return decision
}

func mustKeyStatus(t *testing.T, g *impl.KeyUsageQuotaGuard, keyID string) impl.KeyStatus {
	t.Helper()
	status, err := g.Status(keyID)
	if err != nil {
		t.Fatalf("Status(%q) failed: %v", keyID, err)
	}
	return status
}

func mustKeyAudit(t *testing.T, g *impl.KeyUsageQuotaGuard, keyID string) []impl.KeyAuditEntry {
	t.Helper()
	entries, err := g.Audit(keyID)
	if err != nil {
		t.Fatalf("Audit(%q) failed: %v", keyID, err)
	}
	return entries
}

func hasPurpose(purposes []string, want string) bool {
	for _, p := range purposes {
		if p == want {
			return true
		}
	}
	return false
}

func TestIssueValidatesSpec(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 2, MaxQuota: 10, MaxHistoryEntries: 5})
	bad := []impl.KeySpec{
		{KeyID: " ", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 1},
		{KeyID: "k1", Purposes: nil, Algorithm: "hmac", Quota: 1},
		{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "", Quota: 1},
		{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 0},
		{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 11},
		{KeyID: "k1", Purposes: []string{"sign", "sign"}, Algorithm: "hmac", Quota: 1},
		{KeyID: "k1", Purposes: []string{"sign", "verify", "audit"}, Algorithm: "hmac", Quota: 1},
	}
	for i, spec := range bad {
		if _, err := g.Issue(spec); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Issue case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 5})
	if _, err := g.Issue(impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 5}); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate issue error = %v, want ErrKeyExists", err)
	}
}

func TestIssueReturnsActiveStatus(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 4, MaxQuota: 20, MaxHistoryEntries: 5})
	status := issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign", "verify"}, Algorithm: "hmac", Quota: 5})
	if status.State != "active" || status.Used != 0 || status.Remaining != 5 || status.Quota != 5 || status.Generation != 1 {
		t.Fatalf("status = %+v, want an active key with five remaining calls", status)
	}
	if len(status.Purposes) != 2 || !hasPurpose(status.Purposes, "sign") || !hasPurpose(status.Purposes, "verify") {
		t.Fatalf("purposes = %+v, want sign and verify", status.Purposes)
	}
	got := mustKeyStatus(t, g, "k1")
	if got.Algorithm != "hmac" || got.KeyID != "k1" || got.Used != 0 {
		t.Fatalf("Status = %+v, want the issued key", got)
	}
	stats := g.Stats()
	if stats.Keys != 1 || stats.Active != 1 || stats.Used != 0 {
		t.Fatalf("stats = %+v, want one active key with no use", stats)
	}
}

func TestUseAllowedDeductsQuota(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 2, MaxQuota: 10, MaxHistoryEntries: 10})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 5})
	first := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 2})
	if !first.Allowed || first.Reason != "ok" || first.Remaining != 3 || first.Consumed != 2 {
		t.Fatalf("first decision = %+v, want two units consumed and three remaining", first)
	}
	second := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
	if !second.Allowed || second.Remaining != 2 || second.Consumed != 3 {
		t.Fatalf("second decision = %+v, want three units consumed and two remaining", second)
	}
	status := mustKeyStatus(t, g, "k1")
	if status.Used != 3 || status.Remaining != 2 || status.State != "active" {
		t.Fatalf("status = %+v, want three used and two remaining", status)
	}
	if stats := g.Stats(); stats.Used != 3 {
		t.Fatalf("stats used = %d, want 3", stats.Used)
	}
}

func TestUsePurposeMismatchDeniedNoDeduction(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 2, MaxQuota: 10, MaxHistoryEntries: 10})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 4})
	decision := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "verify", Algorithm: "hmac", Units: 1})
	if decision.Allowed || decision.Reason != "purpose" || decision.Remaining != 4 || decision.Consumed != 0 {
		t.Fatalf("decision = %+v, want a purpose denial without deduction", decision)
	}
	if status := mustKeyStatus(t, g, "k1"); status.Used != 0 || status.Remaining != 4 {
		t.Fatalf("status = %+v, want the full quota intact", status)
	}
}

func TestUseAlgorithmMismatchDeniedNoDeduction(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 2, MaxQuota: 10, MaxHistoryEntries: 10})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 4})
	decision := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "rsa", Units: 1})
	if decision.Allowed || decision.Reason != "algorithm" || decision.Remaining != 4 || decision.Consumed != 0 {
		t.Fatalf("decision = %+v, want an algorithm denial without deduction", decision)
	}
	if _, err := g.Use(impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero units error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Use(impl.UseRequest{KeyID: "k1", Purpose: " ", Algorithm: "hmac", Units: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank purpose error = %v, want ErrInvalidRequest", err)
	}
}

func TestUseUnitsBeyondRemainingDenied(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 2, MaxQuota: 10, MaxHistoryEntries: 10})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 3})
	decision := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 4})
	if decision.Allowed || decision.Reason != "quota" || decision.Remaining != 3 || decision.Consumed != 0 {
		t.Fatalf("decision = %+v, want a quota denial without a partial deduction", decision)
	}
	status := mustKeyStatus(t, g, "k1")
	if status.Used != 0 || status.Remaining != 3 || status.State != "active" {
		t.Fatalf("status = %+v, want the full quota intact", status)
	}
}

func TestUseExhaustsAndHardStops(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 2, MaxQuota: 10, MaxHistoryEntries: 10})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 2})
	decision := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 2})
	if !decision.Allowed || decision.Remaining != 0 || decision.Consumed != 2 {
		t.Fatalf("decision = %+v, want the quota fully consumed", decision)
	}
	status := mustKeyStatus(t, g, "k1")
	if status.State != "exhausted" || status.Used != 2 || status.Remaining != 0 {
		t.Fatalf("status = %+v, want an exhausted key", status)
	}
	blocked := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
	if blocked.Allowed || blocked.Reason != "quota" || blocked.Remaining != 0 || blocked.Consumed != 2 {
		t.Fatalf("blocked decision = %+v, want a hard stop", blocked)
	}
}

func TestExhaustedCannotBypassWithAnotherPurpose(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 3, MaxQuota: 10, MaxHistoryEntries: 10})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign", "verify"}, Algorithm: "hmac", Quota: 1})
	first := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
	if !first.Allowed {
		t.Fatalf("first decision = %+v, want an allowed use", first)
	}
	second := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "verify", Algorithm: "hmac", Units: 1})
	if second.Allowed || second.Reason != "quota" || second.Remaining != 0 {
		t.Fatalf("second decision = %+v, want a quota denial for the other purpose", second)
	}
	if status := mustKeyStatus(t, g, "k1"); status.Used != 1 || status.State != "exhausted" {
		t.Fatalf("status = %+v, want one used unit and an exhausted key", status)
	}
}

func TestExtendReissuesAndReadsOnlyOld(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 4, MaxQuota: 20, MaxHistoryEntries: 10})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 2})
	useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
	next, err := g.Extend("k1", impl.KeySpec{KeyID: "k2", Purposes: []string{"sign", "verify"}, Algorithm: "hmac", Quota: 3})
	if err != nil {
		t.Fatalf("Extend failed: %v", err)
	}
	if next.KeyID != "k2" || next.State != "active" || next.Generation != 2 || next.Used != 0 || next.Remaining != 3 {
		t.Fatalf("new status = %+v, want a fresh generation 2 key", next)
	}
	if len(next.Purposes) != 2 || !hasPurpose(next.Purposes, "verify") {
		t.Fatalf("new purposes = %+v, want sign and verify", next.Purposes)
	}
	old := mustKeyStatus(t, g, "k1")
	if old.State != "readonly" || old.Used != 1 || old.Remaining != 1 {
		t.Fatalf("old status = %+v, want a read-only key with its counter", old)
	}
	blocked := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
	if blocked.Allowed || blocked.Reason != "readonly" || blocked.Consumed != 1 {
		t.Fatalf("old key decision = %+v, want a read-only denial", blocked)
	}
	if decision := useKey(t, g, impl.UseRequest{KeyID: "k2", Purpose: "verify", Algorithm: "hmac", Units: 1}); !decision.Allowed {
		t.Fatalf("new key decision = %+v, want an allowed use", decision)
	}
	stats := g.Stats()
	if stats.Keys != 2 || stats.Active != 1 || stats.ReadOnly != 1 {
		t.Fatalf("stats = %+v, want one active and one read-only key", stats)
	}
}

func TestExtendRequiresSupersetAndSameAlgorithm(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 4, MaxQuota: 20, MaxHistoryEntries: 10})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign", "verify"}, Algorithm: "hmac", Quota: 2})
	if _, err := g.Extend("k1", impl.KeySpec{KeyID: "k2", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 2}); !errors.Is(err, impl.ErrInvalidExtension) {
		t.Fatalf("missing purpose error = %v, want ErrInvalidExtension", err)
	}
	if _, err := g.Extend("k1", impl.KeySpec{KeyID: "k2", Purposes: []string{"sign", "verify"}, Algorithm: "rsa", Quota: 2}); !errors.Is(err, impl.ErrInvalidExtension) {
		t.Fatalf("algorithm change error = %v, want ErrInvalidExtension", err)
	}
	if _, err := g.Extend("k-missing", impl.KeySpec{KeyID: "k2", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 2}); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown old key error = %v, want ErrKeyNotFound", err)
	}
	if _, err := g.Extend("k1", impl.KeySpec{KeyID: "k3", Purposes: nil, Algorithm: "hmac", Quota: 2}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty purpose error = %v, want ErrInvalidRequest", err)
	}
	issueKey(t, g, impl.KeySpec{KeyID: "k2", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 2})
	if _, err := g.Extend("k1", impl.KeySpec{KeyID: "k2", Purposes: []string{"sign", "verify"}, Algorithm: "hmac", Quota: 2}); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate new key error = %v, want ErrKeyExists", err)
	}
	if status := mustKeyStatus(t, g, "k1"); status.State != "active" {
		t.Fatalf("old key after failed extensions = %+v, want active", status)
	}
}

func TestAuditRecordsAllowedAndDenied(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 2, MaxQuota: 10, MaxHistoryEntries: 10})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 2})
	useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
	useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "verify", Algorithm: "hmac", Units: 1})
	useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
	entries := mustKeyAudit(t, g, "k1")
	if len(entries) != 3 {
		t.Fatalf("audit entries = %d, want 3", len(entries))
	}
	wantAllowed := []bool{true, false, true}
	wantReason := []string{"ok", "purpose", "ok"}
	for i, entry := range entries {
		if entry.Seq != i+1 || entry.Allowed != wantAllowed[i] || entry.Reason != wantReason[i] {
			t.Fatalf("entry %d = %+v, want seq %d allowed %v reason %q", i, entry, i+1, wantAllowed[i], wantReason[i])
		}
	}
	if entries[1].Units != 1 || entries[1].Purpose != "verify" {
		t.Fatalf("denied entry = %+v, want the verify attempt", entries[1])
	}
	if _, err := g.Audit("k-missing"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown audit error = %v, want ErrKeyNotFound", err)
	}
}

func TestAuditHistoryCapped(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 2, MaxQuota: 10, MaxHistoryEntries: 2})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 10})
	for i := 0; i < 4; i++ {
		if decision := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1}); !decision.Allowed {
			t.Fatalf("use %d = %+v, want an allowed use", i, decision)
		}
	}
	entries := mustKeyAudit(t, g, "k1")
	if len(entries) != 2 {
		t.Fatalf("audit entries = %d, want the cap of 2", len(entries))
	}
	if entries[0].Seq != 3 || entries[1].Seq != 4 {
		t.Fatalf("kept sequence = %d/%d, want the latest two entries", entries[0].Seq, entries[1].Seq)
	}
	if stats := g.Stats(); stats.Used != 4 {
		t.Fatalf("stats used = %d, want 4", stats.Used)
	}
}

func TestRetireBlocksUseAndStats(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 2, MaxQuota: 10, MaxHistoryEntries: 10})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 2})
	useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
	if err := g.Retire("k1"); err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	decision := useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
	if decision.Allowed || decision.Reason != "retired" || decision.Consumed != 1 {
		t.Fatalf("decision = %+v, want a retired denial", decision)
	}
	status := mustKeyStatus(t, g, "k1")
	if status.State != "retired" || status.Used != 1 || status.Remaining != 1 {
		t.Fatalf("status = %+v, want a retired key with its counter", status)
	}
	if err := g.Retire("k1"); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("second Retire error = %v, want ErrKeyRetired", err)
	}
	if err := g.Retire("k-missing"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown Retire error = %v, want ErrKeyNotFound", err)
	}
	stats := g.Stats()
	if stats.Retired != 1 || stats.Active != 0 || stats.Used != 1 {
		t.Fatalf("stats = %+v, want one retired key with one used unit", stats)
	}
}

func TestConcurrentUseNeverExceedsQuota(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 2, MaxQuota: 20, MaxHistoryEntries: 50})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 10})
	const workers = 32
	var wg sync.WaitGroup
	decisions := make(chan impl.UseDecision, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := g.Use(impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
			decisions <- decision
			errs <- err
		}()
	}
	wg.Wait()
	close(decisions)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Use failed: %v", err)
		}
	}
	allowed := 0
	for decision := range decisions {
		if decision.Allowed {
			allowed++
		}
	}
	if allowed != 10 {
		t.Fatalf("allowed uses = %d, want exactly the quota of 10", allowed)
	}
	status := mustKeyStatus(t, g, "k1")
	if status.Used != 10 || status.Remaining != 0 || status.State != "exhausted" {
		t.Fatalf("status = %+v, want a fully consumed exhausted key", status)
	}
}

func TestSnapshotRestorePreservesConsumedQuota(t *testing.T) {
	g := newKeyGuard(impl.KeyQuotaConfig{MaxPurposesPerKey: 4, MaxQuota: 20, MaxHistoryEntries: 10})
	issueKey(t, g, impl.KeySpec{KeyID: "k1", Purposes: []string{"sign", "verify"}, Algorithm: "hmac", Quota: 5})
	useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 2})
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	useKey(t, g, impl.UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
	restored := impl.NewKeyUsageQuotaGuard(impl.KeyQuotaConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	status := mustKeyStatus(t, restored, "k1")
	if status.Used != 2 || status.Remaining != 3 || status.State != "active" {
		t.Fatalf("restored status = %+v, want two used and three remaining", status)
	}
	if len(status.Purposes) != 2 || !hasPurpose(status.Purposes, "verify") {
		t.Fatalf("restored purposes = %+v, want sign and verify", status.Purposes)
	}
	if stats := restored.Stats(); stats.Used != 2 {
		t.Fatalf("restored stats used = %d, want 2", stats.Used)
	}
	if len(mustKeyAudit(t, restored, "k1")) != 1 {
		t.Fatalf("restored audit = %d, want the one entry stored in the snapshot", len(mustKeyAudit(t, restored, "k1")))
	}
	if err := restored.Restore([]byte("broken-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad Restore error = %v, want ErrBadSnapshot", err)
	}
	if status := mustKeyStatus(t, restored, "k1"); status.Used != 2 {
		t.Fatalf("status after bad restore = %+v, want two used units", status)
	}
	last := useKey(t, restored, impl.UseRequest{KeyID: "k1", Purpose: "verify", Algorithm: "hmac", Units: 3})
	if !last.Allowed || last.Remaining != 0 {
		t.Fatalf("final decision = %+v, want the remaining three units", last)
	}
	if status := mustKeyStatus(t, restored, "k1"); status.State != "exhausted" {
		t.Fatalf("final status = %+v, want exhausted", status)
	}
}

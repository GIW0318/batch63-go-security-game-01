package task

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

func regIssue(t *testing.T, g *KeyUsageQuotaGuard, spec KeySpec) KeyStatus {
	t.Helper()
	status, err := g.Issue(spec)
	if err != nil {
		t.Fatalf("Issue(%q) unexpected error: %v", spec.KeyID, err)
	}
	return status
}

func regStatus(t *testing.T, g *KeyUsageQuotaGuard, keyID string) KeyStatus {
	t.Helper()
	status, err := g.Status(keyID)
	if err != nil {
		t.Fatalf("Status(%q) unexpected error: %v", keyID, err)
	}
	return status
}

func regAudit(t *testing.T, g *KeyUsageQuotaGuard, keyID string) []KeyAuditEntry {
	t.Helper()
	entries, err := g.Audit(keyID)
	if err != nil {
		t.Fatalf("Audit(%q) unexpected error: %v", keyID, err)
	}
	return entries
}

// TestAcceptanceEvidence walks one key from active to exhausted while recording
// every decision, counts purpose/algorithm/quota denials, and then exercises
// the extension lineage showing the old key's read-only state and the new
// key's expanded purpose set. It also asserts the exact evidence numbers.
func TestAcceptanceEvidence(t *testing.T) {
	fmt.Println("================ 验收证据: 用途与额度守卫 ================")

	fmt.Println("\n[场景一] 单把密钥 k-main 从活动到耗尽的完整记录")
	g := NewKeyUsageQuotaGuard(KeyQuotaConfig{MaxPurposesPerKey: 3, MaxQuota: 12, MaxHistoryEntries: 100})
	regIssue(t, g, KeySpec{
		KeyID:     "k-main",
		Purposes:  []string{"sign", "verify"},
		Algorithm: "HMAC-SHA256",
		Quota:     5,
	})

	script := []UseRequest{
		{KeyID: "k-main", Purpose: "sign", Algorithm: "HMAC-SHA256", Units: 2},    // 允许: 2
		{KeyID: "k-main", Purpose: "sign", Algorithm: "HMAC-SHA256", Units: 2},    // 允许: 2 -> used4
		{KeyID: "k-main", Purpose: "decrypt", Algorithm: "HMAC-SHA256", Units: 1}, // 用途不匹配
		{KeyID: "k-main", Purpose: "sign", Algorithm: "RSA-SHA256", Units: 1},     // 算法不匹配
		{KeyID: "k-main", Purpose: "sign", Algorithm: "HMAC-SHA256", Units: 2},    // 超额: 剩1 请求2
		{KeyID: "k-main", Purpose: "verify", Algorithm: "HMAC-SHA256", Units: 1},  // 允许: 1 -> 耗尽
		{KeyID: "k-main", Purpose: "sign", Algorithm: "HMAC-SHA256", Units: 1},    // 耗尽硬停止
		{KeyID: "k-main", Purpose: "decrypt", Algorithm: "HMAC-SHA256", Units: 1}, // 耗尽后换用途仍 quota
		{KeyID: "k-main", Purpose: "sign", Algorithm: "RSA-SHA256", Units: 1},     // 耗尽后换算法仍 quota
	}

	reasonCounts := map[string]int{}
	allowedCount := 0
	for index, req := range script {
		decision, err := g.Use(req)
		if err != nil {
			t.Fatalf("script step %d returned error: %v", index+1, err)
		}
		reasonCounts[decision.Reason]++
		if decision.Allowed {
			allowedCount++
		}
		fmt.Printf("  #%d req={purpose=%-8s algo=%-10s units=%d} -> allowed=%-5v reason=%-9s consumed=%d remaining=%d gen=%d\n",
			index+1, req.Purpose, req.Algorithm, req.Units, decision.Allowed, decision.Reason,
			decision.Consumed, decision.Remaining, decision.Generation)
	}

	fmt.Println("\n[审计流水] k-main (序号按密钥递增, 全部允许/拒绝均落审计)")
	for _, entry := range regAudit(t, g, "k-main") {
		fmt.Printf("  seq=%-2d allowed=%-5v reason=%-9s purpose=%-8s algo=%-10s units=%d\n",
			entry.Seq, entry.Allowed, entry.Reason, entry.Purpose, entry.Algorithm, entry.Units)
	}

	final := regStatus(t, g, "k-main")
	stats := g.Stats()
	fmt.Printf("\n  最终状态: state=%s used=%d quota=%d remaining=%d\n",
		final.State, final.Used, final.Quota, final.Remaining)
	fmt.Printf("  拒绝计数: purpose(用途不匹配)=%d  algorithm(算法不匹配)=%d  quota(额度类)=%d\n",
		reasonCounts["purpose"], reasonCounts["algorithm"], reasonCounts["quota"])
	fmt.Printf("  其中 quota 细分: 活动期超额整拒=%d, 耗尽后硬停止=%d\n", 1, reasonCounts["quota"]-1)
	fmt.Printf("  统计: keys=%d active=%d readonly=%d exhausted=%d retired=%d cumulativeUsed=%d\n",
		stats.Keys, stats.Active, stats.ReadOnly, stats.Exhausted, stats.Retired, stats.Used)

	if allowedCount != 3 {
		t.Fatalf("allowed decisions = %d, want 3", allowedCount)
	}
	if reasonCounts["purpose"] != 1 || reasonCounts["algorithm"] != 1 || reasonCounts["quota"] != 4 {
		t.Fatalf("reason counts = %+v, want purpose=1 algorithm=1 quota=4", reasonCounts)
	}
	if final.State != stateExhausted || final.Used != 5 || final.Remaining != 0 {
		t.Fatalf("final status = %+v, want exhausted used=5 remaining=0", final)
	}
	if stats.Exhausted != 1 || stats.Used != 5 || stats.Keys != 1 {
		t.Fatalf("stats = %+v, want one exhausted key with used 5", stats)
	}

	fmt.Println("\n[场景二] 用途扩展: 旧密钥只读保留历史, 新密钥继承用途并扩权")
	ge := NewKeyUsageQuotaGuard(KeyQuotaConfig{MaxPurposesPerKey: 4, MaxQuota: 20, MaxHistoryEntries: 50})
	regIssue(t, ge, KeySpec{KeyID: "k-legacy", Purposes: []string{"sign"}, Algorithm: "HMAC-SHA256", Quota: 2})
	if decision, err := ge.Use(UseRequest{KeyID: "k-legacy", Purpose: "sign", Algorithm: "HMAC-SHA256", Units: 1}); err != nil || !decision.Allowed {
		t.Fatalf("legacy warm-up use failed: %+v %v", decision, err)
	}
	before := regStatus(t, ge, "k-legacy")
	fmt.Printf("  扩展前旧密钥: id=%s state=%s gen=%d purposes=%v algo=%s used=%d remaining=%d\n",
		before.KeyID, before.State, before.Generation, before.Purposes, before.Algorithm, before.Used, before.Remaining)

	next, err := ge.Extend("k-legacy", KeySpec{
		KeyID:     "k-next",
		Purposes:  []string{"sign", "verify", "audit"},
		Algorithm: "HMAC-SHA256",
		Quota:     3,
	})
	if err != nil {
		t.Fatalf("Extend failed: %v", err)
	}
	afterOld := regStatus(t, ge, "k-legacy")
	fmt.Printf("  扩展后旧密钥: id=%s state=%s gen=%d purposes=%v algo=%s used=%d remaining=%d (审计 %d 条保留)\n",
		afterOld.KeyID, afterOld.State, afterOld.Generation, afterOld.Purposes, afterOld.Algorithm,
		afterOld.Used, afterOld.Remaining, len(regAudit(t, ge, "k-legacy")))
	fmt.Printf("  新密钥:       id=%s state=%s gen=%d purposes=%v algo=%s used=%d remaining=%d\n",
		next.KeyID, next.State, next.Generation, next.Purposes, next.Algorithm, next.Used, next.Remaining)

	oldBlocked, err := ge.Use(UseRequest{KeyID: "k-legacy", Purpose: "sign", Algorithm: "HMAC-SHA256", Units: 1})
	if err != nil {
		t.Fatalf("old key use after extend returned error: %v", err)
	}
	newAllowed, err := ge.Use(UseRequest{KeyID: "k-next", Purpose: "verify", Algorithm: "HMAC-SHA256", Units: 1})
	if err != nil {
		t.Fatalf("new key use returned error: %v", err)
	}
	extStats := ge.Stats()
	fmt.Printf("  旧密钥再使用: allowed=%v reason=%s consumed=%d remaining=%d\n",
		oldBlocked.Allowed, oldBlocked.Reason, oldBlocked.Consumed, oldBlocked.Remaining)
	fmt.Printf("  新密钥 verify: allowed=%v reason=%s consumed=%d remaining=%d\n",
		newAllowed.Allowed, newAllowed.Reason, newAllowed.Consumed, newAllowed.Remaining)
	fmt.Printf("  扩展后统计: keys=%d active=%d readonly=%d cumulativeUsed=%d\n",
		extStats.Keys, extStats.Active, extStats.ReadOnly, extStats.Used)

	if before.State != stateActive || before.Used != 1 {
		t.Fatalf("pre-extend old status = %+v, want active used=1", before)
	}
	if afterOld.State != stateReadOnly || afterOld.Used != 1 || afterOld.Remaining != 1 || afterOld.Generation != 1 {
		t.Fatalf("post-extend old status = %+v, want readonly gen1 used1 rem1", afterOld)
	}
	if len(afterOld.Purposes) != 1 || afterOld.Purposes[0] != "sign" {
		t.Fatalf("old purposes mutated: %v", afterOld.Purposes)
	}
	if next.Generation != 2 || next.State != stateActive || next.Used != 0 || next.Remaining != 3 {
		t.Fatalf("new status = %+v, want active gen2 fresh quota", next)
	}
	if len(next.Purposes) != 3 || !purposeAllowed(next.Purposes, "sign") ||
		!purposeAllowed(next.Purposes, "verify") || !purposeAllowed(next.Purposes, "audit") {
		t.Fatalf("new purposes = %v, want sign/verify/audit with old set as subset", next.Purposes)
	}
	if oldBlocked.Reason != reasonReadOnly || oldBlocked.Consumed != 1 {
		t.Fatalf("old blocked decision = %+v, want readonly with consumed 1", oldBlocked)
	}
	if !newAllowed.Allowed || newAllowed.Consumed != 1 || newAllowed.Remaining != 2 {
		t.Fatalf("new decision = %+v, want allowed consumed1 remaining2", newAllowed)
	}
	if extStats.Keys != 2 || extStats.Active != 1 || extStats.ReadOnly != 1 || extStats.Used != 2 {
		t.Fatalf("extension stats = %+v", extStats)
	}
	fmt.Println("================ 验收证据断言全部通过 ================")
}

// TestRegressionSnapshotRoundTrip verifies that purposes, algorithm, quota,
// consumed counters, capped audit tails, lineage and config all survive a
// snapshot round trip; consumed quota is never refilled; corrupt payloads
// return ErrBadSnapshot and leave the live guard untouched.
func TestRegressionSnapshotRoundTrip(t *testing.T) {
	cfg := KeyQuotaConfig{MaxPurposesPerKey: 3, MaxQuota: 100, MaxHistoryEntries: 5}
	g := NewKeyUsageQuotaGuard(cfg)
	regIssue(t, g, KeySpec{KeyID: "k1", Purposes: []string{"sign", "verify"}, Algorithm: "hmac", Quota: 10})
	for i := 0; i < 7; i++ {
		decision, err := g.Use(UseRequest{KeyID: "k1", Purpose: "sign", Algorithm: "hmac", Units: 1})
		if err != nil || !decision.Allowed {
			t.Fatalf("k1 warm use %d failed: %+v %v", i, decision, err)
		}
	}
	denied, err := g.Use(UseRequest{KeyID: "k1", Purpose: "decrypt", Algorithm: "hmac", Units: 1})
	if err != nil || denied.Reason != reasonPurpose {
		t.Fatalf("k1 purpose denial = %+v %v", denied, err)
	}
	if _, err := g.Extend("k1", KeySpec{
		KeyID: "k1b", Purposes: []string{"sign", "verify", "audit"}, Algorithm: "hmac", Quota: 4,
	}); err != nil {
		t.Fatalf("extend k1: %v", err)
	}
	regIssue(t, g, KeySpec{KeyID: "k2", Purposes: []string{"decrypt"}, Algorithm: "rsa", Quota: 3})
	if d, err := g.Use(UseRequest{KeyID: "k2", Purpose: "decrypt", Algorithm: "rsa", Units: 2}); err != nil || !d.Allowed {
		t.Fatalf("k2 use failed: %+v %v", d, err)
	}
	if d, err := g.Use(UseRequest{KeyID: "k2", Purpose: "decrypt", Algorithm: "hmac", Units: 1}); err != nil || d.Reason != reasonAlgorithm {
		t.Fatalf("k2 algo denial = %+v %v", d, err)
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}

	restored := NewKeyUsageQuotaGuard(KeyQuotaConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.Config() != cfg {
		t.Fatalf("config after restore = %+v, want %+v", restored.Config(), cfg)
	}

	old1 := regStatus(t, restored, "k1")
	if old1.State != stateReadOnly || old1.Used != 7 || old1.Remaining != 3 || old1.Generation != 1 {
		t.Fatalf("restored k1 = %+v", old1)
	}
	if len(old1.Purposes) != 2 || !purposeAllowed(old1.Purposes, "verify") {
		t.Fatalf("restored k1 purposes = %v", old1.Purposes)
	}
	audit1 := regAudit(t, restored, "k1")
	if len(audit1) != 5 || audit1[0].Seq != 4 || audit1[4].Seq != 8 || audit1[4].Reason != reasonPurpose {
		t.Fatalf("restored k1 audit = %+v", audit1)
	}
	next1 := regStatus(t, restored, "k1b")
	if next1.State != stateActive || next1.Generation != 2 || next1.Used != 0 || next1.Remaining != 4 {
		t.Fatalf("restored k1b = %+v", next1)
	}
	if len(next1.Purposes) != 3 || !purposeAllowed(next1.Purposes, "audit") {
		t.Fatalf("restored k1b purposes = %v", next1.Purposes)
	}
	old2 := regStatus(t, restored, "k2")
	if old2.Algorithm != "rsa" || old2.Used != 2 || old2.Remaining != 1 || old2.State != stateActive {
		t.Fatalf("restored k2 = %+v", old2)
	}
	stats := restored.Stats()
	if stats.Keys != 3 || stats.ReadOnly != 1 || stats.Active != 2 || stats.Used != 9 {
		t.Fatalf("restored stats = %+v", stats)
	}

	// The consumed quota must not be refilled: finish k1b's fresh budget.
	finish, err := restored.Use(UseRequest{KeyID: "k1b", Purpose: "audit", Algorithm: "hmac", Units: 4})
	if err != nil || !finish.Allowed || finish.Remaining != 0 {
		t.Fatalf("k1b finish use = %+v %v", finish, err)
	}
	again, err := restored.Snapshot()
	if err != nil {
		t.Fatalf("second Snapshot: %v", err)
	}
	restored2 := NewKeyUsageQuotaGuard(KeyQuotaConfig{})
	if err := restored2.Restore(again); err != nil {
		t.Fatalf("second Restore: %v", err)
	}
	finished := regStatus(t, restored2, "k1b")
	if finished.Used != 4 || finished.Remaining != 0 || finished.State != stateExhausted {
		t.Fatalf("post-roundtrip k1b = %+v, consumed quota was refilled", finished)
	}
	k1After := regStatus(t, restored2, "k1")
	if k1After.Used != 7 || k1After.State != stateReadOnly {
		t.Fatalf("post-roundtrip k1 = %+v", k1After)
	}

	badPayloads := [][]byte{
		[]byte("broken-snapshot"),
		[]byte(`{"version":2,"config":{},"keys":[]}`),
		[]byte(`{"version":1,"config":{},"keys":[{"key_id":"x","purposes":[],"algorithm":"h","quota":1,"used":0,"state":"active","generation":1,"sequence":0,"audit":[]}]}`),
		[]byte(`{"version":1,"config":{},"keys":[{"key_id":"x","purposes":["p"],"algorithm":"h","quota":5,"used":9,"state":"active","generation":1,"sequence":0,"audit":[]}]}`),
		[]byte(`{"version":1,"config":{},"keys":[{"key_id":"k1","purposes":["sign"],"algorithm":"hmac","quota":5,"used":2,"state":"exhausted","generation":1,"sequence":1,"audit":[{"Seq":1,"KeyID":"k1","Purpose":"sign","Algorithm":"hmac","Units":2,"Allowed":true,"Reason":"ok"}]}]}`),
		[]byte(`{"version":1,"config":{},"keys":[{"key_id":"dup","purposes":["p"],"algorithm":"h","quota":1,"used":0,"state":"active","generation":1,"sequence":0,"audit":[]},{"key_id":"dup","purposes":["q"],"algorithm":"h","quota":1,"used":0,"state":"active","generation":1,"sequence":0,"audit":[]}]}`),
	}
	for index, payload := range badPayloads {
		if err := restored2.Restore(payload); !errors.Is(err, ErrBadSnapshot) {
			t.Fatalf("bad payload %d error = %v, want ErrBadSnapshot", index, err)
		}
	}
	preserved := regStatus(t, restored2, "k1b")
	if preserved.Used != 4 || preserved.State != stateExhausted {
		t.Fatalf("state changed after corrupt restores: %+v", preserved)
	}
	if err := restored2.Restore(data); err != nil {
		t.Fatalf("valid snapshot after corrupt ones: %v", err)
	}
	if got := regStatus(t, restored2, "k1"); got.Used != 7 {
		t.Fatalf("valid restore did not restore k1: %+v", got)
	}
}

// TestRegressionConcurrentMixed hammers one key with a mix of valid and
// invalid requests plus concurrent readers/snapshots. Exactly quota units can
// ever be consumed and every decision gets a contiguous per-key sequence.
func TestRegressionConcurrentMixed(t *testing.T) {
	g := NewKeyUsageQuotaGuard(KeyQuotaConfig{MaxPurposesPerKey: 2, MaxQuota: 1000, MaxHistoryEntries: 100000})
	regIssue(t, g, KeySpec{KeyID: "k", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 50})

	const workers = 32
	const perWorker = 10
	var wg sync.WaitGroup
	var allowed int64
	var errorCount int64
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for call := 0; call < perWorker; call++ {
				req := UseRequest{KeyID: "k", Purpose: "sign", Algorithm: "hmac", Units: 1}
				if (worker+call)%7 == 0 {
					req.Purpose = "decrypt"
				}
				if (worker+call)%11 == 0 {
					req.Algorithm = "rsa"
				}
				decision, err := g.Use(req)
				if err != nil {
					atomic.AddInt64(&errorCount, 1)
					continue
				}
				if decision.Allowed {
					atomic.AddInt64(&allowed, 1)
				}
			}
			_ = g.Stats()
			_, _ = g.Status("k")
			_, _ = g.Audit("k")
			_, _ = g.Snapshot()
		}(worker)
	}
	wg.Wait()

	if errorCount != 0 {
		t.Fatalf("concurrent Use returned %d errors", errorCount)
	}
	if allowed != 50 {
		t.Fatalf("allowed uses = %d, want exactly quota 50", allowed)
	}
	status := regStatus(t, g, "k")
	if status.Used != 50 || status.Remaining != 0 || status.State != stateExhausted {
		t.Fatalf("final status = %+v", status)
	}
	if stats := g.Stats(); stats.Used != 50 || stats.Exhausted != 1 || stats.Keys != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	entries := regAudit(t, g, "k")
	if len(entries) != workers*perWorker {
		t.Fatalf("audit entries = %d, want %d (every decision audited)", len(entries), workers*perWorker)
	}
	for index, entry := range entries {
		if entry.Seq != index+1 {
			t.Fatalf("audit sequence gap at index %d: seq=%d want %d", index, entry.Seq, index+1)
		}
		if entry.KeyID != "k" {
			t.Fatalf("audit entry key mismatch: %+v", entry)
		}
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("concurrent Snapshot: %v", err)
	}
	restored := NewKeyUsageQuotaGuard(KeyQuotaConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("restore concurrent snapshot: %v", err)
	}
	if got := regStatus(t, restored, "k"); got.Used != 50 || got.State != stateExhausted {
		t.Fatalf("post-concurrency restore = %+v, quota refilled", got)
	}
}

// TestRegressionConcurrentChunkedQuota proves multi-unit deductions are
// atomic: chunks larger than the leftover are rejected whole and the consumed
// amount never crosses the quota in non-chunk multiples.
func TestRegressionConcurrentChunkedQuota(t *testing.T) {
	g := NewKeyUsageQuotaGuard(KeyQuotaConfig{MaxPurposesPerKey: 1, MaxQuota: 10, MaxHistoryEntries: 1000})
	regIssue(t, g, KeySpec{KeyID: "k", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 10})

	const workers = 20
	var wg sync.WaitGroup
	var allowed int64
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := g.Use(UseRequest{KeyID: "k", Purpose: "sign", Algorithm: "hmac", Units: 3})
			if err != nil {
				t.Errorf("chunk Use error: %v", err)
				return
			}
			if decision.Allowed {
				atomic.AddInt64(&allowed, 1)
			}
		}()
	}
	wg.Wait()

	status := regStatus(t, g, "k")
	if status.Used > 10 || status.Used%3 != 0 {
		t.Fatalf("used = %d violates chunk atomicity/quota", status.Used)
	}
	if allowed != 3 || status.Used != 9 || status.Remaining != 1 || status.State != stateActive {
		t.Fatalf("allowed chunks=%d status=%+v, want 3 allowed chunks, used 9 remaining 1 active", allowed, status)
	}
	blocked, err := g.Use(UseRequest{KeyID: "k", Purpose: "sign", Algorithm: "hmac", Units: 2})
	if err != nil || blocked.Reason != reasonQuota || blocked.Allowed {
		t.Fatalf("leftover 1 vs units 2 decision = %+v %v", blocked, err)
	}
	if status := regStatus(t, g, "k"); status.Used != 9 {
		t.Fatalf("partial deduction happened: used=%d", status.Used)
	}
}

// TestRegressionBoundsAndExtendAtomicity enforces every cap and proves failed
// extensions neither mutate the old key nor publish a replacement.
func TestRegressionBoundsAndExtendAtomicity(t *testing.T) {
	cfg := KeyQuotaConfig{MaxPurposesPerKey: 1, MaxQuota: 3, MaxHistoryEntries: 2}
	g := NewKeyUsageQuotaGuard(cfg)

	badSpecs := []KeySpec{
		{KeyID: "a", Purposes: []string{"p", "q"}, Algorithm: "h", Quota: 1},
		{KeyID: "a", Purposes: []string{"p"}, Algorithm: "h", Quota: 4},
		{KeyID: "a", Purposes: []string{"p"}, Algorithm: "h", Quota: 0},
		{KeyID: " ", Purposes: []string{"p"}, Algorithm: "h", Quota: 1},
		{KeyID: "a", Purposes: []string{"p", "p"}, Algorithm: "h", Quota: 1},
	}
	for index, spec := range badSpecs {
		if _, err := g.Issue(spec); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("bad spec %d (%+v) error = %v, want ErrInvalidRequest", index, spec, err)
		}
	}
	regIssue(t, g, KeySpec{KeyID: "k", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 3})

	for i := 0; i < 3; i++ {
		decision, err := g.Use(UseRequest{KeyID: "k", Purpose: "sign", Algorithm: "hmac", Units: 1})
		if err != nil || !decision.Allowed {
			t.Fatalf("cap warm use %d failed: %+v %v", i, decision, err)
		}
	}
	entries := regAudit(t, g, "k")
	if len(entries) != 2 || entries[0].Seq != 2 || entries[1].Seq != 3 {
		t.Fatalf("capped audit = %+v, want seqs 2,3", entries)
	}
	exhausted := regStatus(t, g, "k")
	if exhausted.State != stateExhausted || exhausted.Used != 3 {
		t.Fatalf("k = %+v want exhausted used3", exhausted)
	}

	failures := []struct {
		oldKey string
		spec   KeySpec
		want   error
	}{
		{"k", KeySpec{KeyID: "k2", Purposes: []string{"verify"}, Algorithm: "hmac", Quota: 1}, ErrInvalidExtension},
		{"k", KeySpec{KeyID: "k2", Purposes: []string{"sign"}, Algorithm: "rsa", Quota: 1}, ErrInvalidExtension},
		{"k", KeySpec{KeyID: "k2", Purposes: nil, Algorithm: "hmac", Quota: 1}, ErrInvalidRequest},
		{"missing", KeySpec{KeyID: "k2", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 1}, ErrKeyNotFound},
	}
	for index, failure := range failures {
		if _, err := g.Extend(failure.oldKey, failure.spec); !errors.Is(err, failure.want) {
			t.Fatalf("extend failure %d error = %v, want %v", index, err, failure.want)
		}
	}
	stillExhausted := regStatus(t, g, "k")
	if stillExhausted.State != stateExhausted || stillExhausted.Used != 3 {
		t.Fatalf("old key changed after failed extensions: %+v", stillExhausted)
	}
	if stats := g.Stats(); stats.Keys != 1 {
		t.Fatalf("keys = %d after failed extends, want 1", stats.Keys)
	}

	// Extending an exhausted key is the recovery path: old becomes read-only
	// with its counters/history intact; the replacement is a fresh gen-2 key.
	next, err := g.Extend("k", KeySpec{KeyID: "k2", Purposes: []string{"sign"}, Algorithm: "hmac", Quota: 3})
	if err != nil {
		t.Fatalf("extend exhausted key: %v", err)
	}
	if next.Generation != 2 || next.State != stateActive || next.Used != 0 || next.Remaining != 3 {
		t.Fatalf("next = %+v", next)
	}
	old := regStatus(t, g, "k")
	if old.State != stateReadOnly || old.Used != 3 || old.Remaining != 0 {
		t.Fatalf("old after successful extend = %+v, want readonly used3", old)
	}
	if kept := regAudit(t, g, "k"); len(kept) != 2 || kept[1].Seq != 3 {
		t.Fatalf("old audit history not retained: %+v", kept)
	}
	if stats := g.Stats(); stats.Keys != 2 || stats.ReadOnly != 1 || stats.Active != 1 ||
		stats.Exhausted != 0 || stats.Retired != 0 || stats.Used != 3 {
		t.Fatalf("stats after extend = %+v", stats)
	}
	blocked, err := g.Use(UseRequest{KeyID: "k", Purpose: "sign", Algorithm: "hmac", Units: 1})
	if err != nil || blocked.Reason != reasonReadOnly || blocked.Consumed != 3 {
		t.Fatalf("readonly old use = %+v %v", blocked, err)
	}

	// Retiring the read-only predecessor is allowed and keeps its data.
	if err := g.Retire("k"); err != nil {
		t.Fatalf("Retire readonly key: %v", err)
	}
	retired := regStatus(t, g, "k")
	if retired.State != stateRetired || retired.Used != 3 {
		t.Fatalf("retired old = %+v", retired)
	}
	if err := g.Retire("k"); !errors.Is(err, ErrKeyRetired) {
		t.Fatalf("re-retire error = %v, want ErrKeyRetired", err)
	}
	if stats := g.Stats(); stats.Retired != 1 || stats.ReadOnly != 0 || stats.Used != 3 {
		t.Fatalf("stats after retire = %+v", stats)
	}
}

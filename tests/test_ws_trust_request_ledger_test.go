package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-auth-09"
)

var trustNow = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func newTrust(maxRenewals int) *impl.WsTrustRequestLedger {
	l := impl.NewWsTrustRequestLedger(impl.TrustConfig{
		TokenTTL:    time.Hour,
		MaxRenewals: maxRenewals,
	})
	l.SetNow(trustNow)
	return l
}

func trustService(t *testing.T, l *impl.WsTrustRequestLedger, id string) {
	t.Helper()
	if err := l.RegisterService(id); err != nil {
		t.Fatalf("RegisterService(%q) failed: %v", id, err)
	}
}

func trustRequest(id, subject, target, proof string) impl.TokenRequest {
	return impl.TokenRequest{
		RequestID:     id,
		Subject:       subject,
		TargetService: target,
		EntropyProof:  proof,
	}
}

func trustRenew(subject, target, proof string) impl.RenewRequest {
	return impl.RenewRequest{Subject: subject, TargetService: target, EntropyProof: proof}
}

func trustIssue(t *testing.T, l *impl.WsTrustRequestLedger, req impl.TokenRequest) impl.TokenGrant {
	t.Helper()
	grant, err := l.RequestToken(req)
	if err != nil {
		t.Fatalf("RequestToken(%q) failed: %v", req.RequestID, err)
	}
	return grant
}

func TestRegisterServiceValidatesAndRejectsDuplicates(t *testing.T) {
	l := newTrust(4)
	if err := l.RegisterService(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank service error = %v, want ErrInvalidRequest", err)
	}
	trustService(t, l, "svc-mail")
	if err := l.RegisterService("svc-mail"); !errors.Is(err, impl.ErrServiceExists) {
		t.Fatalf("duplicate service error = %v, want ErrServiceExists", err)
	}
	if stats := l.Stats(); stats.Services != 1 || stats.Requests != 0 {
		t.Fatalf("stats = %+v, want one service and no requests", stats)
	}
}

func TestRequestTokenValidatesInputs(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")
	if _, err := l.RequestToken(trustRequest(" ", "alice", "svc-mail", "proof-a")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := l.RequestToken(trustRequest("req-1", "", "svc-mail", "proof-a")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if _, err := l.RequestToken(trustRequest("req-1", "alice", "svc-mail", " ")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank entropy error = %v, want ErrInvalidRequest", err)
	}
	if _, err := l.RequestToken(trustRequest("req-1", "alice", "svc-ghost", "proof-a")); !errors.Is(err, impl.ErrServiceNotFound) {
		t.Fatalf("unknown service error = %v, want ErrServiceNotFound", err)
	}
	if stats := l.Stats(); stats.Grants != 0 || stats.Requests != 0 {
		t.Fatalf("stats after rejected requests = %+v, want no grants", stats)
	}
}

func TestRequestTokenRejectsReusedEntropy(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")
	first := trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	if _, err := l.RequestToken(trustRequest("req-2", "alice", "svc-mail", "proof-a")); !errors.Is(err, impl.ErrEntropyReused) {
		t.Fatalf("reused entropy error = %v, want ErrEntropyReused", err)
	}
	if _, ok := l.Lookup("req-2"); ok {
		t.Fatal("rejected request created a ledger record")
	}
	if stats := l.Stats(); stats.Grants != 1 || stats.EntropyProofs != 1 {
		t.Fatalf("stats after reused entropy = %+v, want one grant and one proof", stats)
	}
	if second := trustIssue(t, l, trustRequest("req-3", "alice", "svc-mail", "proof-b")); second.GrantID == first.GrantID {
		t.Fatal("distinct requests share one grant id")
	}
}

func TestRequestTokenIsIdempotentPerRequestID(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")
	first := trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	second := trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	if second.GrantID != first.GrantID || second.Generation != 1 || !second.IssuedAt.Equal(first.IssuedAt) {
		t.Fatalf("repeated request = %+v, want %+v", second, first)
	}
	if stats := l.Stats(); stats.Grants != 1 || stats.Requests != 1 {
		t.Fatalf("stats after repeat = %+v, want one grant", stats)
	}
	if _, err := l.RequestToken(trustRequest("req-1", "bob", "svc-mail", "proof-b")); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("conflicting request error = %v, want ErrRequestConflict", err)
	}
	if stats := l.Stats(); stats.Grants != 1 {
		t.Fatalf("grants after conflict = %d, want 1", stats.Grants)
	}
}

func TestRenewRequiresExistingRequest(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")
	if _, err := l.Renew("req-ghost", trustRenew("alice", "svc-mail", "proof-b")); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("unknown renew error = %v, want ErrRequestNotFound", err)
	}
	if stats := l.Stats(); stats.Renewals != 0 || stats.Grants != 0 {
		t.Fatalf("stats after unknown renew = %+v, want no renewals", stats)
	}
}

func TestRenewRejectsScopeExpansion(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")
	trustService(t, l, "svc-other")
	grant := trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	if _, err := l.Renew("req-1", trustRenew("alice", "svc-other", "proof-b")); !errors.Is(err, impl.ErrScopeExpanded) {
		t.Fatalf("changed target error = %v, want ErrScopeExpanded", err)
	}
	if _, err := l.Renew("req-1", trustRenew("bob", "svc-mail", "proof-c")); !errors.Is(err, impl.ErrScopeExpanded) {
		t.Fatalf("changed subject error = %v, want ErrScopeExpanded", err)
	}
	record, ok := l.Lookup("req-1")
	if !ok || record.Generation != 1 || record.State != "active" {
		t.Fatalf("record after rejected renewals = %+v/%v, want generation 1 active", record, ok)
	}
	current, err := l.ValidateToken(grant.GrantID)
	if err != nil || !current.Usable || current.Generation != 1 {
		t.Fatalf("original grant after rejected renewals = %+v/%v, want it usable", current, err)
	}
	if stats := l.Stats(); stats.Renewals != 0 {
		t.Fatalf("renewals after rejected renewals = %d, want 0", stats.Renewals)
	}
}

func TestRenewAdvancesGeneration(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")
	first := trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	second, err := l.Renew("req-1", trustRenew("alice", "svc-mail", "proof-b"))
	if err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	if second.Generation != 2 || second.RequestID != "req-1" || second.Subject != "alice" || second.TargetService != "svc-mail" {
		t.Fatalf("renewed grant = %+v, want generation 2 of req-1", second)
	}
	if !second.IssuedAt.Equal(trustNow) || !second.ExpiresAt.Equal(trustNow.Add(time.Hour)) || !second.Usable {
		t.Fatalf("renewed grant lifetime = %+v, want one hour from the ledger clock", second)
	}
	if _, err := l.ValidateToken(first.GrantID); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("previous generation error = %v, want ErrGrantRevoked", err)
	}
	current, err := l.ValidateToken(second.GrantID)
	if err != nil || !current.Usable {
		t.Fatalf("renewed grant validation = %+v/%v, want usable", current, err)
	}
	if stats := l.Stats(); stats.Grants != 2 || stats.UsableGrants != 1 || stats.Renewals != 1 {
		t.Fatalf("stats after renewal = %+v, want two grants with one usable", stats)
	}
}

func TestRenewConsumesFreshEntropy(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")
	trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	if _, err := l.Renew("req-1", trustRenew("alice", "svc-mail", "proof-a")); !errors.Is(err, impl.ErrEntropyReused) {
		t.Fatalf("reused renewal entropy error = %v, want ErrEntropyReused", err)
	}
	record, ok := l.Lookup("req-1")
	if !ok || record.Generation != 1 {
		t.Fatalf("record after reused entropy = %+v/%v, want generation 1", record, ok)
	}
	if _, err := l.Renew("req-1", trustRenew("alice", "svc-mail", "proof-b")); err != nil {
		t.Fatalf("renewal with fresh entropy failed: %v", err)
	}
	if record, ok := l.Lookup("req-1"); !ok || record.Generation != 2 {
		t.Fatalf("record after renewal = %+v/%v, want generation 2", record, ok)
	}
}

func TestCancelInvalidatesWholeChain(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")
	first := trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	second, err := l.Renew("req-1", trustRenew("alice", "svc-mail", "proof-b"))
	if err != nil {
		t.Fatalf("first renewal failed: %v", err)
	}
	third, err := l.Renew("req-1", trustRenew("alice", "svc-mail", "proof-c"))
	if err != nil {
		t.Fatalf("second renewal failed: %v", err)
	}
	affected, err := l.Cancel("req-1")
	if err != nil || affected != 3 {
		t.Fatalf("Cancel = %d/%v, want 3 grants affected", affected, err)
	}
	for _, grant := range []impl.TokenGrant{first, second, third} {
		if _, err := l.ValidateToken(grant.GrantID); !errors.Is(err, impl.ErrGrantRevoked) {
			t.Fatalf("validate %q after cancel error = %v, want ErrGrantRevoked", grant.GrantID, err)
		}
	}
	record, ok := l.Lookup("req-1")
	if !ok || record.State != "cancelled" || record.Generation != 3 {
		t.Fatalf("record after cancel = %+v/%v, want cancelled generation 3", record, ok)
	}
	if affected, err := l.Cancel("req-1"); err != nil || affected != 0 {
		t.Fatalf("repeated cancel = %d/%v, want 0/nil", affected, err)
	}
	if _, err := l.Cancel("req-ghost"); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("unknown cancel error = %v, want ErrRequestNotFound", err)
	}
	stats := l.Stats()
	if stats.Grants != 3 || stats.UsableGrants != 0 || stats.Revoked != 3 || stats.ActiveRequests != 0 {
		t.Fatalf("stats after cancel = %+v, want three revoked grants", stats)
	}
}

func TestRenewalBudgetCapsChain(t *testing.T) {
	l := newTrust(2)
	trustService(t, l, "svc-mail")
	trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	if _, err := l.Renew("req-1", trustRenew("alice", "svc-mail", "proof-b")); err != nil {
		t.Fatalf("first renewal failed: %v", err)
	}
	latest, err := l.Renew("req-1", trustRenew("alice", "svc-mail", "proof-c"))
	if err != nil || latest.Generation != 3 {
		t.Fatalf("second renewal = %+v/%v, want generation 3", latest, err)
	}
	if _, err := l.Renew("req-1", trustRenew("alice", "svc-mail", "proof-d")); !errors.Is(err, impl.ErrRenewalBudget) {
		t.Fatalf("over budget error = %v, want ErrRenewalBudget", err)
	}
	record, ok := l.Lookup("req-1")
	if !ok || record.Generation != 3 {
		t.Fatalf("record at budget = %+v/%v, want generation 3", record, ok)
	}
	if current, err := l.ValidateToken(latest.GrantID); err != nil || !current.Usable {
		t.Fatalf("latest grant at budget = %+v/%v, want usable", current, err)
	}
	if stats := l.Stats(); stats.Renewals != 2 || stats.Grants != 3 {
		t.Fatalf("stats at budget = %+v, want two renewals and three grants", stats)
	}
}

func TestValidateTokenReportsState(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")
	if _, err := l.ValidateToken("grant-ghost"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("unknown grant error = %v, want ErrGrantNotFound", err)
	}
	grant := trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	l.SetNow(trustNow.Add(2 * time.Hour))
	if _, err := l.ValidateToken(grant.GrantID); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("expired grant error = %v, want ErrGrantExpired", err)
	}
	if stats := l.Stats(); stats.Grants != 1 {
		t.Fatalf("grants after expiry = %d, want 1", stats.Grants)
	}
}

func TestConcurrentSameEntropySingleIssuance(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		reqID := "req-" + string(rune('a'+i))
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, err := l.RequestToken(trustRequest(id, "alice", "svc-mail", "proof-shared"))
			errs <- err
		}(reqID)
	}
	wg.Wait()
	close(errs)
	accepted := 0
	rejected := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrEntropyReused):
			rejected++
		default:
			t.Fatalf("concurrent issue error = %v, want nil or ErrEntropyReused", err)
		}
	}
	if accepted != 1 || rejected != workers-1 {
		t.Fatalf("accepted/rejected = %d/%d, want 1/%d", accepted, rejected, workers-1)
	}
	if stats := l.Stats(); stats.Grants != 1 {
		t.Fatalf("grants after concurrent issue = %d, want 1", stats.Grants)
	}
}

func TestConcurrentRenewalsProduceDistinctGenerations(t *testing.T) {
	l := newTrust(0)
	trustService(t, l, "svc-mail")
	trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-0"))

	const workers = 8
	var wg sync.WaitGroup
	generations := make(chan int, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		proof := "proof-" + string(rune('a'+i))
		wg.Add(1)
		go func(p string) {
			defer wg.Done()
			grant, err := l.Renew("req-1", trustRenew("alice", "svc-mail", p))
			if err != nil {
				errs <- err
				return
			}
			generations <- grant.Generation
		}(proof)
	}
	wg.Wait()
	close(generations)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent renewal error = %v, want nil", err)
	}
	seen := make(map[int]bool, workers)
	for generation := range generations {
		seen[generation] = true
	}
	for want := 2; want <= workers+1; want++ {
		if !seen[want] {
			t.Fatalf("generation %d missing from %v", want, seen)
		}
	}
	if len(seen) != workers {
		t.Fatalf("distinct generations = %d, want %d", len(seen), workers)
	}
	record, ok := l.Lookup("req-1")
	if !ok || record.Generation != workers+1 {
		t.Fatalf("final record = %+v/%v, want generation %d", record, ok, workers+1)
	}
	if stats := l.Stats(); stats.Renewals != workers || stats.Grants != workers+1 || stats.UsableGrants != 1 {
		t.Fatalf("stats after concurrent renewals = %+v, want %d renewals", stats, workers)
	}
}

func TestSnapshotRestorePreservesLedger(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")
	first := trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	second, err := l.Renew("req-1", trustRenew("alice", "svc-mail", "proof-b"))
	if err != nil {
		t.Fatalf("renewal failed: %v", err)
	}
	if _, err := l.Cancel("req-1"); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTrust(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, grant := range []impl.TokenGrant{first, second} {
		if _, err := restored.ValidateToken(grant.GrantID); !errors.Is(err, impl.ErrGrantRevoked) {
			t.Fatalf("restored grant %q error = %v, want ErrGrantRevoked", grant.GrantID, err)
		}
	}
	record, ok := restored.Lookup("req-1")
	if !ok || record.State != "cancelled" || record.Generation != 2 {
		t.Fatalf("restored record = %+v/%v, want cancelled generation 2", record, ok)
	}
	if _, err := restored.RequestToken(trustRequest("req-2", "alice", "svc-mail", "proof-a")); !errors.Is(err, impl.ErrEntropyReused) {
		t.Fatalf("restored entropy error = %v, want ErrEntropyReused", err)
	}
	fresh := trustIssue(t, restored, trustRequest("req-3", "alice", "svc-mail", "proof-c"))
	if !fresh.Usable || fresh.Generation != 1 {
		t.Fatalf("fresh grant after restore = %+v, want a usable generation 1 grant", fresh)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	l := newTrust(4)
	trustService(t, l, "svc-mail")
	grant := trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	if err := l.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := l.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	record, ok := l.Lookup("req-1")
	if !ok || record.State != "active" || record.Generation != 1 {
		t.Fatalf("record after bad restore = %+v/%v, want the active request", record, ok)
	}
	current, err := l.ValidateToken(grant.GrantID)
	if err != nil || !current.Usable {
		t.Fatalf("grant after bad restore = %+v/%v, want usable", current, err)
	}
	repeat := trustIssue(t, l, trustRequest("req-1", "alice", "svc-mail", "proof-a"))
	if repeat.GrantID != grant.GrantID {
		t.Fatalf("repeated grant = %q, want %q", repeat.GrantID, grant.GrantID)
	}
}

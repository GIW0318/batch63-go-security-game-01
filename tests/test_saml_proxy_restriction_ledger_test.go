package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-auth-10"
)

func newLedger(depth int) *impl.SamlProxyRestrictionLedger {
	return impl.NewSamlProxyRestrictionLedger(impl.ProxyConfig{MaxForwardDepth: depth})
}

func ledgerAudience(t *testing.T, l *impl.SamlProxyRestrictionLedger, id string) {
	t.Helper()
	if err := l.RegisterAudience(id); err != nil {
		t.Fatalf("RegisterAudience(%q) failed: %v", id, err)
	}
}

func ledgerAssertion(id string, count int, audiences []string) impl.Assertion {
	return impl.Assertion{
		AssertionID: id,
		Issuer:      "idp-1",
		ProxyCount:  count,
		CountSet:    true,
		Audiences:   audiences,
	}
}

func ledgerAdmit(t *testing.T, l *impl.SamlProxyRestrictionLedger, assertion impl.Assertion) impl.ProxyPermit {
	t.Helper()
	permit, err := l.Admit(assertion)
	if err != nil {
		t.Fatalf("Admit(%q) failed: %v", assertion.AssertionID, err)
	}
	return permit
}

func TestRegisterAudienceValidatesAndRejectsDuplicates(t *testing.T) {
	l := newLedger(4)
	if err := l.RegisterAudience(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank audience error = %v, want ErrInvalidRequest", err)
	}
	ledgerAudience(t, l, "svc-a")
	if err := l.RegisterAudience("svc-a"); !errors.Is(err, impl.ErrAudienceExists) {
		t.Fatalf("duplicate audience error = %v, want ErrAudienceExists", err)
	}
}

func TestAdmitValidatesAssertion(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	blankID := ledgerAssertion(" ", 2, []string{"svc-a"})
	if _, err := l.Admit(blankID); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank assertion id error = %v, want ErrInvalidRequest", err)
	}
	blankIssuer := ledgerAssertion("assert-1", 2, []string{"svc-a"})
	blankIssuer.Issuer = " "
	if _, err := l.Admit(blankIssuer); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidRequest", err)
	}
	duplicateAudience := ledgerAssertion("assert-1", 2, []string{"svc-a", "svc-a"})
	if _, err := l.Admit(duplicateAudience); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate audience in assertion error = %v, want ErrInvalidRequest", err)
	}
	if stats := l.Stats(); stats.Assertions != 0 {
		t.Fatalf("assertions after rejected admits = %d, want 0", stats.Assertions)
	}
}

func TestAdmitRejectsUnknownAudience(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	if _, err := l.Admit(ledgerAssertion("assert-1", 2, []string{"svc-a", "svc-ghost"})); !errors.Is(err, impl.ErrAudienceNotFound) {
		t.Fatalf("unknown audience error = %v, want ErrAudienceNotFound", err)
	}
	if stats := l.Stats(); stats.Assertions != 0 {
		t.Fatalf("assertions after unknown audience = %d, want 0", stats.Assertions)
	}
}

func TestAdmitRejectsDuplicateAssertion(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	ledgerAdmit(t, l, ledgerAssertion("assert-1", 2, []string{"svc-a"}))
	if _, err := l.Admit(ledgerAssertion("assert-1", 3, []string{"svc-a"})); !errors.Is(err, impl.ErrAssertionExists) {
		t.Fatalf("duplicate assertion error = %v, want ErrAssertionExists", err)
	}
	if stats := l.Stats(); stats.Assertions != 1 {
		t.Fatalf("assertions after duplicate = %d, want 1", stats.Assertions)
	}
}

func TestForwardDecrementsRemainingByOne(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	ledgerAudience(t, l, "svc-b")
	permit := ledgerAdmit(t, l, ledgerAssertion("assert-1", 3, []string{"svc-a", "svc-b"}))
	if permit.Remaining != 3 || len(permit.Hops) != 0 || permit.Revoked {
		t.Fatalf("initial permit = %+v, want remaining 3 with no hops", permit)
	}
	first, err := l.Forward("assert-1", "svc-a")
	if err != nil {
		t.Fatalf("first forward failed: %v", err)
	}
	if first.Remaining != 2 || !reflect.DeepEqual(first.Hops, []string{"svc-a"}) {
		t.Fatalf("first forward = %+v, want remaining 2 after svc-a", first)
	}
	second, err := l.Forward("assert-1", "svc-b")
	if err != nil {
		t.Fatalf("second forward failed: %v", err)
	}
	if second.Remaining != 1 || !reflect.DeepEqual(second.Hops, []string{"svc-a", "svc-b"}) {
		t.Fatalf("second forward = %+v, want remaining 1 after svc-b", second)
	}
	if stats := l.Stats(); stats.Forwards != 2 || stats.Rejected != 0 {
		t.Fatalf("stats after forwards = %+v, want two forwards", stats)
	}
}

func TestForwardRejectsUnknownAssertion(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	if _, err := l.Forward("assert-ghost", "svc-a"); !errors.Is(err, impl.ErrAssertionNotFound) {
		t.Fatalf("unknown assertion error = %v, want ErrAssertionNotFound", err)
	}
	if _, err := l.Chain("assert-ghost"); !errors.Is(err, impl.ErrAssertionNotFound) {
		t.Fatalf("unknown chain error = %v, want ErrAssertionNotFound", err)
	}
}

func TestForwardRejectsAudienceOutOfScope(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	ledgerAudience(t, l, "svc-b")
	ledgerAdmit(t, l, ledgerAssertion("assert-1", 2, []string{"svc-a"}))
	if _, err := l.Forward("assert-1", "svc-b"); !errors.Is(err, impl.ErrAudienceOutOfScope) {
		t.Fatalf("out of scope error = %v, want ErrAudienceOutOfScope", err)
	}
	permit, ok := l.Permit("assert-1")
	if !ok || permit.Remaining != 2 || len(permit.Hops) != 0 {
		t.Fatalf("permit after out of scope = %+v/%v, want remaining 2 and no hops", permit, ok)
	}
	if stats := l.Stats(); stats.Rejected != 1 || stats.Forwards != 0 {
		t.Fatalf("stats after out of scope = %+v, want one rejection", stats)
	}
}

func TestForwardRejectsCycle(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	ledgerAudience(t, l, "svc-b")
	ledgerAdmit(t, l, ledgerAssertion("assert-1", 3, []string{"svc-a", "svc-b"}))
	if _, err := l.Forward("assert-1", "svc-a"); err != nil {
		t.Fatalf("first forward failed: %v", err)
	}
	if _, err := l.Forward("assert-1", "svc-a"); !errors.Is(err, impl.ErrProxyCycle) {
		t.Fatalf("cycle error = %v, want ErrProxyCycle", err)
	}
	permit, ok := l.Permit("assert-1")
	if !ok || permit.Remaining != 2 || !reflect.DeepEqual(permit.Hops, []string{"svc-a"}) {
		t.Fatalf("permit after cycle = %+v/%v, want remaining 2 and one hop", permit, ok)
	}
	if stats := l.Stats(); stats.Forwards != 1 || stats.Rejected != 1 {
		t.Fatalf("stats after cycle = %+v, want one forward and one rejection", stats)
	}
}

func TestRevokeBlocksForwarding(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	ledgerAdmit(t, l, ledgerAssertion("assert-1", 2, []string{"svc-a"}))
	if err := l.Revoke("assert-1"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if _, err := l.Forward("assert-1", "svc-a"); !errors.Is(err, impl.ErrAssertionRevoked) {
		t.Fatalf("forward after revoke error = %v, want ErrAssertionRevoked", err)
	}
	permit, ok := l.Permit("assert-1")
	if !ok || !permit.Revoked || permit.Remaining != 2 {
		t.Fatalf("permit after revoke = %+v/%v, want a revoked permit", permit, ok)
	}
	if err := l.Revoke("assert-1"); !errors.Is(err, impl.ErrAssertionRevoked) {
		t.Fatalf("repeated revoke error = %v, want ErrAssertionRevoked", err)
	}
	if err := l.Revoke("assert-ghost"); !errors.Is(err, impl.ErrAssertionNotFound) {
		t.Fatalf("unknown revoke error = %v, want ErrAssertionNotFound", err)
	}
}

func TestChainAndPermit(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	ledgerAudience(t, l, "svc-b")
	ledgerAdmit(t, l, ledgerAssertion("assert-1", 3, []string{"svc-a", "svc-b"}))
	if _, err := l.Forward("assert-1", "svc-a"); err != nil {
		t.Fatalf("first forward failed: %v", err)
	}
	if _, err := l.Forward("assert-1", "svc-b"); err != nil {
		t.Fatalf("second forward failed: %v", err)
	}
	chain, err := l.Chain("assert-1")
	if err != nil {
		t.Fatalf("Chain failed: %v", err)
	}
	if !reflect.DeepEqual(chain, []string{"idp-1", "svc-a", "svc-b"}) {
		t.Fatalf("chain = %v, want [idp-1 svc-a svc-b]", chain)
	}
	permit, ok := l.Permit("assert-1")
	if !ok || permit.Remaining != 1 || permit.Issuer != "idp-1" || len(permit.Audiences) != 2 {
		t.Fatalf("permit = %+v/%v, want remaining 1 for idp-1", permit, ok)
	}
}

func TestStatsCounts(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	ledgerAudience(t, l, "svc-b")
	ledgerAdmit(t, l, ledgerAssertion("assert-1", 3, []string{"svc-a", "svc-b"}))
	ledgerAdmit(t, l, ledgerAssertion("assert-2", 2, []string{"svc-a"}))
	ledgerAdmit(t, l, ledgerAssertion("assert-3", 1, []string{"svc-b"}))
	if _, err := l.Forward("assert-1", "svc-a"); err != nil {
		t.Fatalf("first forward failed: %v", err)
	}
	if _, err := l.Forward("assert-1", "svc-b"); err != nil {
		t.Fatalf("second forward failed: %v", err)
	}
	stats := l.Stats()
	if stats.Assertions != 3 || stats.Forwards != 2 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want three assertions and two forwards", stats)
	}
	if stats.Forwardable != 3 || stats.Revoked != 0 || stats.Exhausted != 0 {
		t.Fatalf("stats = %+v, want three forwardable assertions", stats)
	}
}

func TestConcurrentDistinctAudiences(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	ledgerAudience(t, l, "svc-b")
	ledgerAudience(t, l, "svc-c")
	ledgerAdmit(t, l, ledgerAssertion("assert-1", 3, []string{"svc-a", "svc-b", "svc-c"}))

	audiences := []string{"svc-a", "svc-b", "svc-c"}
	var wg sync.WaitGroup
	errs := make(chan error, len(audiences))
	for _, audience := range audiences {
		wg.Add(1)
		go func(next string) {
			defer wg.Done()
			_, err := l.Forward("assert-1", next)
			errs <- err
		}(audience)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent forward error = %v, want nil", err)
		}
	}
	permit, ok := l.Permit("assert-1")
	if !ok || permit.Remaining != 0 || len(permit.Hops) != 3 {
		t.Fatalf("permit after concurrent forwards = %+v/%v, want remaining 0 with three hops", permit, ok)
	}
	if stats := l.Stats(); stats.Forwards != 3 {
		t.Fatalf("forwards = %d, want 3", stats.Forwards)
	}
}

func TestConcurrentSameAudienceOnlyOneAccepted(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	ledgerAdmit(t, l, ledgerAssertion("assert-1", 2, []string{"svc-a"}))

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Forward("assert-1", "svc-a")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	rejected := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrProxyCycle):
			rejected++
		default:
			t.Fatalf("concurrent forward error = %v, want nil or ErrProxyCycle", err)
		}
	}
	if accepted != 1 || rejected != workers-1 {
		t.Fatalf("accepted/rejected = %d/%d, want 1/%d", accepted, rejected, workers-1)
	}
	permit, ok := l.Permit("assert-1")
	if !ok || permit.Remaining != 1 || !reflect.DeepEqual(permit.Hops, []string{"svc-a"}) {
		t.Fatalf("permit after concurrent same-audience forwards = %+v/%v, want one hop", permit, ok)
	}
	if stats := l.Stats(); stats.Forwards != 1 {
		t.Fatalf("forwards after concurrent same-audience = %d, want 1", stats.Forwards)
	}
}

func TestSnapshotRestorePreservesRestriction(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	ledgerAudience(t, l, "svc-b")
	ledgerAdmit(t, l, ledgerAssertion("assert-1", 2, []string{"svc-a", "svc-b"}))
	if _, err := l.Forward("assert-1", "svc-a"); err != nil {
		t.Fatalf("forward failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLedger(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	permit, ok := restored.Permit("assert-1")
	if !ok || permit.Remaining != 1 || !reflect.DeepEqual(permit.Hops, []string{"svc-a"}) {
		t.Fatalf("restored permit = %+v/%v, want remaining 1 after svc-a", permit, ok)
	}
	if _, err := restored.Forward("assert-1", "svc-a"); !errors.Is(err, impl.ErrProxyCycle) {
		t.Fatalf("restored cycle error = %v, want ErrProxyCycle", err)
	}
	if _, err := restored.Forward("assert-1", "svc-b"); err != nil {
		t.Fatalf("forward after restore failed: %v", err)
	}
	chain, err := restored.Chain("assert-1")
	if err != nil || !reflect.DeepEqual(chain, []string{"idp-1", "svc-a", "svc-b"}) {
		t.Fatalf("restored chain = %v/%v, want [idp-1 svc-a svc-b]", chain, err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	l := newLedger(4)
	ledgerAudience(t, l, "svc-a")
	ledgerAdmit(t, l, ledgerAssertion("assert-1", 2, []string{"svc-a"}))
	if err := l.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := l.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	permit, ok := l.Permit("assert-1")
	if !ok || permit.Remaining != 2 || permit.Revoked {
		t.Fatalf("permit after bad restore = %+v/%v, want the original permit", permit, ok)
	}
	forwarded, err := l.Forward("assert-1", "svc-a")
	if err != nil || forwarded.Remaining != 1 {
		t.Fatalf("forward after bad restore = %+v/%v, want remaining 1", forwarded, err)
	}
	if stats := l.Stats(); stats.Assertions != 1 || stats.Forwards != 1 {
		t.Fatalf("stats after bad restore = %+v, want the original ledger plus one forward", stats)
	}
}

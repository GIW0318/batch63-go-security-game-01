package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-auth-06"
)

var pkinitNow = time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)

func newPkinit(window time.Duration) *impl.PkinitCertificateExchange {
	e := impl.NewPkinitCertificateExchange(impl.PkinitConfig{
		ReplayWindow:  window,
		MinKeyBytes:   8,
		AllowedGroups: []string{"ecdh-p256", "ecdh-p384"},
		GrantTTL:      time.Hour,
	})
	e.SetNow(pkinitNow)
	return e
}

func pkinitAnchor(t *testing.T, e *impl.PkinitCertificateExchange) {
	t.Helper()
	if err := e.RegisterTrustAnchor(impl.TrustAnchor{AnchorID: "anchor-1", Subject: "ca-root"}); err != nil {
		t.Fatalf("RegisterTrustAnchor failed: %v", err)
	}
}

func pkinitLeaf(t *testing.T, e *impl.PkinitCertificateExchange, fingerprint, subject string, notAfter time.Time) {
	t.Helper()
	if err := e.RegisterCertificate(impl.Certificate{
		Fingerprint: fingerprint,
		Subject:     subject,
		Issuer:      "ca-root",
		AnchorID:    "anchor-1",
		NotBefore:   pkinitNow.Add(-24 * time.Hour),
		NotAfter:    notAfter,
		KeyUsage:    []string{"initiator-auth", "key-agreement"},
	}); err != nil {
		t.Fatalf("RegisterCertificate(%q) failed: %v", fingerprint, err)
	}
}

func pkinitRule(t *testing.T, e *impl.PkinitCertificateExchange, certSubject, identity string) {
	t.Helper()
	if err := e.AddSubjectRule(impl.SubjectRule{CertSubject: certSubject, Identity: identity}); err != nil {
		t.Fatalf("AddSubjectRule(%q) failed: %v", certSubject, err)
	}
}

func pkinitReq(id, subject, chain, key string) impl.PkinitRequest {
	return impl.PkinitRequest{
		RequestID:       id,
		DeclaredSubject: subject,
		CertChain:       []string{chain},
		Group:           "ecdh-p256",
		KeyMaterial:     key,
	}
}

func pkinitGrant(t *testing.T, e *impl.PkinitCertificateExchange, req impl.PkinitRequest) impl.PkinitGrant {
	t.Helper()
	grant, err := e.Submit(req)
	if err != nil {
		t.Fatalf("Submit(%q) failed: %v", req.RequestID, err)
	}
	return grant
}

func TestRegisterTrustAnchorValidatesAndRejectsDuplicates(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	if err := e.RegisterTrustAnchor(impl.TrustAnchor{AnchorID: " ", Subject: "ca-root"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank anchor id error = %v, want ErrInvalidRequest", err)
	}
	if err := e.RegisterTrustAnchor(impl.TrustAnchor{AnchorID: "anchor-1", Subject: ""}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank anchor subject error = %v, want ErrInvalidRequest", err)
	}
	pkinitAnchor(t, e)
	if err := e.RegisterTrustAnchor(impl.TrustAnchor{AnchorID: "anchor-1", Subject: "ca-root"}); !errors.Is(err, impl.ErrAnchorExists) {
		t.Fatalf("duplicate anchor error = %v, want ErrAnchorExists", err)
	}
	if stats := e.Stats(); stats.Anchors != 1 {
		t.Fatalf("anchors = %d, want 1", stats.Anchors)
	}
}

func TestRegisterCertificateValidatesAndRejectsDuplicates(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	if err := e.RegisterCertificate(impl.Certificate{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty certificate error = %v, want ErrInvalidRequest", err)
	}
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-1", "alice", pkinitNow.Add(24*time.Hour))
	if err := e.RegisterCertificate(impl.Certificate{
		Fingerprint: "leaf-1",
		Subject:     "alice",
		Issuer:      "ca-root",
		AnchorID:    "anchor-1",
		NotBefore:   pkinitNow.Add(-time.Hour),
		NotAfter:    pkinitNow.Add(time.Hour),
		KeyUsage:    []string{"initiator-auth"},
	}); !errors.Is(err, impl.ErrCertificateExists) {
		t.Fatalf("duplicate certificate error = %v, want ErrCertificateExists", err)
	}
	if stats := e.Stats(); stats.Certificates != 1 {
		t.Fatalf("certificates = %d, want 1", stats.Certificates)
	}
}

func TestSubmitRejectsIncompleteRequest(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-1", "alice", pkinitNow.Add(24*time.Hour))
	pkinitRule(t, e, "alice", "alice@example")

	if _, err := e.Submit(impl.PkinitRequest{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty request error = %v, want ErrInvalidRequest", err)
	}
	blankID := pkinitReq(" ", "alice@example", "leaf-1", "key-material-aaaa")
	if _, err := e.Submit(blankID); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request id error = %v, want ErrInvalidRequest", err)
	}
	blankSubject := pkinitReq("req-1", "", "leaf-1", "key-material-aaaa")
	if _, err := e.Submit(blankSubject); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	blankKey := pkinitReq("req-2", "alice@example", "leaf-1", "")
	if _, err := e.Submit(blankKey); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key error = %v, want ErrInvalidRequest", err)
	}
	noChain := impl.PkinitRequest{
		RequestID:       "req-3",
		DeclaredSubject: "alice@example",
		Group:           "ecdh-p256",
		KeyMaterial:     "key-material-aaaa",
	}
	if _, err := e.Submit(noChain); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty chain error = %v, want ErrInvalidRequest", err)
	}
	if stats := e.Stats(); stats.Grants != 0 || stats.Requests != 0 {
		t.Fatalf("stats after rejected requests = %+v, want no grants", stats)
	}
}

func TestSubmitRejectsUntrustedChain(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	if err := e.RegisterCertificate(impl.Certificate{
		Fingerprint: "leaf-orphan",
		Subject:     "alice",
		Issuer:      "ca-root",
		NotBefore:   pkinitNow.Add(-time.Hour),
		NotAfter:    pkinitNow.Add(24 * time.Hour),
		KeyUsage:    []string{"initiator-auth"},
	}); err != nil {
		t.Fatalf("registering orphan certificate failed: %v", err)
	}
	pkinitRule(t, e, "alice", "alice@example")
	if _, err := e.Submit(pkinitReq("req-1", "alice@example", "leaf-orphan", "key-material-aaaa")); !errors.Is(err, impl.ErrChainUntrusted) {
		t.Fatalf("unanchored chain error = %v, want ErrChainUntrusted", err)
	}
	if _, err := e.Submit(pkinitReq("req-2", "alice@example", "leaf-missing", "key-material-bbbb")); !errors.Is(err, impl.ErrCertificateUnknown) {
		t.Fatalf("unknown certificate error = %v, want ErrCertificateUnknown", err)
	}
	pkinitLeaf(t, e, "leaf-2", "alice", pkinitNow.Add(24*time.Hour))
	if err := e.RegisterCertificate(impl.Certificate{
		Fingerprint: "leaf-broken",
		Subject:     "alice",
		Issuer:      "stranger",
		AnchorID:    "anchor-1",
		NotBefore:   pkinitNow.Add(-time.Hour),
		NotAfter:    pkinitNow.Add(24 * time.Hour),
		KeyUsage:    []string{"initiator-auth"},
	}); err != nil {
		t.Fatalf("registering broken certificate failed: %v", err)
	}
	if _, err := e.Submit(pkinitReq("req-3", "alice@example", "leaf-broken", "key-material-cccc")); !errors.Is(err, impl.ErrChainUntrusted) {
		t.Fatalf("broken issuer link error = %v, want ErrChainUntrusted", err)
	}
	if stats := e.Stats(); stats.Grants != 0 {
		t.Fatalf("grants after untrusted chains = %d, want 0", stats.Grants)
	}
}

func TestSubmitRejectsExpiredChainCertificate(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-expired", "alice", pkinitNow.Add(-time.Minute))
	pkinitRule(t, e, "alice", "alice@example")
	if _, err := e.Submit(pkinitReq("req-1", "alice@example", "leaf-expired", "key-material-aaaa")); !errors.Is(err, impl.ErrChainExpired) {
		t.Fatalf("expired leaf error = %v, want ErrChainExpired", err)
	}

	if err := e.RegisterCertificate(impl.Certificate{
		Fingerprint: "int-expired",
		Subject:     "ca-int",
		Issuer:      "ca-root",
		AnchorID:    "anchor-1",
		NotBefore:   pkinitNow.Add(-48 * time.Hour),
		NotAfter:    pkinitNow.Add(-time.Hour),
		KeyUsage:    []string{"cert-sign"},
	}); err != nil {
		t.Fatalf("registering expired intermediate failed: %v", err)
	}
	if err := e.RegisterCertificate(impl.Certificate{
		Fingerprint: "leaf-via-int",
		Subject:     "alice",
		Issuer:      "ca-int",
		NotBefore:   pkinitNow.Add(-time.Hour),
		NotAfter:    pkinitNow.Add(24 * time.Hour),
		KeyUsage:    []string{"initiator-auth"},
	}); err != nil {
		t.Fatalf("registering leaf under intermediate failed: %v", err)
	}
	req := impl.PkinitRequest{
		RequestID:       "req-2",
		DeclaredSubject: "alice@example",
		CertChain:       []string{"leaf-via-int", "int-expired"},
		Group:           "ecdh-p256",
		KeyMaterial:     "key-material-bbbb",
	}
	if _, err := e.Submit(req); !errors.Is(err, impl.ErrChainExpired) {
		t.Fatalf("expired intermediate error = %v, want ErrChainExpired", err)
	}
	if stats := e.Stats(); stats.Grants != 0 {
		t.Fatalf("grants after expired chains = %d, want 0", stats.Grants)
	}
}

func TestResolveSubjectMapsRegisteredRule(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	if err := e.AddSubjectRule(impl.SubjectRule{CertSubject: " ", Identity: "alice@example"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank rule subject error = %v, want ErrInvalidRequest", err)
	}
	pkinitRule(t, e, "alice", "alice@example")
	if err := e.AddSubjectRule(impl.SubjectRule{CertSubject: "alice", Identity: "alice@example"}); err != nil {
		t.Fatalf("repeated identical rule failed: %v", err)
	}
	if err := e.AddSubjectRule(impl.SubjectRule{CertSubject: "alice", Identity: "alice@evil"}); !errors.Is(err, impl.ErrSubjectMappingConflict) {
		t.Fatalf("conflicting rule error = %v, want ErrSubjectMappingConflict", err)
	}
	identity, err := e.ResolveSubject("alice")
	if err != nil || identity != "alice@example" {
		t.Fatalf("ResolveSubject = %q/%v, want alice@example", identity, err)
	}
	if _, err := e.ResolveSubject("bob"); !errors.Is(err, impl.ErrSubjectUnmapped) {
		t.Fatalf("unmapped subject error = %v, want ErrSubjectUnmapped", err)
	}
	if stats := e.Stats(); stats.Rules != 1 {
		t.Fatalf("rules = %d, want 1", stats.Rules)
	}
}

func TestSubmitIssuesGrantWithMetadata(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-1", "alice", pkinitNow.Add(24*time.Hour))
	pkinitRule(t, e, "alice", "alice@example")
	grant := pkinitGrant(t, e, pkinitReq("req-1", "alice@example", "leaf-1", "key-material-aaaa"))
	if grant.GrantID == "" || grant.RequestID != "req-1" || grant.Subject != "alice@example" {
		t.Fatalf("grant identity = %+v, want a grant for req-1 and alice@example", grant)
	}
	if !grant.IssuedAt.Equal(pkinitNow) {
		t.Fatalf("issued at = %v, want %v", grant.IssuedAt, pkinitNow)
	}
	if !grant.ExpiresAt.Equal(pkinitNow.Add(time.Hour)) {
		t.Fatalf("expires at = %v, want %v", grant.ExpiresAt, pkinitNow.Add(time.Hour))
	}
	if !grant.Usable {
		t.Fatal("fresh grant is not usable")
	}
	again, ok := e.Lookup("req-1")
	if !ok || again.GrantID != grant.GrantID || !again.Usable {
		t.Fatalf("Lookup = %+v/%v, want the issued grant", again, ok)
	}
	if _, ok := e.Lookup("req-missing"); ok {
		t.Fatal("Lookup reported a grant for an unknown request")
	}
	stats := e.Stats()
	if stats.Grants != 1 || stats.UsableGrants != 1 || stats.Requests != 1 {
		t.Fatalf("stats = %+v, want one usable grant", stats)
	}
}

func TestSubmitIsIdempotentPerRequestID(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-1", "alice", pkinitNow.Add(24*time.Hour))
	pkinitLeaf(t, e, "leaf-2", "bob", pkinitNow.Add(24*time.Hour))
	pkinitRule(t, e, "alice", "alice@example")
	pkinitRule(t, e, "bob", "bob@example")

	first := pkinitGrant(t, e, pkinitReq("req-1", "alice@example", "leaf-1", "key-material-aaaa"))
	second := pkinitGrant(t, e, pkinitReq("req-1", "alice@example", "leaf-1", "key-material-aaaa"))
	if second.GrantID != first.GrantID || !second.IssuedAt.Equal(first.IssuedAt) {
		t.Fatalf("repeated request = %+v, want %+v", second, first)
	}
	if stats := e.Stats(); stats.Grants != 1 || stats.Requests != 1 {
		t.Fatalf("stats after repeat = %+v, want one grant", stats)
	}
	if _, err := e.Submit(pkinitReq("req-1", "bob@example", "leaf-2", "key-material-bbbb")); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("conflicting request error = %v, want ErrRequestConflict", err)
	}
	if stats := e.Stats(); stats.Grants != 1 {
		t.Fatalf("grants after conflict = %d, want 1", stats.Grants)
	}
}

func TestSubmitRejectsReplayedAgreementKey(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-1", "alice", pkinitNow.Add(24*time.Hour))
	pkinitRule(t, e, "alice", "alice@example")
	first := pkinitGrant(t, e, pkinitReq("req-1", "alice@example", "leaf-1", "key-material-shared"))
	if _, err := e.Submit(pkinitReq("req-2", "alice@example", "leaf-1", "key-material-shared")); !errors.Is(err, impl.ErrKeyReplayed) {
		t.Fatalf("replayed key error = %v, want ErrKeyReplayed", err)
	}
	if _, ok := e.Lookup("req-2"); ok {
		t.Fatal("replayed request produced a grant")
	}
	if stats := e.Stats(); stats.Grants != 1 || stats.UsableGrants != 1 {
		t.Fatalf("stats after replay = %+v, want the first grant only", stats)
	}
	second := pkinitGrant(t, e, pkinitReq("req-3", "alice@example", "leaf-1", "key-material-fresh"))
	if second.GrantID == first.GrantID {
		t.Fatal("distinct requests share one grant id")
	}
}

func TestAgreementKeyAllowedAgainAfterWindow(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-1", "alice", pkinitNow.Add(24*time.Hour))
	pkinitRule(t, e, "alice", "alice@example")
	pkinitGrant(t, e, pkinitReq("req-1", "alice@example", "leaf-1", "key-material-shared"))
	e.SetNow(pkinitNow.Add(31 * time.Minute))
	grant := pkinitGrant(t, e, pkinitReq("req-2", "alice@example", "leaf-1", "key-material-shared"))
	if grant.RequestID != "req-2" || !grant.IssuedAt.Equal(pkinitNow.Add(31*time.Minute)) {
		t.Fatalf("grant after window = %+v, want req-2 issued at the advanced clock", grant)
	}
	if stats := e.Stats(); stats.Grants != 2 {
		t.Fatalf("grants after window = %d, want 2", stats.Grants)
	}
}

func TestRevokeMakesGrantUnusable(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-1", "alice", pkinitNow.Add(24*time.Hour))
	pkinitRule(t, e, "alice", "alice@example")
	grant := pkinitGrant(t, e, pkinitReq("req-1", "alice@example", "leaf-1", "key-material-aaaa"))
	if err := e.Revoke(grant.GrantID); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	revoked, ok := e.Lookup("req-1")
	if !ok || revoked.Usable {
		t.Fatalf("Lookup after revoke = %+v/%v, want a visible unusable grant", revoked, ok)
	}
	if err := e.Revoke(grant.GrantID); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("second revoke error = %v, want ErrGrantRevoked", err)
	}
	if err := e.Revoke("grant-missing"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("unknown revoke error = %v, want ErrGrantNotFound", err)
	}
	stats := e.Stats()
	if stats.Revoked != 1 || stats.UsableGrants != 0 || stats.Grants != 1 {
		t.Fatalf("stats after revoke = %+v, want one revoked grant", stats)
	}
}

func TestConcurrentSubmitProducesSingleGrant(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-1", "alice", pkinitNow.Add(24*time.Hour))
	pkinitRule(t, e, "alice", "alice@example")
	req := pkinitReq("req-1", "alice@example", "leaf-1", "key-material-aaaa")

	const workers = 32
	var wg sync.WaitGroup
	grants := make(chan impl.PkinitGrant, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			grant, err := e.Submit(req)
			grants <- grant
			errs <- err
		}()
	}
	wg.Wait()
	close(grants)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent submit error = %v, want nil", err)
		}
	}
	var grantID string
	for grant := range grants {
		if grantID == "" {
			grantID = grant.GrantID
		}
		if grant.GrantID != grantID {
			t.Fatalf("grant ids diverged: %q vs %q", grant.GrantID, grantID)
		}
	}
	if stats := e.Stats(); stats.Grants != 1 || stats.Requests != 1 {
		t.Fatalf("stats after concurrent submit = %+v, want a single grant", stats)
	}
}

func TestConcurrentSameKeyOnlyOneIssued(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-1", "alice", pkinitNow.Add(24*time.Hour))
	pkinitRule(t, e, "alice", "alice@example")

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		reqID := "req-" + string(rune('a'+i))
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, err := e.Submit(pkinitReq(id, "alice@example", "leaf-1", "key-material-shared"))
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
		case errors.Is(err, impl.ErrKeyReplayed):
			rejected++
		default:
			t.Fatalf("concurrent key error = %v, want nil or ErrKeyReplayed", err)
		}
	}
	if accepted != 1 || rejected != workers-1 {
		t.Fatalf("accepted/rejected = %d/%d, want 1/%d", accepted, rejected, workers-1)
	}
	if stats := e.Stats(); stats.Grants != 1 {
		t.Fatalf("grants after concurrent replay = %d, want 1", stats.Grants)
	}
}

func TestSnapshotRestorePreservesGrantsAndReplayWindow(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-1", "alice", pkinitNow.Add(24*time.Hour))
	pkinitRule(t, e, "alice", "alice@example")
	grant := pkinitGrant(t, e, pkinitReq("req-1", "alice@example", "leaf-1", "key-material-shared"))
	if err := e.Revoke(grant.GrantID); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPkinit(30 * time.Minute)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	revoked, ok := restored.Lookup("req-1")
	if !ok || revoked.Usable {
		t.Fatalf("restored grant = %+v/%v, want a visible unusable grant", revoked, ok)
	}
	if _, err := restored.Submit(pkinitReq("req-2", "alice@example", "leaf-1", "key-material-shared")); !errors.Is(err, impl.ErrKeyReplayed) {
		t.Fatalf("replay after restore error = %v, want ErrKeyReplayed", err)
	}
	fresh := pkinitGrant(t, restored, pkinitReq("req-3", "alice@example", "leaf-1", "key-material-fresh"))
	if fresh.RequestID != "req-3" {
		t.Fatalf("fresh grant = %+v, want req-3", fresh)
	}
	if stats := restored.Stats(); stats.Grants != 2 || stats.Revoked != 1 || stats.UsableGrants != 1 {
		t.Fatalf("restored stats = %+v, want two grants with one revoked", stats)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	e := newPkinit(30 * time.Minute)
	pkinitAnchor(t, e)
	pkinitLeaf(t, e, "leaf-1", "alice", pkinitNow.Add(24*time.Hour))
	pkinitRule(t, e, "alice", "alice@example")
	grant := pkinitGrant(t, e, pkinitReq("req-1", "alice@example", "leaf-1", "key-material-aaaa"))
	if err := e.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := e.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	again, ok := e.Lookup("req-1")
	if !ok || again.GrantID != grant.GrantID || !again.Usable {
		t.Fatalf("grant after bad restore = %+v/%v, want the original grant", again, ok)
	}
	if stats := e.Stats(); stats.Grants != 1 || stats.Anchors != 1 || stats.Rules != 1 {
		t.Fatalf("stats after bad restore = %+v, want the original state", stats)
	}
	repeat := pkinitGrant(t, e, pkinitReq("req-1", "alice@example", "leaf-1", "key-material-aaaa"))
	if repeat.GrantID != grant.GrantID {
		t.Fatalf("repeated grant = %q, want %q", repeat.GrantID, grant.GrantID)
	}
}

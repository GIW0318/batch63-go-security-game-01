package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-auth-14"
)

const (
	issuerA   = "issuer-a"
	issuerB   = "issuer-b"
	subjectA  = "subject-a"
	statusURL = "https://status.example.com/marks"
)

func newRegistry(maxMarks int) *impl.FederationTrustMarkRegistry {
	return impl.NewFederationTrustMarkRegistry(impl.RegistryConfig{MaxMarksPerIssuer: maxMarks})
}

func authorizeA(t *testing.T, r *impl.FederationTrustMarkRegistry) {
	t.Helper()
	if err := r.AuthorizeIssuer(issuerA, "edu"); err != nil {
		t.Fatalf("AuthorizeIssuer failed: %v", err)
	}
}

func eduMark(markID string) impl.TrustMark {
	return impl.TrustMark{
		MarkID:        markID,
		Issuer:        issuerA,
		Subject:       subjectA,
		Scope:         "edu",
		StatusURL:     statusURL,
		IssuedAtStep:  10,
		ExpiresAtStep: 20,
	}
}

func issueMark(t *testing.T, r *impl.FederationTrustMarkRegistry, mark impl.TrustMark) {
	t.Helper()
	if err := r.Issue(mark, mark.IssuedAtStep); err != nil {
		t.Fatalf("Issue(%q) failed: %v", mark.MarkID, err)
	}
}

func publishValid(t *testing.T, r *impl.FederationTrustMarkRegistry, markID string) {
	t.Helper()
	if err := r.PublishStatus(markID, issuerA, "valid"); err != nil {
		t.Fatalf("PublishStatus(%q) failed: %v", markID, err)
	}
}

func TestAuthorizeIssuerValidatesAndRejectsDuplicates(t *testing.T) {
	r := newRegistry(4)
	if err := r.AuthorizeIssuer("", "edu"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidRequest", err)
	}
	if err := r.AuthorizeIssuer(issuerA, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank prefix error = %v, want ErrInvalidRequest", err)
	}
	authorizeA(t, r)
	if err := r.AuthorizeIssuer(issuerA, "edu"); !errors.Is(err, impl.ErrGrantExists) {
		t.Fatalf("duplicate authorization error = %v, want ErrGrantExists", err)
	}
	if err := r.WithdrawIssuerGrant(issuerA, "edu"); err != nil {
		t.Fatalf("WithdrawIssuerGrant failed: %v", err)
	}
	if err := r.WithdrawIssuerGrant(issuerA, "edu"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("second withdrawal error = %v, want ErrGrantNotFound", err)
	}
	if stats := r.Stats(); stats.Grants != 0 {
		t.Fatalf("grant count = %d, want 0", stats.Grants)
	}
}

func TestIssueRequiresCoveringGrant(t *testing.T) {
	r := newRegistry(4)
	if err := r.Issue(eduMark("edu.mark.1"), 10); !errors.Is(err, impl.ErrIssuerUnauthorized) {
		t.Fatalf("unauthorized issue error = %v, want ErrIssuerUnauthorized", err)
	}
	authorizeA(t, r)
	if err := r.Issue(eduMark("edu.mark.1"), 10); err != nil {
		t.Fatalf("authorized issue failed: %v", err)
	}
	if stats := r.Stats(); stats.Marks != 1 {
		t.Fatalf("mark count = %d, want 1", stats.Marks)
	}
}

func TestIssueValidatesFieldsAndRejectsDuplicates(t *testing.T) {
	r := newRegistry(4)
	authorizeA(t, r)
	blankID := eduMark("")
	if err := r.Issue(blankID, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank mark id error = %v, want ErrInvalidRequest", err)
	}
	blankIssuer := eduMark("edu.mark.1")
	blankIssuer.Issuer = ""
	if err := r.Issue(blankIssuer, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank issuer field error = %v, want ErrInvalidRequest", err)
	}
	blankSubject := eduMark("edu.mark.1")
	blankSubject.Subject = ""
	if err := r.Issue(blankSubject, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	blankStatus := eduMark("edu.mark.1")
	blankStatus.StatusURL = ""
	if err := r.Issue(blankStatus, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank status address error = %v, want ErrInvalidRequest", err)
	}
	badExpiry := eduMark("edu.mark.1")
	badExpiry.ExpiresAtStep = 10
	if err := r.Issue(badExpiry, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("expiry equal to issue step error = %v, want ErrInvalidRequest", err)
	}
	issueMark(t, r, eduMark("edu.mark.1"))
	if err := r.Issue(eduMark("edu.mark.1"), 12); !errors.Is(err, impl.ErrMarkExists) {
		t.Fatalf("duplicate mark error = %v, want ErrMarkExists", err)
	}
}

func TestIssueEnforcesPerIssuerBudget(t *testing.T) {
	r := newRegistry(1)
	authorizeA(t, r)
	issueMark(t, r, eduMark("edu.mark.1"))
	if err := r.Issue(eduMark("edu.mark.2"), 10); !errors.Is(err, impl.ErrMarkBudget) {
		t.Fatalf("second mark error = %v, want ErrMarkBudget", err)
	}
	if stats := r.Stats(); stats.Marks != 1 {
		t.Fatalf("mark count = %d, want 1", stats.Marks)
	}
}

func TestVerifyAcceptsValidMark(t *testing.T) {
	r := newRegistry(4)
	authorizeA(t, r)
	issueMark(t, r, eduMark("edu.mark.1"))
	publishValid(t, r, "edu.mark.1")
	verified, err := r.Verify("edu.mark.1", issuerA, subjectA, 15)
	if err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if verified.MarkID != "edu.mark.1" || verified.Issuer != issuerA || verified.Subject != subjectA {
		t.Fatalf("verified mark = %+v, want the issued record", verified)
	}
	stats := r.Stats()
	if stats.Verifications != 1 || stats.Accepted != 1 || stats.Rejected != 0 {
		t.Fatalf("stats after verify = %+v, want one acceptance", stats)
	}
}

func TestVerifyRejectsUnknownMark(t *testing.T) {
	r := newRegistry(4)
	if _, err := r.Verify("edu.mark.ghost", issuerA, subjectA, 10); !errors.Is(err, impl.ErrMarkNotFound) {
		t.Fatalf("unknown mark error = %v, want ErrMarkNotFound", err)
	}
	if stats := r.Stats(); stats.Verifications != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestVerifyRejectsExpiredMark(t *testing.T) {
	r := newRegistry(4)
	authorizeA(t, r)
	issueMark(t, r, eduMark("edu.mark.1"))
	publishValid(t, r, "edu.mark.1")
	if _, err := r.Verify("edu.mark.1", issuerA, subjectA, 20); err != nil {
		t.Fatalf("verify at expiry step failed: %v", err)
	}
	if _, err := r.Verify("edu.mark.1", issuerA, subjectA, 21); !errors.Is(err, impl.ErrMarkExpired) {
		t.Fatalf("verify past expiry error = %v, want ErrMarkExpired", err)
	}
	stats := r.Stats()
	if stats.Verifications != 2 || stats.Accepted != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one acceptance and one rejection", stats)
	}
}

func TestVerifyRejectsRevokedStatus(t *testing.T) {
	r := newRegistry(4)
	authorizeA(t, r)
	issueMark(t, r, eduMark("edu.mark.1"))
	if err := r.PublishStatus("edu.mark.1", issuerA, "revoked"); err != nil {
		t.Fatalf("PublishStatus failed: %v", err)
	}
	if _, err := r.Verify("edu.mark.1", issuerA, subjectA, 15); !errors.Is(err, impl.ErrMarkRevoked) {
		t.Fatalf("revoked mark error = %v, want ErrMarkRevoked", err)
	}
}

func TestVerifyRejectsWithdrawnIssuerGrant(t *testing.T) {
	r := newRegistry(4)
	authorizeA(t, r)
	issueMark(t, r, eduMark("edu.mark.1"))
	publishValid(t, r, "edu.mark.1")
	if _, err := r.Verify("edu.mark.1", issuerA, subjectA, 15); err != nil {
		t.Fatalf("verify before withdrawal failed: %v", err)
	}
	if err := r.WithdrawIssuerGrant(issuerA, "edu"); err != nil {
		t.Fatalf("WithdrawIssuerGrant failed: %v", err)
	}
	if _, err := r.Verify("edu.mark.1", issuerA, subjectA, 15); !errors.Is(err, impl.ErrIssuerUnauthorized) {
		t.Fatalf("verify after withdrawal error = %v, want ErrIssuerUnauthorized", err)
	}
}

func TestPublishStatusValidatesInput(t *testing.T) {
	r := newRegistry(4)
	if err := r.PublishStatus("edu.mark.1", issuerA, "valid"); !errors.Is(err, impl.ErrMarkNotFound) {
		t.Fatalf("status for unknown mark error = %v, want ErrMarkNotFound", err)
	}
	authorizeA(t, r)
	issueMark(t, r, eduMark("edu.mark.1"))
	if err := r.PublishStatus("edu.mark.1", issuerA, "expired"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid status error = %v, want ErrInvalidRequest", err)
	}
	publishValid(t, r, "edu.mark.1")
	state, ok := r.Status("edu.mark.1", issuerA)
	if !ok || state != "valid" {
		t.Fatalf("Status = %q/%v, want valid/true", state, ok)
	}
	if _, ok := r.Status("edu.mark.ghost", issuerA); ok {
		t.Fatal("Status found an unknown mark")
	}
}

func TestStatsCountsVerifications(t *testing.T) {
	r := newRegistry(4)
	authorizeA(t, r)
	issueMark(t, r, eduMark("edu.mark.1"))
	issueMark(t, r, eduMark("edu.mark.2"))
	publishValid(t, r, "edu.mark.1")
	publishValid(t, r, "edu.mark.2")
	for i := 0; i < 3; i++ {
		if _, err := r.Verify("edu.mark.1", issuerA, subjectA, 15); err != nil {
			t.Fatalf("verify %d failed: %v", i, err)
		}
	}
	if _, err := r.Verify("edu.mark.ghost", issuerA, subjectA, 15); !errors.Is(err, impl.ErrMarkNotFound) {
		t.Fatalf("unknown mark error = %v, want ErrMarkNotFound", err)
	}
	stats := r.Stats()
	if stats.Grants != 1 || stats.Marks != 2 || stats.Verifications != 4 || stats.Accepted != 3 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want 1/2/4/3/1", stats)
	}
}

func TestSnapshotRestorePreservesRegistry(t *testing.T) {
	r := newRegistry(4)
	authorizeA(t, r)
	issueMark(t, r, eduMark("edu.mark.1"))
	issueMark(t, r, eduMark("edu.mark.2"))
	publishValid(t, r, "edu.mark.1")
	publishValid(t, r, "edu.mark.2")
	if _, err := r.Verify("edu.mark.1", issuerA, subjectA, 15); err != nil {
		t.Fatalf("verify before snapshot failed: %v", err)
	}
	before := r.Stats()
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRegistry(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	if _, err := restored.Verify("edu.mark.1", issuerA, subjectA, 15); err != nil {
		t.Fatalf("verify after restore failed: %v", err)
	}
	if _, err := restored.Verify("edu.mark.2", issuerA, subjectA, 15); err != nil {
		t.Fatalf("verify of the second mark after restore failed: %v", err)
	}
	after := restored.Stats()
	if after.Grants != before.Grants || after.Marks != before.Marks || after.Verifications != before.Verifications+2 || after.Accepted != before.Accepted+2 || after.Rejected != before.Rejected {
		t.Fatalf("stats after restore = %+v, want %+v plus two acceptances", after, before)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	r := newRegistry(4)
	authorizeA(t, r)
	issueMark(t, r, eduMark("edu.mark.1"))
	publishValid(t, r, "edu.mark.1")
	before := r.Stats()
	if err := r.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := r.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	state, ok := r.Status("edu.mark.1", issuerA)
	if !ok || state != "valid" {
		t.Fatalf("status after bad restore = %q/%v, want valid/true", state, ok)
	}
}

func TestConcurrentIssueSameMark(t *testing.T) {
	r := newRegistry(4)
	authorizeA(t, r)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- r.Issue(eduMark("edu.mark.1"), 10)
		}()
	}
	wg.Wait()
	close(errs)

	issued := 0
	duplicates := 0
	for err := range errs {
		switch {
		case err == nil:
			issued++
		case errors.Is(err, impl.ErrMarkExists):
			duplicates++
		default:
			t.Fatalf("concurrent issue error = %v, want nil or ErrMarkExists", err)
		}
	}
	if issued != 1 || duplicates != workers-1 {
		t.Fatalf("outcomes = %d issued and %d duplicates, want 1 and %d", issued, duplicates, workers-1)
	}
	if stats := r.Stats(); stats.Marks != 1 {
		t.Fatalf("mark count after concurrent issue = %d, want 1", stats.Marks)
	}
}

func TestBudgetIsPerIssuer(t *testing.T) {
	r := newRegistry(1)
	authorizeA(t, r)
	if err := r.AuthorizeIssuer(issuerB, "org"); err != nil {
		t.Fatalf("AuthorizeIssuer(issuer-b) failed: %v", err)
	}
	issueMark(t, r, eduMark("edu.mark.1"))
	otherMark := eduMark("org.mark.1")
	otherMark.Issuer = issuerB
	otherMark.Scope = "org"
	issueMark(t, r, otherMark)
	if err := r.Issue(eduMark("edu.mark.2"), 10); !errors.Is(err, impl.ErrMarkBudget) {
		t.Fatalf("second mark for issuer-a error = %v, want ErrMarkBudget", err)
	}
	if stats := r.Stats(); stats.Marks != 2 || stats.Grants != 2 {
		t.Fatalf("stats = %+v, want two marks and two grants", stats)
	}
}

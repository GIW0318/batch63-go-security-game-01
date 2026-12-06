package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-auth-03"
)

var relatedNow = time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)

func newOriginRegistry(maxOrigins int) *impl.WebauthnRelatedOriginRegistry {
	r := impl.NewWebauthnRelatedOriginRegistry(impl.RelatedOriginConfig{MaxOriginsPerStatement: maxOrigins})
	r.SetNow(relatedNow)
	return r
}

func mustPublishStatement(t *testing.T, r *impl.WebauthnRelatedOriginRegistry, domain string, origins []string, expiresAt time.Time) int {
	t.Helper()
	version, err := r.Publish(domain, origins, expiresAt)
	if err != nil {
		t.Fatalf("Publish(%q) failed: %v", domain, err)
	}
	return version
}

func TestPublishValidation(t *testing.T) {
	r := newOriginRegistry(4)
	expiry := relatedNow.Add(time.Hour)
	if _, err := r.Publish("   ", []string{"https://app.example.com"}, expiry); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank domain error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.Publish("example.com", nil, expiry); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty origins error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.Publish("example.com", []string{"https://app.example.com/path"}, expiry); !errors.Is(err, impl.ErrInvalidOrigin) {
		t.Fatalf("origin with path error = %v, want ErrInvalidOrigin", err)
	}
	if _, err := r.Publish("example.com", []string{"app.example.com"}, expiry); !errors.Is(err, impl.ErrInvalidOrigin) {
		t.Fatalf("origin without scheme error = %v, want ErrInvalidOrigin", err)
	}
	if _, err := r.Publish("example.com", []string{"https://app.example.com", "https://app.example.com"}, expiry); !errors.Is(err, impl.ErrDuplicateOrigin) {
		t.Fatalf("duplicate origin error = %v, want ErrDuplicateOrigin", err)
	}
	if version, ok := r.Version("example.com"); ok || version != 0 {
		t.Fatalf("version after rejected publishes = %d/%v, want 0/false", version, ok)
	}
}

func TestPublishVersionMonotonic(t *testing.T) {
	r := newOriginRegistry(4)
	first := mustPublishStatement(t, r, "example.com", []string{"https://app.example.com"}, relatedNow.Add(time.Hour))
	second := mustPublishStatement(t, r, "example.com", []string{"https://app.example.com", "https://login.example.com"}, relatedNow.Add(2*time.Hour))
	if first != 1 || second != 2 {
		t.Fatalf("published versions = %d and %d, want 1 and 2", first, second)
	}
	if version, ok := r.Version("example.com"); !ok || version != 2 {
		t.Fatalf("Version = %d/%v, want 2/true", version, ok)
	}
	if version, ok := r.Version("other.example"); ok || version != 0 {
		t.Fatalf("Version of unpublished domain = %d/%v, want 0/false", version, ok)
	}
}

func TestPublishOriginBudget(t *testing.T) {
	r := newOriginRegistry(2)
	if _, err := r.Publish("example.com", []string{"https://a.example.com", "https://b.example.com", "https://c.example.com"}, relatedNow.Add(time.Hour)); !errors.Is(err, impl.ErrStatementTooLarge) {
		t.Fatalf("over budget error = %v, want ErrStatementTooLarge", err)
	}
	if _, ok := r.Statement("example.com"); ok {
		t.Fatal("over budget publish left a statement behind")
	}
	version := mustPublishStatement(t, r, "example.com", []string{"https://a.example.com", "https://b.example.com"}, relatedNow.Add(time.Hour))
	if version != 1 {
		t.Fatalf("first accepted version = %d, want 1", version)
	}
}

func TestPublishRejectsPastExpiry(t *testing.T) {
	r := newOriginRegistry(4)
	origins := []string{"https://app.example.com"}
	if _, err := r.Publish("example.com", origins, relatedNow); !errors.Is(err, impl.ErrInvalidStatement) {
		t.Fatalf("expiry equal to now error = %v, want ErrInvalidStatement", err)
	}
	if _, err := r.Publish("example.com", origins, relatedNow.Add(-time.Minute)); !errors.Is(err, impl.ErrInvalidStatement) {
		t.Fatalf("past expiry error = %v, want ErrInvalidStatement", err)
	}
	if _, err := r.Publish("example.com", origins, time.Time{}); !errors.Is(err, impl.ErrInvalidStatement) {
		t.Fatalf("zero expiry error = %v, want ErrInvalidStatement", err)
	}
	if _, ok := r.Statement("example.com"); ok {
		t.Fatal("rejected expiry left a statement behind")
	}
}

func TestStatementReflectsLatestPublish(t *testing.T) {
	r := newOriginRegistry(4)
	mustPublishStatement(t, r, "example.com", []string{"https://app.example.com"}, relatedNow.Add(time.Hour))
	expiry := relatedNow.Add(2 * time.Hour)
	mustPublishStatement(t, r, "example.com", []string{"https://app.example.com", "https://login.example.com"}, expiry)
	statement, ok := r.Statement("example.com")
	if !ok || statement.Version != 2 || len(statement.Origins) != 2 {
		t.Fatalf("statement = %+v/%v, want version 2 with two origins", statement, ok)
	}
	if !statement.IssuedAt.Equal(relatedNow) || !statement.ExpiresAt.Equal(expiry) {
		t.Fatalf("statement window = %v..%v, want %v..%v", statement.IssuedAt, statement.ExpiresAt, relatedNow, expiry)
	}
	if err := r.Check("example.com", "https://login.example.com"); err != nil {
		t.Fatalf("Check newest origin failed: %v", err)
	}
	if err := r.Check("example.com", "https://app.example.com"); err != nil {
		t.Fatalf("Check retained origin failed: %v", err)
	}
}

func TestCheckAllowsListedOrigin(t *testing.T) {
	r := newOriginRegistry(4)
	mustPublishStatement(t, r, "example.com", []string{"https://app.example.com"}, relatedNow.Add(time.Hour))
	if err := r.Check("example.com", "https://app.example.com"); err != nil {
		t.Fatalf("Check listed origin failed: %v", err)
	}
	allowed, err := r.Allows("example.com", "https://app.example.com")
	if err != nil || !allowed {
		t.Fatalf("Allows listed origin = %v/%v, want true/nil", allowed, err)
	}
}

func TestCheckRejectsUnlistedOrigin(t *testing.T) {
	r := newOriginRegistry(4)
	mustPublishStatement(t, r, "example.com", []string{"https://app.example.com"}, relatedNow.Add(time.Hour))
	if err := r.Check("example.com", "https://other.example.net"); !errors.Is(err, impl.ErrOriginNotListed) {
		t.Fatalf("Check unlisted origin error = %v, want ErrOriginNotListed", err)
	}
	allowed, err := r.Allows("example.com", "https://other.example.net")
	if allowed || !errors.Is(err, impl.ErrOriginNotListed) {
		t.Fatalf("Allows unlisted origin = %v/%v, want false/ErrOriginNotListed", allowed, err)
	}
}

func TestCheckRejectsUnknownDomain(t *testing.T) {
	r := newOriginRegistry(4)
	if err := r.Check("example.com", "https://app.example.com"); !errors.Is(err, impl.ErrStatementMissing) {
		t.Fatalf("Check unknown domain error = %v, want ErrStatementMissing", err)
	}
	allowed, err := r.Allows("example.com", "https://app.example.com")
	if allowed || !errors.Is(err, impl.ErrStatementMissing) {
		t.Fatalf("Allows unknown domain = %v/%v, want false/ErrStatementMissing", allowed, err)
	}
}

func TestCheckRejectsExpiredStatement(t *testing.T) {
	r := newOriginRegistry(4)
	mustPublishStatement(t, r, "example.com", []string{"https://app.example.com"}, relatedNow.Add(10*time.Minute))
	r.SetNow(relatedNow.Add(9 * time.Minute))
	if err := r.Check("example.com", "https://app.example.com"); err != nil {
		t.Fatalf("Check before expiry failed: %v", err)
	}
	r.SetNow(relatedNow.Add(10 * time.Minute))
	if err := r.Check("example.com", "https://app.example.com"); !errors.Is(err, impl.ErrStatementExpired) {
		t.Fatalf("Check at expiry error = %v, want ErrStatementExpired", err)
	}
}

func TestWithdrawRemovesStatement(t *testing.T) {
	r := newOriginRegistry(4)
	mustPublishStatement(t, r, "example.com", []string{"https://app.example.com"}, relatedNow.Add(time.Hour))
	if err := r.Withdraw("example.com"); err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	if err := r.Check("example.com", "https://app.example.com"); !errors.Is(err, impl.ErrStatementMissing) {
		t.Fatalf("Check after withdraw error = %v, want ErrStatementMissing", err)
	}
	if err := r.Withdraw("example.com"); !errors.Is(err, impl.ErrStatementMissing) {
		t.Fatalf("second withdraw error = %v, want ErrStatementMissing", err)
	}
	if stats := r.Stats(); stats.Domains != 0 || stats.Origins != 0 {
		t.Fatalf("stats after withdraw = %+v, want no domains or origins", stats)
	}
}

func TestStatsCountsDomainsOriginsExpired(t *testing.T) {
	r := newOriginRegistry(4)
	mustPublishStatement(t, r, "example.com", []string{"https://app.example.com", "https://login.example.com"}, relatedNow.Add(time.Hour))
	mustPublishStatement(t, r, "example.net", []string{"https://app.example.net"}, relatedNow.Add(2*time.Hour))
	stats := r.Stats()
	if stats.Domains != 2 || stats.Origins != 3 || stats.Expired != 0 {
		t.Fatalf("stats = %+v, want 2 domains, 3 origins and 0 expired", stats)
	}
	r.SetNow(relatedNow.Add(time.Hour))
	stats = r.Stats()
	if stats.Domains != 2 || stats.Origins != 3 || stats.Expired != 1 {
		t.Fatalf("stats at first expiry = %+v, want 2 domains, 3 origins and 1 expired", stats)
	}
}

func TestConcurrentPublishKeepsVersionsUnique(t *testing.T) {
	const workers = 6
	r := newOriginRegistry(4)
	origins := []string{"https://app.example.com"}
	expiry := relatedNow.Add(time.Hour)
	var wg sync.WaitGroup
	results := make(chan struct {
		version int
		err     error
	}, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			version, err := r.Publish("example.com", origins, expiry)
			results <- struct {
				version int
				err     error
			}{version: version, err: err}
		}()
	}
	wg.Wait()
	close(results)
	seen := make(map[int]bool, workers)
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent publish error = %v, want nil", result.err)
		}
		if seen[result.version] {
			t.Fatalf("version %d was published twice", result.version)
		}
		seen[result.version] = true
	}
	for version := 1; version <= workers; version++ {
		if !seen[version] {
			t.Fatalf("published versions = %v, want 1..%d", seen, workers)
		}
	}
	if version, ok := r.Version("example.com"); !ok || version != workers {
		t.Fatalf("final version = %d/%v, want %d/true", version, ok, workers)
	}
}

func TestSnapshotRestoreKeepsStatements(t *testing.T) {
	r := newOriginRegistry(8)
	mustPublishStatement(t, r, "example.com", []string{"https://app.example.com"}, relatedNow.Add(time.Hour))
	mustPublishStatement(t, r, "example.com", []string{"https://app.example.com", "https://login.example.com"}, relatedNow.Add(2*time.Hour))
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newOriginRegistry(1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if cfg := restored.Config(); cfg.MaxOriginsPerStatement != 8 {
		t.Fatalf("restored origin budget = %d, want 8", cfg.MaxOriginsPerStatement)
	}
	version, ok := restored.Version("example.com")
	if !ok || version != 2 {
		t.Fatalf("restored version = %d/%v, want 2/true", version, ok)
	}
	statement, ok := restored.Statement("example.com")
	if !ok || len(statement.Origins) != 2 {
		t.Fatalf("restored statement = %+v/%v, want two origins", statement, ok)
	}
	if err := restored.Check("example.com", "https://app.example.com"); err != nil {
		t.Fatalf("Check after restore failed: %v", err)
	}
	next := mustPublishStatement(t, restored, "example.com", []string{"https://app.example.com"}, relatedNow.Add(3*time.Hour))
	if next != 3 {
		t.Fatalf("version after restore = %d, want 3", next)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	r := newOriginRegistry(4)
	mustPublishStatement(t, r, "example.com", []string{"https://app.example.com"}, relatedNow.Add(time.Hour))
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore([]byte("not-a-statement-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	version, ok := r.Version("example.com")
	if !ok || version != 1 {
		t.Fatalf("version after bad restore = %d/%v, want 1/true", version, ok)
	}
	if err := r.Check("example.com", "https://app.example.com"); err != nil {
		t.Fatalf("Check after bad restore failed: %v", err)
	}
}

func TestAllowsReportsCheckResult(t *testing.T) {
	r := newOriginRegistry(4)
	mustPublishStatement(t, r, "example.com", []string{"https://app.example.com"}, relatedNow.Add(time.Hour))
	allowed, err := r.Allows("example.com", "https://app.example.com")
	if err != nil || !allowed {
		t.Fatalf("Allows listed = %v/%v, want true/nil", allowed, err)
	}
	allowed, err = r.Allows("example.com", "https://other.example.net")
	if allowed || !errors.Is(err, impl.ErrOriginNotListed) {
		t.Fatalf("Allows unlisted = %v/%v, want false/ErrOriginNotListed", allowed, err)
	}
	allowed, err = r.Allows("unknown.example", "https://app.example.com")
	if allowed || !errors.Is(err, impl.ErrStatementMissing) {
		t.Fatalf("Allows unknown domain = %v/%v, want false/ErrStatementMissing", allowed, err)
	}
}

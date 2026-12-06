package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-auth-19"
)

func newSnapshot(maxResources int) *impl.ResourceMetadataSnapshot {
	return impl.NewResourceMetadataSnapshot(impl.SnapshotConfig{MaxResources: maxResources})
}

func metadata(resourceID string, version int, servers, scopes []string) impl.ResourceMetadata {
	return impl.ResourceMetadata{
		ResourceID:           resourceID,
		AuthorizationServers: servers,
		Scopes:               scopes,
		Version:              version,
	}
}

func mustRegisterSnapshot(t *testing.T, s *impl.ResourceMetadataSnapshot, meta impl.ResourceMetadata) {
	t.Helper()
	if err := s.RegisterSnapshot(meta); err != nil {
		t.Fatalf("RegisterSnapshot(%+v) failed: %v", meta, err)
	}
}

func mustAuthorize(t *testing.T, s *impl.ResourceMetadataSnapshot, resourceID string, token impl.TokenClaims) impl.AuthorizationDecision {
	t.Helper()
	decision, err := s.Authorize(resourceID, token)
	if err != nil {
		t.Fatalf("Authorize(%q, %+v) failed: %v", resourceID, token, err)
	}
	return decision
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestRegisterSnapshotValidatesMetadata(t *testing.T) {
	s := newSnapshot(4)
	cases := []impl.ResourceMetadata{
		{Version: 1},
		{ResourceID: "res-1", AuthorizationServers: []string{"issuer-a"}, Scopes: []string{"read"}},
		{ResourceID: "res-1", AuthorizationServers: []string{""}, Scopes: []string{"read"}, Version: 1},
		{ResourceID: "res-1", AuthorizationServers: []string{"issuer-a"}, Scopes: []string{"read", "read"}, Version: 1},
		{ResourceID: "res-1", AuthorizationServers: []string{"issuer-a", "issuer-a"}, Scopes: []string{"read"}, Version: 1},
	}
	for i, meta := range cases {
		if err := s.RegisterSnapshot(meta); !errors.Is(err, impl.ErrInvalidMetadata) {
			t.Fatalf("case %d error = %v, want ErrInvalidMetadata", i, err)
		}
	}
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a"}, []string{"read"}))
	stats := s.Stats()
	if stats.Resources != 1 || stats.Snapshots != 1 || stats.StaleRejected != 0 {
		t.Fatalf("stats after registration = %+v, want one snapshot", stats)
	}
}

func TestRegisterSnapshotRejectsStaleVersion(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-1", 2, []string{"issuer-a"}, []string{"read"}))
	if err := s.RegisterSnapshot(metadata("res-1", 1, []string{"issuer-a"}, []string{"read"})); !errors.Is(err, impl.ErrStaleSnapshot) {
		t.Fatalf("older version error = %v, want ErrStaleSnapshot", err)
	}
	if err := s.RegisterSnapshot(metadata("res-1", 2, []string{"issuer-b"}, []string{"write"})); !errors.Is(err, impl.ErrStaleSnapshot) {
		t.Fatalf("same version error = %v, want ErrStaleSnapshot", err)
	}
	stored, ok := s.ResourceMetadata("res-1")
	if !ok || stored.Version != 2 || !equalStrings(stored.AuthorizationServers, []string{"issuer-a"}) {
		t.Fatalf("stored snapshot after stale registrations = %+v/%v", stored, ok)
	}
	stats := s.Stats()
	if stats.Snapshots != 1 || stats.StaleRejected != 2 {
		t.Fatalf("stats after stale registrations = %+v", stats)
	}
}

func TestNewSnapshotReplacesIssuerSet(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a", "issuer-b"}, []string{"read"}))
	decision := mustAuthorize(t, s, "res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read"}})
	if !decision.Accepted {
		t.Fatalf("decision before replacement = %+v, want accepted", decision)
	}
	mustRegisterSnapshot(t, s, metadata("res-1", 2, []string{"issuer-b"}, []string{"read"}))
	if _, err := s.Authorize("res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read"}}); !errors.Is(err, impl.ErrIssuerNotAllowed) {
		t.Fatalf("retired issuer error = %v, want ErrIssuerNotAllowed", err)
	}
	decision = mustAuthorize(t, s, "res-1", impl.TokenClaims{Issuer: "issuer-b", Scopes: []string{"read"}})
	if !decision.Accepted {
		t.Fatalf("decision after replacement = %+v, want accepted", decision)
	}
}

func TestResourceBudgetCapsResources(t *testing.T) {
	s := newSnapshot(1)
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a"}, []string{"read"}))
	if err := s.RegisterSnapshot(metadata("res-2", 1, []string{"issuer-a"}, []string{"read"})); !errors.Is(err, impl.ErrResourceBudget) {
		t.Fatalf("second resource error = %v, want ErrResourceBudget", err)
	}
	if stats := s.Stats(); stats.Resources != 1 || stats.Snapshots != 1 {
		t.Fatalf("stats at resource budget = %+v", stats)
	}
	if _, err := s.Authorize("res-2", impl.TokenClaims{Issuer: "issuer-a"}); !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("authorize of rejected resource error = %v, want ErrResourceUnknown", err)
	}
}

func TestAuthorizeUnknownResource(t *testing.T) {
	s := newSnapshot(4)
	decision, err := s.Authorize("res-missing", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read"}})
	if !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("unknown resource error = %v, want ErrResourceUnknown", err)
	}
	if decision.Accepted || len(decision.Granted) != 0 {
		t.Fatalf("decision for unknown resource = %+v, want a denial", decision)
	}
	if stats := s.Stats(); stats.Denials != 1 || stats.Authorizations != 0 {
		t.Fatalf("stats after unknown resource = %+v", stats)
	}
}

func TestAuthorizeRejectsUnknownIssuer(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a"}, []string{"read"}))
	mustAuthorize(t, s, "res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read"}})
	if _, err := s.Authorize("res-1", impl.TokenClaims{Issuer: "issuer-b", Scopes: []string{"read"}}); !errors.Is(err, impl.ErrIssuerNotAllowed) {
		t.Fatalf("unknown issuer error = %v, want ErrIssuerNotAllowed", err)
	}
	stats := s.Stats()
	if stats.Authorizations != 1 || stats.Denials != 1 {
		t.Fatalf("stats after unknown issuer = %+v", stats)
	}
}

func TestAuthorizeRejectsUndeclaredScope(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a"}, []string{"read", "write"}))
	decision, err := s.Authorize("res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read", "admin"}})
	if !errors.Is(err, impl.ErrScopeNotGranted) {
		t.Fatalf("undeclared scope error = %v, want ErrScopeNotGranted", err)
	}
	if decision.Accepted || len(decision.Granted) != 0 {
		t.Fatalf("decision for undeclared scope = %+v, want a denial without grants", decision)
	}
	if stats := s.Stats(); stats.Denials != 1 || stats.Authorizations != 0 {
		t.Fatalf("stats after undeclared scope = %+v", stats)
	}
}

func TestAuthorizeAcceptsSubsetAndSortsGrant(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a"}, []string{"write", "read"}))
	decision := mustAuthorize(t, s, "res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"write", "read", "write"}})
	if !decision.Accepted || decision.ResourceID != "res-1" || decision.Issuer != "issuer-a" {
		t.Fatalf("accepted decision = %+v", decision)
	}
	if !equalStrings(decision.Granted, []string{"read", "write"}) {
		t.Fatalf("granted scopes = %v, want [read write]", decision.Granted)
	}
	if stats := s.Stats(); stats.Authorizations != 1 || stats.Denials != 0 {
		t.Fatalf("stats after accepted check = %+v", stats)
	}
}

func TestAuthorizeEmptyScopeList(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a"}, []string{"read"}))
	decision := mustAuthorize(t, s, "res-1", impl.TokenClaims{Issuer: "issuer-a"})
	if !decision.Accepted || len(decision.Granted) != 0 {
		t.Fatalf("decision with no requested scopes = %+v, want accepted with no grants", decision)
	}
}

func TestCatalogLookupsAreSorted(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-b", 1, []string{"issuer-z", "issuer-a"}, []string{"write", "read"}))
	mustRegisterSnapshot(t, s, metadata("res-a", 1, []string{"issuer-m"}, []string{"read"}))
	if got := s.Resources(); !equalStrings(got, []string{"res-a", "res-b"}) {
		t.Fatalf("Resources = %v, want [res-a res-b]", got)
	}
	issuers, ok := s.Issuers("res-b")
	if !ok || !equalStrings(issuers, []string{"issuer-a", "issuer-z"}) {
		t.Fatalf("Issuers = %v/%v, want [issuer-a issuer-z]", issuers, ok)
	}
	scopes, ok := s.DeclaredScopes("res-b")
	if !ok || !equalStrings(scopes, []string{"read", "write"}) {
		t.Fatalf("DeclaredScopes = %v/%v, want [read write]", scopes, ok)
	}
	stored, ok := s.ResourceMetadata("res-b")
	if !ok || stored.ResourceID != "res-b" || stored.Version != 1 {
		t.Fatalf("ResourceMetadata = %+v/%v", stored, ok)
	}
	if _, ok := s.Issuers("res-missing"); ok {
		t.Fatal("Issuers of an unknown resource reported a set")
	}
	if _, ok := s.ResourceMetadata("res-missing"); ok {
		t.Fatal("ResourceMetadata of an unknown resource reported a snapshot")
	}
}

func TestRevokeResource(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a"}, []string{"read"}))
	if err := s.RevokeResource("res-1"); err != nil {
		t.Fatalf("RevokeResource failed: %v", err)
	}
	if _, err := s.Authorize("res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read"}}); !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("authorize after revocation error = %v, want ErrResourceUnknown", err)
	}
	if _, ok := s.ResourceMetadata("res-1"); ok {
		t.Fatal("revoked resource still reports a snapshot")
	}
	if err := s.RevokeResource("res-1"); !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("second revocation error = %v, want ErrResourceUnknown", err)
	}
	if stats := s.Stats(); stats.Resources != 0 {
		t.Fatalf("stats after revocation = %+v, want no resource", stats)
	}
}

func TestStatsCounters(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a"}, []string{"read"}))
	if err := s.RegisterSnapshot(metadata("res-1", 1, []string{"issuer-b"}, []string{"write"})); !errors.Is(err, impl.ErrStaleSnapshot) {
		t.Fatalf("stale snapshot error = %v, want ErrStaleSnapshot", err)
	}
	if _, err := s.Authorize("res-missing", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read"}}); !errors.Is(err, impl.ErrResourceUnknown) {
		t.Fatalf("unknown resource error = %v, want ErrResourceUnknown", err)
	}
	mustAuthorize(t, s, "res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read"}})
	want := impl.SnapshotStats{Resources: 1, Snapshots: 1, StaleRejected: 1, Authorizations: 1, Denials: 1}
	if stats := s.Stats(); stats != want {
		t.Fatalf("stats = %+v, want %+v", stats, want)
	}
}

func TestSnapshotRestorePreservesVersions(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a"}, []string{"read"}))
	mustRegisterSnapshot(t, s, metadata("res-1", 2, []string{"issuer-b"}, []string{"write"}))
	mustRegisterSnapshot(t, s, metadata("res-2", 1, []string{"issuer-c"}, []string{"read"}))
	if err := s.RevokeResource("res-2"); err != nil {
		t.Fatalf("RevokeResource failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSnapshot(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), s.Config())
	}
	if restored.Stats() != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
	stored, ok := restored.ResourceMetadata("res-1")
	if !ok || stored.Version != 2 || !equalStrings(stored.Scopes, []string{"write"}) {
		t.Fatalf("restored metadata = %+v/%v", stored, ok)
	}
	if _, err := restored.Authorize("res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"write"}}); !errors.Is(err, impl.ErrIssuerNotAllowed) {
		t.Fatalf("retired issuer after restore error = %v, want ErrIssuerNotAllowed", err)
	}
	mustAuthorize(t, restored, "res-1", impl.TokenClaims{Issuer: "issuer-b", Scopes: []string{"write"}})
	if err := restored.RegisterSnapshot(metadata("res-1", 1, []string{"issuer-a"}, []string{"read"})); !errors.Is(err, impl.ErrStaleSnapshot) {
		t.Fatalf("old version after restore error = %v, want ErrStaleSnapshot", err)
	}
	mustRegisterSnapshot(t, restored, metadata("res-1", 3, []string{"issuer-a"}, []string{"read"}))
	mustAuthorize(t, restored, "res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read"}})
	if _, err := restored.Authorize("res-1", impl.TokenClaims{Issuer: "issuer-b", Scopes: []string{"read"}}); !errors.Is(err, impl.ErrIssuerNotAllowed) {
		t.Fatalf("replaced issuer after restore error = %v, want ErrIssuerNotAllowed", err)
	}
	if _, ok := restored.ResourceMetadata("res-2"); ok {
		t.Fatal("restored registry revived a revoked resource")
	}
}

func TestRestoreRejectsMalformedKeepsState(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a"}, []string{"read"}))
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	stored, ok := s.ResourceMetadata("res-1")
	if !ok || stored.Version != 1 {
		t.Fatalf("metadata after rejected restore = %+v/%v", stored, ok)
	}
	mustAuthorize(t, s, "res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read"}})
}

func TestConcurrentAuthorizationDuringReplacement(t *testing.T) {
	s := newSnapshot(4)
	mustRegisterSnapshot(t, s, metadata("res-1", 1, []string{"issuer-a"}, []string{"read"}))

	const workers = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, workers)
	accepted := make(chan bool, workers)
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		if err := s.RegisterSnapshot(metadata("res-1", 2, []string{"issuer-b"}, []string{"read"})); err != nil {
			errs <- err
		}
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			decision, err := s.Authorize("res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read"}})
			if err != nil {
				errs <- err
				return
			}
			errs <- nil
			accepted <- decision.Accepted
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	close(accepted)
	for err := range errs {
		if err != nil && !errors.Is(err, impl.ErrIssuerNotAllowed) {
			t.Fatalf("concurrent authorization error = %v, want nil or ErrIssuerNotAllowed", err)
		}
	}
	for ok := range accepted {
		if !ok {
			t.Fatal("an authorization that returned no error was not accepted")
		}
	}
	if _, err := s.Authorize("res-1", impl.TokenClaims{Issuer: "issuer-a", Scopes: []string{"read"}}); !errors.Is(err, impl.ErrIssuerNotAllowed) {
		t.Fatalf("final authorization of the retired issuer error = %v, want ErrIssuerNotAllowed", err)
	}
	decision := mustAuthorize(t, s, "res-1", impl.TokenClaims{Issuer: "issuer-b", Scopes: []string{"read"}})
	if !decision.Accepted {
		t.Fatalf("final decision = %+v, want accepted", decision)
	}
}

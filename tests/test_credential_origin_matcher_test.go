package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-auth-12"
)

func newMatcher(maxCandidates int) *impl.CredentialOriginMatcher {
	return impl.NewCredentialOriginMatcher(impl.MatcherConfig{MaxCandidates: maxCandidates})
}

func loginOrigin(path string) impl.Origin {
	return impl.Origin{Scheme: "https", Host: "login.example.com", Port: 443, Path: path}
}

func registerEntry(t *testing.T, m *impl.CredentialOriginMatcher, entryID, username string, origin impl.Origin) {
	t.Helper()
	if err := m.RegisterEntry(impl.CredentialEntry{EntryID: entryID, Origin: origin, Username: username}); err != nil {
		t.Fatalf("RegisterEntry(%q) failed: %v", entryID, err)
	}
}

func TestNormalizeOriginCanonicalizes(t *testing.T) {
	m := newMatcher(4)
	got, err := m.NormalizeOrigin(impl.Origin{Scheme: "HTTPS", Host: "Login.Example.COM.", Path: "/App/"})
	if err != nil {
		t.Fatalf("NormalizeOrigin failed: %v", err)
	}
	want := impl.Origin{Scheme: "https", Host: "login.example.com", Port: 443, Path: "/App"}
	if got != want {
		t.Fatalf("normalized origin = %+v, want %+v", got, want)
	}
	plain, err := m.NormalizeOrigin(impl.Origin{Scheme: "http", Host: "example.com"})
	if err != nil {
		t.Fatalf("NormalizeOrigin(http) failed: %v", err)
	}
	if plain.Port != 80 || plain.Path != "/" {
		t.Fatalf("http origin = %+v, want port 80 and root path", plain)
	}
	for _, bad := range []impl.Origin{
		{Scheme: "ftp", Host: "example.com"},
		{Scheme: "https"},
		{Scheme: "https", Host: "example.com", Port: 70000},
	} {
		if _, err := m.NormalizeOrigin(bad); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("NormalizeOrigin(%+v) error = %v, want ErrInvalidRequest", bad, err)
		}
	}
}

func TestRegisterEntryValidatesInput(t *testing.T) {
	m := newMatcher(4)
	if err := m.RegisterEntry(impl.CredentialEntry{Origin: loginOrigin("/mail"), Username: "alice"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank entry id error = %v, want ErrInvalidRequest", err)
	}
	if err := m.RegisterEntry(impl.CredentialEntry{EntryID: "e1", Origin: loginOrigin("/mail")}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank username error = %v, want ErrInvalidRequest", err)
	}
	if err := m.RegisterEntry(impl.CredentialEntry{EntryID: "e1", Origin: impl.Origin{Scheme: "https", Path: "/mail"}, Username: "alice"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank host error = %v, want ErrInvalidRequest", err)
	}
	registerEntry(t, m, "e1", "alice", loginOrigin("/mail"))
	if err := m.RegisterEntry(impl.CredentialEntry{EntryID: "e1", Origin: loginOrigin("/other"), Username: "bob"}); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate entry error = %v, want ErrEntryExists", err)
	}
	if stats := m.Stats(); stats.Entries != 1 {
		t.Fatalf("entry count = %d, want 1", stats.Entries)
	}
}

func TestMatchFillsExactOriginEntry(t *testing.T) {
	m := newMatcher(4)
	registerEntry(t, m, "e1", "alice", loginOrigin("/mail"))
	decision, err := m.Match(loginOrigin("/mail"), "")
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if !decision.Filled || decision.Selected.EntryID != "e1" || decision.Selected.Username != "alice" || decision.Selected.AppBound {
		t.Fatalf("decision = %+v, want a filled plain entry", decision)
	}
	if len(decision.Candidates) != 1 || decision.Truncated {
		t.Fatalf("candidates = %+v, truncated = %v, want one candidate", decision.Candidates, decision.Truncated)
	}
	if stats := m.Stats(); stats.Matches != 1 || stats.Misses != 0 {
		t.Fatalf("stats = %+v, want one match", stats)
	}
}

func TestMatchRejectsCrossRegistrableDomain(t *testing.T) {
	m := newMatcher(4)
	registerEntry(t, m, "e1", "alice", loginOrigin("/mail"))
	for _, host := range []string{"login.example.com.evil.net", "example.co"} {
		request := impl.Origin{Scheme: "https", Host: host, Port: 443, Path: "/mail"}
		decision, err := m.Match(request, "")
		if err != nil {
			t.Fatalf("Match(%q) failed: %v", host, err)
		}
		if decision.Filled || len(decision.Candidates) != 0 {
			t.Fatalf("decision for %q = %+v, want no fill", host, decision)
		}
	}
	if stats := m.Stats(); stats.Matches != 0 || stats.Misses != 2 {
		t.Fatalf("stats = %+v, want two misses", stats)
	}
}

func TestMatchRequiresPathSegmentBoundary(t *testing.T) {
	m := newMatcher(4)
	registerEntry(t, m, "e1", "alice", loginOrigin("/app"))
	inside, err := m.Match(loginOrigin("/app/admin"), "")
	if err != nil {
		t.Fatalf("Match(/app/admin) failed: %v", err)
	}
	if !inside.Filled {
		t.Fatalf("decision for a child path = %+v, want fill", inside)
	}
	outside, err := m.Match(loginOrigin("/apple"), "")
	if err != nil {
		t.Fatalf("Match(/apple) failed: %v", err)
	}
	if outside.Filled {
		t.Fatalf("decision for /apple = %+v, want no fill", outside)
	}
}

func TestMatchRejectsDifferentPort(t *testing.T) {
	m := newMatcher(4)
	registerEntry(t, m, "e1", "alice", loginOrigin("/mail"))
	request := loginOrigin("/mail")
	request.Port = 8443
	decision, err := m.Match(request, "")
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if decision.Filled {
		t.Fatalf("decision for a different port = %+v, want no fill", decision)
	}
}

func TestMatchBudgetTruncatesCandidates(t *testing.T) {
	m := newMatcher(2)
	registerEntry(t, m, "e1", "alice", loginOrigin("/mail"))
	registerEntry(t, m, "e2", "bob", loginOrigin("/mail"))
	registerEntry(t, m, "e3", "carol", loginOrigin("/mail"))
	decision, err := m.Match(loginOrigin("/mail"), "")
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if !decision.Filled || !decision.Truncated {
		t.Fatalf("decision = %+v, want filled and truncated", decision)
	}
	if len(decision.Candidates) != 2 {
		t.Fatalf("candidate count = %d, want 2", len(decision.Candidates))
	}
	if decision.Selected.EntryID != "e1" {
		t.Fatalf("selected = %+v, want e1", decision.Selected)
	}
}

func TestCandidateOrderPrefersSpecificPath(t *testing.T) {
	m := newMatcher(4)
	registerEntry(t, m, "e-wide", "wide", loginOrigin("/mail"))
	registerEntry(t, m, "e-inbox", "inbox", loginOrigin("/mail/inbox"))
	decision, err := m.Match(loginOrigin("/mail/inbox"), "")
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if len(decision.Candidates) != 2 {
		t.Fatalf("candidates = %+v, want two entries", decision.Candidates)
	}
	if decision.Candidates[0].EntryID != "e-inbox" || decision.Selected.EntryID != "e-inbox" {
		t.Fatalf("candidates = %+v, want the specific path first", decision.Candidates)
	}
}

func TestMatchBrowserSkipsAppBoundEntry(t *testing.T) {
	m := newMatcher(4)
	registerEntry(t, m, "e-plain", "alice", loginOrigin("/mail"))
	registerEntry(t, m, "e-app", "app-user", loginOrigin("/mail"))
	if err := m.BindEntryApp("e-app", "app-mail"); err != nil {
		t.Fatalf("BindEntryApp failed: %v", err)
	}
	decision, err := m.Match(loginOrigin("/mail"), "")
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if !decision.Filled || len(decision.Candidates) != 1 || decision.Candidates[0].EntryID != "e-plain" {
		t.Fatalf("browser decision = %+v, want only the plain entry", decision)
	}
}

func TestMatchAppRequiresAgreeingDeclarations(t *testing.T) {
	m := newMatcher(4)
	registerEntry(t, m, "e1", "alice", loginOrigin("/mail"))
	if err := m.BindEntryApp("e1", "app-mail"); err != nil {
		t.Fatalf("BindEntryApp failed: %v", err)
	}
	if err := m.DeclareAppOrigin("app-mail", impl.Origin{Scheme: "https", Host: "other.example.com", Port: 443, Path: "/"}); err != nil {
		t.Fatalf("DeclareAppOrigin failed: %v", err)
	}
	decision, err := m.Match(loginOrigin("/mail"), "app-mail")
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if decision.Filled {
		t.Fatalf("decision with disagreeing declarations = %+v, want no fill", decision)
	}
	if err := m.DeclareAppOrigin("app-mail", impl.Origin{Scheme: "https", Host: "login.example.com", Port: 443, Path: "/"}); err != nil {
		t.Fatalf("DeclareAppOrigin failed: %v", err)
	}
	decision, err = m.Match(loginOrigin("/mail"), "app-mail")
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if !decision.Filled || !decision.Selected.AppBound || decision.Selected.EntryID != "e1" {
		t.Fatalf("decision with agreeing declarations = %+v, want app-bound fill", decision)
	}
}

func TestAppDeclarationsValidateAndCount(t *testing.T) {
	m := newMatcher(4)
	if err := m.BindEntryApp("missing", "app-mail"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown entry binding error = %v, want ErrEntryNotFound", err)
	}
	registerEntry(t, m, "e1", "alice", loginOrigin("/mail"))
	if err := m.BindEntryApp("e1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank app id error = %v, want ErrInvalidRequest", err)
	}
	if err := m.BindEntryApp("e1", "app-mail"); err != nil {
		t.Fatalf("BindEntryApp failed: %v", err)
	}
	if err := m.DeclareAppOrigin("", loginOrigin("/")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank app declaration error = %v, want ErrInvalidRequest", err)
	}
	if err := m.DeclareAppOrigin("app-mail", impl.Origin{Scheme: "https"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank app origin error = %v, want ErrInvalidRequest", err)
	}
	if err := m.DeclareAppOrigin("app-mail", loginOrigin("/")); err != nil {
		t.Fatalf("DeclareAppOrigin failed: %v", err)
	}
	stats := m.Stats()
	if stats.AppBindings != 1 || stats.AppOrigins != 1 {
		t.Fatalf("stats = %+v, want one declaration on each side", stats)
	}
}

func TestRemoveEntryDropsSiteDeclaration(t *testing.T) {
	m := newMatcher(4)
	registerEntry(t, m, "e1", "alice", loginOrigin("/mail"))
	if err := m.BindEntryApp("e1", "app-mail"); err != nil {
		t.Fatalf("BindEntryApp failed: %v", err)
	}
	if err := m.RemoveEntry("e1"); err != nil {
		t.Fatalf("RemoveEntry failed: %v", err)
	}
	if err := m.RemoveEntry("e1"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("second remove error = %v, want ErrEntryNotFound", err)
	}
	decision, err := m.Match(loginOrigin("/mail"), "")
	if err != nil {
		t.Fatalf("Match after remove failed: %v", err)
	}
	if decision.Filled {
		t.Fatalf("decision after remove = %+v, want no fill", decision)
	}
	if stats := m.Stats(); stats.Entries != 0 || stats.AppBindings != 0 {
		t.Fatalf("stats after remove = %+v, want no entry and no binding", stats)
	}
}

func TestSnapshotRestorePreservesEntriesAndDeclarations(t *testing.T) {
	m := newMatcher(4)
	registerEntry(t, m, "e1", "alice", loginOrigin("/mail"))
	if err := m.BindEntryApp("e1", "app-mail"); err != nil {
		t.Fatalf("BindEntryApp failed: %v", err)
	}
	if err := m.DeclareAppOrigin("app-mail", loginOrigin("/")); err != nil {
		t.Fatalf("DeclareAppOrigin failed: %v", err)
	}
	if _, err := m.Match(loginOrigin("/mail"), "app-mail"); err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	before := m.Stats()
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMatcher(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != m.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), m.Config())
	}
	decision, err := restored.Match(loginOrigin("/mail"), "app-mail")
	if err != nil {
		t.Fatalf("Match after restore failed: %v", err)
	}
	if !decision.Filled || decision.Selected.EntryID != "e1" {
		t.Fatalf("decision after restore = %+v, want the restored entry", decision)
	}
	if stats := restored.Stats(); stats.Entries != before.Entries || stats.AppBindings != before.AppBindings || stats.AppOrigins != before.AppOrigins || stats.Matches != before.Matches+1 {
		t.Fatalf("stats after restore = %+v, want %+v plus one match", restored.Stats(), before)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	m := newMatcher(4)
	registerEntry(t, m, "e1", "alice", loginOrigin("/mail"))
	before := m.Stats()
	if err := m.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := m.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	decision, err := m.Match(loginOrigin("/mail"), "")
	if err != nil || !decision.Filled {
		t.Fatalf("decision after bad restore = %+v/%v, want the existing entry", decision, err)
	}
}

func TestConcurrentRegisterSameEntryID(t *testing.T) {
	m := newMatcher(4)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- m.RegisterEntry(impl.CredentialEntry{EntryID: "e1", Origin: loginOrigin("/mail"), Username: "alice"})
		}()
	}
	wg.Wait()
	close(errs)

	created := 0
	duplicates := 0
	for err := range errs {
		switch {
		case err == nil:
			created++
		case errors.Is(err, impl.ErrEntryExists):
			duplicates++
		default:
			t.Fatalf("concurrent register error = %v, want nil or ErrEntryExists", err)
		}
	}
	if created != 1 || duplicates != workers-1 {
		t.Fatalf("outcomes = %d created and %d duplicates, want 1 and %d", created, duplicates, workers-1)
	}
	if stats := m.Stats(); stats.Entries != 1 {
		t.Fatalf("entry count after concurrent register = %d, want 1", stats.Entries)
	}
}

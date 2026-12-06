package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-auth-11"
)

const (
	aliceToken = "token-alice"
	aliceHost  = "mail.example.com"
	alicePort  = 143
)

func newExchange(window int) *impl.SaslBearerExchange {
	return impl.NewSaslBearerExchange(impl.SaslConfig{ReplayWindow: window})
}

func registerAlice(t *testing.T, e *impl.SaslBearerExchange) {
	t.Helper()
	if err := e.RegisterCredential("alice", aliceToken, aliceHost, alicePort, []string{"imap", "managesieve"}); err != nil {
		t.Fatalf("RegisterCredential failed: %v", err)
	}
}

func aliceRequest(token string) impl.ExchangeRequest {
	return impl.ExchangeRequest{InitialResponse: token, Host: aliceHost, Port: alicePort, Service: "imap"}
}

func TestRegisterCredentialValidatesInput(t *testing.T) {
	e := newExchange(4)
	if err := e.RegisterCredential("alice", "", aliceHost, alicePort, []string{"imap"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank token error = %v, want ErrInvalidRequest", err)
	}
	if err := e.RegisterCredential("", aliceToken, aliceHost, alicePort, []string{"imap"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if err := e.RegisterCredential("alice", aliceToken, aliceHost, 70000, []string{"imap"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("out of range port error = %v, want ErrInvalidRequest", err)
	}
	if err := e.RegisterCredential("alice", aliceToken, aliceHost, 0, []string{"imap"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero port error = %v, want ErrInvalidRequest", err)
	}
	if err := e.RegisterCredential("alice", aliceToken, aliceHost, alicePort, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty service set error = %v, want ErrInvalidRequest", err)
	}
	registerAlice(t, e)
	if err := e.RegisterCredential("bob", aliceToken, aliceHost, alicePort, []string{"imap"}); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	if stats := e.Stats(); stats.Credentials != 1 {
		t.Fatalf("credential count = %d, want 1", stats.Credentials)
	}
}

func TestBeginApprovesBoundCredential(t *testing.T) {
	e := newExchange(4)
	registerAlice(t, e)
	digest := e.Digest(aliceToken)
	if digest == "" {
		t.Fatal("Digest returned an empty value")
	}
	approval, challenge, err := e.Begin(aliceRequest(aliceToken))
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if approval.Subject != "alice" || approval.Host != aliceHost || approval.Port != alicePort || approval.Service != "imap" {
		t.Fatalf("approval = %+v, want the registered binding", approval)
	}
	if approval.Digest != digest {
		t.Fatalf("approval digest = %q, want %q", approval.Digest, digest)
	}
	if challenge.Mechanism != "" || challenge.Status != "" {
		t.Fatalf("challenge on success = %+v, want zero value", challenge)
	}
	stats := e.Stats()
	if stats.Exchanges != 1 || stats.Approvals != 1 || stats.Rejections != 0 || stats.Replays != 0 {
		t.Fatalf("stats after approval = %+v, want one approval", stats)
	}
}

func TestBeginRejectsUnknownToken(t *testing.T) {
	e := newExchange(4)
	approval, challenge, err := e.Begin(aliceRequest("token-ghost"))
	if !errors.Is(err, impl.ErrAuthRejected) {
		t.Fatalf("unknown token error = %v, want ErrAuthRejected", err)
	}
	if approval.Subject != "" {
		t.Fatalf("approval for unknown token = %+v, want zero value", approval)
	}
	if challenge.Mechanism != "XOAUTH2" || challenge.Status != "challenge" {
		t.Fatalf("challenge = %+v, want XOAUTH2/challenge", challenge)
	}
	if len(challenge.Fields) == 0 {
		t.Fatal("rejection challenge has no fields")
	}
	if stats := e.Stats(); stats.Rejections != 1 || stats.Approvals != 0 {
		t.Fatalf("stats after rejection = %+v, want one rejection", stats)
	}
}

func TestBeginRejectsHostMismatch(t *testing.T) {
	e := newExchange(4)
	registerAlice(t, e)
	req := aliceRequest(aliceToken)
	req.Host = "other.example.com"
	if _, _, err := e.Begin(req); !errors.Is(err, impl.ErrAuthRejected) {
		t.Fatalf("host mismatch error = %v, want ErrAuthRejected", err)
	}
	if stats := e.Stats(); stats.Approvals != 0 || stats.Rejections != 1 {
		t.Fatalf("stats after host mismatch = %+v, want one rejection", stats)
	}
}

func TestChallengeIsUniformAcrossFailures(t *testing.T) {
	e := newExchange(4)
	registerAlice(t, e)
	_, ghostChallenge, err := e.Begin(aliceRequest("token-ghost"))
	if !errors.Is(err, impl.ErrAuthRejected) {
		t.Fatalf("unknown token error = %v, want ErrAuthRejected", err)
	}
	portRequest := aliceRequest(aliceToken)
	portRequest.Port = 993
	_, portChallenge, err := e.Begin(portRequest)
	if !errors.Is(err, impl.ErrAuthRejected) {
		t.Fatalf("port mismatch error = %v, want ErrAuthRejected", err)
	}
	if !reflect.DeepEqual(ghostChallenge, portChallenge) {
		t.Fatalf("challenges differ: %+v vs %+v", ghostChallenge, portChallenge)
	}
}

func TestBeginRejectsBlankService(t *testing.T) {
	e := newExchange(4)
	registerAlice(t, e)
	req := aliceRequest(aliceToken)
	req.Service = "  "
	if _, _, err := e.Begin(req); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank service error = %v, want ErrInvalidRequest", err)
	}
}

func TestReplayWindowRejectsRepeatedInitialResponse(t *testing.T) {
	e := newExchange(4)
	registerAlice(t, e)
	if _, _, err := e.Begin(aliceRequest(aliceToken)); err != nil {
		t.Fatalf("first exchange failed: %v", err)
	}
	if _, _, err := e.Begin(aliceRequest(aliceToken)); !errors.Is(err, impl.ErrAuthRejected) {
		t.Fatalf("replayed exchange error = %v, want ErrAuthRejected", err)
	}
	stats := e.Stats()
	if stats.Exchanges != 2 || stats.Approvals != 1 || stats.Rejections != 1 || stats.Replays != 1 {
		t.Fatalf("stats after replay = %+v, want one approval and one replay", stats)
	}
}

func TestReplayWindowExpires(t *testing.T) {
	e := newExchange(2)
	for _, subject := range []string{"alice", "bob", "carol"} {
		token := "token-" + subject
		if err := e.RegisterCredential(subject, token, aliceHost, alicePort, []string{"imap"}); err != nil {
			t.Fatalf("RegisterCredential(%q) failed: %v", subject, err)
		}
	}
	for _, subject := range []string{"alice", "bob", "carol"} {
		if _, _, err := e.Begin(aliceRequest("token-" + subject)); err != nil {
			t.Fatalf("exchange for %q failed: %v", subject, err)
		}
	}
	if _, _, err := e.Begin(aliceRequest(aliceToken)); err != nil {
		t.Fatalf("exchange outside the window failed: %v", err)
	}
	stats := e.Stats()
	if stats.Approvals != 4 || stats.Replays != 0 {
		t.Fatalf("stats after window expiry = %+v, want four approvals", stats)
	}
}

func TestRevokeCredentialRejectsLaterExchange(t *testing.T) {
	e := newExchange(4)
	registerAlice(t, e)
	if err := e.RevokeCredential(aliceToken); err != nil {
		t.Fatalf("RevokeCredential failed: %v", err)
	}
	if err := e.RevokeCredential(aliceToken); err != nil {
		t.Fatalf("repeated revocation failed: %v", err)
	}
	if err := e.RevokeCredential("token-ghost"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown revocation error = %v, want ErrCredentialNotFound", err)
	}
	if _, _, err := e.Begin(aliceRequest(aliceToken)); !errors.Is(err, impl.ErrAuthRejected) {
		t.Fatalf("revoked credential error = %v, want ErrAuthRejected", err)
	}
}

func TestLookupReturnsBindingCopy(t *testing.T) {
	e := newExchange(4)
	registerAlice(t, e)
	binding, ok := e.Lookup(aliceToken)
	if !ok {
		t.Fatal("Lookup missed the registered credential")
	}
	if binding.Subject != "alice" || binding.Host != aliceHost || binding.Port != alicePort || binding.Revoked {
		t.Fatalf("binding = %+v, want the registered host and port", binding)
	}
	if len(binding.Services) != 2 {
		t.Fatalf("binding services = %v, want two names", binding.Services)
	}
	binding.Services[0] = "smtp"
	again, _ := e.Lookup(aliceToken)
	if again.Services[0] != "imap" {
		t.Fatalf("Lookup shared the service slice: %v", again.Services)
	}
	if _, ok := e.Lookup("token-ghost"); ok {
		t.Fatal("Lookup found an unregistered credential")
	}
}

func TestStatsCountsExchanges(t *testing.T) {
	e := newExchange(4)
	registerAlice(t, e)
	if err := e.RegisterCredential("bob", "token-bob", aliceHost, alicePort, []string{"imap"}); err != nil {
		t.Fatalf("RegisterCredential(bob) failed: %v", err)
	}
	if _, _, err := e.Begin(aliceRequest(aliceToken)); err != nil {
		t.Fatalf("accepted exchange failed: %v", err)
	}
	if _, _, err := e.Begin(aliceRequest(aliceToken)); !errors.Is(err, impl.ErrAuthRejected) {
		t.Fatalf("replay error = %v, want ErrAuthRejected", err)
	}
	wrongPort := aliceRequest("token-bob")
	wrongPort.Port = 993
	if _, _, err := e.Begin(wrongPort); !errors.Is(err, impl.ErrAuthRejected) {
		t.Fatalf("port mismatch error = %v, want ErrAuthRejected", err)
	}
	if _, _, err := e.Begin(aliceRequest("token-ghost")); !errors.Is(err, impl.ErrAuthRejected) {
		t.Fatalf("unknown token error = %v, want ErrAuthRejected", err)
	}
	stats := e.Stats()
	if stats.Exchanges != 4 || stats.Approvals != 1 || stats.Rejections != 3 || stats.Replays != 1 || stats.Credentials != 2 {
		t.Fatalf("stats = %+v, want 4/1/3/1/2", stats)
	}
}

func TestSnapshotRestoreKeepsBindingsAndReplayWindow(t *testing.T) {
	e := newExchange(4)
	registerAlice(t, e)
	if _, _, err := e.Begin(aliceRequest(aliceToken)); err != nil {
		t.Fatalf("exchange failed: %v", err)
	}
	before := e.Stats()
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newExchange(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != e.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), e.Config())
	}
	if _, ok := restored.Lookup(aliceToken); !ok {
		t.Fatal("restored exchange lost the credential binding")
	}
	if stats := restored.Stats(); stats != before {
		t.Fatalf("restored stats = %+v, want %+v", stats, before)
	}
	if _, _, err := restored.Begin(aliceRequest(aliceToken)); !errors.Is(err, impl.ErrAuthRejected) {
		t.Fatalf("replay after restore error = %v, want ErrAuthRejected", err)
	}
	if stats := restored.Stats(); stats.Replays != before.Replays+1 {
		t.Fatalf("replay count after restore = %d, want %d", stats.Replays, before.Replays+1)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	e := newExchange(4)
	registerAlice(t, e)
	if _, _, err := e.Begin(aliceRequest(aliceToken)); err != nil {
		t.Fatalf("exchange failed: %v", err)
	}
	before := e.Stats()
	if err := e.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := e.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := e.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, ok := e.Lookup(aliceToken); !ok {
		t.Fatal("bad restore dropped the credential binding")
	}
}

func TestConcurrentBeginApprovesOnce(t *testing.T) {
	e := newExchange(8)
	registerAlice(t, e)

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := e.Begin(aliceRequest(aliceToken))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)

	approvals := 0
	rejections := 0
	for err := range errs {
		switch {
		case err == nil:
			approvals++
		case errors.Is(err, impl.ErrAuthRejected):
			rejections++
		default:
			t.Fatalf("concurrent exchange error = %v, want nil or ErrAuthRejected", err)
		}
	}
	if approvals != 1 || rejections != workers-1 {
		t.Fatalf("outcomes = %d approvals and %d rejections, want 1 and %d", approvals, rejections, workers-1)
	}
	stats := e.Stats()
	if stats.Approvals != 1 || stats.Rejections != workers-1 || stats.Replays != workers-1 {
		t.Fatalf("stats after concurrent exchange = %+v", stats)
	}
}

func TestDigestIsStableAndDistinct(t *testing.T) {
	e := newExchange(4)
	if got := e.Config().ReplayWindow; got != 4 {
		t.Fatalf("Config window = %d, want 4", got)
	}
	first := e.Digest(aliceToken)
	if len(first) != 64 {
		t.Fatalf("digest length = %d, want 64", len(first))
	}
	if again := e.Digest(aliceToken); again != first {
		t.Fatalf("digest changed: %q vs %q", first, again)
	}
	if other := e.Digest("token-bob"); other == first {
		t.Fatalf("two credentials share digest %q", first)
	}
}

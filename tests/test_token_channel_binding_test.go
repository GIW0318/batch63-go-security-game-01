package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-auth-13"
)

const (
	exporterAlgorithm = "tls-exporter"
	endpointAlgorithm = "tls-server-endpoint"
)

func newBinding(policy string) *impl.TokenChannelBinding {
	return impl.NewTokenChannelBinding(impl.ChannelBindingConfig{
		Policy:     policy,
		Algorithms: []string{exporterAlgorithm, endpointAlgorithm},
	})
}

func openChannel(t *testing.T, b *impl.TokenChannelBinding, channelID, material string) {
	t.Helper()
	if err := b.OpenChannel(channelID, material); err != nil {
		t.Fatalf("OpenChannel(%q) failed: %v", channelID, err)
	}
}

func headerFor(t *testing.T, b *impl.TokenChannelBinding, channelID, algorithm string) string {
	t.Helper()
	digest, err := b.ChannelDigest(channelID, algorithm)
	if err != nil {
		t.Fatalf("ChannelDigest(%q, %q) failed: %v", channelID, algorithm, err)
	}
	if digest == "" {
		t.Fatalf("ChannelDigest(%q, %q) returned an empty digest", channelID, algorithm)
	}
	return algorithm + ":" + digest
}

func TestOpenChannelValidatesInput(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	if err := b.OpenChannel("", "material-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank channel id error = %v, want ErrInvalidRequest", err)
	}
	if err := b.OpenChannel("chan-a", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank material error = %v, want ErrInvalidRequest", err)
	}
	openChannel(t, b, "chan-a", "material-a")
	if err := b.OpenChannel("chan-a", "material-b"); !errors.Is(err, impl.ErrChannelExists) {
		t.Fatalf("duplicate channel error = %v, want ErrChannelExists", err)
	}
	if stats := b.Stats(); stats.Channels != 1 {
		t.Fatalf("channel count = %d, want 1", stats.Channels)
	}
}

func TestIssueTokenValidatesInput(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	if _, err := b.IssueToken("", "alice", "chan-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank token id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.IssueToken("token-a", " ", "chan-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.IssueToken("token-a", "alice", "chan-missing"); !errors.Is(err, impl.ErrChannelNotFound) {
		t.Fatalf("unknown channel error = %v, want ErrChannelNotFound", err)
	}
	openChannel(t, b, "chan-a", "material-a")
	if _, err := b.IssueToken("token-a", "alice", "chan-a"); err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	if _, err := b.IssueToken("token-a", "bob", "chan-a"); !errors.Is(err, impl.ErrTokenExists) {
		t.Fatalf("duplicate token error = %v, want ErrTokenExists", err)
	}
	optional := newBinding(impl.PolicyOptional)
	unbound, err := optional.IssueToken("token-plain", "alice", "chan-missing")
	if err != nil {
		t.Fatalf("optional unbound issue failed: %v", err)
	}
	if unbound.ChannelID != "" || unbound.Digest != "" || unbound.Generation != 0 {
		t.Fatalf("unbound token = %+v, want no channel binding", unbound)
	}
}

func TestIssueTokenBindsChannelMetadata(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	token, err := b.IssueToken("token-a", "alice", "chan-a")
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	digest, err := b.ChannelDigest("chan-a", exporterAlgorithm)
	if err != nil {
		t.Fatalf("ChannelDigest failed: %v", err)
	}
	if token.Algorithm != exporterAlgorithm || token.ChannelID != "chan-a" || token.Generation != 1 {
		t.Fatalf("token = %+v, want the first algorithm on generation 1", token)
	}
	if token.Digest != digest || token.Digest == "" {
		t.Fatalf("token digest = %q, want %q", token.Digest, digest)
	}
	found, ok := b.Lookup("token-a")
	if !ok || found != token {
		t.Fatalf("Lookup = %+v/%v, want the issued token", found, ok)
	}
}

func TestPresentAcceptsMatchingHeader(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	if _, err := b.IssueToken("token-a", "alice", "chan-a"); err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	token, err := b.Present("token-a", headerFor(t, b, "chan-a", exporterAlgorithm))
	if err != nil {
		t.Fatalf("Present failed: %v", err)
	}
	if token.TokenID != "token-a" || token.ChannelID != "chan-a" || token.Revoked {
		t.Fatalf("presented token = %+v, want the active token", token)
	}
	stats := b.Stats()
	if stats.Presentations != 1 || stats.Accepted != 1 || stats.Rejected != 0 {
		t.Fatalf("stats after presentation = %+v, want one acceptance", stats)
	}
}

func TestPresentOptionalPolicyAllowsMissingHeader(t *testing.T) {
	b := newBinding(impl.PolicyOptional)
	openChannel(t, b, "chan-a", "material-a")
	if _, err := b.IssueToken("token-a", "alice", "chan-a"); err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	token, err := b.Present("token-a", "")
	if err != nil {
		t.Fatalf("Present without header failed: %v", err)
	}
	if token.TokenID != "token-a" {
		t.Fatalf("presented token = %+v, want token-a", token)
	}
	if stats := b.Stats(); stats.Accepted != 1 {
		t.Fatalf("accepted count = %d, want 1", stats.Accepted)
	}
}

func TestPresentRejectsTamperedDigest(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	if _, err := b.IssueToken("token-a", "alice", "chan-a"); err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	if _, err := b.Present("token-a", exporterAlgorithm+":"+strings.Repeat("0", 64)); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("tampered digest error = %v, want ErrBindingMismatch", err)
	}
	if stats := b.Stats(); stats.Rejected != 1 || stats.Accepted != 0 {
		t.Fatalf("stats after mismatch = %+v, want one rejection", stats)
	}
}

func TestPresentRejectsUnknownAndRevokedToken(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	if _, err := b.IssueToken("token-a", "alice", "chan-a"); err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	if _, err := b.Present("token-ghost", headerFor(t, b, "chan-a", exporterAlgorithm)); !errors.Is(err, impl.ErrTokenNotFound) {
		t.Fatalf("unknown token error = %v, want ErrTokenNotFound", err)
	}
	if err := b.RevokeToken("token-a"); err != nil {
		t.Fatalf("RevokeToken failed: %v", err)
	}
	if err := b.RevokeToken("token-a"); err != nil {
		t.Fatalf("repeated revocation failed: %v", err)
	}
	if err := b.RevokeToken("token-ghost"); !errors.Is(err, impl.ErrTokenNotFound) {
		t.Fatalf("unknown revocation error = %v, want ErrTokenNotFound", err)
	}
	if _, err := b.Present("token-a", headerFor(t, b, "chan-a", exporterAlgorithm)); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("revoked token error = %v, want ErrTokenRevoked", err)
	}
}

func TestPresentKeepsChannelsSeparate(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	openChannel(t, b, "chan-b", "material-b")
	if _, err := b.IssueToken("token-a", "alice", "chan-a"); err != nil {
		t.Fatalf("IssueToken(chan-a) failed: %v", err)
	}
	if _, err := b.IssueToken("token-b", "bob", "chan-b"); err != nil {
		t.Fatalf("IssueToken(chan-b) failed: %v", err)
	}
	if _, err := b.Present("token-a", headerFor(t, b, "chan-a", exporterAlgorithm)); err != nil {
		t.Fatalf("Present(token-a) failed: %v", err)
	}
	if _, err := b.Present("token-b", headerFor(t, b, "chan-b", exporterAlgorithm)); err != nil {
		t.Fatalf("Present(token-b) failed: %v", err)
	}
	if stats := b.Stats(); stats.Channels != 2 || stats.Tokens != 2 || stats.Accepted != 2 {
		t.Fatalf("stats = %+v, want two channels and two tokens", stats)
	}
}

func TestReopenChannelAdvancesGeneration(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	generation, err := b.ReopenChannel("chan-a", "material-b")
	if err != nil {
		t.Fatalf("ReopenChannel failed: %v", err)
	}
	if generation != 2 {
		t.Fatalf("generation after reopen = %d, want 2", generation)
	}
	token, err := b.IssueToken("token-a", "alice", "chan-a")
	if err != nil {
		t.Fatalf("IssueToken after reopen failed: %v", err)
	}
	if token.Generation != 2 {
		t.Fatalf("token generation = %d, want 2", token.Generation)
	}
	if _, err := b.Present("token-a", headerFor(t, b, "chan-a", exporterAlgorithm)); err != nil {
		t.Fatalf("Present after reopen failed: %v", err)
	}
}

func TestStatsCountsPresentations(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	if _, err := b.IssueToken("token-a", "alice", "chan-a"); err != nil {
		t.Fatalf("IssueToken(token-a) failed: %v", err)
	}
	if _, err := b.IssueToken("token-b", "bob", "chan-a"); err != nil {
		t.Fatalf("IssueToken(token-b) failed: %v", err)
	}
	if _, err := b.Present("token-a", headerFor(t, b, "chan-a", exporterAlgorithm)); err != nil {
		t.Fatalf("accepted presentation failed: %v", err)
	}
	if _, err := b.Present("token-b", exporterAlgorithm+":"+strings.Repeat("0", 64)); !errors.Is(err, impl.ErrBindingMismatch) {
		t.Fatalf("mismatch error = %v, want ErrBindingMismatch", err)
	}
	if _, err := b.Present("token-ghost", headerFor(t, b, "chan-a", exporterAlgorithm)); !errors.Is(err, impl.ErrTokenNotFound) {
		t.Fatalf("unknown token error = %v, want ErrTokenNotFound", err)
	}
	stats := b.Stats()
	if stats.Channels != 1 || stats.Tokens != 2 || stats.Presentations != 3 || stats.Accepted != 1 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want 1/2/3/1/2", stats)
	}
}

func TestSnapshotRestorePreservesBindingState(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	openChannel(t, b, "chan-b", "material-b")
	if _, err := b.IssueToken("token-a", "alice", "chan-a"); err != nil {
		t.Fatalf("IssueToken(token-a) failed: %v", err)
	}
	if _, err := b.IssueToken("token-b", "bob", "chan-b"); err != nil {
		t.Fatalf("IssueToken(token-b) failed: %v", err)
	}
	if err := b.RevokeToken("token-b"); err != nil {
		t.Fatalf("RevokeToken failed: %v", err)
	}
	before := b.Stats()
	digestBefore := headerFor(t, b, "chan-a", exporterAlgorithm)
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBinding(impl.PolicyRequired)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().Policy != b.Config().Policy || len(restored.Config().Algorithms) != len(b.Config().Algorithms) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	if got := headerFor(t, restored, "chan-a", exporterAlgorithm); got != digestBefore {
		t.Fatalf("restored digest = %q, want %q", got, digestBefore)
	}
	if _, err := restored.Present("token-a", digestBefore); err != nil {
		t.Fatalf("Present after restore failed: %v", err)
	}
	if _, err := restored.Present("token-b", headerFor(t, restored, "chan-b", exporterAlgorithm)); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("revoked token after restore error = %v, want ErrTokenRevoked", err)
	}
	after := restored.Stats()
	if after.Channels != before.Channels || after.Tokens != before.Tokens || after.Presentations != before.Presentations+1 || after.Accepted != before.Accepted+1 || after.Rejected != before.Rejected+1 {
		t.Fatalf("stats after restore = %+v, want %+v plus one accepted and one rejected", after, before)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	if _, err := b.IssueToken("token-a", "alice", "chan-a"); err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	before := b.Stats()
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := b.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, ok := b.Lookup("token-a"); !ok {
		t.Fatal("bad restore dropped the issued token")
	}
}

func TestConcurrentIssueSameTokenID(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.IssueToken("token-a", "alice", "chan-a")
			errs <- err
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
		case errors.Is(err, impl.ErrTokenExists):
			duplicates++
		default:
			t.Fatalf("concurrent issue error = %v, want nil or ErrTokenExists", err)
		}
	}
	if issued != 1 || duplicates != workers-1 {
		t.Fatalf("outcomes = %d issued and %d duplicates, want 1 and %d", issued, duplicates, workers-1)
	}
	if stats := b.Stats(); stats.Tokens != 1 {
		t.Fatalf("token count after concurrent issue = %d, want 1", stats.Tokens)
	}
}

func TestChannelDigestIsStablePerChannel(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	openChannel(t, b, "chan-b", "material-b")
	first, err := b.ChannelDigest("chan-a", exporterAlgorithm)
	if err != nil {
		t.Fatalf("ChannelDigest failed: %v", err)
	}
	again, err := b.ChannelDigest("chan-a", exporterAlgorithm)
	if err != nil {
		t.Fatalf("ChannelDigest failed: %v", err)
	}
	if first == "" || first != again {
		t.Fatalf("digest for one channel = %q then %q, want a stable non-empty value", first, again)
	}
	other, err := b.ChannelDigest("chan-b", exporterAlgorithm)
	if err != nil {
		t.Fatalf("ChannelDigest(chan-b) failed: %v", err)
	}
	if other == first {
		t.Fatalf("two channels share digest %q", first)
	}
	alternate, err := b.ChannelDigest("chan-a", endpointAlgorithm)
	if err != nil {
		t.Fatalf("ChannelDigest(alternate algorithm) failed: %v", err)
	}
	if alternate == first {
		t.Fatalf("two algorithms share digest %q", first)
	}
	if _, err := b.ChannelDigest("chan-missing", exporterAlgorithm); !errors.Is(err, impl.ErrChannelNotFound) {
		t.Fatalf("unknown channel error = %v, want ErrChannelNotFound", err)
	}
}

func TestPresentRejectsMalformedHeader(t *testing.T) {
	b := newBinding(impl.PolicyRequired)
	openChannel(t, b, "chan-a", "material-a")
	if _, err := b.IssueToken("token-a", "alice", "chan-a"); err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	if _, err := b.Present("token-a", "no-colon"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("malformed header error = %v, want ErrInvalidRequest", err)
	}
}

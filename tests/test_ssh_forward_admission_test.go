package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-net-06"
)

func newForwardAdmission(max int) *impl.SshForwardAdmission {
	return impl.NewSshForwardAdmission(impl.ForwardPolicy{MaxChannelsPerSession: max})
}

func mustOpenSession(t *testing.T, a *impl.SshForwardAdmission, sessionID, identity string) {
	t.Helper()
	if err := a.OpenSession(sessionID, identity); err != nil {
		t.Fatalf("OpenSession(%q, %q) failed: %v", sessionID, identity, err)
	}
}

func directRequest(channelID, sessionID, identity, host string, port int) impl.ForwardRequest {
	return impl.ForwardRequest{
		ChannelID:      channelID,
		Direction:      impl.ForwardDirect,
		Host:           host,
		Port:           port,
		SessionID:      sessionID,
		SourceIdentity: identity,
	}
}

func reverseRequest(channelID, sessionID, identity, bindAddr string, bindPort int, host string, port int) impl.ForwardRequest {
	return impl.ForwardRequest{
		ChannelID:      channelID,
		Direction:      impl.ForwardReverse,
		BindAddr:       bindAddr,
		BindPort:       bindPort,
		Host:           host,
		Port:           port,
		SessionID:      sessionID,
		SourceIdentity: identity,
	}
}

func TestOpenSessionValidatesAndRejectsDuplicates(t *testing.T) {
	a := newForwardAdmission(4)
	if err := a.OpenSession("", "alice"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if err := a.OpenSession("session-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank identity error = %v, want ErrInvalidRequest", err)
	}
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.OpenSession("session-1", "alice"); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	if err := a.CloseSession("session-missing"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("close unknown session error = %v, want ErrSessionNotFound", err)
	}
	if err := a.CloseSession("session-1"); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	if err := a.CloseSession("session-1"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("second close error = %v, want ErrSessionNotFound", err)
	}
}

func TestAdmitRejectsUnknownAndClosedSession(t *testing.T) {
	a := newForwardAdmission(4)
	req := directRequest("channel-1", "session-missing", "alice", "db.internal", 5432)
	if _, err := a.Admit(req); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session error = %v, want ErrSessionNotFound", err)
	}
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	if err := a.CloseSession("session-1"); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	req.SessionID = "session-1"
	if _, err := a.Admit(req); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("closed session error = %v, want ErrSessionNotFound", err)
	}
	if stats := a.Stats(); stats.OpenChannels != 0 {
		t.Fatalf("open channels = %d, want 0", stats.OpenChannels)
	}
}

func TestDirectForwardRequiresWhitelistedTarget(t *testing.T) {
	a := newForwardAdmission(4)
	mustOpenSession(t, a, "session-1", "alice")
	req := directRequest("channel-1", "session-1", "alice", "db.internal", 5432)
	if _, err := a.Admit(req); !errors.Is(err, impl.ErrTargetNotAllowed) {
		t.Fatalf("unlisted direct target error = %v, want ErrTargetNotAllowed", err)
	}
	if stats := a.Stats(); stats.Denied != 1 || stats.Allowed != 0 {
		t.Fatalf("stats after denied direct target = %+v, want one denial", stats)
	}
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	decision, err := a.Admit(req)
	if err != nil {
		t.Fatalf("Admit failed: %v", err)
	}
	if !decision.Allowed || decision.ChannelID != "channel-1" || decision.Direction != impl.ForwardDirect {
		t.Fatalf("decision = %+v, want an allowed direct channel", decision)
	}
	info, ok := a.Channel("channel-1")
	if !ok || info.Closed || info.Host != "db.internal" || info.Port != 5432 {
		t.Fatalf("channel = %+v/%v, want open db.internal:5432", info, ok)
	}
	if stats := a.Stats(); stats.Allowed != 1 || stats.OpenChannels != 1 || stats.Sessions != 1 {
		t.Fatalf("stats after direct admit = %+v, want one allowed open channel", stats)
	}
}

func TestReverseForwardUsesBindSetNotDirectTargets(t *testing.T) {
	a := newForwardAdmission(4)
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.AllowDirectTarget("files.internal", 443); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	if err := a.AllowBindAddress("203.0.113.7", 2222); err != nil {
		t.Fatalf("AllowBindAddress failed: %v", err)
	}
	req := reverseRequest("channel-r1", "session-1", "alice", "203.0.113.7", 2222, "files.internal", 443)
	if _, err := a.Admit(req); !errors.Is(err, impl.ErrTargetNotAllowed) {
		t.Fatalf("reverse with direct-only target error = %v, want ErrTargetNotAllowed", err)
	}
	if err := a.AllowReverseTarget("files.internal", 443); err != nil {
		t.Fatalf("AllowReverseTarget failed: %v", err)
	}
	decision, err := a.Admit(req)
	if err != nil {
		t.Fatalf("reverse Admit failed: %v", err)
	}
	if !decision.Allowed || decision.Direction != impl.ForwardReverse {
		t.Fatalf("reverse decision = %+v, want an allowed reverse channel", decision)
	}
	info, ok := a.Channel("channel-r1")
	if !ok || info.Direction != impl.ForwardReverse || info.Closed {
		t.Fatalf("reverse channel = %+v/%v, want an open reverse channel", info, ok)
	}
}

func TestReverseForwardRejectsWildcardBind(t *testing.T) {
	a := newForwardAdmission(4)
	for _, addr := range []string{"", "0.0.0.0", "::", "*"} {
		if err := a.AllowBindAddress(addr, 2222); !errors.Is(err, impl.ErrWildcardBind) {
			t.Fatalf("AllowBindAddress(%q) error = %v, want ErrWildcardBind", addr, err)
		}
	}
	if err := a.AllowBindAddress("198.51.100.9", 2222); err != nil {
		t.Fatalf("AllowBindAddress concrete failed: %v", err)
	}
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.AllowReverseTarget("files.internal", 443); err != nil {
		t.Fatalf("AllowReverseTarget failed: %v", err)
	}
	req := reverseRequest("channel-r1", "session-1", "alice", "0.0.0.0", 2222, "files.internal", 443)
	if _, err := a.Admit(req); !errors.Is(err, impl.ErrBindNotAllowed) {
		t.Fatalf("wildcard request bind error = %v, want ErrBindNotAllowed", err)
	}
	req.BindAddr = "198.51.100.9"
	req.BindPort = 2200
	if _, err := a.Admit(req); !errors.Is(err, impl.ErrBindNotAllowed) {
		t.Fatalf("unregistered bind error = %v, want ErrBindNotAllowed", err)
	}
}

func TestIdentityMustMatchSession(t *testing.T) {
	a := newForwardAdmission(4)
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	req := directRequest("channel-1", "session-1", "mallory", "db.internal", 5432)
	if _, err := a.Admit(req); !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("foreign identity error = %v, want ErrIdentityMismatch", err)
	}
	req.SourceIdentity = ""
	if _, err := a.Admit(req); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank identity error = %v, want ErrInvalidRequest", err)
	}
	if stats := a.Stats(); stats.OpenChannels != 0 || stats.Allowed != 0 {
		t.Fatalf("stats after identity failures = %+v, want no channels", stats)
	}
}

func TestChannelBoundToSingleSession(t *testing.T) {
	a := newForwardAdmission(4)
	mustOpenSession(t, a, "session-1", "alice")
	mustOpenSession(t, a, "session-2", "alice")
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	if _, err := a.Admit(directRequest("channel-1", "session-1", "alice", "db.internal", 5432)); err != nil {
		t.Fatalf("first admit failed: %v", err)
	}
	if _, err := a.Admit(directRequest("channel-1", "session-2", "alice", "db.internal", 5432)); !errors.Is(err, impl.ErrChannelConflict) {
		t.Fatalf("cross session channel error = %v, want ErrChannelConflict", err)
	}
	info, ok := a.Channel("channel-1")
	if !ok || info.SessionID != "session-1" || info.Closed {
		t.Fatalf("channel = %+v/%v, want session-1 open", info, ok)
	}
}

func TestAdmitIsIdempotentForSameRequest(t *testing.T) {
	a := newForwardAdmission(4)
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	req := directRequest("channel-1", "session-1", "alice", "db.internal", 5432)
	first, err := a.Admit(req)
	if err != nil {
		t.Fatalf("first admit failed: %v", err)
	}
	second, err := a.Admit(req)
	if err != nil {
		t.Fatalf("repeated admit failed: %v", err)
	}
	if first != second {
		t.Fatalf("repeated decision = %+v, want %+v", second, first)
	}
	if stats := a.Stats(); stats.OpenChannels != 1 || stats.Allowed != 1 || stats.ClosedChannels != 0 {
		t.Fatalf("stats after repeated admit = %+v, want one channel", stats)
	}
}

func TestChannelTargetChangeConflicts(t *testing.T) {
	a := newForwardAdmission(4)
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	if err := a.AllowDirectTarget("cache.internal", 6379); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	if _, err := a.Admit(directRequest("channel-1", "session-1", "alice", "db.internal", 5432)); err != nil {
		t.Fatalf("first admit failed: %v", err)
	}
	if _, err := a.Admit(directRequest("channel-1", "session-1", "alice", "cache.internal", 6379)); !errors.Is(err, impl.ErrChannelConflict) {
		t.Fatalf("changed target error = %v, want ErrChannelConflict", err)
	}
	info, ok := a.Channel("channel-1")
	if !ok || info.Host != "db.internal" || info.Port != 5432 || info.Closed {
		t.Fatalf("channel = %+v/%v, want the original open target", info, ok)
	}
	if stats := a.Stats(); stats.OpenChannels != 1 {
		t.Fatalf("open channels = %d, want 1", stats.OpenChannels)
	}
}

func TestChannelBudgetPerSession(t *testing.T) {
	a := newForwardAdmission(1)
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	if _, err := a.Admit(directRequest("channel-1", "session-1", "alice", "db.internal", 5432)); err != nil {
		t.Fatalf("first admit failed: %v", err)
	}
	if _, err := a.Admit(directRequest("channel-2", "session-1", "alice", "db.internal", 5432)); !errors.Is(err, impl.ErrChannelBudget) {
		t.Fatalf("budget error = %v, want ErrChannelBudget", err)
	}
	if stats := a.Stats(); stats.OpenChannels != 1 {
		t.Fatalf("open channels at budget = %d, want 1", stats.OpenChannels)
	}
	if err := a.CloseChannel("channel-1"); err != nil {
		t.Fatalf("CloseChannel failed: %v", err)
	}
	if _, err := a.Admit(directRequest("channel-2", "session-1", "alice", "db.internal", 5432)); err != nil {
		t.Fatalf("admit after budget release failed: %v", err)
	}
	if stats := a.Stats(); stats.OpenChannels != 1 || stats.ClosedChannels != 1 {
		t.Fatalf("stats after budget release = %+v, want one open and one closed", stats)
	}
}

func TestCloseChannelErrors(t *testing.T) {
	a := newForwardAdmission(4)
	if err := a.CloseChannel("channel-ghost"); !errors.Is(err, impl.ErrChannelNotFound) {
		t.Fatalf("unknown channel close error = %v, want ErrChannelNotFound", err)
	}
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	if _, err := a.Admit(directRequest("channel-1", "session-1", "alice", "db.internal", 5432)); err != nil {
		t.Fatalf("admit failed: %v", err)
	}
	if err := a.CloseChannel("channel-1"); err != nil {
		t.Fatalf("CloseChannel failed: %v", err)
	}
	info, ok := a.Channel("channel-1")
	if !ok || !info.Closed {
		t.Fatalf("closed channel = %+v/%v, want closed record", info, ok)
	}
	if err := a.CloseChannel("channel-1"); !errors.Is(err, impl.ErrChannelClosed) {
		t.Fatalf("second close error = %v, want ErrChannelClosed", err)
	}
	if stats := a.Stats(); stats.OpenChannels != 0 || stats.ClosedChannels != 1 {
		t.Fatalf("stats after close = %+v, want one closed channel", stats)
	}
}

func TestCloseSessionClosesChannels(t *testing.T) {
	a := newForwardAdmission(4)
	mustOpenSession(t, a, "session-1", "alice")
	mustOpenSession(t, a, "session-2", "bob")
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	for _, channel := range []string{"channel-1", "channel-2"} {
		if _, err := a.Admit(directRequest(channel, "session-1", "alice", "db.internal", 5432)); err != nil {
			t.Fatalf("admit %q failed: %v", channel, err)
		}
	}
	if _, err := a.Admit(directRequest("channel-3", "session-2", "bob", "db.internal", 5432)); err != nil {
		t.Fatalf("admit channel-3 failed: %v", err)
	}
	if err := a.CloseSession("session-1"); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	stats := a.Stats()
	if stats.OpenChannels != 1 || stats.ClosedChannels != 2 {
		t.Fatalf("stats after session close = %+v, want one open and two closed", stats)
	}
	for _, channel := range []string{"channel-1", "channel-2"} {
		info, ok := a.Channel(channel)
		if !ok || !info.Closed {
			t.Fatalf("channel %q = %+v/%v, want closed", channel, info, ok)
		}
	}
	if info, ok := a.Channel("channel-3"); !ok || info.Closed {
		t.Fatalf("channel-3 = %+v/%v, want still open", info, ok)
	}
	if _, err := a.Admit(directRequest("channel-4", "session-1", "alice", "db.internal", 5432)); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("admit on closed session error = %v, want ErrSessionNotFound", err)
	}
}

func TestConcurrentAdmitSameChannel(t *testing.T) {
	a := newForwardAdmission(4)
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	req := directRequest("channel-1", "session-1", "alice", "db.internal", 5432)

	const workers = 32
	var wg sync.WaitGroup
	decisions := make(chan impl.AdmissionDecision, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := a.Admit(req)
			decisions <- decision
			errs <- err
		}()
	}
	wg.Wait()
	close(decisions)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent admit error = %v, want nil", err)
		}
	}
	var first impl.AdmissionDecision
	for decision := range decisions {
		if !decision.Allowed {
			t.Fatalf("concurrent decision = %+v, want allowed", decision)
		}
		if first.ChannelID == "" {
			first = decision
			continue
		}
		if decision != first {
			t.Fatalf("concurrent decisions diverged: %+v vs %+v", decision, first)
		}
	}
	if stats := a.Stats(); stats.OpenChannels != 1 || stats.ClosedChannels != 0 {
		t.Fatalf("stats after concurrent admit = %+v, want one open channel", stats)
	}
}

func TestSnapshotRestorePreservesAdmission(t *testing.T) {
	a := newForwardAdmission(4)
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	if err := a.AllowBindAddress("203.0.113.7", 2222); err != nil {
		t.Fatalf("AllowBindAddress failed: %v", err)
	}
	if err := a.AllowReverseTarget("files.internal", 443); err != nil {
		t.Fatalf("AllowReverseTarget failed: %v", err)
	}
	if _, err := a.Admit(directRequest("channel-1", "session-1", "alice", "db.internal", 5432)); err != nil {
		t.Fatalf("direct admit failed: %v", err)
	}
	if _, err := a.Admit(reverseRequest("channel-2", "session-1", "alice", "203.0.113.7", 2222, "files.internal", 443)); err != nil {
		t.Fatalf("reverse admit failed: %v", err)
	}
	if err := a.CloseChannel("channel-1"); err != nil {
		t.Fatalf("CloseChannel failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newForwardAdmission(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	closed, ok := restored.Channel("channel-1")
	if !ok || !closed.Closed {
		t.Fatalf("restored channel-1 = %+v/%v, want closed", closed, ok)
	}
	open, ok := restored.Channel("channel-2")
	if !ok || open.Closed || open.Direction != impl.ForwardReverse {
		t.Fatalf("restored channel-2 = %+v/%v, want open reverse", open, ok)
	}
	if _, err := restored.Admit(directRequest("channel-3", "session-1", "alice", "db.internal", 5432)); err != nil {
		t.Fatalf("admit after restore failed: %v", err)
	}
	if err := restored.CloseChannel("channel-1"); !errors.Is(err, impl.ErrChannelClosed) {
		t.Fatalf("close restored channel-1 error = %v, want ErrChannelClosed", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newForwardAdmission(4)
	mustOpenSession(t, a, "session-1", "alice")
	if err := a.AllowDirectTarget("db.internal", 5432); err != nil {
		t.Fatalf("AllowDirectTarget failed: %v", err)
	}
	if _, err := a.Admit(directRequest("channel-1", "session-1", "alice", "db.internal", 5432)); err != nil {
		t.Fatalf("admit failed: %v", err)
	}
	before := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := a.Channel("channel-1")
	if !ok || info.Closed {
		t.Fatalf("channel after bad restore = %+v/%v, want open", info, ok)
	}
	if after := a.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}

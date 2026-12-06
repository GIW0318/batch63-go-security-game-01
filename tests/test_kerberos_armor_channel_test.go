package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-auth-07"
)

var armorNow = time.Date(2026, 10, 8, 7, 15, 0, 0, time.UTC)

func newArmor(maxSteps int) *impl.KerberosArmorChannel {
	m := impl.NewKerberosArmorChannel(impl.ArmorConfig{
		AllowedEnctypes: []string{"rc4-hmac", "aes128-cts", "aes256-cts"},
		EnctypeFloor:    "aes128-cts",
		MaxPreAuthSteps: maxSteps,
		ChannelTTL:      15 * time.Minute,
	})
	m.SetNow(armorNow)
	return m
}

func armorCred(t *testing.T, m *impl.KerberosArmorChannel, id string, expires time.Time) {
	t.Helper()
	if err := m.RegisterCredential(impl.ArmorCredential{CredentialID: id, ExpiresAt: expires}); err != nil {
		t.Fatalf("RegisterCredential(%q) failed: %v", id, err)
	}
}

func armorOpen(t *testing.T, m *impl.KerberosArmorChannel, credentialID, enctype string) impl.ArmorChannel {
	t.Helper()
	channel, err := m.OpenChannel(credentialID, enctype)
	if err != nil {
		t.Fatalf("OpenChannel(%q, %q) failed: %v", credentialID, enctype, err)
	}
	return channel
}

func armorStep(seq int) impl.PreAuthMessage {
	return impl.PreAuthMessage{
		Sequence:    seq,
		Enctype:     "aes256-cts",
		Armored:     true,
		IntegrityOK: true,
		Payload:     "preauth-body",
		Continue:    true,
	}
}

func TestRegisterCredentialValidatesAndRejectsDuplicates(t *testing.T) {
	m := newArmor(4)
	if err := m.RegisterCredential(impl.ArmorCredential{CredentialID: " ", ExpiresAt: armorNow.Add(time.Hour)}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential id error = %v, want ErrInvalidRequest", err)
	}
	if err := m.RegisterCredential(impl.ArmorCredential{CredentialID: "cred-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing expiry error = %v, want ErrInvalidRequest", err)
	}
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	if err := m.RegisterCredential(impl.ArmorCredential{CredentialID: "cred-1", ExpiresAt: armorNow.Add(2 * time.Hour)}); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	if stats := m.Stats(); stats.Credentials != 1 {
		t.Fatalf("credentials = %d, want 1", stats.Credentials)
	}
}

func TestOpenChannelCredentialChecks(t *testing.T) {
	m := newArmor(4)
	if _, err := m.OpenChannel(" ", "aes256-cts"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential error = %v, want ErrInvalidRequest", err)
	}
	if _, err := m.OpenChannel("cred-ghost", "aes256-cts"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	armorCred(t, m, "cred-expired", armorNow.Add(-time.Minute))
	if _, err := m.OpenChannel("cred-expired", "aes256-cts"); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("expired credential error = %v, want ErrCredentialExpired", err)
	}
	if stats := m.Stats(); stats.Channels != 0 || stats.Open != 0 {
		t.Fatalf("stats after rejected opens = %+v, want no channels", stats)
	}
}

func TestOpenChannelEnctypeRules(t *testing.T) {
	m := newArmor(4)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	if _, err := m.OpenChannel("cred-1", "des-cbc"); !errors.Is(err, impl.ErrEnctypeNotRegistered) {
		t.Fatalf("unregistered enctype error = %v, want ErrEnctypeNotRegistered", err)
	}
	if _, err := m.OpenChannel("cred-1", "rc4-hmac"); !errors.Is(err, impl.ErrEnctypeTooWeak) {
		t.Fatalf("below-floor enctype error = %v, want ErrEnctypeTooWeak", err)
	}
	if stats := m.Stats(); stats.Channels != 0 {
		t.Fatalf("channels after rejected enctypes = %d, want 0", stats.Channels)
	}
	channel := armorOpen(t, m, "cred-1", "aes128-cts")
	if channel.Enctype != "aes128-cts" || channel.Generation != 1 || channel.KeyID == "" {
		t.Fatalf("channel = %+v, want a generation 1 aes128-cts channel with a key", channel)
	}
}

func TestOpenChannelIsIdempotentAndRejectsEnctypeChange(t *testing.T) {
	m := newArmor(4)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	first := armorOpen(t, m, "cred-1", "aes256-cts")
	if first.ChannelID == "" || first.KeyID == "" || first.Closed {
		t.Fatalf("first channel = %+v, want an open channel", first)
	}
	if !first.OpenedAt.Equal(armorNow) {
		t.Fatalf("opened at = %v, want %v", first.OpenedAt, armorNow)
	}
	second := armorOpen(t, m, "cred-1", "aes256-cts")
	if second.ChannelID != first.ChannelID || second.KeyID != first.KeyID {
		t.Fatalf("reopened channel = %+v, want %+v", second, first)
	}
	if stats := m.Stats(); stats.Channels != 1 || stats.Open != 1 {
		t.Fatalf("stats after reopen = %+v, want one open channel", stats)
	}
	if _, err := m.OpenChannel("cred-1", "aes128-cts"); !errors.Is(err, impl.ErrChannelConflict) {
		t.Fatalf("enctype change error = %v, want ErrChannelConflict", err)
	}
}

func TestCloseChannelLifecycle(t *testing.T) {
	m := newArmor(4)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	if err := m.CloseChannel("channel-ghost"); !errors.Is(err, impl.ErrChannelNotFound) {
		t.Fatalf("unknown close error = %v, want ErrChannelNotFound", err)
	}
	channel := armorOpen(t, m, "cred-1", "aes256-cts")
	if err := m.CloseChannel(channel.ChannelID); err != nil {
		t.Fatalf("CloseChannel failed: %v", err)
	}
	if err := m.CloseChannel(channel.ChannelID); !errors.Is(err, impl.ErrChannelClosed) {
		t.Fatalf("second close error = %v, want ErrChannelClosed", err)
	}
	if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(1)); !errors.Is(err, impl.ErrChannelClosed) {
		t.Fatalf("message to closed channel error = %v, want ErrChannelClosed", err)
	}
	if stats := m.Stats(); stats.Open != 0 || stats.Channels != 1 {
		t.Fatalf("stats after close = %+v, want one closed channel", stats)
	}
}

func TestPreAuthenticateRequiresArmoredMessage(t *testing.T) {
	m := newArmor(4)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	channel := armorOpen(t, m, "cred-1", "aes256-cts")
	bare := armorStep(1)
	bare.Armored = false
	if _, err := m.PreAuthenticate(channel.ChannelID, bare); !errors.Is(err, impl.ErrUnarmoredMessage) {
		t.Fatalf("unarmored message error = %v, want ErrUnarmoredMessage", err)
	}
	if stats := m.Stats(); stats.Messages != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after unarmored message = %+v, want no accepted message", stats)
	}
	result, err := m.PreAuthenticate(channel.ChannelID, armorStep(1))
	if err != nil || result.Steps != 1 || result.Done {
		t.Fatalf("first armored step = %+v/%v, want one accepted non-final step", result, err)
	}
}

func TestPreAuthenticateEnforcesSequence(t *testing.T) {
	m := newArmor(6)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	channel := armorOpen(t, m, "cred-1", "aes256-cts")
	if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(0)); !errors.Is(err, impl.ErrSequenceOutOfOrder) {
		t.Fatalf("zero sequence error = %v, want ErrSequenceOutOfOrder", err)
	}
	if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(2)); !errors.Is(err, impl.ErrSequenceOutOfOrder) {
		t.Fatalf("skipped sequence error = %v, want ErrSequenceOutOfOrder", err)
	}
	if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(1)); err != nil {
		t.Fatalf("first step failed: %v", err)
	}
	if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(3)); !errors.Is(err, impl.ErrSequenceOutOfOrder) {
		t.Fatalf("out of order step error = %v, want ErrSequenceOutOfOrder", err)
	}
	result, err := m.PreAuthenticate(channel.ChannelID, armorStep(2))
	if err != nil || result.Steps != 2 {
		t.Fatalf("second step = %+v/%v, want two accepted steps", result, err)
	}
	if stats := m.Stats(); stats.Messages != 2 {
		t.Fatalf("accepted messages = %d, want 2", stats.Messages)
	}
}

func TestPreAuthenticateRejectsEnctypeDowngrade(t *testing.T) {
	m := newArmor(4)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	channel := armorOpen(t, m, "cred-1", "aes256-cts")
	weak := armorStep(1)
	weak.Enctype = "aes128-cts"
	if _, err := m.PreAuthenticate(channel.ChannelID, weak); !errors.Is(err, impl.ErrEnctypeDowngrade) {
		t.Fatalf("weaker message enctype error = %v, want ErrEnctypeDowngrade", err)
	}
	if stats := m.Stats(); stats.Messages != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after downgrade = %+v, want no accepted message", stats)
	}
	if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(1)); err != nil {
		t.Fatalf("matching enctype step failed: %v", err)
	}
}

func TestPreAuthenticateStepBudget(t *testing.T) {
	m := newArmor(2)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	channel := armorOpen(t, m, "cred-1", "aes256-cts")
	for seq := 1; seq <= 2; seq++ {
		if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(seq)); err != nil {
			t.Fatalf("step %d failed: %v", seq, err)
		}
	}
	if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(3)); !errors.Is(err, impl.ErrStepBudget) {
		t.Fatalf("over budget error = %v, want ErrStepBudget", err)
	}
	if stats := m.Stats(); stats.Messages != 2 || stats.Completed != 0 {
		t.Fatalf("stats at budget = %+v, want two accepted messages", stats)
	}
}

func TestPreAuthenticateCompletesExchange(t *testing.T) {
	m := newArmor(4)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	channel := armorOpen(t, m, "cred-1", "aes256-cts")
	first, err := m.PreAuthenticate(channel.ChannelID, armorStep(1))
	if err != nil || first.Done {
		t.Fatalf("first step = %+v/%v, want an unfinished exchange", first, err)
	}
	final := armorStep(2)
	final.Continue = false
	final.Final = true
	result, err := m.PreAuthenticate(channel.ChannelID, final)
	if err != nil {
		t.Fatalf("final step failed: %v", err)
	}
	if !result.Done || result.SessionKey == "" || result.Steps != 2 || result.ChannelID != channel.ChannelID {
		t.Fatalf("final result = %+v, want a completed two-step exchange with a session key", result)
	}
	if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(3)); !errors.Is(err, impl.ErrChannelCompleted) {
		t.Fatalf("message after completion error = %v, want ErrChannelCompleted", err)
	}
	if stats := m.Stats(); stats.Completed != 1 || stats.Messages != 2 {
		t.Fatalf("stats after completion = %+v, want one completed exchange", stats)
	}
}

func TestRotateCredentialStalesChannels(t *testing.T) {
	m := newArmor(4)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	channel := armorOpen(t, m, "cred-1", "aes256-cts")
	rotated, err := m.RotateCredential("cred-1")
	if err != nil || rotated.Generation != 2 {
		t.Fatalf("RotateCredential = %+v/%v, want generation 2", rotated, err)
	}
	if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(1)); !errors.Is(err, impl.ErrChannelStale) {
		t.Fatalf("message on stale channel error = %v, want ErrChannelStale", err)
	}
	fresh := armorOpen(t, m, "cred-1", "aes256-cts")
	if fresh.Generation != 2 || fresh.ChannelID == channel.ChannelID || fresh.KeyID == channel.KeyID {
		t.Fatalf("fresh channel = %+v, want a generation 2 channel with a new key", fresh)
	}
	if _, err := m.PreAuthenticate(fresh.ChannelID, armorStep(1)); err != nil {
		t.Fatalf("first step on fresh channel failed: %v", err)
	}
	if _, err := m.RotateCredential("cred-ghost"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown rotate error = %v, want ErrCredentialNotFound", err)
	}
}

func TestChannelInfoAndStats(t *testing.T) {
	m := newArmor(4)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	armorCred(t, m, "cred-2", armorNow.Add(time.Hour))
	first := armorOpen(t, m, "cred-1", "aes256-cts")
	second := armorOpen(t, m, "cred-2", "aes128-cts")
	if _, ok := m.ChannelInfo("channel-ghost"); ok {
		t.Fatal("ChannelInfo reported an unknown channel")
	}
	info, ok := m.ChannelInfo(first.ChannelID)
	if !ok || info.CredentialID != "cred-1" || info.Closed {
		t.Fatalf("ChannelInfo = %+v/%v, want the open cred-1 channel", info, ok)
	}
	stats := m.Stats()
	if stats.Credentials != 2 || stats.Channels != 2 || stats.Open != 2 {
		t.Fatalf("stats = %+v, want two credentials and two open channels", stats)
	}
	if err := m.CloseChannel(second.ChannelID); err != nil {
		t.Fatalf("CloseChannel failed: %v", err)
	}
	closed, ok := m.ChannelInfo(second.ChannelID)
	if !ok || !closed.Closed {
		t.Fatalf("closed channel info = %+v/%v, want a closed channel", closed, ok)
	}
	if stats := m.Stats(); stats.Open != 1 {
		t.Fatalf("open channels = %d, want 1", stats.Open)
	}
}

func TestConcurrentSequenceOnlyOneAccepted(t *testing.T) {
	m := newArmor(4)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	channel := armorOpen(t, m, "cred-1", "aes256-cts")

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.PreAuthenticate(channel.ChannelID, armorStep(1))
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
		case errors.Is(err, impl.ErrSequenceOutOfOrder):
			rejected++
		default:
			t.Fatalf("concurrent step error = %v, want nil or ErrSequenceOutOfOrder", err)
		}
	}
	if accepted != 1 || rejected != workers-1 {
		t.Fatalf("accepted/rejected = %d/%d, want 1/%d", accepted, rejected, workers-1)
	}
	if stats := m.Stats(); stats.Messages != 1 {
		t.Fatalf("accepted messages = %d, want 1", stats.Messages)
	}
}

func TestSnapshotRestorePreservesChannel(t *testing.T) {
	m := newArmor(4)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	channel := armorOpen(t, m, "cred-1", "aes256-cts")
	if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(1)); err != nil {
		t.Fatalf("first step failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArmor(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, ok := restored.ChannelInfo(channel.ChannelID)
	if !ok || info.KeyID != channel.KeyID || info.Generation != 1 {
		t.Fatalf("restored channel = %+v/%v, want %+v", info, ok, channel)
	}
	result, err := restored.PreAuthenticate(channel.ChannelID, armorStep(2))
	if err != nil || result.Steps != 2 || result.Done {
		t.Fatalf("second step after restore = %+v/%v, want step two accepted", result, err)
	}
	if stats := restored.Stats(); stats.Messages != 2 || stats.Open != 1 {
		t.Fatalf("restored stats = %+v, want one open channel with two messages", stats)
	}
	final := armorStep(3)
	final.Continue = false
	final.Final = true
	done, err := restored.PreAuthenticate(channel.ChannelID, final)
	if err != nil || !done.Done {
		t.Fatalf("final step after restore = %+v/%v, want a completed exchange", done, err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	m := newArmor(4)
	armorCred(t, m, "cred-1", armorNow.Add(time.Hour))
	channel := armorOpen(t, m, "cred-1", "aes256-cts")
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := m.ChannelInfo(channel.ChannelID)
	if !ok || info.KeyID != channel.KeyID || info.Closed {
		t.Fatalf("channel after bad restore = %+v/%v, want the original channel", info, ok)
	}
	if _, err := m.PreAuthenticate(channel.ChannelID, armorStep(1)); err != nil {
		t.Fatalf("step after bad restore failed: %v", err)
	}
	if stats := m.Stats(); stats.Credentials != 1 || stats.Channels != 1 || stats.Open != 1 {
		t.Fatalf("stats after bad restore = %+v, want the original state", stats)
	}
}

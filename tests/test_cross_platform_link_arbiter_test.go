package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch63-go-game-other-01"
)

func newLinkArbiter(maxChannels, cooldown int) *impl.CrossPlatformLinkArbiter {
	return impl.NewCrossPlatformLinkArbiter(impl.LinkConfig{
		MaxChannelsPerSubject: maxChannels,
		CooldownFrames:        cooldown,
	})
}

func mustSubmitBind(t *testing.T, a *impl.CrossPlatformLinkArbiter, reqID, subjectID, channel, externalID string) {
	t.Helper()
	if err := a.SubmitBind(reqID, subjectID, channel, externalID); err != nil {
		t.Fatalf("SubmitBind(%q, %q, %q, %q) failed: %v", reqID, subjectID, channel, externalID, err)
	}
}

func mustSettle(t *testing.T, a *impl.CrossPlatformLinkArbiter, frame int) []impl.LinkOutcome {
	t.Helper()
	outcomes, err := a.SettleFrame(frame)
	if err != nil {
		t.Fatalf("SettleFrame(%d) failed: %v", frame, err)
	}
	return outcomes
}

func outcomeFor(t *testing.T, outcomes []impl.LinkOutcome, reqID string) impl.LinkOutcome {
	t.Helper()
	for _, outcome := range outcomes {
		if outcome.ReqID == reqID {
			return outcome
		}
	}
	t.Fatalf("settlement has no outcome for %q", reqID)
	return impl.LinkOutcome{}
}

func mustBind(t *testing.T, a *impl.CrossPlatformLinkArbiter, reqID, subjectID, channel, externalID string, frame int) impl.Binding {
	t.Helper()
	mustSubmitBind(t, a, reqID, subjectID, channel, externalID)
	outcome := outcomeFor(t, mustSettle(t, a, frame), reqID)
	if !outcome.Accepted {
		t.Fatalf("binding %q rejected: %v", reqID, outcome.Err)
	}
	return outcome.Binding
}

func TestSubmitBindValidatesInput(t *testing.T) {
	bad := impl.NewCrossPlatformLinkArbiter(impl.LinkConfig{MaxChannelsPerSubject: 0, CooldownFrames: -1})
	if err := bad.SubmitBind("r1", "subject-a", "channel-a", "ext-1"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("SubmitBind() with bad config error = %v, want ErrInvalidConfig", err)
	}
	a := newLinkArbiter(2, 2)
	cases := [][4]string{
		{"", "subject-a", "channel-a", "ext-1"},
		{"r1", "", "channel-a", "ext-1"},
		{"r1", "subject-a", "", "ext-1"},
		{"r1", "subject-a", "channel-a", ""},
	}
	for _, c := range cases {
		if err := a.SubmitBind(c[0], c[1], c[2], c[3]); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("SubmitBind(%v) error = %v, want ErrInvalidRequest", c, err)
		}
	}
	if stats := a.Stats(); stats.Pending != 0 || stats.Bindings != 0 {
		t.Fatalf("stats after rejected requests = %+v, want empty", stats)
	}
}

func TestSubmitBindIsIdempotentPerReqID(t *testing.T) {
	a := newLinkArbiter(2, 2)
	mustSubmitBind(t, a, "r1", "subject-a", "channel-a", "ext-1")
	mustSubmitBind(t, a, "r1", "subject-a", "channel-a", "ext-1")
	outcomes := mustSettle(t, a, 0)
	if len(outcomes) != 1 || !outcomes[0].Accepted {
		t.Fatalf("settlement = %+v, want one accepted request", outcomes)
	}
	if binding, ok := a.Resolve("channel-a", "ext-1"); !ok || binding.SubjectID != "subject-a" {
		t.Fatalf("Resolve() = %+v/%v, want subject-a", binding, ok)
	}
	if err := a.SubmitBind("r1", "subject-b", "channel-a", "ext-2"); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("reused request id error = %v, want ErrRequestConflict", err)
	}
}

func TestSettleBindsInRequestOrder(t *testing.T) {
	a := newLinkArbiter(2, 2)
	mustSubmitBind(t, a, "r2", "subject-b", "channel-a", "ext-x")
	mustSubmitBind(t, a, "r1", "subject-a", "channel-a", "ext-x")
	outcomes := mustSettle(t, a, 0)
	if len(outcomes) != 2 {
		t.Fatalf("outcomes = %d, want 2", len(outcomes))
	}
	if outcomes[0].ReqID != "r1" || outcomes[1].ReqID != "r2" {
		t.Fatalf("settlement order = %s,%s, want r1,r2", outcomes[0].ReqID, outcomes[1].ReqID)
	}
	if !outcomes[0].Accepted || outcomes[0].Binding.SubjectID != "subject-a" {
		t.Fatalf("first outcome = %+v, want subject-a accepted", outcomes[0])
	}
	if outcomes[1].Accepted || !errors.Is(outcomes[1].Err, impl.ErrExternalTaken) {
		t.Fatalf("second outcome = %+v, want ErrExternalTaken", outcomes[1])
	}
	if binding, ok := a.Resolve("channel-a", "ext-x"); !ok || binding.SubjectID != "subject-a" {
		t.Fatalf("Resolve() = %+v/%v, want subject-a", binding, ok)
	}
}

func TestSettleRejectsSameChannelConflict(t *testing.T) {
	a := newLinkArbiter(2, 2)
	mustBind(t, a, "r1", "subject-a", "channel-a", "ext-1", 0)
	mustSubmitBind(t, a, "r2", "subject-a", "channel-a", "ext-2")
	outcome := outcomeFor(t, mustSettle(t, a, 1), "r2")
	if outcome.Accepted || !errors.Is(outcome.Err, impl.ErrChannelTaken) {
		t.Fatalf("second channel binding outcome = %+v, want ErrChannelTaken", outcome)
	}
	if _, ok := a.Resolve("channel-a", "ext-2"); ok {
		t.Fatal("rejected channel binding was stored")
	}
	if binding, ok := a.Resolve("channel-a", "ext-1"); !ok || binding.SubjectID != "subject-a" {
		t.Fatalf("original binding = %+v/%v, want subject-a", binding, ok)
	}
}

func TestSettleHonorsChannelLimit(t *testing.T) {
	a := newLinkArbiter(1, 2)
	mustBind(t, a, "r1", "subject-a", "channel-a", "ext-1", 0)
	mustSubmitBind(t, a, "r2", "subject-a", "channel-b", "ext-2")
	outcome := outcomeFor(t, mustSettle(t, a, 1), "r2")
	if outcome.Accepted || !errors.Is(outcome.Err, impl.ErrSubjectChannelLimit) {
		t.Fatalf("over-budget channel outcome = %+v, want ErrSubjectChannelLimit", outcome)
	}
	if links := a.SubjectLinks("subject-a"); len(links) != 1 {
		t.Fatalf("subject links = %d, want 1", len(links))
	}
}

func TestUnbindRequiresExistingBinding(t *testing.T) {
	a := newLinkArbiter(2, 2)
	if err := a.Unbind("", "subject-a", "channel-a", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("Unbind() empty request error = %v, want ErrInvalidRequest", err)
	}
	if err := a.Unbind("u1", "subject-a", "channel-a", 1); !errors.Is(err, impl.ErrBindingNotFound) {
		t.Fatalf("Unbind() unknown binding error = %v, want ErrBindingNotFound", err)
	}
	if stats := a.Stats(); stats.Bindings != 0 || stats.Cooldowns != 0 {
		t.Fatalf("stats after rejected unbind = %+v, want empty", stats)
	}
}

func TestUnbindStartsCooldown(t *testing.T) {
	a := newLinkArbiter(2, 3)
	mustBind(t, a, "r1", "subject-a", "channel-a", "ext-1", 10)
	if err := a.Unbind("u1", "subject-a", "channel-a", 12); err != nil {
		t.Fatalf("Unbind() failed: %v", err)
	}
	if remaining := a.CooldownRemaining("ext-1", 12); remaining != 3 {
		t.Fatalf("cooldown remaining = %d, want 3", remaining)
	}
	mustSubmitBind(t, a, "r2", "subject-b", "channel-a", "ext-1")
	outcome := outcomeFor(t, mustSettle(t, a, 14), "r2")
	if outcome.Accepted || !errors.Is(outcome.Err, impl.ErrCooldown) {
		t.Fatalf("rebind during cooldown outcome = %+v, want ErrCooldown", outcome)
	}
	mustSubmitBind(t, a, "r3", "subject-b", "channel-a", "ext-1")
	outcome = outcomeFor(t, mustSettle(t, a, 15), "r3")
	if !outcome.Accepted {
		t.Fatalf("rebind after cooldown rejected: %v", outcome.Err)
	}
}

func TestUnbindIsIdempotentPerReqID(t *testing.T) {
	a := newLinkArbiter(2, 3)
	mustBind(t, a, "r1", "subject-a", "channel-a", "ext-1", 10)
	if err := a.Unbind("u1", "subject-a", "channel-a", 12); err != nil {
		t.Fatalf("first Unbind() failed: %v", err)
	}
	if err := a.Unbind("u1", "subject-a", "channel-a", 13); err != nil {
		t.Fatalf("repeated Unbind() failed: %v", err)
	}
	if remaining := a.CooldownRemaining("ext-1", 13); remaining != 2 {
		t.Fatalf("cooldown remaining = %d, want 2 without extension", remaining)
	}
}

func TestResolveAndSubjectLinks(t *testing.T) {
	a := newLinkArbiter(3, 2)
	mustBind(t, a, "r1", "subject-a", "channel-b", "ext-2", 0)
	mustBind(t, a, "r2", "subject-a", "channel-a", "ext-1", 0)
	mustBind(t, a, "r3", "subject-b", "channel-a", "ext-3", 0)
	binding, ok := a.Resolve("channel-a", "ext-1")
	if !ok || binding.SubjectID != "subject-a" || binding.BoundFrame != 0 {
		t.Fatalf("Resolve() = %+v/%v, want subject-a at frame 0", binding, ok)
	}
	if _, ok := a.Resolve("channel-c", "ext-1"); ok {
		t.Fatal("Resolve() found a binding on an unbound channel")
	}
	links := a.SubjectLinks("subject-a")
	if len(links) != 2 || links[0].Channel != "channel-a" || links[1].Channel != "channel-b" {
		t.Fatalf("subject links = %+v, want two links in channel order", links)
	}
}

func TestMergeProgressPrefersTargetFields(t *testing.T) {
	a := newLinkArbiter(3, 2)
	mustBind(t, a, "r1", "subject-a", "channel-a", "ext-1", 0)
	mustBind(t, a, "r2", "subject-b", "channel-b", "ext-2", 0)
	if err := a.SetProgress("subject-a", map[string]string{"xp": "10", "rank": "gold", "wins": "2"}); err != nil {
		t.Fatalf("SetProgress(target) failed: %v", err)
	}
	if err := a.SetProgress("subject-b", map[string]string{"xp": "99", "rank": "silver", "wins": "7", "streak": "4"}); err != nil {
		t.Fatalf("SetProgress(source) failed: %v", err)
	}
	result, err := a.MergeProgress("m1", "subject-a", "subject-b")
	if err != nil {
		t.Fatalf("MergeProgress() failed: %v", err)
	}
	if result.TargetID != "subject-a" || result.SourceID != "subject-b" {
		t.Fatalf("merge sides = %s/%s, want subject-a/subject-b", result.TargetID, result.SourceID)
	}
	want := map[string]string{"xp": "10", "rank": "gold", "wins": "2", "streak": "4"}
	if !reflect.DeepEqual(result.Fields, want) {
		t.Fatalf("merged fields = %v, want %v", result.Fields, want)
	}
	if !reflect.DeepEqual(result.Carried, []string{"streak"}) {
		t.Fatalf("carried fields = %v, want [streak]", result.Carried)
	}
	if stored, ok := a.ProgressOf("subject-a"); !ok || !reflect.DeepEqual(stored, want) {
		t.Fatalf("target progress = %v/%v, want %v", stored, ok, want)
	}
}

func TestMergeProgressIsIdempotentPerReqID(t *testing.T) {
	a := newLinkArbiter(3, 2)
	mustBind(t, a, "r1", "subject-a", "channel-a", "ext-1", 0)
	mustBind(t, a, "r2", "subject-b", "channel-b", "ext-2", 0)
	if err := a.SetProgress("subject-a", map[string]string{"xp": "10"}); err != nil {
		t.Fatalf("SetProgress(target) failed: %v", err)
	}
	if err := a.SetProgress("subject-b", map[string]string{"streak": "4"}); err != nil {
		t.Fatalf("SetProgress(source) failed: %v", err)
	}
	first, err := a.MergeProgress("m1", "subject-a", "subject-b")
	if err != nil {
		t.Fatalf("first MergeProgress() failed: %v", err)
	}
	second, err := a.MergeProgress("m1", "subject-a", "subject-b")
	if err != nil {
		t.Fatalf("repeated MergeProgress() failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated merge = %+v, want %+v", second, first)
	}
	if stats := a.Stats(); stats.Merged != 2 {
		t.Fatalf("merged subjects = %d, want 2", stats.Merged)
	}
}

func TestProgressOfReportsStoredFields(t *testing.T) {
	a := newLinkArbiter(2, 2)
	if err := a.SetProgress("subject-a", map[string]string{"xp": "5"}); err != nil {
		t.Fatalf("SetProgress() failed: %v", err)
	}
	fields, ok := a.ProgressOf("subject-a")
	if !ok || fields["xp"] != "5" {
		t.Fatalf("ProgressOf() = %v/%v, want xp=5", fields, ok)
	}
	fields["xp"] = "0"
	again, ok := a.ProgressOf("subject-a")
	if !ok || again["xp"] != "5" {
		t.Fatalf("ProgressOf() after caller mutation = %v/%v, want xp=5", again, ok)
	}
	if _, ok := a.ProgressOf("subject-missing"); ok {
		t.Fatal("ProgressOf() found absent progress")
	}
}

func TestStatsCountsBindingsAndMerges(t *testing.T) {
	a := newLinkArbiter(3, 2)
	mustBind(t, a, "r1", "subject-a", "channel-a", "ext-1", 0)
	mustBind(t, a, "r2", "subject-b", "channel-b", "ext-2", 0)
	if err := a.SetProgress("subject-a", map[string]string{"xp": "1"}); err != nil {
		t.Fatalf("SetProgress(target) failed: %v", err)
	}
	if err := a.SetProgress("subject-b", map[string]string{"xp": "2"}); err != nil {
		t.Fatalf("SetProgress(source) failed: %v", err)
	}
	if _, err := a.MergeProgress("m1", "subject-a", "subject-b"); err != nil {
		t.Fatalf("MergeProgress() failed: %v", err)
	}
	stats := a.Stats()
	if stats.Subjects != 2 || stats.Bindings != 2 || stats.Pending != 0 {
		t.Fatalf("binding stats = %+v, want two subjects and two bindings", stats)
	}
	if stats.Merged != 2 || stats.Channels != 2 || stats.Cooldowns != 0 {
		t.Fatalf("merge stats = %+v, want two merged and two channels", stats)
	}
}

func TestSnapshotRestorePreservesBindingsAndCooldown(t *testing.T) {
	a := newLinkArbiter(3, 2)
	mustBind(t, a, "r1", "subject-a", "channel-a", "ext-1", 5)
	mustBind(t, a, "r2", "subject-b", "channel-b", "ext-2", 5)
	if err := a.Unbind("u1", "subject-a", "channel-a", 6); err != nil {
		t.Fatalf("Unbind() failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newLinkArbiter(3, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if _, ok := restored.Resolve("channel-a", "ext-1"); ok {
		t.Fatal("restored arbiter revived the unbound external account")
	}
	if binding, ok := restored.Resolve("channel-b", "ext-2"); !ok || binding.SubjectID != "subject-b" {
		t.Fatalf("restored binding = %+v/%v, want subject-b", binding, ok)
	}
	if remaining := restored.CooldownRemaining("ext-1", 7); remaining != 1 {
		t.Fatalf("restored cooldown remaining = %d, want 1", remaining)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newLinkArbiter(3, 2)
	mustBind(t, a, "r1", "subject-b", "channel-b", "ext-2", 5)
	before := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore() malformed error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if a.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", a.Stats(), before)
	}
	if _, ok := a.Resolve("channel-b", "ext-2"); !ok {
		t.Fatal("binding was lost after a rejected restore")
	}
}

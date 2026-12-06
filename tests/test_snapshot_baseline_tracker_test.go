package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-17"
)

func newBaselineTracker(unacked, entries, receivers int) *impl.SnapshotBaselineTracker {
	return impl.NewSnapshotBaselineTracker(impl.BaselineConfig{
		MaxUnackedTotal:    unacked,
		MaxEntriesPerDelta: entries,
		MaxReceivers:       receivers,
	})
}

func mustRegisterReceiver(t *testing.T, tr *impl.SnapshotBaselineTracker, receiverID string) {
	t.Helper()
	if err := tr.RegisterReceiver(receiverID); err != nil {
		t.Fatalf("RegisterReceiver(%q) failed: %v", receiverID, err)
	}
}

func establishBaseline(t *testing.T, tr *impl.SnapshotBaselineTracker, receiverID string) string {
	t.Helper()
	mustRegisterReceiver(t, tr, receiverID)
	full, err := tr.SendFull(receiverID, []impl.Entry{{Key: "hp", Value: "10"}})
	if err != nil {
		t.Fatalf("SendFull(%q) failed: %v", receiverID, err)
	}
	if full.Revision == "" {
		t.Fatalf("SendFull(%q) returned an empty revision", receiverID)
	}
	if err := tr.ConfirmFull(receiverID, full.Revision); err != nil {
		t.Fatalf("ConfirmFull(%q) failed: %v", receiverID, err)
	}
	return full.Revision
}

func mustSendDelta(t *testing.T, tr *impl.SnapshotBaselineTracker, receiverID string, changes []impl.Entry) impl.DeltaFrame {
	t.Helper()
	frame, err := tr.SendDelta(receiverID, changes)
	if err != nil {
		t.Fatalf("SendDelta(%q) failed: %v", receiverID, err)
	}
	return frame
}

func TestBaselineConfigFallsBackToSingleLimits(t *testing.T) {
	tr := impl.NewSnapshotBaselineTracker(impl.BaselineConfig{})
	cfg := tr.Config()
	if cfg.MaxUnackedTotal != 1 || cfg.MaxEntriesPerDelta != 1 || cfg.MaxReceivers != 1 {
		t.Fatalf("zero config = %+v, want every limit at 1", cfg)
	}
	tr = newBaselineTracker(4, 6, 8)
	cfg = tr.Config()
	if cfg.MaxUnackedTotal != 4 || cfg.MaxEntriesPerDelta != 6 || cfg.MaxReceivers != 8 {
		t.Fatalf("explicit config = %+v, want limits preserved", cfg)
	}
}

func TestRegisterReceiverValidatesAndCapsGrowth(t *testing.T) {
	tr := newBaselineTracker(4, 4, 2)
	if err := tr.RegisterReceiver(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank receiver error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterReceiver(t, tr, "r1")
	if err := tr.RegisterReceiver("r1"); !errors.Is(err, impl.ErrReceiverExists) {
		t.Fatalf("duplicate receiver error = %v, want ErrReceiverExists", err)
	}
	mustRegisterReceiver(t, tr, "r2")
	if err := tr.RegisterReceiver("r3"); !errors.Is(err, impl.ErrReceiverBudget) {
		t.Fatalf("overflow receiver error = %v, want ErrReceiverBudget", err)
	}
	if stats := tr.Stats(); stats.Receivers != 2 {
		t.Fatalf("receivers = %d, want 2", stats.Receivers)
	}
}

func TestSendDeltaRequiresConfirmedBaseline(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	mustRegisterReceiver(t, tr, "r1")
	if _, err := tr.SendDelta("r1", []impl.Entry{{Key: "hp", Value: "20"}}); !errors.Is(err, impl.ErrNoBaseline) {
		t.Fatalf("delta without baseline error = %v, want ErrNoBaseline", err)
	}
	if _, err := tr.SendDelta("r-ghost", []impl.Entry{{Key: "hp", Value: "20"}}); !errors.Is(err, impl.ErrReceiverNotFound) {
		t.Fatalf("delta for unknown receiver error = %v, want ErrReceiverNotFound", err)
	}
}

func TestFullSnapshotNeedsMatchingConfirmation(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	mustRegisterReceiver(t, tr, "r1")
	full, err := tr.SendFull("r1", []impl.Entry{{Key: "hp", Value: "10"}, {Key: "mp", Value: "5"}})
	if err != nil {
		t.Fatalf("SendFull failed: %v", err)
	}
	if full.ReceiverID != "r1" || full.Revision == "" || len(full.Entries) != 2 {
		t.Fatalf("full frame = %+v, want receiver r1 with a revision and two entries", full)
	}
	if err := tr.ConfirmFull("r1", "foreign-revision"); !errors.Is(err, impl.ErrBaselineMismatch) {
		t.Fatalf("wrong revision error = %v, want ErrBaselineMismatch", err)
	}
	if status, err := tr.Status("r1"); err != nil || status.HasBaseline {
		t.Fatalf("status after wrong confirmation = %+v/%v, want no baseline", status, err)
	}
	if err := tr.ConfirmFull("r1", full.Revision); err != nil {
		t.Fatalf("ConfirmFull failed: %v", err)
	}
	status, err := tr.Status("r1")
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if !status.HasBaseline || status.BaselineID != full.Revision {
		t.Fatalf("status = %+v, want baseline %q", status, full.Revision)
	}
	if err := tr.ConfirmFull("r-ghost", full.Revision); !errors.Is(err, impl.ErrReceiverNotFound) {
		t.Fatalf("unknown receiver confirmation error = %v, want ErrReceiverNotFound", err)
	}
}

func TestSendDeltaEncodesAgainstBaseline(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	baseline := establishBaseline(t, tr, "r1")
	frame := mustSendDelta(t, tr, "r1", []impl.Entry{{Key: "hp", Value: "20"}, {Key: "mp", Value: "8"}})
	if frame.Seq != 1 || frame.BaseRevision != baseline || frame.Reused {
		t.Fatalf("delta frame = %+v, want seq 1 on baseline %q", frame, baseline)
	}
	status, err := tr.Status("r1")
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if status.PendingSeq != 1 || status.PendingEntries != 2 || !status.HasBaseline {
		t.Fatalf("status = %+v, want one pending delta with two entries", status)
	}
}

func TestRepeatedDeltaRequestReusesPendingDelta(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	establishBaseline(t, tr, "r1")
	first := mustSendDelta(t, tr, "r1", []impl.Entry{{Key: "hp", Value: "20"}, {Key: "mp", Value: "8"}})
	second, err := tr.SendDelta("r1", []impl.Entry{{Key: "xp", Value: "1"}})
	if err != nil {
		t.Fatalf("second SendDelta failed: %v", err)
	}
	if !second.Reused || second.Seq != first.Seq {
		t.Fatalf("second delta = %+v, want the pending seq %d reused", second, first.Seq)
	}
	if !reflect.DeepEqual(second.Entries, first.Entries) {
		t.Fatalf("reused delta entries = %v, want %v", second.Entries, first.Entries)
	}
	if stats := tr.Stats(); stats.PendingDeltas != 1 {
		t.Fatalf("pending deltas = %d, want 1", stats.PendingDeltas)
	}
}

func TestDeltaBudgetsFailClosed(t *testing.T) {
	tr := newBaselineTracker(1, 2, 4)
	establishBaseline(t, tr, "r1")
	establishBaseline(t, tr, "r2")
	if _, err := tr.SendDelta("r1", []impl.Entry{{Key: "a", Value: "1"}, {Key: "b", Value: "2"}, {Key: "c", Value: "3"}}); !errors.Is(err, impl.ErrDeltaTooLarge) {
		t.Fatalf("oversized delta error = %v, want ErrDeltaTooLarge", err)
	}
	if status, _ := tr.Status("r1"); status.PendingSeq != 0 || status.PendingEntries != 0 {
		t.Fatalf("status after oversized delta = %+v, want no pending delta", status)
	}
	mustSendDelta(t, tr, "r1", []impl.Entry{{Key: "a", Value: "1"}, {Key: "b", Value: "2"}})
	if _, err := tr.SendDelta("r2", []impl.Entry{{Key: "x", Value: "9"}}); !errors.Is(err, impl.ErrUnackedBudget) {
		t.Fatalf("global unacked budget error = %v, want ErrUnackedBudget", err)
	}
	if status, _ := tr.Status("r2"); status.PendingSeq != 0 {
		t.Fatalf("status of budget-rejected receiver = %+v, want no pending delta", status)
	}
}

func TestConfirmDeltaAdvancesBaseline(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	baseline := establishBaseline(t, tr, "r1")
	frame := mustSendDelta(t, tr, "r1", []impl.Entry{{Key: "hp", Value: "20"}, {Key: "mp", Value: "8"}})
	result, err := tr.ConfirmDelta("r1", frame.Seq, baseline)
	if err != nil {
		t.Fatalf("ConfirmDelta failed: %v", err)
	}
	if !result.Applied || result.Seq != 1 || result.BaselineID == "" || result.BaselineID == baseline {
		t.Fatalf("ack result = %+v, want an advanced baseline", result)
	}
	status, err := tr.Status("r1")
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if !status.HasBaseline || status.BaselineID != result.BaselineID || status.PendingSeq != 0 {
		t.Fatalf("status after confirmation = %+v, want the new baseline and no pending delta", status)
	}
	if status.LastConfirmedSeq != 1 {
		t.Fatalf("last confirmed seq = %d, want 1", status.LastConfirmedSeq)
	}
	if stats := tr.Stats(); stats.ConfirmedDeltas != 1 || stats.ConfirmedEntries != 2 || stats.PendingDeltas != 0 {
		t.Fatalf("stats after confirmation = %+v, want one confirmed delta with two entries", stats)
	}
	next := mustSendDelta(t, tr, "r1", []impl.Entry{{Key: "xp", Value: "3"}})
	if next.Seq != 2 || next.BaseRevision != result.BaselineID {
		t.Fatalf("next delta = %+v, want seq 2 on the advanced baseline", next)
	}
}

func TestBaselineMismatchEntersRebuild(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	baseline := establishBaseline(t, tr, "r1")
	frame := mustSendDelta(t, tr, "r1", []impl.Entry{{Key: "hp", Value: "20"}})
	result, err := tr.ConfirmDelta("r1", frame.Seq, "foreign-baseline")
	if !errors.Is(err, impl.ErrBaselineMismatch) {
		t.Fatalf("mismatch error = %v, want ErrBaselineMismatch", err)
	}
	if !result.NeedFull {
		t.Fatalf("mismatch result = %+v, want NeedFull", result)
	}
	status, _ := tr.Status("r1")
	if status.HasBaseline || !status.NeedFull || status.PendingSeq != 0 {
		t.Fatalf("status after mismatch = %+v, want a receiver waiting for a full snapshot", status)
	}
	if _, err := tr.SendDelta("r1", []impl.Entry{{Key: "hp", Value: "21"}}); !errors.Is(err, impl.ErrNoBaseline) {
		t.Fatalf("delta during rebuild error = %v, want ErrNoBaseline", err)
	}
	if stats := tr.Stats(); stats.Rebuilds != 1 || stats.PendingDeltas != 0 {
		t.Fatalf("stats after mismatch = %+v, want one rebuild and no pending delta", stats)
	}
	full, err := tr.SendFull("r1", []impl.Entry{{Key: "hp", Value: "22"}})
	if err != nil {
		t.Fatalf("SendFull after mismatch failed: %v", err)
	}
	if err := tr.ConfirmFull("r1", full.Revision); err != nil {
		t.Fatalf("ConfirmFull after mismatch failed: %v", err)
	}
	status, _ = tr.Status("r1")
	if !status.HasBaseline || status.NeedFull || status.BaselineID != full.Revision {
		t.Fatalf("status after rebuild = %+v, want the new baseline %q", status, full.Revision)
	}
	_ = baseline
}

func TestUnknownDeltaSequenceLeavesPendingDelta(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	baseline := establishBaseline(t, tr, "r1")
	frame := mustSendDelta(t, tr, "r1", []impl.Entry{{Key: "hp", Value: "20"}})
	if _, err := tr.ConfirmDelta("r1", frame.Seq+4, baseline); !errors.Is(err, impl.ErrUnknownDelta) {
		t.Fatalf("unknown sequence error = %v, want ErrUnknownDelta", err)
	}
	status, _ := tr.Status("r1")
	if status.PendingSeq != frame.Seq || status.PendingEntries != 1 {
		t.Fatalf("status after unknown sequence = %+v, want the pending delta untouched", status)
	}
	if _, err := tr.ConfirmDelta("r1", frame.Seq, baseline); err != nil {
		t.Fatalf("delayed correct confirmation failed: %v", err)
	}
}

func TestSendDeltaRejectsInvalidEntries(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	establishBaseline(t, tr, "r1")
	if _, err := tr.SendDelta("r1", nil); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("empty delta error = %v, want ErrInvalidEntry", err)
	}
	if _, err := tr.SendDelta("r1", []impl.Entry{{Key: " ", Value: "1"}}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank key error = %v, want ErrInvalidEntry", err)
	}
	if _, err := tr.SendDelta("r1", []impl.Entry{{Key: "hp", Value: "1"}, {Key: "hp", Value: "2"}}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("duplicate key error = %v, want ErrInvalidEntry", err)
	}
	if status, _ := tr.Status("r1"); status.PendingSeq != 0 || status.PendingEntries != 0 {
		t.Fatalf("status after invalid deltas = %+v, want no pending delta", status)
	}
}

func TestStatsReportReceiversAndDeltaCounters(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	establishBaseline(t, tr, "r1")
	establishBaseline(t, tr, "r2")
	baseline := mustSendDelta(t, tr, "r1", []impl.Entry{{Key: "hp", Value: "20"}})
	stats := tr.Stats()
	if stats.Receivers != 2 || stats.Baselines != 2 || stats.PendingDeltas != 1 || stats.ConfirmedDeltas != 0 {
		t.Fatalf("stats before confirmation = %+v, want two baselines and one pending delta", stats)
	}
	if _, err := tr.ConfirmDelta("r1", baseline.Seq, baseline.BaseRevision); err != nil {
		t.Fatalf("ConfirmDelta failed: %v", err)
	}
	stats = tr.Stats()
	if stats.PendingDeltas != 0 || stats.ConfirmedDeltas != 1 || stats.ConfirmedEntries != 1 || stats.Rebuilds != 0 {
		t.Fatalf("stats after confirmation = %+v, want one confirmed delta with one entry", stats)
	}
}

func TestSnapshotRestoreKeepsBaselinesAndPendingDeltas(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	baseline := establishBaseline(t, tr, "r1")
	establishBaseline(t, tr, "r2")
	frame := mustSendDelta(t, tr, "r1", []impl.Entry{{Key: "hp", Value: "20"}, {Key: "mp", Value: "8"}})
	data, err := tr.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBaselineTracker(4, 4, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != tr.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), tr.Stats())
	}
	status, err := restored.Status("r1")
	if err != nil {
		t.Fatalf("restored Status failed: %v", err)
	}
	if status.BaselineID != baseline || status.PendingSeq != frame.Seq || status.PendingEntries != 2 {
		t.Fatalf("restored status = %+v, want baseline %q with pending seq %d", status, baseline, frame.Seq)
	}
	result, err := restored.ConfirmDelta("r1", frame.Seq, baseline)
	if err != nil {
		t.Fatalf("restored ConfirmDelta failed: %v", err)
	}
	next := mustSendDelta(t, restored, "r1", []impl.Entry{{Key: "xp", Value: "4"}})
	if next.Seq != frame.Seq+1 || next.BaseRevision != result.BaselineID {
		t.Fatalf("next delta after restore = %+v, want a continued sequence", next)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	baseline := establishBaseline(t, tr, "r1")
	mustSendDelta(t, tr, "r1", []impl.Entry{{Key: "hp", Value: "20"}})
	before := tr.Stats()
	if err := tr.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := tr.Restore([]byte("not-a-baseline-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if tr.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", tr.Stats(), before)
	}
	status, err := tr.Status("r1")
	if err != nil || status.BaselineID != baseline || status.PendingSeq != 1 {
		t.Fatalf("status after bad restore = %+v/%v, want the pending delta preserved", status, err)
	}
}

func TestConcurrentDeltaRequestsCreateOnePendingDelta(t *testing.T) {
	tr := newBaselineTracker(4, 4, 4)
	establishBaseline(t, tr, "r1")

	const workers = 32
	var wg sync.WaitGroup
	type outcome struct {
		seq    uint64
		reused bool
		err    error
	}
	results := make(chan outcome, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			frame, err := tr.SendDelta("r1", []impl.Entry{{Key: "hp", Value: "20"}})
			results <- outcome{seq: frame.Seq, reused: frame.Reused, err: err}
		}()
	}
	wg.Wait()
	close(results)
	fresh := 0
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent SendDelta error = %v, want nil", result.err)
		}
		if result.seq != 1 {
			t.Fatalf("concurrent delta seq = %d, want 1", result.seq)
		}
		if !result.reused {
			fresh++
		}
	}
	if fresh != 1 {
		t.Fatalf("concurrent delta requests created %d pending deltas, want exactly 1", fresh)
	}
	if stats := tr.Stats(); stats.PendingDeltas != 1 {
		t.Fatalf("pending deltas = %d, want 1", stats.PendingDeltas)
	}
}

package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-16"
)

func newFrameGate(stall, burst, peers int) *impl.LockstepFrameGate {
	return impl.NewLockstepFrameGate(impl.GateConfig{
		StallLimit:   stall,
		MaxSkipBurst: burst,
		MaxPeers:     peers,
	}, "host")
}

func mustJoin(t *testing.T, g *impl.LockstepFrameGate, peerID string) {
	t.Helper()
	if err := g.JoinPeer(peerID); err != nil {
		t.Fatalf("JoinPeer(%q) failed: %v", peerID, err)
	}
}

func mustSubmit(t *testing.T, g *impl.LockstepFrameGate, frame uint64, peerID, digest string) impl.SubmitReport {
	t.Helper()
	report, err := g.SubmitInput(frame, peerID, digest)
	if err != nil {
		t.Fatalf("SubmitInput(%d, %q) failed: %v", frame, peerID, err)
	}
	return report
}

func mustAdvance(t *testing.T, g *impl.LockstepFrameGate) impl.AdvanceReport {
	t.Helper()
	report := g.Advance()
	if !report.Advanced {
		t.Fatalf("Advance did not commit frame %d: %+v", report.Frame, report)
	}
	return report
}

func TestGateConfigFallsBackToSingleLimits(t *testing.T) {
	g := impl.NewLockstepFrameGate(impl.GateConfig{}, "host")
	cfg := g.Config()
	if cfg.StallLimit != 1 || cfg.MaxSkipBurst != 1 || cfg.MaxPeers != 1 {
		t.Fatalf("zero config = %+v, want every limit at 1", cfg)
	}
	g = impl.NewLockstepFrameGate(impl.GateConfig{StallLimit: 3, MaxSkipBurst: 2, MaxPeers: 5}, "host")
	cfg = g.Config()
	if cfg.StallLimit != 3 || cfg.MaxSkipBurst != 2 || cfg.MaxPeers != 5 {
		t.Fatalf("explicit config = %+v, want limits preserved", cfg)
	}
	if g.HostPeer() != "host" {
		t.Fatalf("HostPeer = %q, want host", g.HostPeer())
	}
}

func TestJoinPeerValidatesIdentityAndBudget(t *testing.T) {
	g := newFrameGate(2, 2, 3)
	if err := g.JoinPeer(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank peer error = %v, want ErrInvalidRequest", err)
	}
	mustJoin(t, g, "peer-b")
	mustJoin(t, g, "peer-a")
	if err := g.JoinPeer("peer-a"); !errors.Is(err, impl.ErrPeerExists) {
		t.Fatalf("duplicate peer error = %v, want ErrPeerExists", err)
	}
	if err := g.JoinPeer("peer-c"); !errors.Is(err, impl.ErrPeerBudget) {
		t.Fatalf("overflow peer error = %v, want ErrPeerBudget", err)
	}
	want := []string{"host", "peer-a", "peer-b"}
	if got := g.OnlinePeers(); !reflect.DeepEqual(got, want) {
		t.Fatalf("OnlinePeers = %v, want %v", got, want)
	}
	if stats := g.Stats(); stats.Online != 3 {
		t.Fatalf("online peers = %d, want 3", stats.Online)
	}
}

func TestLeavePeerRejectsHostAndUnknownPeer(t *testing.T) {
	g := newFrameGate(2, 2, 4)
	mustJoin(t, g, "peer-a")
	mustJoin(t, g, "peer-b")
	if err := g.LeavePeer("host"); !errors.Is(err, impl.ErrHostLeave) {
		t.Fatalf("host leave error = %v, want ErrHostLeave", err)
	}
	if err := g.LeavePeer("peer-ghost"); !errors.Is(err, impl.ErrPeerUnknown) {
		t.Fatalf("unknown leave error = %v, want ErrPeerUnknown", err)
	}
	if err := g.LeavePeer("peer-a"); err != nil {
		t.Fatalf("LeavePeer(peer-a) failed: %v", err)
	}
	want := []string{"host", "peer-b"}
	if got := g.OnlinePeers(); !reflect.DeepEqual(got, want) {
		t.Fatalf("OnlinePeers = %v, want %v", got, want)
	}
}

func TestSubmitInputRejectsBadPeerDigestAndFrame(t *testing.T) {
	g := newFrameGate(2, 2, 4)
	if _, err := g.SubmitInput(0, "peer-ghost", "ab"); !errors.Is(err, impl.ErrPeerUnknown) {
		t.Fatalf("unknown peer input error = %v, want ErrPeerUnknown", err)
	}
	if _, err := g.SubmitInput(0, "host", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidRequest", err)
	}
	mustJoin(t, g, "peer-a")
	mustSubmit(t, g, 0, "host", "host-0")
	if _, err := g.SubmitInput(1, "host", "host-1"); !errors.Is(err, impl.ErrFrameAhead) {
		t.Fatalf("ahead frame error = %v, want ErrFrameAhead", err)
	}
	mustSubmit(t, g, 0, "peer-a", "peer-0")
	mustAdvance(t, g)
	if _, err := g.SubmitInput(0, "host", "late"); !errors.Is(err, impl.ErrFrameClosed) {
		t.Fatalf("closed frame error = %v, want ErrFrameClosed", err)
	}
}

func TestAdvanceWaitsForEveryOnlinePeer(t *testing.T) {
	g := newFrameGate(3, 2, 4)
	mustJoin(t, g, "peer-a")
	mustSubmit(t, g, 0, "host", "host-0")

	first := g.Advance()
	if first.Advanced || first.Frame != 0 {
		t.Fatalf("first advance = %+v, want frame 0 pending", first)
	}
	if first.StallFrames != 1 || first.SkipEligible {
		t.Fatalf("first stall = %+v, want one stalled attempt below the threshold", first)
	}
	if !reflect.DeepEqual(first.Missing, []string{"peer-a"}) {
		t.Fatalf("missing peers = %v, want [peer-a]", first.Missing)
	}
	second := g.Advance()
	if second.StallFrames != 2 {
		t.Fatalf("second stall = %d, want 2", second.StallFrames)
	}
	mustSubmit(t, g, 0, "peer-a", "peer-0")
	committed := mustAdvance(t, g)
	if committed.Frame != 0 || committed.Digest == "" {
		t.Fatalf("committed frame = %+v, want frame 0 with a digest", committed)
	}
	if got := g.CurrentFrame(); got != 1 {
		t.Fatalf("CurrentFrame = %d, want 1", got)
	}
}

func TestAdvanceWaitsForHostInput(t *testing.T) {
	g := newFrameGate(2, 2, 4)
	mustJoin(t, g, "peer-a")
	mustSubmit(t, g, 0, "peer-a", "peer-0")
	report := g.Advance()
	if report.Advanced {
		t.Fatalf("gate advanced without host input: %+v", report)
	}
	if !reflect.DeepEqual(report.Missing, []string{"host"}) {
		t.Fatalf("missing peers = %v, want [host]", report.Missing)
	}
}

func TestSkipRejectedBeforeStallThreshold(t *testing.T) {
	g := newFrameGate(2, 2, 4)
	mustJoin(t, g, "peer-a")
	mustSubmit(t, g, 0, "host", "host-0")
	g.Advance()
	g.Advance()
	if _, err := g.Skip(1); !errors.Is(err, impl.ErrSkipNotEligible) {
		t.Fatalf("skip at the threshold error = %v, want ErrSkipNotEligible", err)
	}
	if got := g.CurrentFrame(); got != 0 {
		t.Fatalf("CurrentFrame after rejected skip = %d, want 0", got)
	}
}

func TestSkipWritesMarkerAndAdvancesFrame(t *testing.T) {
	g := newFrameGate(1, 2, 4)
	mustJoin(t, g, "peer-a")
	mustSubmit(t, g, 0, "host", "host-0")
	if first := g.Advance(); first.StallFrames != 1 || first.SkipEligible {
		t.Fatalf("first stalled attempt = %+v, want the threshold not yet exceeded", first)
	}
	if second := g.Advance(); !second.SkipEligible {
		t.Fatalf("second stalled attempt = %+v, want skip eligible", second)
	}
	report, err := g.Skip(1)
	if err != nil {
		t.Fatalf("Skip(1) failed: %v", err)
	}
	if report.FromFrame != 0 || report.Count != 1 || report.ToFrame != 1 {
		t.Fatalf("skip report = %+v, want one frame from 0 to 1", report)
	}
	marker, ok := g.FrameRecord(0)
	if !ok || !marker.Skipped || marker.Digest == "" {
		t.Fatalf("skipped marker = %+v/%v, want a skipped frame 0 with a digest", marker, ok)
	}
	if got := g.CurrentFrame(); got != 1 {
		t.Fatalf("CurrentFrame after skip = %d, want 1", got)
	}
	stats := g.Stats()
	if stats.Advanced != 0 || stats.Skipped != 1 || stats.Stall != 0 {
		t.Fatalf("stats after skip = %+v, want one skip and no advance", stats)
	}
}

func TestSkipCapsFramesPerRequest(t *testing.T) {
	g := newFrameGate(1, 2, 4)
	mustJoin(t, g, "peer-a")
	mustSubmit(t, g, 0, "host", "host-0")
	g.Advance()
	g.Advance()
	report, err := g.Skip(5)
	if err != nil {
		t.Fatalf("Skip(5) failed: %v", err)
	}
	if report.Count != 2 || report.ToFrame != 2 {
		t.Fatalf("skip report = %+v, want the burst capped at 2", report)
	}
	for frame := uint64(0); frame < 2; frame++ {
		marker, ok := g.FrameRecord(frame)
		if !ok || !marker.Skipped {
			t.Fatalf("frame %d marker = %+v/%v, want skipped", frame, marker, ok)
		}
	}
	if got := g.CurrentFrame(); got != 2 {
		t.Fatalf("CurrentFrame = %d, want 2", got)
	}
}

func TestSkipClearsStallAndPendingInputs(t *testing.T) {
	g := newFrameGate(1, 2, 4)
	mustJoin(t, g, "peer-a")
	mustSubmit(t, g, 0, "host", "host-0")
	g.Advance()
	g.Advance()
	if _, err := g.Skip(1); err != nil {
		t.Fatalf("Skip(1) failed: %v", err)
	}
	if stats := g.Stats(); stats.Stall != 0 {
		t.Fatalf("stall after skip = %d, want 0", stats.Stall)
	}
	report := g.Advance()
	if report.Advanced {
		t.Fatalf("gate advanced with no input for the new frame: %+v", report)
	}
	if !reflect.DeepEqual(report.Missing, []string{"host", "peer-a"}) {
		t.Fatalf("missing peers after skip = %v, want both online peers", report.Missing)
	}
}

func TestFrameRecordsOnlyGrowMonotonically(t *testing.T) {
	g := newFrameGate(5, 2, 4)
	for frame := uint64(0); frame < 3; frame++ {
		mustSubmit(t, g, frame, "host", "host-digest")
		report := mustAdvance(t, g)
		if report.Frame != frame {
			t.Fatalf("committed frame = %d, want %d", report.Frame, frame)
		}
	}
	for frame := uint64(0); frame < 3; frame++ {
		marker, ok := g.FrameRecord(frame)
		if !ok || marker.Skipped || marker.Digest == "" {
			t.Fatalf("frame %d marker = %+v/%v, want a committed marker", frame, marker, ok)
		}
	}
	if _, ok := g.FrameRecord(3); ok {
		t.Fatal("FrameRecord(3) reported a marker that was never committed")
	}
	if got := g.CurrentFrame(); got != 3 {
		t.Fatalf("CurrentFrame = %d, want 3", got)
	}
}

func TestStatsTrackAdvancesSkipsAndStall(t *testing.T) {
	g := newFrameGate(1, 3, 4)
	mustJoin(t, g, "peer-a")
	mustSubmit(t, g, 0, "host", "host-0")
	mustSubmit(t, g, 0, "peer-a", "peer-0")
	mustAdvance(t, g)
	mustSubmit(t, g, 1, "host", "host-1")
	g.Advance()
	g.Advance()
	if _, err := g.Skip(1); err != nil {
		t.Fatalf("Skip(1) failed: %v", err)
	}
	stats := g.Stats()
	want := impl.GateStats{CurrentFrame: 2, Online: 2, Advanced: 1, Skipped: 1, Duplicates: 0, Stall: 0}
	if stats != want {
		t.Fatalf("Stats = %+v, want %+v", stats, want)
	}
}

func TestSnapshotRestoreKeepsGatePosition(t *testing.T) {
	g := newFrameGate(1, 3, 4)
	mustJoin(t, g, "peer-a")
	mustSubmit(t, g, 0, "host", "host-0")
	mustSubmit(t, g, 0, "peer-a", "peer-0")
	mustAdvance(t, g)
	mustSubmit(t, g, 1, "host", "host-1")
	g.Advance()
	g.Advance()
	if _, err := g.Skip(1); err != nil {
		t.Fatalf("Skip(1) failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFrameGate(1, 3, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if !reflect.DeepEqual(restored.OnlinePeers(), g.OnlinePeers()) {
		t.Fatalf("restored peers = %v, want %v", restored.OnlinePeers(), g.OnlinePeers())
	}
	skipped, ok := restored.FrameRecord(1)
	if !ok || !skipped.Skipped {
		t.Fatalf("restored frame 1 = %+v/%v, want skipped", skipped, ok)
	}
	mustSubmit(t, restored, 2, "host", "host-2")
	mustSubmit(t, restored, 2, "peer-a", "peer-2")
	mustAdvance(t, restored)
	if got := restored.CurrentFrame(); got != 3 {
		t.Fatalf("CurrentFrame after restore = %d, want 3", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newFrameGate(2, 2, 4)
	mustJoin(t, g, "peer-a")
	mustSubmit(t, g, 0, "host", "host-0")
	g.Advance()
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("not-a-gate-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if got := g.CurrentFrame(); got != 0 {
		t.Fatalf("CurrentFrame after bad restore = %d, want 0", got)
	}
	if stats := g.Stats(); stats.Stall != 1 || stats.Online != 2 {
		t.Fatalf("stats after bad restore = %+v, want the stalled attempt preserved", stats)
	}
	if want := []string{"host", "peer-a"}; !reflect.DeepEqual(g.OnlinePeers(), want) {
		t.Fatalf("peers after bad restore = %v, want %v", g.OnlinePeers(), want)
	}
}

func TestConcurrentAdvanceCommitsExactlyOnce(t *testing.T) {
	g := newFrameGate(2, 3, 4)
	mustJoin(t, g, "peer-a")
	mustSubmit(t, g, 0, "host", "host-0")
	mustSubmit(t, g, 0, "peer-a", "peer-0")

	const workers = 32
	var wg sync.WaitGroup
	committed := make(chan bool, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			committed <- g.Advance().Advanced
		}()
	}
	wg.Wait()
	close(committed)
	advanced := 0
	for result := range committed {
		if result {
			advanced++
		}
	}
	if advanced != 1 {
		t.Fatalf("concurrent advances committed %d times, want exactly 1", advanced)
	}
	if got := g.CurrentFrame(); got != 1 {
		t.Fatalf("CurrentFrame = %d, want 1", got)
	}
	if stats := g.Stats(); stats.Advanced != 1 {
		t.Fatalf("stats after concurrent advance = %+v, want exactly one commit", stats)
	}
}

package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-net-08"
)

func newEcnArbiter(max int) *impl.EcnFeedbackArbiter {
	return impl.NewEcnFeedbackArbiter(impl.EcnConfig{MaxPathsPerConnection: max})
}

func mustOpenPath(t *testing.T, e *impl.EcnFeedbackArbiter, connID, pathID string) {
	t.Helper()
	if err := e.OpenPath(connID, pathID); err != nil {
		t.Fatalf("OpenPath(%q, %q) failed: %v", connID, pathID, err)
	}
}

func mustEnablePath(t *testing.T, e *impl.EcnFeedbackArbiter, connID, pathID string) {
	t.Helper()
	if err := e.SetLocalSupport(connID, pathID, true); err != nil {
		t.Fatalf("SetLocalSupport failed: %v", err)
	}
	if err := e.SetPeerSupport(connID, pathID, true); err != nil {
		t.Fatalf("SetPeerSupport failed: %v", err)
	}
}

func ecnFeedback(connID, pathID string, marks, covered, generation int) impl.EcnFeedback {
	return impl.EcnFeedback{
		ConnID:       connID,
		PathID:       pathID,
		Marks:        marks,
		CoveredBytes: covered,
		Generation:   generation,
	}
}

func TestOpenPathValidatesAndRejectsDuplicates(t *testing.T) {
	e := newEcnArbiter(4)
	if err := e.OpenPath("", "path-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank connection error = %v, want ErrInvalidRequest", err)
	}
	if err := e.OpenPath("conn-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank path error = %v, want ErrInvalidRequest", err)
	}
	mustOpenPath(t, e, "conn-1", "path-1")
	if err := e.OpenPath("conn-1", "path-1"); !errors.Is(err, impl.ErrPathExists) {
		t.Fatalf("duplicate path error = %v, want ErrPathExists", err)
	}
	if err := e.SetLocalSupport("conn-1", "path-2", true); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("support on unknown path error = %v, want ErrPathNotFound", err)
	}
	if _, err := e.MarkSent("conn-1", "path-2", 1, 10); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("mark on unknown path error = %v, want ErrPathNotFound", err)
	}
	if _, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-2", 1, 10, 1)); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("feedback on unknown path error = %v, want ErrPathNotFound", err)
	}
}

func TestPathStartsDisabled(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	state, ok := e.PathState("conn-1", "path-1")
	if !ok || state.Enabled || state.LocalSupport || state.PeerSupport {
		t.Fatalf("fresh path state = %+v/%v, want disabled", state, ok)
	}
	if _, err := e.MarkSent("conn-1", "path-1", 1, 100); !errors.Is(err, impl.ErrNotNegotiated) {
		t.Fatalf("mark on disabled path error = %v, want ErrNotNegotiated", err)
	}
	if stats := e.Stats(); stats.Paths != 1 || stats.EnabledPaths != 0 {
		t.Fatalf("stats = %+v, want one disabled path", stats)
	}
}

func TestSingleSidedSupportStaysDisabled(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	if err := e.SetLocalSupport("conn-1", "path-1", true); err != nil {
		t.Fatalf("SetLocalSupport failed: %v", err)
	}
	state, ok := e.PathState("conn-1", "path-1")
	if !ok || state.Enabled || !state.LocalSupport || state.PeerSupport {
		t.Fatalf("one sided state = %+v/%v, want disabled with local support only", state, ok)
	}
	if _, err := e.MarkSent("conn-1", "path-1", 1, 100); !errors.Is(err, impl.ErrNotNegotiated) {
		t.Fatalf("mark with one sided support error = %v, want ErrNotNegotiated", err)
	}
	if stats := e.Stats(); stats.EnabledPaths != 0 {
		t.Fatalf("enabled paths = %d, want 0", stats.EnabledPaths)
	}
}

func TestBothSidesEnablePath(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	mustEnablePath(t, e, "conn-1", "path-1")
	state, err := e.MarkSent("conn-1", "path-1", 2, 900)
	if err != nil {
		t.Fatalf("MarkSent failed: %v", err)
	}
	if !state.Enabled || state.SentMarks != 2 || state.UnackedBytes != 900 || state.Generation != 1 {
		t.Fatalf("state after mark = %+v, want enabled with two marks and 900 bytes", state)
	}
	lookup, ok := e.PathState("conn-1", "path-1")
	if !ok || lookup != state {
		t.Fatalf("PathState = %+v/%v, want %+v", lookup, ok, state)
	}
	if stats := e.Stats(); stats.Paths != 1 || stats.EnabledPaths != 1 {
		t.Fatalf("stats = %+v, want one enabled path", stats)
	}
}

func TestWithdrawSupportDisablesPath(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	mustEnablePath(t, e, "conn-1", "path-1")
	if err := e.SetPeerSupport("conn-1", "path-1", false); err != nil {
		t.Fatalf("withdraw peer support failed: %v", err)
	}
	state, ok := e.PathState("conn-1", "path-1")
	if !ok || state.Enabled || !state.LocalSupport {
		t.Fatalf("state after withdrawal = %+v/%v, want disabled", state, ok)
	}
	if _, err := e.MarkSent("conn-1", "path-1", 1, 100); !errors.Is(err, impl.ErrNotNegotiated) {
		t.Fatalf("mark after withdrawal error = %v, want ErrNotNegotiated", err)
	}
	if err := e.SetPeerSupport("conn-1", "path-1", true); err != nil {
		t.Fatalf("restore peer support failed: %v", err)
	}
	state, ok = e.PathState("conn-1", "path-1")
	if !ok || !state.Enabled {
		t.Fatalf("state after re-enable = %+v/%v, want enabled", state, ok)
	}
	if stats := e.Stats(); stats.EnabledPaths != 1 {
		t.Fatalf("enabled paths = %d, want 1", stats.EnabledPaths)
	}
}

func TestMarkSentValidatesInput(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	mustEnablePath(t, e, "conn-1", "path-1")
	if _, err := e.MarkSent("conn-1", "path-1", -1, 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative marks error = %v, want ErrInvalidRequest", err)
	}
	if _, err := e.MarkSent("conn-1", "path-1", 1, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero bytes error = %v, want ErrInvalidRequest", err)
	}
	if _, err := e.MarkSent("conn-1", "path-1", 1, -5); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative bytes error = %v, want ErrInvalidRequest", err)
	}
	state, ok := e.PathState("conn-1", "path-1")
	if !ok || state.SentMarks != 0 || state.UnackedBytes != 0 {
		t.Fatalf("state after invalid marks = %+v/%v, want untouched", state, ok)
	}
}

func TestFeedbackMarksMustNotRegress(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	mustEnablePath(t, e, "conn-1", "path-1")
	if _, err := e.MarkSent("conn-1", "path-1", 5, 1000); err != nil {
		t.Fatalf("MarkSent failed: %v", err)
	}
	state, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-1", 3, 100, 1))
	if err != nil {
		t.Fatalf("first feedback failed: %v", err)
	}
	if state.FeedbackMarks != 3 || state.UnackedBytes != 900 || state.SentMarks != 5 {
		t.Fatalf("state after first feedback = %+v, want feedback 3 and 900 unacked", state)
	}
	if _, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-1", 2, 100, 1)); !errors.Is(err, impl.ErrFeedbackInvalid) {
		t.Fatalf("regressing feedback error = %v, want ErrFeedbackInvalid", err)
	}
	lookup, ok := e.PathState("conn-1", "path-1")
	if !ok || lookup.FeedbackMarks != 3 || lookup.UnackedBytes != 900 {
		t.Fatalf("state after rejected feedback = %+v/%v, want unchanged", lookup, ok)
	}
	if stats := e.Stats(); stats.AcceptedFeedback != 1 || stats.RejectedFeedback != 1 {
		t.Fatalf("feedback stats = %+v, want one accepted and one rejected", stats)
	}
}

func TestFeedbackCoveredBytesCappedByUnacked(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	mustEnablePath(t, e, "conn-1", "path-1")
	if _, err := e.MarkSent("conn-1", "path-1", 5, 500); err != nil {
		t.Fatalf("MarkSent failed: %v", err)
	}
	if _, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-1", 2, 501, 1)); !errors.Is(err, impl.ErrFeedbackInvalid) {
		t.Fatalf("over covering feedback error = %v, want ErrFeedbackInvalid", err)
	}
	if _, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-1", 2, 0, 1)); !errors.Is(err, impl.ErrFeedbackInvalid) {
		t.Fatalf("zero covering feedback error = %v, want ErrFeedbackInvalid", err)
	}
	state, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-1", 2, 500, 1))
	if err != nil {
		t.Fatalf("full covering feedback failed: %v", err)
	}
	if state.UnackedBytes != 0 || state.FeedbackMarks != 2 {
		t.Fatalf("state after full feedback = %+v, want zero unacked", state)
	}
	if _, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-1", 2, 1, 1)); !errors.Is(err, impl.ErrFeedbackInvalid) {
		t.Fatalf("feedback with no unacked bytes error = %v, want ErrFeedbackInvalid", err)
	}
}

func TestFeedbackCannotExceedSentMarks(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	mustEnablePath(t, e, "conn-1", "path-1")
	if _, err := e.MarkSent("conn-1", "path-1", 2, 1000); err != nil {
		t.Fatalf("MarkSent failed: %v", err)
	}
	if _, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-1", 3, 100, 1)); !errors.Is(err, impl.ErrFeedbackInvalid) {
		t.Fatalf("feedback above sent marks error = %v, want ErrFeedbackInvalid", err)
	}
	if stats := e.Stats(); stats.AcceptedFeedback != 0 || stats.RejectedFeedback != 1 {
		t.Fatalf("feedback stats = %+v, want one rejection", stats)
	}
}

func TestFeedbackGenerationMustMatch(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	mustEnablePath(t, e, "conn-1", "path-1")
	if _, err := e.MarkSent("conn-1", "path-1", 1, 100); err != nil {
		t.Fatalf("MarkSent failed: %v", err)
	}
	if _, err := e.ResetPath("conn-1", "path-1"); err != nil {
		t.Fatalf("ResetPath failed: %v", err)
	}
	if _, err := e.MarkSent("conn-1", "path-1", 1, 100); err != nil {
		t.Fatalf("MarkSent after reset failed: %v", err)
	}
	if _, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-1", 1, 10, 1)); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation feedback error = %v, want ErrStaleGeneration", err)
	}
	state, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-1", 1, 10, 2))
	if err != nil {
		t.Fatalf("current generation feedback failed: %v", err)
	}
	if state.Generation != 2 {
		t.Fatalf("generation after feedback = %d, want 2", state.Generation)
	}
}

func TestResetPathAdvancesGeneration(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	mustEnablePath(t, e, "conn-1", "path-1")
	if _, err := e.MarkSent("conn-1", "path-1", 3, 300); err != nil {
		t.Fatalf("MarkSent failed: %v", err)
	}
	state, err := e.ResetPath("conn-1", "path-1")
	if err != nil {
		t.Fatalf("ResetPath failed: %v", err)
	}
	if state.Generation != 2 || !state.Enabled || !state.LocalSupport || !state.PeerSupport {
		t.Fatalf("state after reset = %+v, want generation 2 and still enabled", state)
	}
	if _, err := e.ResetPath("conn-1", "path-2"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("reset unknown path error = %v, want ErrPathNotFound", err)
	}
	if stats := e.Stats(); stats.Paths != 1 || stats.EnabledPaths != 1 {
		t.Fatalf("stats after reset = %+v, want one enabled path", stats)
	}
}

func TestPathBudgetPerConnection(t *testing.T) {
	e := newEcnArbiter(1)
	mustOpenPath(t, e, "conn-1", "path-a")
	if err := e.OpenPath("conn-1", "path-b"); !errors.Is(err, impl.ErrPathBudget) {
		t.Fatalf("second path error = %v, want ErrPathBudget", err)
	}
	mustOpenPath(t, e, "conn-2", "path-a")
	if stats := e.Stats(); stats.Paths != 2 {
		t.Fatalf("paths = %d, want 2", stats.Paths)
	}
}

func TestConcurrentMarkSentAccumulates(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	mustEnablePath(t, e, "conn-1", "path-1")

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.MarkSent("conn-1", "path-1", 1, 10)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent mark error = %v, want nil", err)
		}
	}
	state, ok := e.PathState("conn-1", "path-1")
	if !ok || state.SentMarks != workers || state.UnackedBytes != workers*10 {
		t.Fatalf("state after concurrent marks = %+v/%v, want %d marks and %d bytes", state, ok, workers, workers*10)
	}
	accepted, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-1", workers, workers*10, 1))
	if err != nil {
		t.Fatalf("feedback for concurrent marks failed: %v", err)
	}
	if accepted.UnackedBytes != 0 || accepted.FeedbackMarks != workers {
		t.Fatalf("state after feedback = %+v, want fully acknowledged", accepted)
	}
}

func TestSnapshotRestorePreservesEcnState(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	mustEnablePath(t, e, "conn-1", "path-1")
	if _, err := e.MarkSent("conn-1", "path-1", 4, 400); err != nil {
		t.Fatalf("MarkSent failed: %v", err)
	}
	if _, err := e.AcceptFeedback(ecnFeedback("conn-1", "path-1", 1, 100, 1)); err != nil {
		t.Fatalf("feedback failed: %v", err)
	}
	mustOpenPath(t, e, "conn-2", "path-1")
	if err := e.SetLocalSupport("conn-2", "path-1", true); err != nil {
		t.Fatalf("SetLocalSupport failed: %v", err)
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newEcnArbiter(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != e.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), e.Stats())
	}
	for _, connID := range []string{"conn-1", "conn-2"} {
		want, _ := e.PathState(connID, "path-1")
		got, ok := restored.PathState(connID, "path-1")
		if !ok || got != want {
			t.Fatalf("restored %s state = %+v/%v, want %+v", connID, got, ok, want)
		}
	}
	if _, err := restored.AcceptFeedback(ecnFeedback("conn-1", "path-1", 2, 100, 1)); err != nil {
		t.Fatalf("feedback after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	e := newEcnArbiter(4)
	mustOpenPath(t, e, "conn-1", "path-1")
	mustEnablePath(t, e, "conn-1", "path-1")
	if _, err := e.MarkSent("conn-1", "path-1", 2, 200); err != nil {
		t.Fatalf("MarkSent failed: %v", err)
	}
	before := e.Stats()
	want, _ := e.PathState("conn-1", "path-1")
	if err := e.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := e.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	got, ok := e.PathState("conn-1", "path-1")
	if !ok || got != want {
		t.Fatalf("state after bad restore = %+v/%v, want %+v", got, ok, want)
	}
	if after := e.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}

package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-19"
)

func newMapArbiter(acts, perLayer, choices int) *impl.BranchMapArbiter {
	return impl.NewBranchMapArbiter(impl.MapConfig{
		MaxActs:          acts,
		MaxNodesPerLayer: perLayer,
		MaxChoicesPerRun: choices,
	})
}

func mustNode(t *testing.T, a *impl.BranchMapArbiter, nodeID string, act, layer int) {
	t.Helper()
	if err := a.AddNode(nodeID, act, layer); err != nil {
		t.Fatalf("AddNode(%q, %d, %d) failed: %v", nodeID, act, layer, err)
	}
}

func mustEdge(t *testing.T, a *impl.BranchMapArbiter, fromID, toID string) {
	t.Helper()
	if err := a.AddEdge(fromID, toID); err != nil {
		t.Fatalf("AddEdge(%q, %q) failed: %v", fromID, toID, err)
	}
}

func mustStart(t *testing.T, a *impl.BranchMapArbiter) impl.RunStatus {
	t.Helper()
	status, err := a.Start()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	return status
}

func mustChoose(t *testing.T, a *impl.BranchMapArbiter, requestID, nodeID string) impl.ChoiceResult {
	t.Helper()
	result, err := a.Choose(requestID, nodeID)
	if err != nil {
		t.Fatalf("Choose(%q, %q) failed: %v", requestID, nodeID, err)
	}
	return result
}

func TestMapConfigFallsBackToSingleLimits(t *testing.T) {
	a := impl.NewBranchMapArbiter(impl.MapConfig{})
	cfg := a.Config()
	if cfg.MaxActs != 1 || cfg.MaxNodesPerLayer != 1 || cfg.MaxChoicesPerRun != 1 {
		t.Fatalf("zero config = %+v, want every limit at 1", cfg)
	}
	a = newMapArbiter(3, 5, 9)
	cfg = a.Config()
	if cfg.MaxActs != 3 || cfg.MaxNodesPerLayer != 5 || cfg.MaxChoicesPerRun != 9 {
		t.Fatalf("explicit config = %+v, want limits preserved", cfg)
	}
}

func TestAddNodeValidatesIdentityAndLayerBudget(t *testing.T) {
	a := newMapArbiter(2, 2, 8)
	if err := a.AddNode(" ", 1, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank node error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddNode("bad-act", 0, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("act zero error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddNode("bad-layer", 1, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative layer error = %v, want ErrInvalidRequest", err)
	}
	mustNode(t, a, "a", 1, 0)
	if err := a.AddNode("a", 1, 0); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate node error = %v, want ErrNodeExists", err)
	}
	mustNode(t, a, "b", 1, 0)
	if err := a.AddNode("c", 1, 0); !errors.Is(err, impl.ErrLayerBudget) {
		t.Fatalf("layer overflow error = %v, want ErrLayerBudget", err)
	}
	if stats := a.Stats(); stats.Nodes != 2 {
		t.Fatalf("nodes = %d, want 2", stats.Nodes)
	}
}

func TestAddEdgeValidatesShapeAndDuplicates(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "a", 1, 0)
	mustNode(t, a, "b", 1, 1)
	mustNode(t, a, "x", 1, 0)
	mustNode(t, a, "c", 2, 0)
	if err := a.AddEdge("a", "ghost"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("missing target error = %v, want ErrNodeNotFound", err)
	}
	if err := a.AddEdge("ghost", "a"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("missing source error = %v, want ErrNodeNotFound", err)
	}
	if err := a.AddEdge("a", "a"); !errors.Is(err, impl.ErrInvalidEdge) {
		t.Fatalf("self edge error = %v, want ErrInvalidEdge", err)
	}
	if err := a.AddEdge("a", "x"); !errors.Is(err, impl.ErrInvalidEdge) {
		t.Fatalf("same-layer edge error = %v, want ErrInvalidEdge", err)
	}
	if err := a.AddEdge("a", "c"); !errors.Is(err, impl.ErrInvalidEdge) {
		t.Fatalf("cross-act edge from non-gate error = %v, want ErrInvalidEdge", err)
	}
	mustEdge(t, a, "a", "b")
	if err := a.AddEdge("a", "b"); !errors.Is(err, impl.ErrEdgeExists) {
		t.Fatalf("duplicate edge error = %v, want ErrEdgeExists", err)
	}
	if stats := a.Stats(); stats.Edges != 1 {
		t.Fatalf("edges = %d, want 1", stats.Edges)
	}
}

func TestMarkGateChecksShapeAndCrossActEdges(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "start", 1, 0)
	mustNode(t, a, "mid", 1, 1)
	mustNode(t, a, "gate1", 1, 0)
	mustNode(t, a, "next", 2, 0)
	mustEdge(t, a, "start", "mid")
	if err := a.MarkGate("ghost"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("missing gate node error = %v, want ErrNodeNotFound", err)
	}
	if err := a.MarkGate("start"); !errors.Is(err, impl.ErrInvalidGate) {
		t.Fatalf("gate with same-act edge error = %v, want ErrInvalidGate", err)
	}
	if err := a.MarkGate("gate1"); err != nil {
		t.Fatalf("MarkGate(gate1) failed: %v", err)
	}
	if err := a.MarkGate("gate1"); !errors.Is(err, impl.ErrGateExists) {
		t.Fatalf("duplicate gate error = %v, want ErrGateExists", err)
	}
	mustEdge(t, a, "gate1", "next")
	if stats := a.Stats(); stats.Nodes != 4 || stats.Edges != 2 {
		t.Fatalf("stats = %+v, want four nodes and two edges", stats)
	}
}

func TestStartRequiresFreshRun(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "a", 1, 0)
	mustNode(t, a, "b", 1, 1)
	mustEdge(t, a, "a", "b")
	if _, err := a.Choose("r0", "a"); !errors.Is(err, impl.ErrNotStarted) {
		t.Fatalf("choose before start error = %v, want ErrNotStarted", err)
	}
	status := mustStart(t, a)
	if !status.Started || status.Ended || status.Act != 1 || status.Layer != 0 || status.Current != "" {
		t.Fatalf("start status = %+v, want a fresh first act", status)
	}
	if got := a.Available(); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("Available = %v, want [a]", got)
	}
	if _, err := a.Start(); !errors.Is(err, impl.ErrAlreadyStarted) {
		t.Fatalf("second start error = %v, want ErrAlreadyStarted", err)
	}
}

func TestStartWithoutFirstActLayerZeroFails(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "second", 2, 0)
	if _, err := a.Start(); !errors.Is(err, impl.ErrNoStart) {
		t.Fatalf("start without entry error = %v, want ErrNoStart", err)
	}
	if status := a.Status(); status.Started {
		t.Fatalf("status after failed start = %+v, want an unstarted run", status)
	}
}

func TestFirstChoiceClosesSiblingsAndListsSuccessors(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "a", 1, 0)
	mustNode(t, a, "b", 1, 0)
	mustNode(t, a, "c", 1, 1)
	mustNode(t, a, "d", 1, 1)
	mustEdge(t, a, "a", "c")
	mustEdge(t, a, "a", "d")
	mustEdge(t, a, "b", "c")
	mustStart(t, a)
	result := mustChoose(t, a, "r1", "a")
	if result.NodeID != "a" || result.Act != 1 || result.Layer != 0 || result.Choices != 1 || result.Ended {
		t.Fatalf("choice result = %+v, want node a on the first layer", result)
	}
	if !reflect.DeepEqual(result.Available, []string{"c", "d"}) {
		t.Fatalf("available after choice = %v, want [c d]", result.Available)
	}
	if !reflect.DeepEqual(a.Path(), []string{"a"}) {
		t.Fatalf("path = %v, want [a]", a.Path())
	}
	status := a.Status()
	if status.Current != "a" || status.Layer != 0 || status.Choices != 1 || status.Closed != 1 {
		t.Fatalf("status = %+v, want current a, layer 0, one closed sibling", status)
	}
	stats := a.Stats()
	if stats.Nodes != 4 || stats.Edges != 3 || stats.Closed != 1 || stats.Choices != 1 || stats.Act != 1 {
		t.Fatalf("stats = %+v, want one closed node and one choice", stats)
	}
}

func TestChooseValidatesRequestAndAvailability(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "a", 1, 0)
	mustNode(t, a, "b", 1, 0)
	mustNode(t, a, "c", 1, 1)
	mustEdge(t, a, "a", "c")
	mustStart(t, a)
	if _, err := a.Choose(" ", "a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Choose("r2", "ghost"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("missing node error = %v, want ErrNodeNotFound", err)
	}
	if _, err := a.Choose("r3", "c"); !errors.Is(err, impl.ErrNotAvailable) {
		t.Fatalf("unavailable layer error = %v, want ErrNotAvailable", err)
	}
	if got := a.Path(); len(got) != 0 {
		t.Fatalf("path after rejected choices = %v, want empty", got)
	}
	if got := a.Available(); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("Available after rejected choices = %v, want [a b]", got)
	}
	if stats := a.Stats(); stats.Choices != 0 || stats.Closed != 0 {
		t.Fatalf("stats after rejected choices = %+v, want nothing recorded", stats)
	}
}

func TestRepeatedRequestReturnsFirstChoice(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "a", 1, 0)
	mustNode(t, a, "b", 1, 0)
	mustNode(t, a, "c", 1, 1)
	mustNode(t, a, "d", 1, 1)
	mustEdge(t, a, "a", "c")
	mustEdge(t, a, "a", "d")
	mustEdge(t, a, "b", "c")
	mustStart(t, a)
	first := mustChoose(t, a, "r1", "a")
	again := mustChoose(t, a, "r1", "d")
	if again.NodeID != first.NodeID || again.Choices != 1 {
		t.Fatalf("repeated request result = %+v, want the first choice %q", again, first.NodeID)
	}
	if !reflect.DeepEqual(again.Available, first.Available) {
		t.Fatalf("repeated request available = %v, want %v", again.Available, first.Available)
	}
	if path := a.Path(); !reflect.DeepEqual(path, []string{"a"}) {
		t.Fatalf("path after repeated request = %v, want [a]", path)
	}
	if stats := a.Stats(); stats.Choices != 1 || stats.Closed != 1 {
		t.Fatalf("stats after repeated request = %+v, want one choice", stats)
	}
	mustChoose(t, a, "r1", "a")
}

func TestCrossGateEntersNextAct(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "gate", 1, 0)
	mustNode(t, a, "x", 2, 0)
	mustNode(t, a, "y", 2, 0)
	if err := a.MarkGate("gate"); err != nil {
		t.Fatalf("MarkGate failed: %v", err)
	}
	mustEdge(t, a, "gate", "x")
	mustEdge(t, a, "gate", "y")
	mustStart(t, a)
	mustChoose(t, a, "r1", "gate")
	status := a.Status()
	if !status.AtGate || status.Ended {
		t.Fatalf("status at gate = %+v, want a pending gate crossing", status)
	}
	result, err := a.CrossGate("r2")
	if err != nil {
		t.Fatalf("CrossGate failed: %v", err)
	}
	if result.FromAct != 1 || result.ToAct != 2 || result.Ended {
		t.Fatalf("gate result = %+v, want act 1 to act 2", result)
	}
	if !reflect.DeepEqual(result.Available, []string{"x", "y"}) {
		t.Fatalf("available after crossing = %v, want [x y]", result.Available)
	}
	status = a.Status()
	if status.Act != 2 || status.Layer != 0 || status.Current != "" || status.AtGate {
		t.Fatalf("status after crossing = %+v, want a fresh second act", status)
	}
	if stats := a.Stats(); stats.Act != 2 || stats.Choices != 1 {
		t.Fatalf("stats after crossing = %+v, want act 2 with one choice", stats)
	}
}

func TestCrossGateRejectsNonGatePosition(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "a", 1, 0)
	mustNode(t, a, "b", 1, 1)
	mustNode(t, a, "c", 2, 0)
	mustEdge(t, a, "a", "b")
	if _, err := a.CrossGate("r0"); !errors.Is(err, impl.ErrNotStarted) {
		t.Fatalf("cross before start error = %v, want ErrNotStarted", err)
	}
	mustStart(t, a)
	mustChoose(t, a, "r1", "a")
	if _, err := a.CrossGate("r2"); !errors.Is(err, impl.ErrNotAtGate) {
		t.Fatalf("cross away from gate error = %v, want ErrNotAtGate", err)
	}
	status := a.Status()
	if status.Act != 1 || status.Current != "a" {
		t.Fatalf("status after rejected crossing = %+v, want to stay on node a in act 1", status)
	}
	if _, err := a.CrossGate("r3"); !errors.Is(err, impl.ErrNotAtGate) {
		t.Fatalf("second rejected crossing error = %v, want ErrNotAtGate", err)
	}
	_ = "c"
}

func TestTerminalNodeEndsTheRun(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "end", 1, 0)
	mustStart(t, a)
	result := mustChoose(t, a, "r1", "end")
	if !result.Ended || len(result.Available) != 0 {
		t.Fatalf("terminal choice = %+v, want the run ended with no candidates", result)
	}
	if status := a.Status(); !status.Ended || status.Current != "end" {
		t.Fatalf("status = %+v, want the run ended on node end", status)
	}
	if _, err := a.Choose("r2", "end"); !errors.Is(err, impl.ErrRunEnded) {
		t.Fatalf("choose after end error = %v, want ErrRunEnded", err)
	}
	if path := a.Path(); !reflect.DeepEqual(path, []string{"end"}) {
		t.Fatalf("path = %v, want [end]", path)
	}
}

func TestSnapshotRestoreKeepsMapAndRunPosition(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "a", 1, 0)
	mustNode(t, a, "b", 1, 0)
	mustNode(t, a, "c", 1, 1)
	mustNode(t, a, "d", 1, 1)
	mustEdge(t, a, "a", "c")
	mustEdge(t, a, "a", "d")
	mustEdge(t, a, "b", "c")
	mustStart(t, a)
	mustChoose(t, a, "r1", "a")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMapArbiter(2, 4, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Status() != a.Status() {
		t.Fatalf("restored status = %+v, want %+v", restored.Status(), a.Status())
	}
	if !reflect.DeepEqual(restored.Path(), []string{"a"}) {
		t.Fatalf("restored path = %v, want [a]", restored.Path())
	}
	if !reflect.DeepEqual(restored.Available(), []string{"c", "d"}) {
		t.Fatalf("restored available = %v, want [c d]", restored.Available())
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	replay := mustChoose(t, restored, "r1", "d")
	if replay.NodeID != "a" || replay.Choices != 1 {
		t.Fatalf("replayed request after restore = %+v, want the memorized choice a", replay)
	}
	next := mustChoose(t, restored, "r3", "c")
	if next.NodeID != "c" || len(next.Available) != 0 || !next.Ended {
		t.Fatalf("next choice after restore = %+v, want c as the last layer", next)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "a", 1, 0)
	mustNode(t, a, "c", 1, 1)
	mustEdge(t, a, "a", "c")
	mustStart(t, a)
	mustChoose(t, a, "r1", "a")
	before := a.Stats()
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("not-a-map-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if a.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", a.Stats(), before)
	}
	if path := a.Path(); !reflect.DeepEqual(path, []string{"a"}) {
		t.Fatalf("path after bad restore = %v, want [a]", path)
	}
	if got := a.Available(); !reflect.DeepEqual(got, []string{"c"}) {
		t.Fatalf("available after bad restore = %v, want [c]", got)
	}
}

func TestConcurrentRepeatedChoiceRecordsOnePathItem(t *testing.T) {
	a := newMapArbiter(2, 4, 8)
	mustNode(t, a, "a", 1, 0)
	mustNode(t, a, "b", 1, 0)
	mustNode(t, a, "c", 1, 1)
	mustEdge(t, a, "a", "c")
	mustStart(t, a)

	const workers = 24
	var wg sync.WaitGroup
	results := make(chan impl.ChoiceResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := a.Choose("r1", "a")
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent choose error = %v, want nil", err)
		}
	}
	for result := range results {
		if result.NodeID != "a" || result.Choices != 1 {
			t.Fatalf("concurrent result = %+v, want the first choice with one record", result)
		}
	}
	if path := a.Path(); !reflect.DeepEqual(path, []string{"a"}) {
		t.Fatalf("path after concurrent choose = %v, want [a]", path)
	}
	if stats := a.Stats(); stats.Choices != 1 {
		t.Fatalf("choices = %d, want 1", stats.Choices)
	}
}

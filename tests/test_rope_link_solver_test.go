package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-18"
)

func newRopeSolver(iterations, maxNodes, maxLinks int, maxTension float64) *impl.RopeLinkSolver {
	return impl.NewRopeLinkSolver(impl.RopeConfig{
		IterationsPerStep: iterations,
		MaxNodes:          maxNodes,
		MaxLinks:          maxLinks,
		MaxTensionLimit:   maxTension,
	})
}

func mustAddNode(t *testing.T, s *impl.RopeLinkSolver, mass, x, y float64) int {
	t.Helper()
	index, err := s.AddNode(mass, impl.Vec2{X: x, Y: y})
	if err != nil {
		t.Fatalf("AddNode(%v, %v/%v) failed: %v", mass, x, y, err)
	}
	return index
}

func mustAddLink(t *testing.T, s *impl.RopeLinkSolver, a, b int, maxLength, tensionLimit float64) int {
	t.Helper()
	index, err := s.AddLink(a, b, maxLength, tensionLimit)
	if err != nil {
		t.Fatalf("AddLink(%d, %d) failed: %v", a, b, err)
	}
	return index
}

func nearlyEqual(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9
}

func TestRopeConfigFallsBackToScaleLimits(t *testing.T) {
	s := impl.NewRopeLinkSolver(impl.RopeConfig{})
	cfg := s.Config()
	if cfg.IterationsPerStep != 1 || cfg.MaxNodes != 2 || cfg.MaxLinks != 1 || cfg.MaxTensionLimit != 0 {
		t.Fatalf("zero config = %+v, want iterations 1, nodes 2, links 1", cfg)
	}
	s = newRopeSolver(4, 32, 8, 500)
	cfg = s.Config()
	if cfg.IterationsPerStep != 4 || cfg.MaxNodes != 32 || cfg.MaxLinks != 8 || cfg.MaxTensionLimit != 500 {
		t.Fatalf("explicit config = %+v, want limits preserved", cfg)
	}
}

func TestAddNodeValidatesMassAndBudget(t *testing.T) {
	s := newRopeSolver(2, 2, 4, 100)
	if _, err := s.AddNode(0, impl.Vec2{}); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero mass error = %v, want ErrInvalidConfig", err)
	}
	first := mustAddNode(t, s, 1, 1, 2)
	second := mustAddNode(t, s, 3, 4, 5)
	if first != 0 || second != 1 {
		t.Fatalf("node indexes = %d/%d, want 0/1", first, second)
	}
	if _, err := s.AddNode(1, impl.Vec2{}); !errors.Is(err, impl.ErrNodeBudget) {
		t.Fatalf("node overflow error = %v, want ErrNodeBudget", err)
	}
	pos, ok := s.NodePosition(0)
	if !ok || pos.X != 1 || pos.Y != 2 {
		t.Fatalf("NodePosition(0) = %+v/%v, want (1,2)", pos, ok)
	}
	if _, ok := s.NodePosition(2); ok {
		t.Fatal("NodePosition(2) reported a node that was never added")
	}
}

func TestAddLinkValidatesEndpointsAndLimits(t *testing.T) {
	s := newRopeSolver(2, 8, 2, 50)
	mustAddNode(t, s, 1, 0, 0)
	mustAddNode(t, s, 1, 10, 0)
	mustAddNode(t, s, 1, 20, 0)
	if _, err := s.AddLink(0, 0, 10, 10); !errors.Is(err, impl.ErrInvalidLink) {
		t.Fatalf("self link error = %v, want ErrInvalidLink", err)
	}
	if _, err := s.AddLink(0, 9, 10, 10); !errors.Is(err, impl.ErrInvalidLink) {
		t.Fatalf("missing node error = %v, want ErrInvalidLink", err)
	}
	mustAddLink(t, s, 0, 1, 10, 20)
	if _, err := s.AddLink(1, 0, 10, 20); !errors.Is(err, impl.ErrLinkExists) {
		t.Fatalf("duplicate pair error = %v, want ErrLinkExists", err)
	}
	if _, err := s.AddLink(1, 2, 0, 20); !errors.Is(err, impl.ErrInvalidLink) {
		t.Fatalf("zero length error = %v, want ErrInvalidLink", err)
	}
	if _, err := s.AddLink(1, 2, 10, 80); !errors.Is(err, impl.ErrTensionLimit) {
		t.Fatalf("tension above cap error = %v, want ErrTensionLimit", err)
	}
	mustAddLink(t, s, 1, 2, 10, 30)
	if _, err := s.AddLink(0, 2, 10, 30); !errors.Is(err, impl.ErrLinkBudget) {
		t.Fatalf("link overflow error = %v, want ErrLinkBudget", err)
	}
}

func TestPinNodeAndApplyOffset(t *testing.T) {
	s := newRopeSolver(2, 8, 4, 100)
	mustAddNode(t, s, 1, 10, 10)
	mustAddNode(t, s, 1, 20, 20)
	if err := s.PinNode(5); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("pin missing node error = %v, want ErrInvalidNode", err)
	}
	if err := s.PinNode(0); err != nil {
		t.Fatalf("PinNode(0) failed: %v", err)
	}
	if err := s.ApplyOffset(0, impl.Vec2{X: 1, Y: 1}); !errors.Is(err, impl.ErrNodePinned) {
		t.Fatalf("offset on pinned node error = %v, want ErrNodePinned", err)
	}
	if err := s.ApplyOffset(1, impl.Vec2{X: 3, Y: 4}); err != nil {
		t.Fatalf("ApplyOffset(1) failed: %v", err)
	}
	pos, _ := s.NodePosition(1)
	if pos.X != 23 || pos.Y != 24 {
		t.Fatalf("offset node position = %+v, want (23,24)", pos)
	}
	if err := s.ApplyOffset(9, impl.Vec2{}); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("offset missing node error = %v, want ErrInvalidNode", err)
	}
}

func TestPinnedSingleLinkIsCorrectedToTargetLength(t *testing.T) {
	s := newRopeSolver(1, 8, 4, 1000)
	mustAddNode(t, s, 1, 0, 0)
	mustAddNode(t, s, 1, 100, 0)
	if err := s.PinNode(0); err != nil {
		t.Fatalf("PinNode failed: %v", err)
	}
	mustAddLink(t, s, 0, 1, 10, 1000)
	report := s.Step()
	if report.Corrections != 1 || report.Step != 1 {
		t.Fatalf("step report = %+v, want one correction on step 1", report)
	}
	pos, ok := s.NodePosition(1)
	if !ok || !nearlyEqual(pos.X, 10) || !nearlyEqual(pos.Y, 0) {
		t.Fatalf("node position = %+v/%v, want (10,0)", pos, ok)
	}
}

func TestEqualMassCorrectionKeepsMidpoint(t *testing.T) {
	s := newRopeSolver(1, 8, 4, 1000)
	mustAddNode(t, s, 2, 0, 0)
	mustAddNode(t, s, 2, 100, 0)
	mustAddLink(t, s, 0, 1, 10, 1000)
	s.Step()
	first, _ := s.NodePosition(0)
	second, _ := s.NodePosition(1)
	if !nearlyEqual(first.X, 45) || !nearlyEqual(second.X, 55) {
		t.Fatalf("equal-mass positions = %+v/%+v, want (45,0)/(55,0)", first, second)
	}
	if !nearlyEqual((first.X+second.X)/2, 50) {
		t.Fatalf("midpoint = %v, want 50", (first.X+second.X)/2)
	}
}

func TestStepUsesOneCorrectionPerLinkPerIteration(t *testing.T) {
	s := newRopeSolver(1, 8, 8, 1000)
	mustAddNode(t, s, 1, 0, 0)
	mustAddNode(t, s, 1, 10, 0)
	mustAddNode(t, s, 1, 100, 0)
	if err := s.PinNode(0); err != nil {
		t.Fatalf("PinNode failed: %v", err)
	}
	mustAddLink(t, s, 0, 1, 10, 1000)
	mustAddLink(t, s, 1, 2, 10, 1000)
	report := s.Step()
	if report.Step != 1 || report.Corrections != 1 {
		t.Fatalf("step report = %+v, want one correction in the single iteration", report)
	}
	if len(report.Broken) != 0 {
		t.Fatalf("broken links = %v, want none under the high tension limits", report.Broken)
	}
}

func TestTensionBreakSplitsOnlyOneLink(t *testing.T) {
	s := newRopeSolver(1, 8, 8, 1000)
	mustAddNode(t, s, 1, 0, 0)
	mustAddNode(t, s, 1, 10, 0)
	mustAddNode(t, s, 1, 100, 0)
	if err := s.PinNode(0); err != nil {
		t.Fatalf("PinNode failed: %v", err)
	}
	mustAddLink(t, s, 0, 1, 10, 1000)
	mustAddLink(t, s, 1, 2, 10, 5)
	report := s.Step()
	if len(report.Broken) != 1 || report.Broken[0] != 1 {
		t.Fatalf("broken links = %v, want only link 1", report.Broken)
	}
	broken, ok := s.LinkStatus(1)
	if !ok || !broken.Broken || broken.Tension <= broken.TensionLimit {
		t.Fatalf("link 1 status = %+v/%v, want broken beyond its tension limit", broken, ok)
	}
	intact, _ := s.LinkStatus(0)
	if intact.Broken {
		t.Fatalf("link 0 status = %+v, want it intact", intact)
	}
	chains := s.Chains()
	want := [][]int{{0, 1}, {2}}
	if len(chains) != 2 || chains[0][0] != want[0][0] || chains[0][1] != want[0][1] || len(chains[1]) != 1 || chains[1][0] != 2 {
		t.Fatalf("chains = %v, want %v", chains, want)
	}
	if stats := s.Stats(); stats.Broken != 1 || stats.Links != 2 {
		t.Fatalf("stats = %+v, want one broken link out of two", stats)
	}
}

func TestHighTensionLimitKeepsChainConnected(t *testing.T) {
	s := newRopeSolver(1, 8, 8, 1000)
	mustAddNode(t, s, 1, 0, 0)
	mustAddNode(t, s, 1, 10, 0)
	mustAddNode(t, s, 1, 100, 0)
	if err := s.PinNode(0); err != nil {
		t.Fatalf("PinNode failed: %v", err)
	}
	mustAddLink(t, s, 0, 1, 10, 1000)
	mustAddLink(t, s, 1, 2, 10, 1000)
	report := s.Step()
	if len(report.Broken) != 0 {
		t.Fatalf("broken links = %v, want none", report.Broken)
	}
	chains := s.Chains()
	if len(chains) != 1 || len(chains[0]) != 3 {
		t.Fatalf("chains = %v, want one chain with three nodes", chains)
	}
	if status, _ := s.LinkStatus(1); status.Broken {
		t.Fatalf("link 1 status = %+v, want it intact", status)
	}
}

func TestBrokenLinkStaysOutOfLaterSteps(t *testing.T) {
	s := newRopeSolver(1, 8, 8, 1000)
	mustAddNode(t, s, 1, 0, 0)
	mustAddNode(t, s, 1, 10, 0)
	mustAddNode(t, s, 1, 100, 0)
	if err := s.PinNode(0); err != nil {
		t.Fatalf("PinNode failed: %v", err)
	}
	mustAddLink(t, s, 0, 1, 10, 1000)
	mustAddLink(t, s, 1, 2, 10, 5)
	s.Step()
	if err := s.ApplyOffset(2, impl.Vec2{X: 5}); err != nil {
		t.Fatalf("ApplyOffset(2) failed: %v", err)
	}
	s.Step()
	if status, _ := s.LinkStatus(1); !status.Broken {
		t.Fatalf("link 1 status = %+v, want it to stay broken", status)
	}
	pos, _ := s.NodePosition(2)
	if !nearlyEqual(pos.X, 65) {
		t.Fatalf("node 2 position = %+v, want x=65 untouched by the broken link", pos)
	}
	if chains := s.Chains(); len(chains) != 2 {
		t.Fatalf("chains = %v, want two components", chains)
	}
}

func TestNodeAndLinkLookupsReportPresence(t *testing.T) {
	s := newRopeSolver(1, 8, 8, 100)
	mustAddNode(t, s, 2, 1, 1)
	mustAddNode(t, s, 4, 5, 5)
	mustAddLink(t, s, 0, 1, 12, 40)
	if _, ok := s.NodePosition(-1); ok {
		t.Fatal("NodePosition(-1) reported a node")
	}
	status, ok := s.LinkStatus(0)
	if !ok || status.A != 0 || status.B != 1 || status.MaxLength != 12 || status.TensionLimit != 40 {
		t.Fatalf("LinkStatus(0) = %+v/%v, want link 0-1 with the configured limits", status, ok)
	}
	if status.Broken || status.Tension != 0 {
		t.Fatalf("new link status = %+v, want intact with zero tension", status)
	}
	if _, ok := s.LinkStatus(3); ok {
		t.Fatal("LinkStatus(3) reported a link that was never added")
	}
}

func TestStatsReportChainShape(t *testing.T) {
	s := newRopeSolver(1, 8, 8, 100)
	mustAddNode(t, s, 1, 0, 0)
	mustAddNode(t, s, 1, 10, 0)
	mustAddNode(t, s, 1, 20, 0)
	mustAddLink(t, s, 0, 1, 10, 100)
	mustAddLink(t, s, 1, 2, 10, 100)
	want := impl.RopeStats{Nodes: 3, Links: 2, Broken: 0, Chains: 1, Steps: 0}
	if stats := s.Stats(); stats != want {
		t.Fatalf("Stats = %+v, want %+v", stats, want)
	}
}

func TestSnapshotRestoreKeepsTensionAndPins(t *testing.T) {
	s := newRopeSolver(1, 8, 8, 1000)
	mustAddNode(t, s, 1, 0, 0)
	mustAddNode(t, s, 1, 100, 0)
	if err := s.PinNode(0); err != nil {
		t.Fatalf("PinNode failed: %v", err)
	}
	mustAddLink(t, s, 0, 1, 10, 1000)
	s.Step()
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRopeSolver(1, 8, 8, 1000)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	pos, ok := restored.NodePosition(1)
	if !ok || !nearlyEqual(pos.X, 10) {
		t.Fatalf("restored node position = %+v/%v, want x=10", pos, ok)
	}
	status, _ := restored.LinkStatus(0)
	if !nearlyEqual(status.Tension, 90) {
		t.Fatalf("restored tension = %v, want 90", status.Tension)
	}
	if restored.Stats() != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
	if err := restored.ApplyOffset(0, impl.Vec2{X: 1}); !errors.Is(err, impl.ErrNodePinned) {
		t.Fatalf("restored pin error = %v, want ErrNodePinned", err)
	}
	report := restored.Step()
	if report.Step != 2 {
		t.Fatalf("restored step number = %d, want 2", report.Step)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := newRopeSolver(1, 8, 8, 100)
	mustAddNode(t, s, 1, 0, 0)
	mustAddNode(t, s, 1, 100, 0)
	mustAddLink(t, s, 0, 1, 10, 100)
	s.Step()
	before := s.Stats()
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("not-a-rope-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if s.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", s.Stats(), before)
	}
	pos, _ := s.NodePosition(1)
	if !nearlyEqual(pos.X, 55) {
		t.Fatalf("node position after bad restore = %+v, want x=55", pos)
	}
}

func TestConcurrentStepsAdvanceTheCounter(t *testing.T) {
	s := newRopeSolver(1, 8, 8, 100)
	mustAddNode(t, s, 1, 0, 0)
	mustAddNode(t, s, 1, 10, 0)
	mustAddLink(t, s, 0, 1, 10, 100)

	const workers = 16
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Step()
		}()
	}
	wg.Wait()
	stats := s.Stats()
	if stats.Steps != workers {
		t.Fatalf("steps = %d, want %d", stats.Steps, workers)
	}
	if stats.Nodes != 2 || stats.Links != 1 || stats.Broken != 0 || stats.Chains != 1 {
		t.Fatalf("stats after concurrent steps = %+v, want a two-node single chain", stats)
	}
}

package task

import (
	"errors"
	"testing"

	impl "gsb/batch63-go-game-dev-15"
)

func btConfig() impl.BTConfig {
	return impl.BTConfig{
		MaxInterruptsPerFrame: 2,
		MaxReentriesPerBranch: 2,
		MaxResumeDepth:        3,
	}
}

func newBT(cfg impl.BTConfig) *impl.BehaviorTreeInterruptArbiter {
	return impl.NewBehaviorTreeInterruptArbiter(cfg)
}

func mustAddNode(t *testing.T, a *impl.BehaviorTreeInterruptArbiter, nodeID, parent string, priority int, interrupt bool) {
	t.Helper()
	if err := a.AddNode(nodeID, parent, priority, interrupt); err != nil {
		t.Fatalf("AddNode(%q) failed: %v", nodeID, err)
	}
}

func TestAddNodeValidatesParentsAndDuplicates(t *testing.T) {
	a := newBT(btConfig())
	if err := a.AddNode(" ", "", 0, false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank node error = %v, want ErrInvalidRequest", err)
	}
	mustAddNode(t, a, "leaf-a", "", 0, false)
	if err := a.AddNode("leaf-a", "root", 0, false); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate node error = %v, want ErrNodeExists", err)
	}
	if err := a.AddNode("leaf-b", "ghost", 0, false); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("missing parent error = %v, want ErrNodeNotFound", err)
	}
	if err := a.SetBranchValid("ghost", false); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown branch validity error = %v, want ErrNodeNotFound", err)
	}
	if err := a.SetBranchValid("leaf-a", true); err != nil {
		t.Fatalf("SetBranchValid failed: %v", err)
	}
	if stats := a.Stats(); stats.Nodes != 2 || stats.CurrentNode != "root" {
		t.Fatalf("stats = %+v, want root plus one leaf", stats)
	}
	if cfg := a.Config(); cfg.MaxResumeDepth != 3 || cfg.MaxInterruptsPerFrame != 2 {
		t.Fatalf("Config = %+v, want the configured budgets", cfg)
	}
}

func TestStartRequiresRunnableNode(t *testing.T) {
	a := newBT(btConfig())
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "intr", "", 5, true)
	if err := a.Start("ghost", 1); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown start error = %v, want ErrNodeNotFound", err)
	}
	if err := a.Start("intr", 1); !errors.Is(err, impl.ErrNotRunnable) {
		t.Fatalf("interrupt start error = %v, want ErrNotRunnable", err)
	}
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	current, ok := a.Current()
	if !ok || current.NodeID != "leaf-a" || current.Ticks != 0 || current.Interrupt || current.Frame != 1 {
		t.Fatalf("Current = %+v/%v, want a fresh leaf-a branch", current, ok)
	}
	if stats := a.Stats(); stats.CurrentNode != "leaf-a" {
		t.Fatalf("current node = %q, want leaf-a", stats.CurrentNode)
	}
}

func TestStartRejectsSecondBranchAndCompleteReturnsRoot(t *testing.T) {
	a := newBT(btConfig())
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "leaf-b", "", 0, false)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start leaf-a failed: %v", err)
	}
	if err := a.Start("leaf-b", 2); !errors.Is(err, impl.ErrBranchRunning) {
		t.Fatalf("second branch error = %v, want ErrBranchRunning", err)
	}
	if err := a.CompleteBranch(2); err != nil {
		t.Fatalf("CompleteBranch failed: %v", err)
	}
	current, ok := a.Current()
	if !ok || current.NodeID != "root" {
		t.Fatalf("Current after completion = %+v/%v, want the root node", current, ok)
	}
	if err := a.Start("leaf-b", 3); err != nil {
		t.Fatalf("Start after completion failed: %v", err)
	}
}

func TestTickAdvancesBranchAndEnforcesFrameOrder(t *testing.T) {
	a := newBT(btConfig())
	mustAddNode(t, a, "leaf-a", "", 0, false)
	if err := a.Start("leaf-a", 5); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	for frame := int64(6); frame <= 8; frame++ {
		if err := a.Tick(frame); err != nil {
			t.Fatalf("Tick(%d) failed: %v", frame, err)
		}
	}
	current, _ := a.Current()
	if current.Ticks != 3 || current.Frame != 8 {
		t.Fatalf("Current = %+v, want three ticks at frame 8", current)
	}
	if err := a.Tick(5); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward tick error = %v, want ErrFrameOrder", err)
	}
	if current, _ := a.Current(); current.Ticks != 3 {
		t.Fatalf("ticks after rejected tick = %d, want 3", current.Ticks)
	}
	if err := a.CompleteBranch(9); err != nil {
		t.Fatalf("CompleteBranch failed: %v", err)
	}
	if err := a.Tick(10); !errors.Is(err, impl.ErrNoBranch) {
		t.Fatalf("tick after completion error = %v, want ErrNoBranch", err)
	}
}

func TestTriggerInterruptSuspendsBranch(t *testing.T) {
	a := newBT(btConfig())
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "intr-a", "", 5, true)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	for frame := int64(2); frame <= 3; frame++ {
		if err := a.Tick(frame); err != nil {
			t.Fatalf("Tick(%d) failed: %v", frame, err)
		}
	}
	record, err := a.TriggerInterrupt([]string{"intr-a"}, 4)
	if err != nil {
		t.Fatalf("TriggerInterrupt failed: %v", err)
	}
	if record.NodeID != "intr-a" || record.Preempted != "leaf-a" || record.Frame != 4 {
		t.Fatalf("record = %+v, want intr-a preempting leaf-a", record)
	}
	if record.Discarded != 0 || record.ResumeDepth != 1 || record.ForcedRoot {
		t.Fatalf("record = %+v, want one resume level and no discard", record)
	}
	current, ok := a.Current()
	if !ok || current.NodeID != "intr-a" || !current.Interrupt || current.Ticks != 0 {
		t.Fatalf("Current = %+v/%v, want the interrupt node", current, ok)
	}
	point, ok := a.PendingResume()
	if !ok || point.NodeID != "leaf-a" || point.Ticks != 2 || point.Frame != 3 || point.Interrupt {
		t.Fatalf("PendingResume = %+v/%v, want leaf-a at tick 2", point, ok)
	}
	stats := a.Stats()
	if stats.Interrupts != 1 || stats.ResumeDepth != 1 {
		t.Fatalf("stats = %+v, want one interrupt at depth 1", stats)
	}
}

func TestInterruptPriorityWinsWithinFrame(t *testing.T) {
	a := newBT(btConfig())
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "intr-low", "", 5, true)
	mustAddNode(t, a, "intr-high", "", 9, true)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	record, err := a.TriggerInterrupt([]string{"intr-low", "intr-high"}, 2)
	if err != nil {
		t.Fatalf("TriggerInterrupt failed: %v", err)
	}
	if record.NodeID != "intr-high" || record.Discarded != 1 {
		t.Fatalf("record = %+v, want the high-priority interrupt with one discard", record)
	}
	if current, _ := a.Current(); current.NodeID != "intr-high" {
		t.Fatalf("current = %q, want intr-high", current.NodeID)
	}
	if stats := a.Stats(); stats.DiscardedTriggers != 1 {
		t.Fatalf("discarded triggers = %d, want 1", stats.DiscardedTriggers)
	}
}

func TestInterruptTieUsesRegistrationOrder(t *testing.T) {
	a := newBT(btConfig())
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "intr-first", "", 5, true)
	mustAddNode(t, a, "intr-second", "", 5, true)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	record, err := a.TriggerInterrupt([]string{"intr-second", "intr-first"}, 2)
	if err != nil {
		t.Fatalf("TriggerInterrupt failed: %v", err)
	}
	if record.NodeID != "intr-first" || record.Discarded != 1 {
		t.Fatalf("record = %+v, want the first registered interrupt", record)
	}
}

func TestTriggerRejectsNonInterruptNode(t *testing.T) {
	a := newBT(btConfig())
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "leaf-b", "", 0, false)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if err := a.Tick(2); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if _, err := a.TriggerInterrupt([]string{"leaf-b"}, 3); !errors.Is(err, impl.ErrNotInterrupt) {
		t.Fatalf("non-interrupt trigger error = %v, want ErrNotInterrupt", err)
	}
	if _, err := a.TriggerInterrupt([]string{"ghost"}, 3); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown trigger error = %v, want ErrNodeNotFound", err)
	}
	current, _ := a.Current()
	if current.NodeID != "leaf-a" || current.Ticks != 1 {
		t.Fatalf("current after rejected triggers = %+v, want the untouched branch", current)
	}
	if stats := a.Stats(); stats.Interrupts != 0 {
		t.Fatalf("interrupt count = %d, want 0", stats.Interrupts)
	}
}

func TestEndInterruptResumesSavedBranch(t *testing.T) {
	a := newBT(btConfig())
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "intr-a", "", 5, true)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if err := a.Tick(2); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if err := a.Tick(3); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if _, err := a.TriggerInterrupt([]string{"intr-a"}, 4); err != nil {
		t.Fatalf("TriggerInterrupt failed: %v", err)
	}
	point, err := a.EndInterrupt(5)
	if err != nil {
		t.Fatalf("EndInterrupt failed: %v", err)
	}
	if point.NodeID != "leaf-a" || point.Ticks != 2 {
		t.Fatalf("resume point = %+v, want leaf-a at tick 2", point)
	}
	current, ok := a.Current()
	if !ok || current.NodeID != "leaf-a" || current.Ticks != 2 || current.Interrupt {
		t.Fatalf("Current = %+v/%v, want the resumed branch at tick 2", current, ok)
	}
	if _, ok := a.PendingResume(); ok {
		t.Fatal("PendingResume still reports a suspended point")
	}
	if stats := a.Stats(); stats.ResumeDepth != 0 {
		t.Fatalf("resume depth = %d, want 0", stats.ResumeDepth)
	}
}

func TestEndInterruptWithoutActiveInterrupt(t *testing.T) {
	a := newBT(btConfig())
	if _, err := a.EndInterrupt(1); !errors.Is(err, impl.ErrNoInterrupt) {
		t.Fatalf("fresh end error = %v, want ErrNoInterrupt", err)
	}
	mustAddNode(t, a, "leaf-a", "", 0, false)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if _, err := a.EndInterrupt(2); !errors.Is(err, impl.ErrNoInterrupt) {
		t.Fatalf("branch end error = %v, want ErrNoInterrupt", err)
	}
	if current, _ := a.Current(); current.NodeID != "leaf-a" {
		t.Fatalf("current after rejected end = %q, want leaf-a", current.NodeID)
	}
}

func TestInterruptBudgetPerFrame(t *testing.T) {
	cfg := btConfig()
	cfg.MaxInterruptsPerFrame = 1
	a := newBT(cfg)
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "intr-a", "", 5, true)
	mustAddNode(t, a, "intr-b", "", 6, true)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if _, err := a.TriggerInterrupt([]string{"intr-a"}, 5); err != nil {
		t.Fatalf("first interrupt failed: %v", err)
	}
	if _, err := a.EndInterrupt(5); err != nil {
		t.Fatalf("EndInterrupt failed: %v", err)
	}
	if _, err := a.TriggerInterrupt([]string{"intr-b"}, 5); !errors.Is(err, impl.ErrInterruptBudget) {
		t.Fatalf("second same-frame error = %v, want ErrInterruptBudget", err)
	}
	current, _ := a.Current()
	if current.NodeID != "leaf-a" {
		t.Fatalf("current after budget rejection = %q, want leaf-a", current.NodeID)
	}
	if stats := a.Stats(); stats.Interrupts != 1 {
		t.Fatalf("interrupt count = %d, want 1", stats.Interrupts)
	}
}

func TestReentryBudgetForcesRoot(t *testing.T) {
	cfg := btConfig()
	cfg.MaxReentriesPerBranch = 1
	a := newBT(cfg)
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "intr-a", "", 5, true)
	mustAddNode(t, a, "intr-b", "", 6, true)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if err := a.Tick(2); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if _, err := a.TriggerInterrupt([]string{"intr-a"}, 3); err != nil {
		t.Fatalf("first interrupt failed: %v", err)
	}
	if _, err := a.EndInterrupt(4); err != nil {
		t.Fatalf("EndInterrupt failed: %v", err)
	}
	record, err := a.TriggerInterrupt([]string{"intr-b"}, 5)
	if err != nil {
		t.Fatalf("second interrupt failed: %v", err)
	}
	if !record.ForcedRoot || record.ResumeDepth != 0 || record.Preempted != "leaf-a" {
		t.Fatalf("record = %+v, want a forced root with no resume point", record)
	}
	if current, _ := a.Current(); current.NodeID != "intr-b" || !current.Interrupt {
		t.Fatalf("current during interrupt = %+v, want intr-b", current)
	}
	point, err := a.EndInterrupt(6)
	if err != nil {
		t.Fatalf("EndInterrupt failed: %v", err)
	}
	if point.NodeID != "root" {
		t.Fatalf("resume point = %+v, want the root after forced reset", point)
	}
	if current, ok := a.Current(); !ok || current.NodeID != "root" {
		t.Fatalf("Current after forced end = %+v/%v, want the root", current, ok)
	}
	if _, ok := a.PendingResume(); ok {
		t.Fatal("forced reset left a pending resume point")
	}
	if stats := a.Stats(); stats.ForcedRoots != 1 {
		t.Fatalf("forced roots = %d, want 1", stats.ForcedRoots)
	}
}

func TestResumeDepthLimitRejectsDeepNesting(t *testing.T) {
	cfg := btConfig()
	cfg.MaxResumeDepth = 1
	a := newBT(cfg)
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "intr-a", "", 3, true)
	mustAddNode(t, a, "intr-b", "", 9, true)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if _, err := a.TriggerInterrupt([]string{"intr-a"}, 2); err != nil {
		t.Fatalf("first interrupt failed: %v", err)
	}
	if _, err := a.TriggerInterrupt([]string{"intr-b"}, 3); !errors.Is(err, impl.ErrResumeDepth) {
		t.Fatalf("deep nesting error = %v, want ErrResumeDepth", err)
	}
	current, _ := a.Current()
	if current.NodeID != "intr-a" {
		t.Fatalf("current after depth rejection = %q, want intr-a", current.NodeID)
	}
	if stats := a.Stats(); stats.ResumeDepth != 1 || stats.Interrupts != 1 {
		t.Fatalf("stats = %+v, want one interrupt at depth 1", stats)
	}
	point, err := a.EndInterrupt(4)
	if err != nil {
		t.Fatalf("EndInterrupt failed: %v", err)
	}
	if point.NodeID != "leaf-a" {
		t.Fatalf("resume point = %+v, want leaf-a", point)
	}
}

func TestSnapshotRestorePreservesInterruptStack(t *testing.T) {
	cfg := btConfig()
	a := newBT(cfg)
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "intr-a", "", 5, true)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if err := a.Tick(2); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if _, err := a.TriggerInterrupt([]string{"intr-a"}, 3); err != nil {
		t.Fatalf("TriggerInterrupt failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBT(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	current, ok := restored.Current()
	if !ok || current.NodeID != "intr-a" || !current.Interrupt {
		t.Fatalf("restored current = %+v/%v, want intr-a", current, ok)
	}
	point, ok := restored.PendingResume()
	if !ok || point.NodeID != "leaf-a" || point.Ticks != 1 {
		t.Fatalf("restored pending resume = %+v/%v, want leaf-a at tick 1", point, ok)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore([]byte("not-a-tree-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("stats after bad restore = %+v, want %+v", restored.Stats(), a.Stats())
	}
	resumed, err := restored.EndInterrupt(4)
	if err != nil {
		t.Fatalf("EndInterrupt after restore failed: %v", err)
	}
	if resumed.NodeID != "leaf-a" || resumed.Ticks != 1 {
		t.Fatalf("resumed point after restore = %+v, want leaf-a at tick 1", resumed)
	}
	if current, _ := restored.Current(); current.NodeID != "leaf-a" || current.Ticks != 1 {
		t.Fatalf("current after restore resume = %+v, want leaf-a at tick 1", current)
	}
}

func TestCompleteBranchRejectedWhileInterrupted(t *testing.T) {
	a := newBT(btConfig())
	mustAddNode(t, a, "leaf-a", "", 0, false)
	mustAddNode(t, a, "intr-a", "", 5, true)
	if err := a.Start("leaf-a", 1); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if err := a.CompleteBranch(2); err != nil {
		t.Fatalf("CompleteBranch failed: %v", err)
	}
	if err := a.Start("leaf-a", 3); err != nil {
		t.Fatalf("second Start failed: %v", err)
	}
	if _, err := a.TriggerInterrupt([]string{"intr-a"}, 4); err != nil {
		t.Fatalf("TriggerInterrupt failed: %v", err)
	}
	if err := a.CompleteBranch(5); !errors.Is(err, impl.ErrNoBranch) {
		t.Fatalf("complete while interrupted error = %v, want ErrNoBranch", err)
	}
	if current, _ := a.Current(); current.NodeID != "intr-a" {
		t.Fatalf("current after rejected complete = %q, want intr-a", current.NodeID)
	}
	if _, err := a.EndInterrupt(6); err != nil {
		t.Fatalf("EndInterrupt failed: %v", err)
	}
	if err := a.CompleteBranch(7); err != nil {
		t.Fatalf("complete after resume failed: %v", err)
	}
	if current, _ := a.Current(); current.NodeID != "root" {
		t.Fatalf("current after completion = %q, want root", current.NodeID)
	}
}

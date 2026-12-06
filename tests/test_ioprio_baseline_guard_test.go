package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-sys-07"
)

var (
	prioIdle = impl.IOPriority{Class: impl.IOPrioIdle, Level: 0}
	prioBE0  = impl.IOPriority{Class: impl.IOPrioBestEffort, Level: 0}
	prioBE2  = impl.IOPriority{Class: impl.IOPrioBestEffort, Level: 2}
	prioBE4  = impl.IOPriority{Class: impl.IOPrioBestEffort, Level: 4}
	prioBE7  = impl.IOPriority{Class: impl.IOPrioBestEffort, Level: 7}
	prioRT1  = impl.IOPriority{Class: impl.IOPrioRealtime, Level: 1}
)

func newGuard(realtimeLimit, raiseLimit int) *impl.IoprioBaselineGuard {
	return impl.NewIoprioBaselineGuard(impl.IoprioConfig{
		MaxRealtimePerGroup: realtimeLimit,
		MaxRaisePerGroup:    raiseLimit,
	})
}

func mustGroup(t *testing.T, g *impl.IoprioBaselineGuard, groupID string, baseline impl.IOPriority) {
	t.Helper()
	if err := g.CreateGroup(groupID, baseline); err != nil {
		t.Fatalf("CreateGroup(%q) failed: %v", groupID, err)
	}
}

func mustSpawn(t *testing.T, g *impl.IoprioBaselineGuard, pid int, groupID string) impl.ProcessState {
	t.Helper()
	state, err := g.Spawn(pid, groupID)
	if err != nil {
		t.Fatalf("Spawn(%d, %q) failed: %v", pid, groupID, err)
	}
	return state
}

func TestCreateGroupValidatesAndRejectsDuplicates(t *testing.T) {
	g := newGuard(2, 2)
	if err := g.CreateGroup("", prioBE4); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank group error = %v, want ErrInvalidRequest", err)
	}
	badClass := impl.IOPriority{Class: impl.IOPrioClass(9), Level: 0}
	if err := g.CreateGroup("group-a", badClass); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("bad class error = %v, want ErrInvalidPriority", err)
	}
	badLevel := impl.IOPriority{Class: impl.IOPrioBestEffort, Level: 8}
	if err := g.CreateGroup("group-a", badLevel); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("bad level error = %v, want ErrInvalidPriority", err)
	}
	mustGroup(t, g, "group-a", prioBE4)
	if err := g.CreateGroup("group-a", prioBE2); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("duplicate group error = %v, want ErrGroupExists", err)
	}
	if _, ok := g.Group("group-missing"); ok {
		t.Fatal("Group reported an unknown group as present")
	}
	group, ok := g.Group("group-a")
	if !ok || group.Baseline != prioBE4 || group.RaisesLimit != 2 || group.RealtimeLimit != 2 {
		t.Fatalf("group = %+v/%v, want baseline %+v and limits 2/2", group, ok, prioBE4)
	}
}

func TestSpawnUsesGroupBaseline(t *testing.T) {
	g := newGuard(2, 2)
	mustGroup(t, g, "group-a", prioBE4)
	state := mustSpawn(t, g, 100, "group-a")
	if state.PID != 100 || state.Group != "group-a" {
		t.Fatalf("spawned state = %+v, want pid 100 in group-a", state)
	}
	if !reflect.DeepEqual(state.Baseline, prioBE4) || !reflect.DeepEqual(state.Current, prioBE4) {
		t.Fatalf("spawned priority = %+v/%+v, want baseline %+v", state.Baseline, state.Current, prioBE4)
	}
	if state.Raised || state.BaselineGeneration != 1 {
		t.Fatalf("spawned state = %+v, want unraised generation 1", state)
	}
	if _, err := g.Spawn(100, "group-a"); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate pid error = %v, want ErrProcessExists", err)
	}
	if _, err := g.Spawn(101, "group-missing"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown group error = %v, want ErrGroupNotFound", err)
	}
	if _, err := g.Spawn(0, "group-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero pid error = %v, want ErrInvalidRequest", err)
	}
	group, ok := g.Group("group-a")
	if !ok || group.Processes != 1 || group.Realtime != 0 || group.Raised != 0 {
		t.Fatalf("group accounting = %+v/%v, want one process", group, ok)
	}
}

func TestSetPriorityAllowsLoweringWithoutPrivilege(t *testing.T) {
	g := newGuard(2, 2)
	mustGroup(t, g, "group-a", prioBE4)
	mustSpawn(t, g, 100, "group-a")
	if err := g.SetPriority(100, prioBE7, false); err != nil {
		t.Fatalf("lower inside class failed: %v", err)
	}
	state, ok := g.Process(100)
	if !ok || !reflect.DeepEqual(state.Current, prioBE7) || state.Raised {
		t.Fatalf("state after lowering = %+v/%v, want %+v", state, ok, prioBE7)
	}
	if err := g.SetPriority(100, prioIdle, false); err != nil {
		t.Fatalf("lower to idle failed: %v", err)
	}
	state, _ = g.Process(100)
	if !reflect.DeepEqual(state.Current, prioIdle) {
		t.Fatalf("current = %+v, want idle", state.Current)
	}
	if err := g.SetPriority(100, prioIdle, false); err != nil {
		t.Fatalf("idempotent lowering failed: %v", err)
	}
	group, _ := g.Group("group-a")
	if group.Raised != 0 || group.Realtime != 0 {
		t.Fatalf("group accounting = %+v, want no raises", group)
	}
}

func TestSetPriorityRejectsRaiseWithoutPrivilege(t *testing.T) {
	g := newGuard(2, 2)
	mustGroup(t, g, "group-a", prioBE4)
	mustSpawn(t, g, 100, "group-a")
	if err := g.SetPriority(100, prioBE2, false); !errors.Is(err, impl.ErrPrivilegeRequired) {
		t.Fatalf("raise inside class error = %v, want ErrPrivilegeRequired", err)
	}
	if err := g.SetPriority(100, prioRT1, false); !errors.Is(err, impl.ErrPrivilegeRequired) {
		t.Fatalf("realtime raise error = %v, want ErrPrivilegeRequired", err)
	}
	invalid := impl.IOPriority{Class: impl.IOPrioClass(7), Level: 0}
	if err := g.SetPriority(100, invalid, true); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("invalid priority error = %v, want ErrInvalidPriority", err)
	}
	if err := g.SetPriority(100, impl.IOPriority{Class: impl.IOPrioBestEffort, Level: -1}, true); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("negative level error = %v, want ErrInvalidPriority", err)
	}
	state, _ := g.Process(100)
	if !reflect.DeepEqual(state.Current, prioBE4) || state.Raised {
		t.Fatalf("rejected raise changed state to %+v", state)
	}
	if err := g.SetPriority(999, prioBE7, false); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown process error = %v, want ErrProcessNotFound", err)
	}
}

func TestPrivilegedRaiseAboveBaselineConsumesBudget(t *testing.T) {
	g := newGuard(2, 1)
	mustGroup(t, g, "group-a", prioBE4)
	mustSpawn(t, g, 100, "group-a")
	mustSpawn(t, g, 101, "group-a")
	if err := g.SetPriority(100, prioBE0, true); err != nil {
		t.Fatalf("privileged raise failed: %v", err)
	}
	state, _ := g.Process(100)
	if !reflect.DeepEqual(state.Current, prioBE0) || !state.Raised {
		t.Fatalf("raised state = %+v, want %+v raised", state, prioBE0)
	}
	group, _ := g.Group("group-a")
	if group.Raised != 1 || group.RaisesLimit != 1 {
		t.Fatalf("group raise accounting = %+v, want one raised process", group)
	}
	if err := g.SetPriority(100, prioRT1, true); err != nil {
		t.Fatalf("second raise of the same process failed: %v", err)
	}
	group, _ = g.Group("group-a")
	if group.Raised != 1 || group.Realtime != 1 {
		t.Fatalf("group accounting = %+v, want one raised realtime process", group)
	}
	if err := g.SetPriority(101, prioBE0, true); !errors.Is(err, impl.ErrRaiseBudget) {
		t.Fatalf("budget raise error = %v, want ErrRaiseBudget", err)
	}
	other, _ := g.Process(101)
	if !reflect.DeepEqual(other.Current, prioBE4) || other.Raised {
		t.Fatalf("rejected process state = %+v, want baseline", other)
	}
	if stats := g.Stats(); stats.Raised != 1 || stats.RaisesUsed != 1 {
		t.Fatalf("stats = %+v, want one raise", stats)
	}
}

func TestRaiseBudgetExhaustionFailsClosed(t *testing.T) {
	g := newGuard(2, 1)
	mustGroup(t, g, "group-a", prioBE4)
	mustSpawn(t, g, 100, "group-a")
	mustSpawn(t, g, 101, "group-a")
	if err := g.SetPriority(100, prioBE0, true); err != nil {
		t.Fatalf("first raise failed: %v", err)
	}
	if err := g.SetPriority(101, prioBE0, true); !errors.Is(err, impl.ErrRaiseBudget) {
		t.Fatalf("second raise error = %v, want ErrRaiseBudget", err)
	}
	if stats := g.Stats(); stats.RaisesUsed != 1 || stats.Raised != 1 {
		t.Fatalf("stats at budget = %+v, want one raise", stats)
	}
	if err := g.SetPriority(100, prioBE4, false); err != nil {
		t.Fatalf("restoring baseline failed: %v", err)
	}
	state, _ := g.Process(100)
	if state.Raised {
		t.Fatalf("restored process still reports raised: %+v", state)
	}
	if err := g.SetPriority(101, prioBE0, true); err != nil {
		t.Fatalf("raise after budget release failed: %v", err)
	}

	unbounded := newGuard(2, 0)
	mustGroup(t, unbounded, "group-u", prioBE4)
	mustSpawn(t, unbounded, 200, "group-u")
	mustSpawn(t, unbounded, 201, "group-u")
	if err := unbounded.SetPriority(200, prioBE0, true); err != nil {
		t.Fatalf("unbounded first raise failed: %v", err)
	}
	if err := unbounded.SetPriority(201, prioBE0, true); err != nil {
		t.Fatalf("unbounded second raise failed: %v", err)
	}
	if stats := unbounded.Stats(); stats.Raised != 2 {
		t.Fatalf("unbounded stats = %+v, want two raises", stats)
	}
}

func TestRealtimeClassCapPerGroup(t *testing.T) {
	g := newGuard(1, 4)
	mustGroup(t, g, "group-a", prioBE4)
	mustSpawn(t, g, 100, "group-a")
	mustSpawn(t, g, 101, "group-a")
	if err := g.SetPriority(100, prioRT1, true); err != nil {
		t.Fatalf("first realtime raise failed: %v", err)
	}
	if err := g.SetPriority(101, prioRT1, true); !errors.Is(err, impl.ErrRealtimeBudget) {
		t.Fatalf("second realtime raise error = %v, want ErrRealtimeBudget", err)
	}
	state, _ := g.Process(101)
	if !reflect.DeepEqual(state.Current, prioBE4) || state.Raised {
		t.Fatalf("rejected realtime state = %+v, want baseline", state)
	}
	if err := g.SetPriority(100, prioBE2, true); err != nil {
		t.Fatalf("leaving realtime failed: %v", err)
	}
	if err := g.SetPriority(101, prioRT1, true); err != nil {
		t.Fatalf("realtime raise after release failed: %v", err)
	}
	group, _ := g.Group("group-a")
	if group.Realtime != 1 {
		t.Fatalf("group realtime count = %d, want 1", group.Realtime)
	}
}

func TestMigrateRecomputesBaselineAndClamps(t *testing.T) {
	g := newGuard(3, 3)
	mustGroup(t, g, "group-high", prioBE2)
	mustGroup(t, g, "group-low", prioBE7)
	mustSpawn(t, g, 100, "group-high")
	if err := g.SetPriority(100, prioBE0, true); err != nil {
		t.Fatalf("raise before migration failed: %v", err)
	}
	current, err := g.Migrate(100, "group-low")
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if !reflect.DeepEqual(current, prioBE7) {
		t.Fatalf("migrated current = %+v, want %+v", current, prioBE7)
	}
	state, _ := g.Process(100)
	if !reflect.DeepEqual(state.Baseline, prioBE7) || !reflect.DeepEqual(state.Current, prioBE7) {
		t.Fatalf("migrated state = %+v, want baseline %+v", state, prioBE7)
	}
	if state.Raised || state.BaselineGeneration != 2 {
		t.Fatalf("migrated state = %+v, want unraised generation 2", state)
	}
	high, _ := g.Group("group-high")
	low, _ := g.Group("group-low")
	if high.Processes != 0 || high.Raised != 0 || low.Processes != 1 {
		t.Fatalf("group accounting after migration = %+v / %+v", high, low)
	}
	again, err := g.Migrate(100, "group-low")
	if err != nil || !reflect.DeepEqual(again, prioBE7) {
		t.Fatalf("same-group migration = %+v/%v, want %+v", again, err, prioBE7)
	}
	mustSpawn(t, g, 101, "group-low")
	if err := g.SetPriority(101, prioIdle, false); err != nil {
		t.Fatalf("lowering before migration failed: %v", err)
	}
	moved, err := g.Migrate(101, "group-high")
	if err != nil || !reflect.DeepEqual(moved, prioIdle) {
		t.Fatalf("migration of lowered process = %+v/%v, want idle", moved, err)
	}
}

func TestMigrateUnknownTargetKeepsState(t *testing.T) {
	g := newGuard(2, 2)
	mustGroup(t, g, "group-a", prioBE4)
	mustGroup(t, g, "group-b", prioBE2)
	mustSpawn(t, g, 100, "group-a")
	before, _ := g.Process(100)
	beforeStats := g.Stats()
	if _, err := g.Migrate(100, "group-missing"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown target error = %v, want ErrGroupNotFound", err)
	}
	after, _ := g.Process(100)
	if !reflect.DeepEqual(before, after) || g.Stats() != beforeStats {
		t.Fatalf("failed migration changed state: %+v -> %+v", before, after)
	}
	if _, err := g.Migrate(999, "group-b"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown process error = %v, want ErrProcessNotFound", err)
	}
	if _, ok := g.Process(999); ok {
		t.Fatal("Process reported an unknown process as present")
	}
}

func TestForkInheritsCurrentPriority(t *testing.T) {
	g := newGuard(3, 3)
	mustGroup(t, g, "group-a", prioBE4)
	mustSpawn(t, g, 100, "group-a")
	if err := g.SetPriority(100, prioIdle, false); err != nil {
		t.Fatalf("lowering parent failed: %v", err)
	}
	child, err := g.Fork(100, 200)
	if err != nil {
		t.Fatalf("Fork failed: %v", err)
	}
	if child.PID != 200 || !reflect.DeepEqual(child.Current, prioIdle) || !reflect.DeepEqual(child.Baseline, prioBE4) {
		t.Fatalf("child state = %+v, want idle current and baseline %+v", child, prioBE4)
	}
	if child.Raised {
		t.Fatalf("child of a lowered process reports raised: %+v", child)
	}
	mustSpawn(t, g, 101, "group-a")
	if err := g.SetPriority(101, prioBE0, true); err != nil {
		t.Fatalf("raising parent failed: %v", err)
	}
	raisedChild, err := g.Fork(101, 201)
	if err != nil {
		t.Fatalf("Fork of raised parent failed: %v", err)
	}
	if !reflect.DeepEqual(raisedChild.Current, prioBE0) || !raisedChild.Raised {
		t.Fatalf("raised child state = %+v, want inherited %+v", raisedChild, prioBE0)
	}
	if stats := g.Stats(); stats.Processes != 4 || stats.Raised != 2 {
		t.Fatalf("stats after forks = %+v, want four processes and two raises", stats)
	}
	if _, err := g.Fork(100, 200); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate child error = %v, want ErrProcessExists", err)
	}
	if _, err := g.Fork(999, 202); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrProcessNotFound", err)
	}
}

func TestExecResetsToBaseline(t *testing.T) {
	g := newGuard(2, 2)
	mustGroup(t, g, "group-a", prioBE4)
	mustSpawn(t, g, 100, "group-a")
	if err := g.SetPriority(100, prioRT1, true); err != nil {
		t.Fatalf("raise before exec failed: %v", err)
	}
	current, err := g.Exec(100)
	if err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	if !reflect.DeepEqual(current, prioBE4) {
		t.Fatalf("Exec current = %+v, want %+v", current, prioBE4)
	}
	state, _ := g.Process(100)
	if state.Raised || !reflect.DeepEqual(state.Current, prioBE4) || state.BaselineGeneration != 2 {
		t.Fatalf("state after exec = %+v, want baseline generation 2", state)
	}
	group, _ := g.Group("group-a")
	if group.Raised != 0 || group.Realtime != 0 {
		t.Fatalf("group accounting after exec = %+v, want no raises", group)
	}
	if _, err := g.Exec(999); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown exec error = %v, want ErrProcessNotFound", err)
	}
}

func TestConcurrentSetPriorityIsAtomic(t *testing.T) {
	g := newGuard(4, 1)
	mustGroup(t, g, "group-a", prioBE4)
	const workers = 32
	for i := 0; i < workers; i++ {
		mustSpawn(t, g, 1000+i, "group-a")
	}
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		pid := 1000 + i
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- g.SetPriority(pid, prioBE0, true)
		}()
	}
	wg.Wait()
	close(errs)
	granted := 0
	budgeted := 0
	for err := range errs {
		switch {
		case err == nil:
			granted++
		case errors.Is(err, impl.ErrRaiseBudget):
			budgeted++
		default:
			t.Fatalf("concurrent raise error = %v", err)
		}
	}
	if granted != 1 || budgeted != workers-1 {
		t.Fatalf("concurrent raises = %d granted, %d budgeted, want 1/%d", granted, budgeted, workers-1)
	}
	group, _ := g.Group("group-a")
	if group.Raised != 1 || group.RaisesLimit != 1 {
		t.Fatalf("group accounting = %+v, want exactly one raise", group)
	}
	if stats := g.Stats(); stats.RaisesUsed != 1 {
		t.Fatalf("stats = %+v, want one raise", stats)
	}
}

func TestSnapshotRestorePreservesPolicyState(t *testing.T) {
	g := newGuard(3, 1)
	mustGroup(t, g, "group-a", prioBE4)
	mustGroup(t, g, "group-b", prioBE2)
	mustSpawn(t, g, 100, "group-a")
	mustSpawn(t, g, 101, "group-a")
	if err := g.SetPriority(100, prioBE0, true); err != nil {
		t.Fatalf("raise before snapshot failed: %v", err)
	}
	if err := g.SetPriority(101, prioBE7, false); err != nil {
		t.Fatalf("lowering before snapshot failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGuard(3, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if got, want := mustProcessState(t, restored, 100), mustProcessState(t, g, 100); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored process = %+v, want %+v", got, want)
	}
	gotGroup, ok := restored.Group("group-a")
	wantGroup, _ := g.Group("group-a")
	if !ok || !reflect.DeepEqual(gotGroup, wantGroup) {
		t.Fatalf("restored group = %+v/%v, want %+v", gotGroup, ok, wantGroup)
	}
	mustSpawn(t, restored, 200, "group-a")
	if err := restored.SetPriority(200, prioBE0, true); !errors.Is(err, impl.ErrRaiseBudget) {
		t.Fatalf("raise after restore error = %v, want persisted ErrRaiseBudget", err)
	}
}

func mustProcessState(t *testing.T, g *impl.IoprioBaselineGuard, pid int) impl.ProcessState {
	t.Helper()
	state, ok := g.Process(pid)
	if !ok {
		t.Fatalf("Process(%d) missing", pid)
	}
	return state
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newGuard(2, 2)
	mustGroup(t, g, "group-a", prioBE4)
	mustSpawn(t, g, 100, "group-a")
	before, _ := g.Process(100)
	beforeStats := g.Stats()
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, ok := g.Process(100)
	if !ok || !reflect.DeepEqual(before, after) || g.Stats() != beforeStats {
		t.Fatalf("bad restore changed state: %+v -> %+v", before, after)
	}
	group, _ := g.Group("group-a")
	if group.Processes != 1 {
		t.Fatalf("group processes after bad restore = %d, want 1", group.Processes)
	}
}

func TestStatsAndGroupCounts(t *testing.T) {
	g := newGuard(3, 2)
	mustGroup(t, g, "group-a", prioBE4)
	mustGroup(t, g, "group-b", prioBE2)
	mustSpawn(t, g, 100, "group-a")
	mustSpawn(t, g, 101, "group-a")
	mustSpawn(t, g, 102, "group-b")
	if err := g.SetPriority(100, prioBE0, true); err != nil {
		t.Fatalf("raise failed: %v", err)
	}
	if err := g.SetPriority(101, prioIdle, false); err != nil {
		t.Fatalf("lowering failed: %v", err)
	}
	stats := g.Stats()
	if stats.Groups != 2 || stats.Processes != 3 || stats.Realtime != 0 || stats.Raised != 1 || stats.RaisesUsed != 1 {
		t.Fatalf("stats = %+v, want two groups, three processes and one raise", stats)
	}
	groupA, ok := g.Group("group-a")
	if !ok {
		t.Fatal("group-a missing")
	}
	if groupA.Baseline != prioBE4 || groupA.Processes != 2 || groupA.Raised != 1 {
		t.Fatalf("group-a = %+v, want baseline %+v with two processes and one raise", groupA, prioBE4)
	}
	if groupA.RaisesLimit != 2 || groupA.RealtimeLimit != 3 {
		t.Fatalf("group-a limits = %+v, want 2/3", groupA)
	}
	groupB, _ := g.Group("group-b")
	if groupB.Processes != 1 || groupB.Baseline != prioBE2 {
		t.Fatalf("group-b = %+v, want one process at %+v", groupB, prioBE2)
	}
}

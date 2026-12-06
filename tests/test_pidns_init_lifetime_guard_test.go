package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-sys-01"
)

func defaultPidnsConfig() impl.PidnsConfig {
	return impl.PidnsConfig{
		MaxMembersPerNamespace: 8,
		MaxNamespaces:          4,
		MaxGenerationRefs:      4,
	}
}

func newPidnsGuard() *impl.PidnsInitLifetimeGuard {
	return impl.NewPidnsInitLifetimeGuard(defaultPidnsConfig())
}

func newPidnsGuardWith(cfg impl.PidnsConfig) *impl.PidnsInitLifetimeGuard {
	return impl.NewPidnsInitLifetimeGuard(cfg)
}

func createPidns(t *testing.T, g *impl.PidnsInitLifetimeGuard, namespaceID string, initPID int) impl.NamespaceRef {
	t.Helper()
	ref, err := g.CreateNamespace(namespaceID, initPID)
	if err != nil {
		t.Fatalf("CreateNamespace(%q, %d) failed: %v", namespaceID, initPID, err)
	}
	return ref
}

func joinPidns(t *testing.T, g *impl.PidnsInitLifetimeGuard, ref impl.NamespaceRef, pid, parentPID int) {
	t.Helper()
	if err := g.JoinNamespace(ref, pid, parentPID); err != nil {
		t.Fatalf("JoinNamespace(%q, %d, %d) failed: %v", ref.NamespaceID, pid, parentPID, err)
	}
}

func TestCreateNamespaceValidates(t *testing.T) {
	g := newPidnsGuard()
	if _, err := g.CreateNamespace(" ", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank namespace error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.CreateNamespace("ns-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid init pid error = %v, want ErrInvalidRequest", err)
	}
	createPidns(t, g, "ns-1", 100)
	if _, err := g.CreateNamespace("ns-1", 200); !errors.Is(err, impl.ErrNamespaceExists) {
		t.Fatalf("duplicate namespace error = %v, want ErrNamespaceExists", err)
	}
	cfg := defaultPidnsConfig()
	cfg.MaxNamespaces = 1
	limited := newPidnsGuardWith(cfg)
	createPidns(t, limited, "ns-1", 100)
	if _, err := limited.CreateNamespace("ns-2", 200); !errors.Is(err, impl.ErrNamespaceLimit) {
		t.Fatalf("namespace limit error = %v, want ErrNamespaceLimit", err)
	}
}

func TestCreateNamespaceStartsActive(t *testing.T) {
	g := newPidnsGuard()
	ref := createPidns(t, g, "ns-1", 100)
	if ref.NamespaceID != "ns-1" || ref.Generation != 1 {
		t.Fatalf("created reference = %+v, want ns-1 generation 1", ref)
	}
	info, ok := g.Namespace("ns-1")
	if !ok {
		t.Fatal("Namespace missed the created namespace")
	}
	if info.InitPID != 100 || info.Generation != 1 || info.State != impl.NamespaceActive {
		t.Fatalf("namespace info = %+v, want an active namespace with init 100", info)
	}
	if info.Members != 1 || info.Orphans != 0 || info.OpenRefs != 1 {
		t.Fatalf("namespace counters = %+v, want one member and one reference", info)
	}
	member, ok := g.Member("ns-1", 100)
	if !ok || member.ParentPID != 0 || member.State != impl.MemberActive {
		t.Fatalf("init member = %+v/%v, want an active root member", member, ok)
	}
	stats := g.Stats()
	if stats.Namespaces != 1 || stats.Active != 1 || stats.Members != 1 || stats.Orphans != 0 {
		t.Fatalf("stats = %+v, want one active namespace with one member", stats)
	}
	if g.Config() != defaultPidnsConfig() {
		t.Fatalf("config = %+v, want %+v", g.Config(), defaultPidnsConfig())
	}
}

func TestIssueJoinRefHonorsLimitAndGeneration(t *testing.T) {
	cfg := defaultPidnsConfig()
	cfg.MaxGenerationRefs = 2
	g := newPidnsGuardWith(cfg)
	stale := createPidns(t, g, "ns-1", 100)
	ref, err := g.IssueJoinRef("ns-1")
	if err != nil {
		t.Fatalf("IssueJoinRef failed: %v", err)
	}
	if ref.Generation != 1 {
		t.Fatalf("reference generation = %d, want 1", ref.Generation)
	}
	if _, err := g.IssueJoinRef("ns-1"); !errors.Is(err, impl.ErrRefLimit) {
		t.Fatalf("reference limit error = %v, want ErrRefLimit", err)
	}
	generation, err := g.AdvanceGeneration("ns-1")
	if err != nil || generation != 2 {
		t.Fatalf("AdvanceGeneration = %d/%v, want 2", generation, err)
	}
	info, _ := g.Namespace("ns-1")
	if info.Generation != 2 || info.OpenRefs != 0 {
		t.Fatalf("namespace after advance = %+v, want generation 2 with no references", info)
	}
	fresh, err := g.IssueJoinRef("ns-1")
	if err != nil || fresh.Generation != 2 {
		t.Fatalf("fresh reference = %+v/%v, want generation 2", fresh, err)
	}
	if err := g.JoinNamespace(stale, 101, 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale reference error = %v, want ErrStaleGeneration", err)
	}
	joinPidns(t, g, fresh, 102, 0)
}

func TestJoinValidatesMembers(t *testing.T) {
	g := newPidnsGuard()
	if err := g.JoinNamespace(impl.NamespaceRef{NamespaceID: "ns-ghost", Generation: 1}, 101, 0); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("unknown namespace join error = %v, want ErrNamespaceNotFound", err)
	}
	ref := createPidns(t, g, "ns-1", 100)
	if err := g.JoinNamespace(ref, 0, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid member pid error = %v, want ErrInvalidRequest", err)
	}
	joinPidns(t, g, ref, 101, 0)
	member, ok := g.Member("ns-1", 101)
	if !ok || member.ParentPID != 100 || member.State != impl.MemberActive {
		t.Fatalf("joined member = %+v/%v, want parent 100", member, ok)
	}
	if err := g.JoinNamespace(ref, 101, 0); !errors.Is(err, impl.ErrMemberExists) {
		t.Fatalf("duplicate member error = %v, want ErrMemberExists", err)
	}
	if err := g.JoinNamespace(ref, 102, 999); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrMemberNotFound", err)
	}
	limitedCfg := defaultPidnsConfig()
	limitedCfg.MaxMembersPerNamespace = 2
	limited := newPidnsGuardWith(limitedCfg)
	limitedRef := createPidns(t, limited, "ns-2", 200)
	joinPidns(t, limited, limitedRef, 201, 0)
	if err := limited.JoinNamespace(limitedRef, 202, 0); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("member limit error = %v, want ErrMemberLimit", err)
	}
}

func TestTerminatedNamespaceRejectsReferencesAndAdvance(t *testing.T) {
	g := newPidnsGuard()
	ref := createPidns(t, g, "ns-1", 100)
	joinPidns(t, g, ref, 101, 0)
	if err := g.ExitProcess("ns-1", 100); err != nil {
		t.Fatalf("init exit failed: %v", err)
	}
	info, _ := g.Namespace("ns-1")
	if info.State != impl.NamespaceTerminated {
		t.Fatalf("namespace state = %v, want terminated", info.State)
	}
	if _, err := g.IssueJoinRef("ns-1"); !errors.Is(err, impl.ErrNamespaceTerminated) {
		t.Fatalf("reference on terminated namespace error = %v, want ErrNamespaceTerminated", err)
	}
	if _, err := g.AdvanceGeneration("ns-1"); !errors.Is(err, impl.ErrNamespaceTerminated) {
		t.Fatalf("advance on terminated namespace error = %v, want ErrNamespaceTerminated", err)
	}
}

func TestInitExitTerminatesAndOrphansMembers(t *testing.T) {
	g := newPidnsGuard()
	ref := createPidns(t, g, "ns-1", 100)
	joinPidns(t, g, ref, 101, 0)
	joinPidns(t, g, ref, 102, 0)
	if err := g.ExitProcess("ns-1", 100); err != nil {
		t.Fatalf("init exit failed: %v", err)
	}
	info, _ := g.Namespace("ns-1")
	if info.State != impl.NamespaceTerminated || info.Members != 2 || info.Orphans != 2 {
		t.Fatalf("namespace after init exit = %+v, want terminated with two orphans", info)
	}
	init, ok := g.Member("ns-1", 100)
	if !ok || init.State != impl.MemberReclaimed {
		t.Fatalf("init member = %+v/%v, want reclaimed", init, ok)
	}
	for _, pid := range []int{101, 102} {
		member, ok := g.Member("ns-1", pid)
		if !ok || member.State != impl.MemberOrphan {
			t.Fatalf("member %d = %+v/%v, want orphan", pid, member, ok)
		}
	}
	stats := g.Stats()
	if stats.Terminated != 1 || stats.Orphans != 2 {
		t.Fatalf("stats after init exit = %+v, want one terminated namespace with two orphans", stats)
	}
}

func TestSingleInitExitReleasesNamespace(t *testing.T) {
	g := newPidnsGuard()
	createPidns(t, g, "ns-1", 100)
	if err := g.ExitProcess("ns-1", 100); err != nil {
		t.Fatalf("init exit failed: %v", err)
	}
	info, ok := g.Namespace("ns-1")
	if !ok || info.State != impl.NamespaceReleased || info.Members != 0 || info.Orphans != 0 {
		t.Fatalf("released namespace = %+v/%v, want released with no members", info, ok)
	}
	stats := g.Stats()
	if stats.Released != 1 || stats.Active != 0 {
		t.Fatalf("stats after release = %+v, want one released namespace", stats)
	}
	if err := g.ExitProcess("ns-1", 100); !errors.Is(err, impl.ErrMemberReclaimed) {
		t.Fatalf("second init exit error = %v, want ErrMemberReclaimed", err)
	}
}

func TestParentExitTransfersChildrenToInit(t *testing.T) {
	g := newPidnsGuard()
	ref := createPidns(t, g, "ns-1", 100)
	joinPidns(t, g, ref, 101, 0)
	joinPidns(t, g, ref, 102, 101)
	if err := g.ExitProcess("ns-1", 101); err != nil {
		t.Fatalf("parent exit failed: %v", err)
	}
	parent, ok := g.Member("ns-1", 101)
	if !ok || parent.State != impl.MemberReclaimed {
		t.Fatalf("parent member = %+v/%v, want reclaimed", parent, ok)
	}
	child, ok := g.Member("ns-1", 102)
	if !ok || child.ParentPID != 100 || child.State != impl.MemberActive {
		t.Fatalf("child member = %+v/%v, want transferred to init", child, ok)
	}
	info, _ := g.Namespace("ns-1")
	if info.Members != 2 || info.Orphans != 0 {
		t.Fatalf("namespace after parent exit = %+v, want two live members", info)
	}
}

func TestReapOrphanValidation(t *testing.T) {
	g := newPidnsGuard()
	ref := createPidns(t, g, "ns-1", 100)
	joinPidns(t, g, ref, 101, 0)
	if err := g.ReapOrphan("ns-1", 101); !errors.Is(err, impl.ErrNotOrphan) {
		t.Fatalf("active member reap error = %v, want ErrNotOrphan", err)
	}
	if err := g.ReapOrphan("ns-1", 999); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("unknown member reap error = %v, want ErrMemberNotFound", err)
	}
	if err := g.ExitProcess("ns-1", 100); err != nil {
		t.Fatalf("init exit failed: %v", err)
	}
	if err := g.ReapOrphan("ns-1", 101); err != nil {
		t.Fatalf("orphan reap failed: %v", err)
	}
	member, ok := g.Member("ns-1", 101)
	if !ok || member.State != impl.MemberReclaimed {
		t.Fatalf("reaped member = %+v/%v, want reclaimed", member, ok)
	}
	if err := g.ReapOrphan("ns-1", 101); !errors.Is(err, impl.ErrMemberReclaimed) {
		t.Fatalf("second reap error = %v, want ErrMemberReclaimed", err)
	}
}

func TestLastOrphanReapReleasesNamespace(t *testing.T) {
	g := newPidnsGuard()
	ref := createPidns(t, g, "ns-1", 100)
	joinPidns(t, g, ref, 101, 0)
	if err := g.ExitProcess("ns-1", 100); err != nil {
		t.Fatalf("init exit failed: %v", err)
	}
	if err := g.ReapOrphan("ns-1", 101); err != nil {
		t.Fatalf("orphan reap failed: %v", err)
	}
	info, ok := g.Namespace("ns-1")
	if !ok || info.State != impl.NamespaceReleased || info.Members != 0 || info.Orphans != 0 {
		t.Fatalf("namespace after last orphan = %+v/%v, want released", info, ok)
	}
	if stats := g.Stats(); stats.Released != 1 || stats.Orphans != 0 {
		t.Fatalf("stats after orphan release = %+v, want one released namespace", stats)
	}
}

func TestConcurrentJoinsRespectMemberLimit(t *testing.T) {
	cfg := defaultPidnsConfig()
	cfg.MaxMembersPerNamespace = 4
	g := newPidnsGuardWith(cfg)
	ref := createPidns(t, g, "ns-1", 100)
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(pid int) {
			defer wg.Done()
			errs <- g.JoinNamespace(ref, pid, 0)
		}(101 + i)
	}
	wg.Wait()
	close(errs)
	success := 0
	limited := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrMemberLimit):
			limited++
		default:
			t.Fatalf("unexpected join error = %v", err)
		}
	}
	if success != 3 || limited != workers-3 {
		t.Fatalf("join outcomes = %d success / %d limited, want 3 / %d", success, limited, workers-3)
	}
	info, _ := g.Namespace("ns-1")
	if info.Members != 4 {
		t.Fatalf("members = %d, want 4", info.Members)
	}
}

func TestConcurrentJoinAndInitExit(t *testing.T) {
	g := newPidnsGuard()
	ref := createPidns(t, g, "ns-1", 100)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(pid int) {
			defer wg.Done()
			errs <- g.JoinNamespace(ref, pid, 0)
		}(101 + i)
	}
	if err := g.ExitProcess("ns-1", 100); err != nil {
		t.Fatalf("init exit failed: %v", err)
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrNamespaceTerminated):
		default:
			t.Fatalf("unexpected join error = %v", err)
		}
	}
	info, _ := g.Namespace("ns-1")
	if info.State != impl.NamespaceTerminated && info.State != impl.NamespaceReleased {
		t.Fatalf("namespace state = %v, want terminated or released", info.State)
	}
	if info.Members != success || info.Orphans != success {
		t.Fatalf("members = %d orphans = %d, want %d both", info.Members, info.Orphans, success)
	}
}

func TestSnapshotRestorePreservesNamespacesAndMembers(t *testing.T) {
	g := newPidnsGuard()
	first := createPidns(t, g, "ns-1", 100)
	joinPidns(t, g, first, 101, 0)
	if _, err := g.AdvanceGeneration("ns-1"); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	fresh, err := g.IssueJoinRef("ns-1")
	if err != nil {
		t.Fatalf("IssueJoinRef failed: %v", err)
	}
	second := createPidns(t, g, "ns-2", 200)
	joinPidns(t, g, second, 201, 0)
	if err := g.ExitProcess("ns-2", 200); err != nil {
		t.Fatalf("second init exit failed: %v", err)
	}
	firstInfo, _ := g.Namespace("ns-1")
	secondInfo, _ := g.Namespace("ns-2")
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPidnsGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	restoredFirst, ok := restored.Namespace("ns-1")
	if !ok || restoredFirst != firstInfo {
		t.Fatalf("restored first namespace = %+v/%v, want %+v", restoredFirst, ok, firstInfo)
	}
	restoredSecond, ok := restored.Namespace("ns-2")
	if !ok || restoredSecond != secondInfo {
		t.Fatalf("restored second namespace = %+v/%v, want %+v", restoredSecond, ok, secondInfo)
	}
	orphan, ok := restored.Member("ns-2", 201)
	if !ok || orphan.State != impl.MemberOrphan {
		t.Fatalf("restored orphan = %+v/%v, want orphan", orphan, ok)
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	joinPidns(t, restored, fresh, 102, 0)
	if err := restored.ReapOrphan("ns-2", 201); err != nil {
		t.Fatalf("reap after restore failed: %v", err)
	}
	released, _ := restored.Namespace("ns-2")
	if released.State != impl.NamespaceReleased {
		t.Fatalf("second namespace after reap = %+v, want released", released)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newPidnsGuard()
	ref := createPidns(t, g, "ns-1", 100)
	joinPidns(t, g, ref, 101, 0)
	before := g.Stats()
	for _, data := range [][]byte{nil, []byte("not-a-pidns-snapshot")} {
		if err := g.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	info, ok := g.Namespace("ns-1")
	if !ok || info.State != impl.NamespaceActive || info.Members != 2 {
		t.Fatalf("namespace after malformed restore = %+v/%v, want active with two members", info, ok)
	}
	member, ok := g.Member("ns-1", 101)
	if !ok || member.State != impl.MemberActive {
		t.Fatalf("member after malformed restore = %+v/%v, want active", member, ok)
	}
	if g.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", g.Stats(), before)
	}
}

func TestStatsTracksNamespaceLifecycle(t *testing.T) {
	g := newPidnsGuard()
	first := createPidns(t, g, "ns-1", 100)
	joinPidns(t, g, first, 101, 0)
	if err := g.ExitProcess("ns-1", 100); err != nil {
		t.Fatalf("first init exit failed: %v", err)
	}
	second := createPidns(t, g, "ns-2", 200)
	joinPidns(t, g, second, 201, 0)
	stats := g.Stats()
	if stats.Namespaces != 2 || stats.Active != 1 || stats.Terminated != 1 || stats.Released != 0 {
		t.Fatalf("namespace stats = %+v, want one active and one terminated", stats)
	}
	if stats.Members != 2 || stats.Orphans != 1 {
		t.Fatalf("member stats = %+v, want two members and one orphan", stats)
	}
	if err := g.ReapOrphan("ns-1", 101); err != nil {
		t.Fatalf("orphan reap failed: %v", err)
	}
	stats = g.Stats()
	if stats.Terminated != 0 || stats.Released != 1 || stats.Members != 1 || stats.Orphans != 0 {
		t.Fatalf("stats after reap = %+v, want one released namespace and one member", stats)
	}
}

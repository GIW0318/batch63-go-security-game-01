package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-sys-11"
)

func newTmpfs(pages, inodes, userPages, userInodes, highWater, waiters int) *impl.TmpfsBudgetGuard {
	return impl.NewTmpfsBudgetGuard(impl.TmpfsConfig{
		PageSize:          4096,
		MaxPages:          pages,
		MaxInodes:         inodes,
		MaxUserPages:      userPages,
		MaxUserInodes:     userInodes,
		HighWaterPermille: highWater,
		MaxWaiters:        waiters,
	})
}

func mustInstance(t *testing.T, g *impl.TmpfsBudgetGuard, id string) {
	t.Helper()
	if err := g.CreateInstance(id); err != nil {
		t.Fatalf("CreateInstance(%q) failed: %v", id, err)
	}
}

func mustCreate(t *testing.T, g *impl.TmpfsBudgetGuard, instanceID, fileID, owner string, size int) impl.Admission {
	t.Helper()
	admission, err := g.Create(instanceID, fileID, owner, size)
	if err != nil {
		t.Fatalf("Create(%q, %q) failed: %v", instanceID, fileID, err)
	}
	if !admission.Allowed {
		t.Fatalf("Create(%q, %q) denied: %+v", instanceID, fileID, admission)
	}
	return admission
}

func TestCreateInstanceValidatesAndRejectsDuplicates(t *testing.T) {
	g := newTmpfs(10, 5, 0, 0, 0, 4)
	if err := g.CreateInstance(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank instance error = %v, want ErrInvalidRequest", err)
	}
	mustInstance(t, g, "tmp-a")
	if err := g.CreateInstance("tmp-a"); !errors.Is(err, impl.ErrInstanceExists) {
		t.Fatalf("duplicate instance error = %v, want ErrInstanceExists", err)
	}
	if _, ok := g.Instance("tmp-missing"); ok {
		t.Fatal("Instance reported an unknown instance as present")
	}
	info, ok := g.Instance("tmp-a")
	if !ok || info.PagesUsed != 0 || info.InodesUsed != 0 || info.Waiters != 0 {
		t.Fatalf("instance = %+v/%v, want empty instance", info, ok)
	}
	if info.PagesLimit != 10 || info.InodesLimit != 5 || info.State != "sufficient" {
		t.Fatalf("instance limits/state = %+v, want 10/5 sufficient", info)
	}
	if stats := g.Stats(); stats.Instances != 1 || stats.Files != 0 {
		t.Fatalf("stats = %+v, want one empty instance", stats)
	}
}

func TestCreateConsumesPagesAndInode(t *testing.T) {
	g := newTmpfs(10, 5, 0, 0, 0, 4)
	mustInstance(t, g, "tmp-a")
	admission := mustCreate(t, g, "tmp-a", "file-1", "alice", 100)
	if admission.Pages != 1 || admission.Inodes != 1 {
		t.Fatalf("admission = %+v, want one page and one inode", admission)
	}
	if admission.PagesUsed != 1 || admission.InodesUsed != 1 || admission.Reason != "" {
		t.Fatalf("admission usage = %+v, want 1/1", admission)
	}
	info, _ := g.Instance("tmp-a")
	if info.PagesUsed != 1 || info.InodesUsed != 1 {
		t.Fatalf("instance after create = %+v, want 1/1", info)
	}
	empty := mustCreate(t, g, "tmp-a", "file-2", "alice", 0)
	if empty.Pages != 0 || empty.Inodes != 1 || empty.InodesUsed != 2 {
		t.Fatalf("zero-size admission = %+v, want only one inode", empty)
	}
	info, _ = g.Instance("tmp-a")
	if info.PagesUsed != 1 || info.InodesUsed != 2 {
		t.Fatalf("instance after zero-size = %+v, want 1 page and 2 inodes", info)
	}
	if stats := g.Stats(); stats.Files != 2 || stats.PagesUsed != 1 || stats.InodesUsed != 2 {
		t.Fatalf("stats = %+v, want two files and 1/2 usage", stats)
	}
}

func TestInodeExhaustionRejectsWithoutPages(t *testing.T) {
	g := newTmpfs(10, 1, 0, 0, 0, 4)
	mustInstance(t, g, "tmp-a")
	mustCreate(t, g, "tmp-a", "file-1", "alice", 4096)
	denied, err := g.Create("tmp-a", "file-2", "alice", 8192)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if denied.Allowed || denied.Reason != "inode" {
		t.Fatalf("denied admission = %+v, want inode rejection", denied)
	}
	if denied.Pages != 0 || denied.Inodes != 0 || denied.PagesUsed != 1 || denied.InodesUsed != 1 {
		t.Fatalf("denied admission = %+v, want no budget consumed", denied)
	}
	info, _ := g.Instance("tmp-a")
	if info.PagesUsed != 1 || info.InodesUsed != 1 {
		t.Fatalf("instance after inode rejection = %+v, want 1/1", info)
	}
	if stats := g.Stats(); stats.Files != 1 || stats.Rejected != 1 || stats.Admitted != 1 {
		t.Fatalf("stats = %+v, want one file and one rejection", stats)
	}
}

func TestPageExhaustionRejectsWithoutInode(t *testing.T) {
	g := newTmpfs(2, 5, 0, 0, 0, 4)
	mustInstance(t, g, "tmp-a")
	mustCreate(t, g, "tmp-a", "file-1", "alice", 8192)
	denied, err := g.Create("tmp-a", "file-2", "alice", 4096)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if denied.Allowed || denied.Reason != "pages" {
		t.Fatalf("denied admission = %+v, want page rejection", denied)
	}
	info, _ := g.Instance("tmp-a")
	if info.PagesUsed != 2 || info.InodesUsed != 1 {
		t.Fatalf("instance after page rejection = %+v, want 2/1", info)
	}
	zero := mustCreate(t, g, "tmp-a", "file-3", "alice", 0)
	if zero.Inodes != 1 || zero.InodesUsed != 2 || zero.Pages != 0 {
		t.Fatalf("zero-size admission = %+v, want one inode without pages", zero)
	}
}

func TestPerUserPageQuota(t *testing.T) {
	g := newTmpfs(10, 10, 1, 0, 0, 4)
	mustInstance(t, g, "tmp-a")
	mustCreate(t, g, "tmp-a", "alice-1", "alice", 4096)
	denied, err := g.Create("tmp-a", "alice-2", "alice", 4096)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if denied.Allowed || denied.Reason != "user-pages" {
		t.Fatalf("denied admission = %+v, want user page rejection", denied)
	}
	info, _ := g.Instance("tmp-a")
	if info.PagesUsed != 1 || info.InodesUsed != 1 {
		t.Fatalf("instance after user rejection = %+v, want 1/1", info)
	}
	mustCreate(t, g, "tmp-a", "bob-1", "bob", 4096)
	info, _ = g.Instance("tmp-a")
	if info.PagesUsed != 2 || info.InodesUsed != 2 {
		t.Fatalf("instance after second user = %+v, want 2/2", info)
	}
}

func TestPerUserInodeQuota(t *testing.T) {
	g := newTmpfs(10, 10, 0, 1, 0, 4)
	mustInstance(t, g, "tmp-a")
	mustCreate(t, g, "tmp-a", "alice-1", "alice", 0)
	denied, err := g.Create("tmp-a", "alice-2", "alice", 0)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if denied.Allowed || denied.Reason != "user-inodes" {
		t.Fatalf("denied admission = %+v, want user inode rejection", denied)
	}
	mustCreate(t, g, "tmp-a", "bob-1", "bob", 0)
	write, err := g.Write("tmp-a", "alice-1", "alice", 4096)
	if err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	if !write.Allowed || write.Pages != 1 || write.Inodes != 0 {
		t.Fatalf("write at inode quota = %+v, want one page without a new inode", write)
	}
	info, _ := g.Instance("tmp-a")
	if info.PagesUsed != 1 || info.InodesUsed != 2 {
		t.Fatalf("instance after write = %+v, want 1 page and 2 inodes", info)
	}
}

func TestExtendChargesPageDelta(t *testing.T) {
	g := newTmpfs(10, 10, 0, 0, 0, 4)
	mustInstance(t, g, "tmp-a")
	mustCreate(t, g, "tmp-a", "file-1", "alice", 1)
	extended, err := g.Write("tmp-a", "file-1", "alice", 4097)
	if err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	if !extended.Allowed || extended.Pages != 1 || extended.Inodes != 0 || extended.PagesUsed != 2 {
		t.Fatalf("extension = %+v, want one added page and no inode", extended)
	}
	unchanged, err := g.Write("tmp-a", "file-1", "alice", 4097)
	if err != nil {
		t.Fatalf("same-size Write failed: %v", err)
	}
	if !unchanged.Allowed || unchanged.Pages != 0 || unchanged.PagesUsed != 2 {
		t.Fatalf("same-size write = %+v, want no added page", unchanged)
	}
	if _, err := g.Write("tmp-a", "file-1", "alice", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("shrinking write error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Write("tmp-a", "file-1", "bob", 8192); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("owner mismatch error = %v, want ErrOwnerMismatch", err)
	}
	created, err := g.Write("tmp-a", "file-2", "alice", 4096)
	if err != nil {
		t.Fatalf("write of a new file failed: %v", err)
	}
	if !created.Allowed || created.Inodes != 1 || created.PagesUsed != 3 {
		t.Fatalf("new file via write = %+v, want one inode and 3 pages", created)
	}
	if stats := g.Stats(); stats.Files != 2 || stats.PagesUsed != 3 || stats.InodesUsed != 2 {
		t.Fatalf("stats = %+v, want two files, 3 pages and 2 inodes", stats)
	}
}

func TestRemoveReleasesBothBudgets(t *testing.T) {
	g := newTmpfs(10, 10, 0, 0, 0, 4)
	mustInstance(t, g, "tmp-a")
	mustCreate(t, g, "tmp-a", "file-1", "alice", 8192)
	mustCreate(t, g, "tmp-a", "file-2", "alice", 0)
	if err := g.Remove("tmp-a", "file-1"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	info, _ := g.Instance("tmp-a")
	if info.PagesUsed != 0 || info.InodesUsed != 1 {
		t.Fatalf("instance after removing pages = %+v, want 0 pages and 1 inode", info)
	}
	if err := g.Remove("tmp-a", "file-2"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	info, _ = g.Instance("tmp-a")
	if info.PagesUsed != 0 || info.InodesUsed != 0 {
		t.Fatalf("instance after removing all files = %+v, want empty", info)
	}
	if err := g.Remove("tmp-a", "file-2"); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("second remove error = %v, want ErrFileNotFound", err)
	}
	if err := g.Remove("tmp-missing", "file-1"); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("unknown instance remove error = %v, want ErrInstanceNotFound", err)
	}
	if stats := g.Stats(); stats.Files != 0 || stats.PagesUsed != 0 || stats.InodesUsed != 0 {
		t.Fatalf("stats = %+v, want empty", stats)
	}
}

func TestZeroSizeChargesInodeOnly(t *testing.T) {
	g := newTmpfs(10, 10, 0, 0, 0, 4)
	mustInstance(t, g, "tmp-a")
	admission := mustCreate(t, g, "tmp-a", "empty", "alice", 0)
	if admission.Pages != 0 || admission.Inodes != 1 {
		t.Fatalf("zero-size admission = %+v, want inode only", admission)
	}
	info, _ := g.Instance("tmp-a")
	if info.PagesUsed != 0 || info.InodesUsed != 1 {
		t.Fatalf("instance = %+v, want one inode and no pages", info)
	}
	unchanged, err := g.Write("tmp-a", "empty", "alice", 0)
	if err != nil {
		t.Fatalf("zero-size Write failed: %v", err)
	}
	if !unchanged.Allowed || unchanged.Pages != 0 || unchanged.Inodes != 0 {
		t.Fatalf("zero-size write = %+v, want no charge", unchanged)
	}
	if err := g.Remove("tmp-a", "empty"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	info, _ = g.Instance("tmp-a")
	if info.PagesUsed != 0 || info.InodesUsed != 0 {
		t.Fatalf("instance after remove = %+v, want empty", info)
	}
}

func TestNearLimitRejectsNewAllocation(t *testing.T) {
	g := newTmpfs(10, 10, 0, 0, 800, 4)
	mustInstance(t, g, "tmp-a")
	mustCreate(t, g, "tmp-a", "file-1", "alice", 8*4096)
	denied, err := g.Create("tmp-a", "file-2", "alice", 4096)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if denied.Allowed || denied.Reason != "reclaim" {
		t.Fatalf("near-limit admission = %+v, want reclaim rejection", denied)
	}
	info, _ := g.Instance("tmp-a")
	if info.PagesUsed != 8 || info.State != "reclaiming" {
		t.Fatalf("instance near limit = %+v, want 8 pages reclaiming", info)
	}
	if err := g.Remove("tmp-a", "file-1"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	info, _ = g.Instance("tmp-a")
	if info.PagesUsed != 0 || info.State != "sufficient" {
		t.Fatalf("instance after release = %+v, want empty and sufficient", info)
	}
	mustCreate(t, g, "tmp-a", "file-2", "alice", 4096)
	info, _ = g.Instance("tmp-a")
	if info.PagesUsed != 1 {
		t.Fatalf("instance after retry = %+v, want one page", info)
	}
}

func TestWaiterAdmittedAfterRelease(t *testing.T) {
	g := newTmpfs(2, 5, 0, 0, 0, 4)
	mustInstance(t, g, "tmp-a")
	mustCreate(t, g, "tmp-a", "file-1", "alice", 8192)
	claim, err := g.Wait("tmp-a", "file-2", "alice", 4096)
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if claim <= 0 {
		t.Fatalf("waiter claim = %d, want positive", claim)
	}
	waiter, ok := g.Waiter(claim)
	if !ok || waiter.State != "waiting" || waiter.File != "file-2" || waiter.Pages != 1 {
		t.Fatalf("waiter = %+v/%v, want waiting file-2 with one page", waiter, ok)
	}
	info, _ := g.Instance("tmp-a")
	if info.Waiters != 1 {
		t.Fatalf("instance waiters = %d, want 1", info.Waiters)
	}
	if err := g.Remove("tmp-a", "file-1"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	waiter, ok = g.Waiter(claim)
	if !ok || waiter.State != "admitted" {
		t.Fatalf("waiter after release = %+v/%v, want admitted", waiter, ok)
	}
	info, _ = g.Instance("tmp-a")
	if info.PagesUsed != 1 || info.InodesUsed != 1 || info.Waiters != 0 {
		t.Fatalf("instance after waiter admission = %+v, want 1 page and 0 waiters", info)
	}
	if stats := g.Stats(); stats.Files != 1 || stats.Waiters != 0 {
		t.Fatalf("stats = %+v, want one file and no waiters", stats)
	}
}

func TestWaiterBudgetCapsWaiters(t *testing.T) {
	g := newTmpfs(1, 5, 0, 0, 0, 1)
	mustInstance(t, g, "tmp-a")
	mustCreate(t, g, "tmp-a", "file-1", "alice", 4096)
	if _, err := g.Wait("tmp-a", "file-2", "alice", 4096); err != nil {
		t.Fatalf("first Wait failed: %v", err)
	}
	if _, err := g.Wait("tmp-a", "file-3", "alice", 4096); !errors.Is(err, impl.ErrWaiterBudget) {
		t.Fatalf("second Wait error = %v, want ErrWaiterBudget", err)
	}
	info, _ := g.Instance("tmp-a")
	if info.Waiters != 1 {
		t.Fatalf("instance waiters = %d, want 1", info.Waiters)
	}
	if err := g.Remove("tmp-a", "file-1"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	info, _ = g.Instance("tmp-a")
	if info.PagesUsed != 1 || info.InodesUsed != 1 || info.Waiters != 0 {
		t.Fatalf("instance after first waiter = %+v, want 1 page and 0 waiters", info)
	}
	if stats := g.Stats(); stats.Waiters != 0 {
		t.Fatalf("stats = %+v, want no waiters", stats)
	}
}

func TestConcurrentCreateSameFileIsAtomic(t *testing.T) {
	g := newTmpfs(10, 10, 0, 0, 0, 4)
	mustInstance(t, g, "tmp-a")
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Create("tmp-a", "shared", "alice", 4096)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	granted := 0
	for err := range results {
		switch {
		case err == nil:
			granted++
		case errors.Is(err, impl.ErrFileExists):
		default:
			t.Fatalf("concurrent create error = %v", err)
		}
	}
	if granted != 1 {
		t.Fatalf("successful creates = %d, want 1", granted)
	}
	info, _ := g.Instance("tmp-a")
	if info.PagesUsed != 1 || info.InodesUsed != 1 {
		t.Fatalf("instance after concurrent create = %+v, want 1/1", info)
	}
	if stats := g.Stats(); stats.Files != 1 {
		t.Fatalf("stats = %+v, want one file", stats)
	}
}

func TestSnapshotRestorePreservesBudgetsAndWaiters(t *testing.T) {
	g := newTmpfs(3, 5, 0, 0, 0, 4)
	mustInstance(t, g, "tmp-a")
	mustCreate(t, g, "tmp-a", "file-1", "alice", 8192)
	claim, err := g.Wait("tmp-a", "file-2", "alice", 4096)
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTmpfs(3, 5, 0, 0, 0, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	gotInfo, ok := restored.Instance("tmp-a")
	wantInfo, _ := g.Instance("tmp-a")
	if !ok || !reflect.DeepEqual(gotInfo, wantInfo) {
		t.Fatalf("restored instance = %+v/%v, want %+v", gotInfo, ok, wantInfo)
	}
	gotWaiter, ok := restored.Waiter(claim)
	wantWaiter, _ := g.Waiter(claim)
	if !ok || !reflect.DeepEqual(gotWaiter, wantWaiter) {
		t.Fatalf("restored waiter = %+v/%v, want %+v", gotWaiter, ok, wantWaiter)
	}
	if err := restored.Remove("tmp-a", "file-1"); err != nil {
		t.Fatalf("Remove after restore failed: %v", err)
	}
	admitted, ok := restored.Waiter(claim)
	if !ok || admitted.State != "admitted" {
		t.Fatalf("waiter after restore and release = %+v/%v, want admitted", admitted, ok)
	}
	gotInfo, _ = restored.Instance("tmp-a")
	if gotInfo.PagesUsed != 1 || gotInfo.InodesUsed != 1 {
		t.Fatalf("instance after restored waiter = %+v, want 1/1", gotInfo)
	}
	mustCreate(t, restored, "tmp-a", "file-3", "alice", 8192)
	gotInfo, _ = restored.Instance("tmp-a")
	if gotInfo.PagesUsed != 3 || gotInfo.InodesUsed != 2 {
		t.Fatalf("instance after new create = %+v, want 3/2", gotInfo)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newTmpfs(3, 5, 0, 0, 0, 4)
	mustInstance(t, g, "tmp-a")
	mustCreate(t, g, "tmp-a", "file-1", "alice", 8192)
	claim, err := g.Wait("tmp-a", "file-2", "alice", 4096)
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	beforeStats := g.Stats()
	beforeInfo, _ := g.Instance("tmp-a")
	beforeWaiter, _ := g.Waiter(claim)
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if g.Stats() != beforeStats {
		t.Fatalf("stats after bad restore = %+v, want %+v", g.Stats(), beforeStats)
	}
	afterInfo, _ := g.Instance("tmp-a")
	if !reflect.DeepEqual(afterInfo, beforeInfo) {
		t.Fatalf("instance after bad restore = %+v, want %+v", afterInfo, beforeInfo)
	}
	afterWaiter, ok := g.Waiter(claim)
	if !ok || !reflect.DeepEqual(afterWaiter, beforeWaiter) {
		t.Fatalf("waiter after bad restore = %+v/%v, want %+v", afterWaiter, ok, beforeWaiter)
	}
	if err := g.Remove("tmp-a", "file-1"); err != nil {
		t.Fatalf("Remove after bad restore failed: %v", err)
	}
	if waiter, ok := g.Waiter(claim); !ok || waiter.State != "admitted" {
		t.Fatalf("waiter after release = %+v/%v, want admitted", waiter, ok)
	}
}

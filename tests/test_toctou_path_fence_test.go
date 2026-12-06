package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-vuln-05"
)

func fenceWithTree(t *testing.T, cfg impl.FenceConfig) *impl.ToctouPathFence {
	t.Helper()
	f := impl.NewToctouPathFence(cfg)
	if err := f.AddDir("/", 1, 0); err != nil {
		t.Fatalf("AddDir(/) failed: %v", err)
	}
	if err := f.AddDir("/root", 1, 1); err != nil {
		t.Fatalf("AddDir(/root) failed: %v", err)
	}
	if err := f.AddDir("/root/a", 1, 2); err != nil {
		t.Fatalf("AddDir(/root/a) failed: %v", err)
	}
	if err := f.AddDir("/root/b", 1, 3); err != nil {
		t.Fatalf("AddDir(/root/b) failed: %v", err)
	}
	if err := f.AddFile("/root/a/file.txt", 1, 10); err != nil {
		t.Fatalf("AddFile(/root/a/file.txt) failed: %v", err)
	}
	if err := f.AddFile("/root/b/other.txt", 1, 11); err != nil {
		t.Fatalf("AddFile(/root/b/other.txt) failed: %v", err)
	}
	if err := f.AddSymlink("/root/link.txt", "a/file.txt"); err != nil {
		t.Fatalf("AddSymlink failed: %v", err)
	}
	if err := f.AddRoot("/root"); err != nil {
		t.Fatalf("AddRoot(/root) failed: %v", err)
	}
	return f
}

func defaultFenceConfig() impl.FenceConfig {
	return impl.FenceConfig{MaxPathSegments: 8, MaxSnapshotEntries: 8, MaxVerifyAttempts: 3, MaxOpenHandles: 16}
}

func TestAddRootAndNodeValidation(t *testing.T) {
	f := impl.NewToctouPathFence(defaultFenceConfig())
	if err := f.AddRoot("/root"); !errors.Is(err, impl.ErrRootNotFound) {
		t.Fatalf("AddRoot on missing path error = %v, want ErrRootNotFound", err)
	}
	if err := f.AddDir("root", 1, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("AddDir with relative path error = %v, want ErrInvalidRequest", err)
	}
	if err := f.AddDir("/root", 1, 1); err != nil {
		t.Fatalf("AddDir(/root) failed: %v", err)
	}
	if err := f.AddDir("/root", 1, 2); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate AddDir error = %v, want ErrNodeExists", err)
	}
	if err := f.AddFile("/root/x/../y.txt", 1, 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unclean AddFile path error = %v, want ErrInvalidRequest", err)
	}
	if err := f.AddFile("/nope/y.txt", 1, 3); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("AddFile without parent error = %v, want ErrNodeNotFound", err)
	}
	if err := f.AddSymlink("/root/link.txt", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("AddSymlink with empty target error = %v, want ErrInvalidRequest", err)
	}
	if err := f.AddRoot("/root"); err != nil {
		t.Fatalf("AddRoot(/root) failed: %v", err)
	}
	if err := f.AddRoot("/root"); !errors.Is(err, impl.ErrRootExists) {
		t.Fatalf("duplicate AddRoot error = %v, want ErrRootExists", err)
	}
}

func TestCheckRejectsOutsideRoot(t *testing.T) {
	f := fenceWithTree(t, defaultFenceConfig())
	if _, err := f.Check("/etc/passwd"); !errors.Is(err, impl.ErrOutsideRoot) {
		t.Fatalf("outside path error = %v, want ErrOutsideRoot", err)
	}
	if _, err := f.Check("root/a/file.txt"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("relative path error = %v, want ErrInvalidRequest", err)
	}
}

func TestCheckRejectsMissingAndDirectoryTargets(t *testing.T) {
	f := fenceWithTree(t, defaultFenceConfig())
	if _, err := f.Check("/root/a/ghost.txt"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("missing file error = %v, want ErrNodeNotFound", err)
	}
	if _, err := f.Check("/root/a"); !errors.Is(err, impl.ErrNotRegular) {
		t.Fatalf("directory target error = %v, want ErrNotRegular", err)
	}
	if _, err := f.Check("/root/b/other.txt"); err != nil {
		t.Fatalf("regular file check failed: %v", err)
	}
}

func TestCheckEnforcesSegmentBudget(t *testing.T) {
	f := impl.NewToctouPathFence(impl.FenceConfig{MaxPathSegments: 4, MaxSnapshotEntries: 8, MaxVerifyAttempts: 2, MaxOpenHandles: 4})
	if err := f.AddDir("/", 1, 0); err != nil {
		t.Fatalf("AddDir(/) failed: %v", err)
	}
	if err := f.AddDir("/root", 1, 1); err != nil {
		t.Fatalf("AddDir(/root) failed: %v", err)
	}
	parent := "/root"
	for i := 0; i < 5; i++ {
		next := parent + "/d" + string(rune('0'+i))
		if err := f.AddDir(next, 1, 10+i); err != nil {
			t.Fatalf("AddDir(%s) failed: %v", next, err)
		}
		parent = next
	}
	if err := f.AddFile(parent+"/file.txt", 1, 30); err != nil {
		t.Fatalf("AddFile failed: %v", err)
	}
	if err := f.AddRoot("/root"); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}
	if _, err := f.Check(parent + "/file.txt"); !errors.Is(err, impl.ErrPathBudget) {
		t.Fatalf("deep path error = %v, want ErrPathBudget", err)
	}
}

func TestCheckRecordsSegmentsAndIdentity(t *testing.T) {
	f := fenceWithTree(t, defaultFenceConfig())
	snap, err := f.Check("/root/a/file.txt")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if snap.ID <= 0 || snap.Path != "/root/a/file.txt" {
		t.Fatalf("snapshot = %+v, want a positive id and the same path", snap)
	}
	if len(snap.Segments) != 3 {
		t.Fatalf("segments = %d, want 3: %+v", len(snap.Segments), snap.Segments)
	}
	if snap.Segments[0].Name != "root" || snap.Segments[0].Parent != (impl.FileIdentity{Device: 1, Inode: 0}) {
		t.Fatalf("first segment = %+v, want root below 1:0", snap.Segments[0])
	}
	if snap.Segments[2].Name != "file.txt" || snap.Segments[2].Parent != (impl.FileIdentity{Device: 1, Inode: 2}) {
		t.Fatalf("last segment = %+v, want file.txt below 1:2", snap.Segments[2])
	}
	if snap.Segments[2].Generation != 1 {
		t.Fatalf("last segment generation = %d, want 1", snap.Segments[2].Generation)
	}
	if snap.Final != (impl.FileIdentity{Device: 1, Inode: 10}) {
		t.Fatalf("final identity = %v, want 1:10", snap.Final)
	}
}

func TestCheckResolvesSymlinkToRealPath(t *testing.T) {
	f := fenceWithTree(t, defaultFenceConfig())
	snap, err := f.Check("/root/link.txt")
	if err != nil {
		t.Fatalf("Check on symlink failed: %v", err)
	}
	if snap.Path != "/root/a/file.txt" {
		t.Fatalf("snapshot path = %q, want /root/a/file.txt", snap.Path)
	}
	if snap.Final != (impl.FileIdentity{Device: 1, Inode: 10}) {
		t.Fatalf("final identity = %v, want 1:10", snap.Final)
	}
	if len(snap.Segments) != 3 || snap.Segments[2].Name != "file.txt" {
		t.Fatalf("segments = %+v, want the resolved file.txt segments", snap.Segments)
	}
}

func TestOpenWithFreshSnapshotCommits(t *testing.T) {
	f := fenceWithTree(t, defaultFenceConfig())
	snap, err := f.Check("/root/a/file.txt")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	result, err := f.Open(snap)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if result.Handle == "" || !result.Verified {
		t.Fatalf("open result = %+v, want a verified handle", result)
	}
	if result.Identity != snap.Final || result.Path != snap.Path {
		t.Fatalf("open result = %+v, want the snapshot identity and path", result)
	}
	stats := f.Stats()
	if stats.Opens != 1 || stats.ActiveHandles != 1 || stats.Aborts != 0 {
		t.Fatalf("stats = %+v, want one open and one active handle", stats)
	}
	attempts := f.Attempts()
	if len(attempts) != 1 || attempts[0].Outcome != "committed" || attempts[0].Handle != result.Handle {
		t.Fatalf("attempts = %+v, want one committed record", attempts)
	}
}

func TestOpenAfterFinalReplaceAbortsWithIdentityChange(t *testing.T) {
	f := fenceWithTree(t, defaultFenceConfig())
	snap, err := f.Check("/root/a/file.txt")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if err := f.ReplaceFile("/root/a/file.txt", 1, 77); err != nil {
		t.Fatalf("ReplaceFile failed: %v", err)
	}
	if _, err := f.Open(snap); !errors.Is(err, impl.ErrIdentityChanged) {
		t.Fatalf("open after replace error = %v, want ErrIdentityChanged", err)
	}
	stats := f.Stats()
	if stats.ActiveHandles != 0 || stats.Aborts != 1 || stats.Opens != 0 {
		t.Fatalf("stats = %+v, want one abort and no handle", stats)
	}
	attempts := f.Attempts()
	if len(attempts) != 1 || attempts[0].Outcome != "changed" || attempts[0].Handle != "" {
		t.Fatalf("attempts = %+v, want one changed record without a handle", attempts)
	}
}

func TestOpenAfterDirectoryGenerationChangeAborts(t *testing.T) {
	f := fenceWithTree(t, defaultFenceConfig())
	snap, err := f.Check("/root/a/file.txt")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if err := f.BumpGeneration("/root/a"); err != nil {
		t.Fatalf("BumpGeneration failed: %v", err)
	}
	if _, err := f.Open(snap); !errors.Is(err, impl.ErrSnapshotStale) {
		t.Fatalf("open after generation change error = %v, want ErrSnapshotStale", err)
	}
	stats := f.Stats()
	if stats.Aborts != 1 || stats.StaleSnapshots != 1 || stats.ActiveHandles != 0 {
		t.Fatalf("stats = %+v, want one stale abort", stats)
	}
	attempts := f.Attempts()
	if len(attempts) != 1 || attempts[0].Outcome != "stale" {
		t.Fatalf("attempts = %+v, want one stale record", attempts)
	}
}

func TestOpenRejectsUnknownSnapshot(t *testing.T) {
	f := fenceWithTree(t, defaultFenceConfig())
	if _, err := f.Open(impl.PathSnapshot{}); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("empty snapshot error = %v, want ErrSnapshotInvalid", err)
	}
	if _, err := f.Open(impl.PathSnapshot{ID: 999, Path: "/root/a/file.txt"}); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("foreign snapshot error = %v, want ErrSnapshotInvalid", err)
	}
	if stats := f.Stats(); stats.Opens != 0 || stats.Aborts != 0 {
		t.Fatalf("stats = %+v, want no opens and no aborts", stats)
	}
}

func TestOpenConsumesSnapshotOnce(t *testing.T) {
	f := fenceWithTree(t, defaultFenceConfig())
	snap, err := f.Check("/root/b/other.txt")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if _, err := f.Open(snap); err != nil {
		t.Fatalf("first Open failed: %v", err)
	}
	if _, err := f.Open(snap); !errors.Is(err, impl.ErrSnapshotConsumed) {
		t.Fatalf("second open error = %v, want ErrSnapshotConsumed", err)
	}
	if stats := f.Stats(); stats.Opens != 1 || stats.ActiveHandles != 1 {
		t.Fatalf("stats = %+v, want one open", stats)
	}
}

func TestOpenEnforcesVerifyBudget(t *testing.T) {
	f := fenceWithTree(t, impl.FenceConfig{MaxPathSegments: 8, MaxSnapshotEntries: 8, MaxVerifyAttempts: 3, MaxOpenHandles: 8})
	snap, err := f.Check("/root/a/file.txt")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if err := f.BumpGeneration("/root/a"); err != nil {
		t.Fatalf("BumpGeneration failed: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := f.Open(snap); !errors.Is(err, impl.ErrSnapshotStale) {
			t.Fatalf("attempt %d error = %v, want ErrSnapshotStale", i, err)
		}
	}
	if _, err := f.Open(snap); !errors.Is(err, impl.ErrVerifyBudget) {
		t.Fatalf("over-budget attempt error = %v, want ErrVerifyBudget", err)
	}
	if stats := f.Stats(); stats.Aborts != 3 {
		t.Fatalf("aborts = %d, want 3", stats.Aborts)
	}
}

func TestReleaseClosesHandle(t *testing.T) {
	f := fenceWithTree(t, defaultFenceConfig())
	snap, err := f.Check("/root/a/file.txt")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	result, err := f.Open(snap)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if err := f.Release(result.Handle); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if stats := f.Stats(); stats.ActiveHandles != 0 {
		t.Fatalf("active handles = %d, want 0", stats.ActiveHandles)
	}
	if err := f.Release(result.Handle); !errors.Is(err, impl.ErrHandleNotFound) {
		t.Fatalf("second release error = %v, want ErrHandleNotFound", err)
	}
	if err := f.Release("handle-ghost"); !errors.Is(err, impl.ErrHandleNotFound) {
		t.Fatalf("unknown release error = %v, want ErrHandleNotFound", err)
	}
}

func TestConcurrentCheckAndOpen(t *testing.T) {
	f := fenceWithTree(t, impl.FenceConfig{MaxPathSegments: 8, MaxSnapshotEntries: 8, MaxVerifyAttempts: 4, MaxOpenHandles: 32})
	const workers = 8
	var wg sync.WaitGroup
	handles := make(chan string, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap, err := f.Check("/root/a/file.txt")
			if err != nil {
				errs <- err
				return
			}
			result, err := f.Open(snap)
			if err != nil {
				errs <- err
				return
			}
			handles <- result.Handle
		}()
	}
	wg.Wait()
	close(errs)
	close(handles)
	for err := range errs {
		t.Fatalf("concurrent check/open error = %v, want nil", err)
	}
	seen := make(map[string]bool)
	for handle := range handles {
		if handle == "" || seen[handle] {
			t.Fatalf("handle %q is empty or duplicated", handle)
		}
		seen[handle] = true
	}
	if len(seen) != workers {
		t.Fatalf("handles = %d, want %d", len(seen), workers)
	}
	stats := f.Stats()
	if stats.Checks != workers || stats.Opens != workers || stats.ActiveHandles != workers || stats.Aborts != 0 {
		t.Fatalf("stats = %+v, want %d checks and opens", stats, workers)
	}
}

func TestSnapshotRestoreAndBadSnapshot(t *testing.T) {
	f := fenceWithTree(t, defaultFenceConfig())
	snap, err := f.Check("/root/a/file.txt")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if _, err := f.Open(snap); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	pending, err := f.Check("/root/b/other.txt")
	if err != nil {
		t.Fatalf("second Check failed: %v", err)
	}
	data, err := f.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want a payload", len(data), err)
	}
	restored := impl.NewToctouPathFence(defaultFenceConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != f.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), f.Stats())
	}
	result, err := restored.Open(pending)
	if err != nil {
		t.Fatalf("Open with a restored snapshot failed: %v", err)
	}
	if result.Identity != (impl.FileIdentity{Device: 1, Inode: 11}) {
		t.Fatalf("restored open identity = %v, want 1:11", result.Identity)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if stats := restored.Stats(); stats.ActiveHandles != 2 {
		t.Fatalf("active handles after bad restore = %d, want 2", stats.ActiveHandles)
	}
}

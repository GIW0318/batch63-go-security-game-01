package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-sys-09"
)

func newInstaller(maxSize, maxStaging int) *impl.AtomicFileInstaller {
	return impl.NewAtomicFileInstaller(impl.InstallConfig{
		MaxFileSize: maxSize,
		MaxStaging:  maxStaging,
		SyncBatch:   8,
	})
}

func mustDir(t *testing.T, inst *impl.AtomicFileInstaller, dir string) {
	t.Helper()
	if err := inst.AddDirectory(dir); err != nil {
		t.Fatalf("AddDirectory(%q) failed: %v", dir, err)
	}
}

func mustStage(t *testing.T, inst *impl.AtomicFileInstaller, dir string, content []byte) impl.StagingHandle {
	t.Helper()
	handle, err := inst.Stage(dir, content)
	if err != nil {
		t.Fatalf("Stage(%q) failed: %v", dir, err)
	}
	return handle
}

func mustReady(t *testing.T, inst *impl.AtomicFileInstaller, dir, owner string, mode uint32, content []byte) impl.StagingHandle {
	t.Helper()
	handle := mustStage(t, inst, dir, content)
	if err := inst.SyncStaging(handle.ID); err != nil {
		t.Fatalf("SyncStaging failed: %v", err)
	}
	if err := inst.SetOwner(handle.ID, owner); err != nil {
		t.Fatalf("SetOwner failed: %v", err)
	}
	if err := inst.SetMode(handle.ID, mode); err != nil {
		t.Fatalf("SetMode failed: %v", err)
	}
	return handle
}

func TestAddDirectoryValidatesAndRejectsDuplicates(t *testing.T) {
	inst := newInstaller(1024, 4)
	if err := inst.AddDirectory(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank directory error = %v, want ErrInvalidRequest", err)
	}
	if err := inst.AddDirectory("relative/path"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("relative directory error = %v, want ErrInvalidRequest", err)
	}
	mustDir(t, inst, "/usr/lib")
	if err := inst.AddDirectory("/usr/lib"); !errors.Is(err, impl.ErrDirectoryExists) {
		t.Fatalf("duplicate directory error = %v, want ErrDirectoryExists", err)
	}
	if _, err := inst.Stage("/missing", []byte("x")); !errors.Is(err, impl.ErrDirectoryNotFound) {
		t.Fatalf("unknown directory stage error = %v, want ErrDirectoryNotFound", err)
	}
	if audits := inst.AuditLog(); len(audits) != 0 {
		t.Fatalf("audit log = %+v, want empty", audits)
	}
	if stats := inst.Stats(); stats.Directories != 1 || stats.Staged != 0 {
		t.Fatalf("stats = %+v, want one empty directory", stats)
	}
}

func TestStageEnforcesFileSizeLimit(t *testing.T) {
	inst := newInstaller(8, 4)
	mustDir(t, inst, "/opt/app")
	handle := mustStage(t, inst, "/opt/app", []byte("12345678"))
	if handle.Size != 8 || handle.State != impl.StagingWritten || handle.Directory != "/opt/app" {
		t.Fatalf("staged handle = %+v, want eight written bytes in /opt/app", handle)
	}
	if _, err := inst.Stage("/opt/app", []byte("123456789")); !errors.Is(err, impl.ErrFileTooLarge) {
		t.Fatalf("oversized stage error = %v, want ErrFileTooLarge", err)
	}
	if stats := inst.Stats(); stats.Staged != 1 || stats.Aborted != 0 {
		t.Fatalf("stats = %+v, want one staging inode", stats)
	}
}

func TestStageEnforcesStagingCap(t *testing.T) {
	inst := newInstaller(1024, 1)
	mustDir(t, inst, "/opt/app")
	first := mustStage(t, inst, "/opt/app", []byte("one"))
	if _, err := inst.Stage("/opt/app", []byte("two")); !errors.Is(err, impl.ErrStagingBudget) {
		t.Fatalf("second stage error = %v, want ErrStagingBudget", err)
	}
	if err := inst.Abort(first.ID); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	second := mustStage(t, inst, "/opt/app", []byte("two"))
	if second.ID == "" || second.Size != 3 {
		t.Fatalf("staged after release = %+v, want three bytes", second)
	}
	if stats := inst.Stats(); stats.Staged != 1 || stats.Aborted != 1 {
		t.Fatalf("stats = %+v, want one staged and one aborted", stats)
	}
}

func TestLinkRequiresSyncedStaging(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/app")
	handle := mustStage(t, inst, "/opt/app", []byte("payload"))
	if err := inst.SetOwner(handle.ID, "root"); !errors.Is(err, impl.ErrStagingIncomplete) {
		t.Fatalf("owner before sync error = %v, want ErrStagingIncomplete", err)
	}
	if _, err := inst.Link(handle.ID, "app"); !errors.Is(err, impl.ErrStagingIncomplete) {
		t.Fatalf("link before sync error = %v, want ErrStagingIncomplete", err)
	}
	if err := inst.SyncStaging(handle.ID); err != nil {
		t.Fatalf("SyncStaging failed: %v", err)
	}
	staged, ok := inst.Staging(handle.ID)
	if !ok || staged.State != impl.StagingSynced {
		t.Fatalf("synced staging = %+v/%v, want synced", staged, ok)
	}
	if err := inst.SetOwner(handle.ID, "root"); err != nil {
		t.Fatalf("SetOwner after sync failed: %v", err)
	}
	if _, err := inst.Link(handle.ID, "app"); !errors.Is(err, impl.ErrStagingIncomplete) {
		t.Fatalf("link before mode error = %v, want ErrStagingIncomplete", err)
	}
	if err := inst.SetMode(handle.ID, 0o755); err != nil {
		t.Fatalf("SetMode failed: %v", err)
	}
	if _, err := inst.Link(handle.ID, "app"); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
}

func TestLinkRequiresValidTargetName(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/app")
	handle := mustReady(t, inst, "/opt/app", "root", 0o755, []byte("payload"))
	for _, name := range []string{"", "/", "a/b", ".", ".."} {
		if _, err := inst.Link(handle.ID, name); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("target name %q error = %v, want ErrInvalidRequest", name, err)
		}
	}
	if _, ok := inst.Lookup("/opt/app", "app"); ok {
		t.Fatal("invalid target names published an entry")
	}
	if _, err := inst.Link(handle.ID, "app"); err != nil {
		t.Fatalf("valid Link failed: %v", err)
	}
}

func TestSuccessfulInstallPublishesWholeFile(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/app")
	content := []byte{0x7f, 'E', 'L', 'F', 0x00, 0x01}
	handle := mustReady(t, inst, "/opt/app", "root", 0o4755, content)
	result, err := inst.Link(handle.ID, "app")
	if err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	if result.Name != "app" || result.Directory != "/opt/app" || result.InodeID != handle.ID {
		t.Fatalf("install result = %+v, want app in /opt/app linked to %q", result, handle.ID)
	}
	if result.Size != len(content) || result.Owner != "root" || result.Mode != 0o4755 || !result.DirSynced {
		t.Fatalf("install result = %+v, want complete attributes and synced directory", result)
	}
	entry, ok := inst.Lookup("/opt/app", "app")
	if !ok || entry.InodeID != handle.ID || entry.Owner != "root" || entry.Mode != 0o4755 {
		t.Fatalf("lookup = %+v/%v, want the linked entry", entry, ok)
	}
	if !reflect.DeepEqual(entry.Content, content) {
		t.Fatalf("published content = %v, want %v", entry.Content, content)
	}
	if _, ok := inst.Staging(handle.ID); ok {
		t.Fatal("linked staging inode is still reported as staged")
	}
	if err := inst.Abort(handle.ID); !errors.Is(err, impl.ErrStagingNotFound) {
		t.Fatalf("abort after link error = %v, want ErrStagingNotFound", err)
	}
	if stats := inst.Stats(); stats.Staged != 0 || stats.Installed != 1 || stats.Aborted != 0 {
		t.Fatalf("stats = %+v, want one installed file", stats)
	}
}

func TestExistingTargetIsNotOverwritten(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/app")
	mustDir(t, inst, "/opt/other")
	first := mustReady(t, inst, "/opt/app", "root", 0o755, []byte("original"))
	if _, err := inst.Link(first.ID, "app"); err != nil {
		t.Fatalf("first Link failed: %v", err)
	}
	second := mustReady(t, inst, "/opt/app", "root", 0o755, []byte("replacement"))
	if _, err := inst.Link(second.ID, "app"); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate target error = %v, want ErrTargetExists", err)
	}
	entry, ok := inst.Lookup("/opt/app", "app")
	if !ok || !reflect.DeepEqual(entry.Content, []byte("original")) || entry.InodeID != first.ID {
		t.Fatalf("target after failed link = %+v/%v, want the original entry", entry, ok)
	}
	third := mustReady(t, inst, "/opt/other", "root", 0o600, []byte("other"))
	if _, err := inst.Link(third.ID, "app"); err != nil {
		t.Fatalf("same name in another directory failed: %v", err)
	}
	other, ok := inst.Lookup("/opt/other", "app")
	if !ok || !reflect.DeepEqual(other.Content, []byte("other")) {
		t.Fatalf("other directory entry = %+v/%v, want the new entry", other, ok)
	}
}

func TestOwnerFailureReleasesStaging(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/app")
	handle := mustStage(t, inst, "/opt/app", []byte("payload"))
	if err := inst.SyncStaging(handle.ID); err != nil {
		t.Fatalf("SyncStaging failed: %v", err)
	}
	if err := inst.SetOwner(handle.ID, "  "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank owner error = %v, want ErrInvalidRequest", err)
	}
	if _, ok := inst.Staging(handle.ID); ok {
		t.Fatal("failed owner change left the staging inode alive")
	}
	if stats := inst.Stats(); stats.Staged != 0 || stats.Aborted != 1 {
		t.Fatalf("stats after owner failure = %+v, want no staging and one abort", stats)
	}
	if err := inst.Abort(handle.ID); !errors.Is(err, impl.ErrStagingNotFound) {
		t.Fatalf("abort after owner failure error = %v, want ErrStagingNotFound", err)
	}
	if _, ok := inst.Lookup("/opt/app", "app"); ok {
		t.Fatal("failed owner change left a visible target")
	}
	if err := inst.SetOwner("missing-staging", "root"); !errors.Is(err, impl.ErrStagingNotFound) {
		t.Fatalf("unknown owner change error = %v, want ErrStagingNotFound", err)
	}
}

func TestInvalidModeReleasesStaging(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/app")
	handle := mustStage(t, inst, "/opt/app", []byte("payload"))
	if err := inst.SyncStaging(handle.ID); err != nil {
		t.Fatalf("SyncStaging failed: %v", err)
	}
	if err := inst.SetOwner(handle.ID, "root"); err != nil {
		t.Fatalf("SetOwner failed: %v", err)
	}
	if err := inst.SetMode(handle.ID, 0o10000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidRequest", err)
	}
	if _, ok := inst.Staging(handle.ID); ok {
		t.Fatal("invalid mode left the staging inode alive")
	}
	if stats := inst.Stats(); stats.Staged != 0 || stats.Aborted != 1 {
		t.Fatalf("stats after mode failure = %+v, want no staging and one abort", stats)
	}
	if err := inst.SetMode("missing-staging", 0o755); !errors.Is(err, impl.ErrStagingNotFound) {
		t.Fatalf("unknown mode change error = %v, want ErrStagingNotFound", err)
	}
}

func TestAbortReleasesStaging(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/app")
	handle := mustStage(t, inst, "/opt/app", []byte("payload"))
	if err := inst.Abort(handle.ID); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if _, ok := inst.Staging(handle.ID); ok {
		t.Fatal("aborted staging inode is still present")
	}
	if err := inst.Abort(handle.ID); !errors.Is(err, impl.ErrStagingNotFound) {
		t.Fatalf("second abort error = %v, want ErrStagingNotFound", err)
	}
	if err := inst.SyncStaging(handle.ID); !errors.Is(err, impl.ErrStagingNotFound) {
		t.Fatalf("sync of aborted staging error = %v, want ErrStagingNotFound", err)
	}
	if stats := inst.Stats(); stats.Staged != 0 || stats.Aborted != 1 {
		t.Fatalf("stats = %+v, want one abort", stats)
	}
}

func TestSameNameDifferentDirectoriesIndependent(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/one")
	mustDir(t, inst, "/opt/two")
	first := mustReady(t, inst, "/opt/one", "root", 0o755, []byte("one"))
	second := mustReady(t, inst, "/opt/two", "app", 0o600, []byte("two"))
	firstResult, err := inst.Link(first.ID, "tool")
	if err != nil {
		t.Fatalf("first Link failed: %v", err)
	}
	secondResult, err := inst.Link(second.ID, "tool")
	if err != nil {
		t.Fatalf("second Link failed: %v", err)
	}
	if firstResult.InodeID == secondResult.InodeID {
		t.Fatalf("two directories share inode %q", firstResult.InodeID)
	}
	one, ok := inst.Lookup("/opt/one", "tool")
	if !ok || !reflect.DeepEqual(one.Content, []byte("one")) || one.Mode != 0o755 {
		t.Fatalf("first entry = %+v/%v, want mode 0755 content one", one, ok)
	}
	two, ok := inst.Lookup("/opt/two", "tool")
	if !ok || !reflect.DeepEqual(two.Content, []byte("two")) || two.Mode != 0o600 {
		t.Fatalf("second entry = %+v/%v, want mode 0600 content two", two, ok)
	}
	if stats := inst.Stats(); stats.Directories != 2 || stats.Installed != 2 {
		t.Fatalf("stats = %+v, want two directories and two installs", stats)
	}
}

func TestConcurrentLinkPublishesOnce(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/app")
	content := []byte("atomic")
	handle := mustReady(t, inst, "/opt/app", "root", 0o755, content)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := inst.Link(handle.ID, "app")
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
		case errors.Is(err, impl.ErrStagingNotFound), errors.Is(err, impl.ErrTargetExists):
		default:
			t.Fatalf("concurrent link error = %v", err)
		}
	}
	if granted != 1 {
		t.Fatalf("successful links = %d, want 1", granted)
	}
	entry, ok := inst.Lookup("/opt/app", "app")
	if !ok || !reflect.DeepEqual(entry.Content, content) {
		t.Fatalf("published entry = %+v/%v, want the full content", entry, ok)
	}
	if stats := inst.Stats(); stats.Installed != 1 || stats.Staged != 0 {
		t.Fatalf("stats after concurrent link = %+v, want one install", stats)
	}
}

func TestSnapshotRestorePreservesInstaller(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/one")
	mustDir(t, inst, "/opt/two")
	installed := mustReady(t, inst, "/opt/one", "root", 0o4755, []byte("installed"))
	if _, err := inst.Link(installed.ID, "tool"); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	ready := mustReady(t, inst, "/opt/two", "app", 0o640, []byte("ready-content"))
	written := mustStage(t, inst, "/opt/one", []byte("written-content"))
	data, err := inst.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newInstaller(1024, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != inst.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), inst.Config())
	}
	if restored.Stats() != inst.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), inst.Stats())
	}
	entry, ok := restored.Lookup("/opt/one", "tool")
	if !ok || entry.InodeID != installed.ID || !reflect.DeepEqual(entry.Content, []byte("installed")) {
		t.Fatalf("restored entry = %+v/%v, want the installed tool", entry, ok)
	}
	readyState, ok := restored.Staging(ready.ID)
	if !ok || readyState.State != impl.StagingReady {
		t.Fatalf("restored ready staging = %+v/%v, want ready", readyState, ok)
	}
	writtenState, ok := restored.Staging(written.ID)
	if !ok || writtenState.State != impl.StagingWritten {
		t.Fatalf("restored written staging = %+v/%v, want written", writtenState, ok)
	}
	if _, err := restored.Link(ready.ID, "tool2"); err != nil {
		t.Fatalf("link after restore failed: %v", err)
	}
	fresh := mustStage(t, restored, "/opt/two", []byte("fresh"))
	if fresh.ID == ready.ID || fresh.ID == written.ID || fresh.ID == installed.ID {
		t.Fatalf("fresh staging id %q reused a restored id", fresh.ID)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/app")
	handle := mustReady(t, inst, "/opt/app", "root", 0o755, []byte("payload"))
	if _, err := inst.Link(handle.ID, "app"); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	staged := mustStage(t, inst, "/opt/app", []byte("staged"))
	beforeStats := inst.Stats()
	if err := inst.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := inst.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if inst.Stats() != beforeStats {
		t.Fatalf("stats after bad restore = %+v, want %+v", inst.Stats(), beforeStats)
	}
	entry, ok := inst.Lookup("/opt/app", "app")
	if !ok || !reflect.DeepEqual(entry.Content, []byte("payload")) {
		t.Fatalf("entry after bad restore = %+v/%v, want the installed payload", entry, ok)
	}
	if state, ok := inst.Staging(staged.ID); !ok || state.State != impl.StagingWritten {
		t.Fatalf("staging after bad restore = %+v/%v, want written", state, ok)
	}
}

func TestStatsAndDirectoryEntries(t *testing.T) {
	inst := newInstaller(1024, 4)
	mustDir(t, inst, "/opt/one")
	mustDir(t, inst, "/opt/two")
	staged := mustStage(t, inst, "/opt/one", []byte("aborted"))
	ready := mustReady(t, inst, "/opt/two", "root", 0o755, []byte("installed"))
	if _, err := inst.Link(ready.ID, "tool"); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	if err := inst.Abort(staged.ID); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	stats := inst.Stats()
	if stats.Directories != 2 || stats.Staged != 0 || stats.Installed != 1 || stats.Aborted != 1 || stats.Audits != 0 {
		t.Fatalf("stats = %+v, want two directories, one install and one abort", stats)
	}
	if _, ok := inst.Lookup("/opt/one", "tool"); ok {
		t.Fatal("Lookup found an entry in the wrong directory")
	}
	if _, ok := inst.Lookup("/opt/two", "missing"); ok {
		t.Fatal("Lookup found a missing entry")
	}
	if _, ok := inst.Staging(staged.ID); ok {
		t.Fatal("aborted staging still present")
	}
	written := mustStage(t, inst, "/opt/one", []byte("waiting"))
	if state, ok := inst.Staging(written.ID); !ok || state.State != impl.StagingWritten {
		t.Fatalf("new staging = %+v/%v, want written", state, ok)
	}
	if stats := inst.Stats(); stats.Staged != 1 {
		t.Fatalf("stats with one staging = %+v, want staged 1", stats)
	}
}

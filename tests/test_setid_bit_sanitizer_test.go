package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-sys-10"
)

func newSanitizer(audit, pending int) *impl.SetidBitSanitizer {
	return impl.NewSetidBitSanitizer(impl.SanitizerConfig{
		MaxAuditEntries: audit,
		MaxPendingSets:  pending,
	})
}

func mustInode(t *testing.T, s *impl.SetidBitSanitizer, id, owner, group string, mode uint32, readOnly bool) {
	t.Helper()
	if err := s.AddInode(id, owner, group, mode, readOnly); err != nil {
		t.Fatalf("AddInode(%q) failed: %v", id, err)
	}
}

func mustInfo(t *testing.T, s *impl.SetidBitSanitizer, id string) impl.InodeInfo {
	t.Helper()
	info, ok := s.Inode(id)
	if !ok {
		t.Fatalf("Inode(%q) missing", id)
	}
	return info
}

func TestAddInodeValidatesAndRejectsDuplicates(t *testing.T) {
	s := newSanitizer(4, 2)
	if err := s.AddInode("", "alice", "staff", 0o755, false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank id error = %v, want ErrInvalidRequest", err)
	}
	if err := s.AddInode("inode-1", "", "staff", 0o755, false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank owner error = %v, want ErrInvalidRequest", err)
	}
	if err := s.AddInode("inode-1", "alice", " ", 0o755, false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank group error = %v, want ErrInvalidRequest", err)
	}
	if err := s.AddInode("inode-1", "alice", "staff", 0o10000, false); !errors.Is(err, impl.ErrInvalidMode) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidMode", err)
	}
	mustInode(t, s, "inode-1", "alice", "staff", 0o6755, false)
	if err := s.AddInode("inode-1", "bob", "staff", 0o755, false); !errors.Is(err, impl.ErrInodeExists) {
		t.Fatalf("duplicate inode error = %v, want ErrInodeExists", err)
	}
	if _, ok := s.Inode("inode-missing"); ok {
		t.Fatal("Inode reported an unknown inode as present")
	}
	info := mustInfo(t, s, "inode-1")
	if info.Owner != "alice" || info.Group != "staff" || info.Mode != 0o6755 {
		t.Fatalf("inode info = %+v, want alice/staff mode 06755", info)
	}
	if info.OwnerGeneration != 0 || info.ReadOnly || info.PendingSets != 0 {
		t.Fatalf("inode info = %+v, want fresh writable inode", info)
	}
	stats := s.Stats()
	if stats.Inodes != 1 || stats.Setuid != 1 || stats.Setgid != 1 || stats.Generations != 0 || stats.AuditEntries != 0 {
		t.Fatalf("stats = %+v, want one inode with both set-id bits", stats)
	}
}

func TestOwnerChangeClearsSetidBitsAndBumpsGeneration(t *testing.T) {
	s := newSanitizer(4, 2)
	mustInode(t, s, "inode-1", "alice", "staff", 0o6755, false)
	change, err := s.ChangeOwner("inode-1", "bob", 0)
	if err != nil {
		t.Fatalf("ChangeOwner failed: %v", err)
	}
	if change.Before != 0o6755 || change.After != 0o0755 {
		t.Fatalf("mode change = %+v, want 06755 -> 00755", change)
	}
	if !change.ClearedSetuid || !change.ClearedSetgid || change.Generation != 1 {
		t.Fatalf("mode change flags = %+v, want both bits cleared at generation 1", change)
	}
	info := mustInfo(t, s, "inode-1")
	if info.Owner != "bob" || info.Mode != 0o0755 || info.OwnerGeneration != 1 {
		t.Fatalf("inode after owner change = %+v, want bob mode 00755 generation 1", info)
	}
	if stats := s.Stats(); stats.Generations != 1 || stats.Setuid != 0 || stats.Setgid != 0 {
		t.Fatalf("stats = %+v, want one generation and no set-id bits", stats)
	}
	same, err := s.ChangeOwner("inode-1", "bob", 1)
	if err != nil {
		t.Fatalf("same owner change failed: %v", err)
	}
	if same.After != 0o0755 || same.Generation != 1 {
		t.Fatalf("same owner change = %+v, want no generation advance", same)
	}
	if err := s.AddInode("inode-2", "carol", "staff", 0o755, false); err != nil {
		t.Fatalf("AddInode failed: %v", err)
	}
	if _, err := s.ChangeOwner("inode-2", "   ", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank owner error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.ChangeOwner("inode-missing", "bob", 0); !errors.Is(err, impl.ErrInodeNotFound) {
		t.Fatalf("unknown inode error = %v, want ErrInodeNotFound", err)
	}
}

func TestGroupChangeClearsSetidBitsAndBumpsGeneration(t *testing.T) {
	s := newSanitizer(4, 2)
	mustInode(t, s, "inode-1", "alice", "staff", 0o7755, false)
	change, err := s.ChangeGroup("inode-1", "wheel", 0)
	if err != nil {
		t.Fatalf("ChangeGroup failed: %v", err)
	}
	if change.After != 0o1755 || !change.ClearedSetuid || !change.ClearedSetgid || change.Generation != 1 {
		t.Fatalf("group change = %+v, want both bits cleared at generation 1", change)
	}
	info := mustInfo(t, s, "inode-1")
	if info.Group != "wheel" || info.Owner != "alice" || info.Mode != 0o1755 || info.OwnerGeneration != 1 {
		t.Fatalf("inode after group change = %+v, want wheel mode 01755 generation 1", info)
	}
	if _, err := s.ChangeGroup("inode-1", "wheel", 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale group change error = %v, want ErrStaleGeneration", err)
	}
	if _, err := s.ChangeGroup("inode-missing", "wheel", 0); !errors.Is(err, impl.ErrInodeNotFound) {
		t.Fatalf("unknown inode group change error = %v, want ErrInodeNotFound", err)
	}
}

func TestStaleGenerationRejected(t *testing.T) {
	s := newSanitizer(4, 2)
	mustInode(t, s, "inode-1", "alice", "staff", 0o6755, false)
	if _, err := s.ChangeOwner("inode-1", "bob", 3); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale owner change error = %v, want ErrStaleGeneration", err)
	}
	if _, err := s.ChangeGroup("inode-1", "wheel", 3); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale group change error = %v, want ErrStaleGeneration", err)
	}
	if _, err := s.Write("inode-1", false, 3); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale write error = %v, want ErrStaleGeneration", err)
	}
	if _, err := s.RequestSetuid("inode-1", 3); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale setuid request error = %v, want ErrStaleGeneration", err)
	}
	info := mustInfo(t, s, "inode-1")
	if info.Mode != 0o6755 || info.OwnerGeneration != 0 || info.PendingSets != 0 {
		t.Fatalf("stale operations changed inode to %+v", info)
	}
}

func TestNonPrivilegedWriteClearsSetuidOnly(t *testing.T) {
	s := newSanitizer(4, 2)
	mustInode(t, s, "inode-1", "alice", "staff", 0o6755, false)
	change, err := s.Write("inode-1", false, 0)
	if err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	if change.After != 0o2755 {
		t.Fatalf("mode after write = %o, want 02755", change.After)
	}
	if !change.ClearedSetuid || change.ClearedSetgid {
		t.Fatalf("cleared flags = %+v, want only setuid cleared", change)
	}
	info := mustInfo(t, s, "inode-1")
	if info.Mode != 0o2755 || info.OwnerGeneration != 0 {
		t.Fatalf("inode after write = %+v, want mode 02755 generation 0", info)
	}
	second, err := s.Write("inode-1", false, 0)
	if err != nil {
		t.Fatalf("second write failed: %v", err)
	}
	if second.After != 0o2755 || second.ClearedSetuid {
		t.Fatalf("second write = %+v, want no further change", second)
	}
	if stats := s.Stats(); stats.Setuid != 0 || stats.Setgid != 1 {
		t.Fatalf("stats = %+v, want only setgid remaining", stats)
	}
}

func TestPrivilegedWritePreservesSetidBits(t *testing.T) {
	s := newSanitizer(4, 2)
	mustInode(t, s, "inode-1", "alice", "staff", 0o6755, false)
	change, err := s.Write("inode-1", true, 0)
	if err != nil {
		t.Fatalf("privileged Write failed: %v", err)
	}
	if change.Before != 0o6755 || change.After != 0o6755 {
		t.Fatalf("privileged write = %+v, want unchanged mode", change)
	}
	if change.ClearedSetuid || change.ClearedSetgid || change.Generation != 0 {
		t.Fatalf("privileged write flags = %+v, want no clearing", change)
	}
	info := mustInfo(t, s, "inode-1")
	if info.Mode != 0o6755 || info.OwnerGeneration != 0 {
		t.Fatalf("inode after privileged write = %+v, want mode 06755", info)
	}
	if _, err := s.Write("inode-missing", true, 0); !errors.Is(err, impl.ErrInodeNotFound) {
		t.Fatalf("unknown write error = %v, want ErrInodeNotFound", err)
	}
}

func TestRequestSetuidRejectsStaleAndReadOnly(t *testing.T) {
	s := newSanitizer(4, 2)
	mustInode(t, s, "inode-ro", "alice", "staff", 0o755, true)
	if _, err := s.RequestSetuid("inode-ro", 0); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("read-only setuid request error = %v, want ErrReadOnly", err)
	}
	if _, err := s.RequestSetgid("inode-ro", 0); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("read-only setgid request error = %v, want ErrReadOnly", err)
	}
	mustInode(t, s, "inode-toggle", "alice", "staff", 0o755, false)
	if err := s.SetReadOnly("inode-toggle", true); err != nil {
		t.Fatalf("SetReadOnly true failed: %v", err)
	}
	if info := mustInfo(t, s, "inode-toggle"); !info.ReadOnly {
		t.Fatalf("inode after read-only switch = %+v, want read-only", info)
	}
	if _, err := s.RequestSetuid("inode-toggle", 0); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("request on switched inode error = %v, want ErrReadOnly", err)
	}
	if err := s.SetReadOnly("inode-toggle", false); err != nil {
		t.Fatalf("SetReadOnly false failed: %v", err)
	}
	if _, err := s.RequestSetgid("inode-toggle", 0); err != nil {
		t.Fatalf("request after writable switch failed: %v", err)
	}
	if dropped := s.CancelPending("inode-toggle"); dropped != 1 {
		t.Fatalf("CancelPending = %d, want 1", dropped)
	}
	if err := s.SetReadOnly("inode-missing", true); !errors.Is(err, impl.ErrInodeNotFound) {
		t.Fatalf("unknown read-only switch error = %v, want ErrInodeNotFound", err)
	}
	mustInode(t, s, "inode-1", "alice", "staff", 0o755, false)
	token, err := s.RequestSetuid("inode-1", 0)
	if err != nil {
		t.Fatalf("RequestSetuid failed: %v", err)
	}
	if token <= 0 {
		t.Fatalf("request token = %d, want positive", token)
	}
	info := mustInfo(t, s, "inode-1")
	if info.PendingSets != 1 || info.Mode != 0o755 {
		t.Fatalf("inode after request = %+v, want one pending request and unchanged mode", info)
	}
	if _, err := s.RequestSetuid("inode-1", 5); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale request error = %v, want ErrStaleGeneration", err)
	}
	if _, err := s.RequestSetgid("inode-missing", 0); !errors.Is(err, impl.ErrInodeNotFound) {
		t.Fatalf("unknown request error = %v, want ErrInodeNotFound", err)
	}
	if stats := s.Stats(); stats.PendingSets != 1 {
		t.Fatalf("stats = %+v, want one pending set", stats)
	}
}

func TestApplyPendingSetsBits(t *testing.T) {
	s := newSanitizer(4, 2)
	mustInode(t, s, "inode-1", "alice", "staff", 0o0755, false)
	if _, err := s.RequestSetuid("inode-1", 0); err != nil {
		t.Fatalf("RequestSetuid failed: %v", err)
	}
	if _, err := s.RequestSetgid("inode-1", 0); err != nil {
		t.Fatalf("RequestSetgid failed: %v", err)
	}
	change, err := s.ApplyPending("inode-1")
	if err != nil {
		t.Fatalf("ApplyPending failed: %v", err)
	}
	if change.Before != 0o0755 || change.After != 0o6755 || change.Generation != 0 {
		t.Fatalf("apply change = %+v, want 00755 -> 06755", change)
	}
	info := mustInfo(t, s, "inode-1")
	if info.Mode != 0o6755 || info.PendingSets != 0 {
		t.Fatalf("inode after apply = %+v, want mode 06755 with no pending requests", info)
	}
	again, err := s.ApplyPending("inode-1")
	if err != nil {
		t.Fatalf("second ApplyPending failed: %v", err)
	}
	if again.After != 0o6755 {
		t.Fatalf("second apply changed mode to %o", again.After)
	}
	if _, err := s.ApplyPending("inode-missing"); !errors.Is(err, impl.ErrInodeNotFound) {
		t.Fatalf("unknown apply error = %v, want ErrInodeNotFound", err)
	}
	if stats := s.Stats(); stats.Setuid != 1 || stats.Setgid != 1 || stats.PendingSets != 0 {
		t.Fatalf("stats = %+v, want both bits set and no pending requests", stats)
	}
}

func TestPendingBudgetCapsRequests(t *testing.T) {
	s := newSanitizer(4, 1)
	mustInode(t, s, "inode-1", "alice", "staff", 0o755, false)
	if _, err := s.RequestSetuid("inode-1", 0); err != nil {
		t.Fatalf("first request failed: %v", err)
	}
	if _, err := s.RequestSetgid("inode-1", 0); !errors.Is(err, impl.ErrPendingBudget) {
		t.Fatalf("second request error = %v, want ErrPendingBudget", err)
	}
	info := mustInfo(t, s, "inode-1")
	if info.PendingSets != 1 || info.Mode != 0o755 {
		t.Fatalf("inode at pending budget = %+v, want one pending request", info)
	}
	if dropped := s.CancelPending("inode-1"); dropped != 1 {
		t.Fatalf("CancelPending = %d, want 1", dropped)
	}
	if info := mustInfo(t, s, "inode-1"); info.PendingSets != 0 {
		t.Fatalf("inode after cancel = %+v, want no pending requests", info)
	}
	if _, err := s.RequestSetgid("inode-1", 0); err != nil {
		t.Fatalf("request after cancel failed: %v", err)
	}
}

func TestCancelPendingDropsRequests(t *testing.T) {
	s := newSanitizer(4, 4)
	mustInode(t, s, "inode-1", "alice", "staff", 0o755, false)
	if _, err := s.RequestSetuid("inode-1", 0); err != nil {
		t.Fatalf("RequestSetuid failed: %v", err)
	}
	if _, err := s.RequestSetgid("inode-1", 0); err != nil {
		t.Fatalf("RequestSetgid failed: %v", err)
	}
	if dropped := s.CancelPending("inode-1"); dropped != 2 {
		t.Fatalf("CancelPending = %d, want 2", dropped)
	}
	if dropped := s.CancelPending("inode-1"); dropped != 0 {
		t.Fatalf("second CancelPending = %d, want 0", dropped)
	}
	change, err := s.ApplyPending("inode-1")
	if err != nil {
		t.Fatalf("ApplyPending failed: %v", err)
	}
	if change.After != 0o755 || change.Before != 0o755 {
		t.Fatalf("apply after cancel = %+v, want unchanged mode", change)
	}
	if info := mustInfo(t, s, "inode-1"); info.Mode != 0o755 || info.PendingSets != 0 {
		t.Fatalf("inode after cancel = %+v, want mode 00755", info)
	}
}

func TestOwnerChangeInvalidatesPendingRequests(t *testing.T) {
	s := newSanitizer(4, 4)
	mustInode(t, s, "inode-1", "alice", "staff", 0o6755, false)
	if _, err := s.RequestSetuid("inode-1", 0); err != nil {
		t.Fatalf("RequestSetuid failed: %v", err)
	}
	ownerChange, err := s.ChangeOwner("inode-1", "bob", 0)
	if err != nil {
		t.Fatalf("ChangeOwner failed: %v", err)
	}
	if ownerChange.After != 0o0755 || ownerChange.Generation != 1 {
		t.Fatalf("owner change = %+v, want cleared mode at generation 1", ownerChange)
	}
	change, err := s.ApplyPending("inode-1")
	if err != nil {
		t.Fatalf("ApplyPending failed: %v", err)
	}
	if change.After != 0o0755 {
		t.Fatalf("stale pending request changed mode to %o, want 00755", change.After)
	}
	info := mustInfo(t, s, "inode-1")
	if info.Mode != 0o0755 || info.PendingSets != 0 || info.OwnerGeneration != 1 {
		t.Fatalf("inode after stale apply = %+v, want mode 00755 generation 1", info)
	}
}

func TestConcurrentOwnerChangeOnlyOneWins(t *testing.T) {
	s := newSanitizer(8, 4)
	mustInode(t, s, "inode-1", "alice", "staff", 0o6755, false)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.ChangeOwner("inode-1", "bob", 0)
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
		case errors.Is(err, impl.ErrStaleGeneration):
		default:
			t.Fatalf("concurrent owner change error = %v", err)
		}
	}
	if granted != 1 {
		t.Fatalf("successful owner changes = %d, want 1", granted)
	}
	info := mustInfo(t, s, "inode-1")
	if info.Owner != "bob" || info.OwnerGeneration != 1 || info.Mode != 0o0755 {
		t.Fatalf("inode after concurrent change = %+v, want bob generation 1 mode 00755", info)
	}
	if stats := s.Stats(); stats.Generations != 1 {
		t.Fatalf("stats = %+v, want one generation", stats)
	}
}

func TestSnapshotRestorePreservesInodes(t *testing.T) {
	s := newSanitizer(4, 4)
	mustInode(t, s, "inode-1", "alice", "staff", 0o6755, false)
	if _, err := s.ChangeOwner("inode-1", "bob", 0); err != nil {
		t.Fatalf("ChangeOwner failed: %v", err)
	}
	if _, err := s.RequestSetgid("inode-1", 1); err != nil {
		t.Fatalf("RequestSetgid failed: %v", err)
	}
	mustInode(t, s, "inode-2", "carol", "wheel", 0o755, true)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSanitizer(4, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), s.Config())
	}
	if restored.Stats() != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
	if got, want := mustInfo(t, restored, "inode-1"), mustInfo(t, s, "inode-1"); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored inode = %+v, want %+v", got, want)
	}
	if got, want := mustInfo(t, restored, "inode-2"), mustInfo(t, s, "inode-2"); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored read-only inode = %+v, want %+v", got, want)
	}
	change, err := restored.ApplyPending("inode-1")
	if err != nil {
		t.Fatalf("ApplyPending after restore failed: %v", err)
	}
	if change.After != 0o2755 {
		t.Fatalf("apply after restore = %o, want 02755", change.After)
	}
	if _, err := restored.RequestSetuid("inode-1", 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale request after restore error = %v, want ErrStaleGeneration", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	s := newSanitizer(4, 4)
	mustInode(t, s, "inode-1", "alice", "staff", 0o6755, false)
	if _, err := s.RequestSetuid("inode-1", 0); err != nil {
		t.Fatalf("RequestSetuid failed: %v", err)
	}
	beforeStats := s.Stats()
	beforeInfo := mustInfo(t, s, "inode-1")
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if s.Stats() != beforeStats {
		t.Fatalf("stats after bad restore = %+v, want %+v", s.Stats(), beforeStats)
	}
	if after := mustInfo(t, s, "inode-1"); !reflect.DeepEqual(after, beforeInfo) {
		t.Fatalf("inode after bad restore = %+v, want %+v", after, beforeInfo)
	}
}

func TestStatsAndAuditCap(t *testing.T) {
	s := newSanitizer(2, 4)
	mustInode(t, s, "inode-1", "alice", "staff", 0o6755, false)
	owners := []string{"bob", "carol", "dave", "erin", "frank"}
	for i, owner := range owners {
		if _, err := s.ChangeOwner("inode-1", owner, i); err != nil {
			t.Fatalf("ChangeOwner(%q) failed: %v", owner, err)
		}
	}
	if _, err := s.ChangeGroup("inode-1", "wheel", 5); err != nil {
		t.Fatalf("ChangeGroup failed: %v", err)
	}
	stats := s.Stats()
	if stats.Inodes != 1 || stats.Setuid != 0 || stats.Setgid != 0 || stats.Generations != 6 {
		t.Fatalf("stats = %+v, want one inode, six generations and no set-id bits", stats)
	}
	if stats.AuditEntries != 2 {
		t.Fatalf("audit entries = %d, want the audit field capped at 2", stats.AuditEntries)
	}
	audit := s.Audit("inode-1")
	if len(audit) != 2 {
		t.Fatalf("audit = %+v, want two entries", audit)
	}
	for _, entry := range audit {
		if entry == "" {
			t.Fatal("audit contains an empty entry")
		}
	}
	info := mustInfo(t, s, "inode-1")
	if info.Owner != "frank" || info.Group != "wheel" || info.Mode != 0o0755 || info.OwnerGeneration != 6 {
		t.Fatalf("final inode = %+v, want frank/wheel mode 00755 generation 6", info)
	}
}

package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-sys-03"
)

func newPipeAuthorizer(defaultPages, hardPages, quota, maxPipes int) *impl.PipePageBudgetAuthorizer {
	return impl.NewPipePageBudgetAuthorizer(impl.PipeBudgetConfig{
		DefaultPages: defaultPages,
		HardPages:    hardPages,
		PerUserQuota: quota,
		MaxPipes:     maxPipes,
	})
}

func mustOpenPipe(t *testing.T, a *impl.PipePageBudgetAuthorizer, pipeID, ownerID string) impl.PipeInfo {
	t.Helper()
	info, err := a.Open(pipeID, ownerID)
	if err != nil {
		t.Fatalf("Open(%q, %q) failed: %v", pipeID, ownerID, err)
	}
	return info
}

func TestOpenAssignsDefaultLimitAndQuota(t *testing.T) {
	a := newPipeAuthorizer(2, 8, 10, 4)
	info := mustOpenPipe(t, a, "pipe-1", "alice")
	if info.PipeID != "pipe-1" || info.OwnerID != "alice" {
		t.Fatalf("pipe info = %+v, want pipe-1 owned by alice", info)
	}
	if info.PageLimit != 2 || info.Buffered != 0 || info.ReaderClosed || info.WriterClosed {
		t.Fatalf("pipe info = %+v, want default limit 2 and both ends open", info)
	}
	quota, ok := a.Quota("alice")
	if !ok || quota.UsedPages != 2 || quota.LimitPages != 10 || quota.Overage != 0 {
		t.Fatalf("quota = %+v/%v, want 2/10 without overage", quota, ok)
	}
	stats := a.Stats()
	if stats.Pipes != 1 || stats.Used != 2 || stats.Rejected != 0 || stats.Released != 0 {
		t.Fatalf("stats = %+v, want one pipe using two pages", stats)
	}
	if cfg := a.Config(); cfg.DefaultPages != 2 || cfg.HardPages != 8 || cfg.PerUserQuota != 10 || cfg.MaxPipes != 4 {
		t.Fatalf("Config() = %+v, want the construction bounds", cfg)
	}
}

func TestOpenRejectsInvalidInputAndDuplicate(t *testing.T) {
	a := newPipeAuthorizer(2, 8, 10, 4)
	if _, err := a.Open(" ", "alice"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank pipe error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Open("pipe-1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank owner error = %v, want ErrInvalidRequest", err)
	}
	mustOpenPipe(t, a, "pipe-1", "alice")
	if _, err := a.Open("pipe-1", "bob"); !errors.Is(err, impl.ErrPipeExists) {
		t.Fatalf("duplicate pipe error = %v, want ErrPipeExists", err)
	}
	if _, ok := a.Quota("nobody"); ok {
		t.Fatal("unknown user reported a quota")
	}
}

func TestOpenEnforcesPipeLimitAndQuota(t *testing.T) {
	a := newPipeAuthorizer(4, 8, 6, 1)
	mustOpenPipe(t, a, "pipe-1", "alice")
	if _, err := a.Open("pipe-2", "alice"); !errors.Is(err, impl.ErrPipeLimit) {
		t.Fatalf("second pipe error = %v, want ErrPipeLimit", err)
	}
	stats := a.Stats()
	if stats.Pipes != 1 || stats.Used != 4 {
		t.Fatalf("stats after rejected open = %+v, want one pipe using four pages", stats)
	}
	other := newPipeAuthorizer(4, 8, 6, 2)
	mustOpenPipe(t, other, "pipe-1", "alice")
	if _, err := other.Open("pipe-2", "alice"); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("quota rejection error = %v, want ErrQuotaExceeded", err)
	}
	if quota, ok := other.Quota("alice"); !ok || quota.UsedPages != 4 {
		t.Fatalf("quota after rejection = %+v/%v, want four pages", quota, ok)
	}
}

func TestExpandWithinLimits(t *testing.T) {
	a := newPipeAuthorizer(2, 8, 10, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	info, err := a.RequestPages(impl.PageRequest{PipeID: "pipe-1", UserID: "alice", TargetPages: 6})
	if err != nil {
		t.Fatalf("expansion failed: %v", err)
	}
	if info.PageLimit != 6 || info.Buffered != 0 {
		t.Fatalf("expanded info = %+v, want limit 6", info)
	}
	quota, ok := a.Quota("alice")
	if !ok || quota.UsedPages != 6 || quota.Overage != 0 {
		t.Fatalf("quota after expansion = %+v/%v, want six used pages", quota, ok)
	}
}

func TestExpandRejectsAboveHardLimit(t *testing.T) {
	a := newPipeAuthorizer(2, 8, 20, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	if _, err := a.RequestPages(impl.PageRequest{PipeID: "pipe-1", UserID: "alice", TargetPages: 9}); !errors.Is(err, impl.ErrHardLimitExceeded) {
		t.Fatalf("over hard limit error = %v, want ErrHardLimitExceeded", err)
	}
	info, ok := a.Lookup("pipe-1")
	if !ok || info.PageLimit != 2 {
		t.Fatalf("pipe after hard limit rejection = %+v/%v, want limit 2", info, ok)
	}
	if quota, _ := a.Quota("alice"); quota.UsedPages != 2 {
		t.Fatalf("quota after hard limit rejection = %+v, want two pages", quota)
	}
}

func TestExpandRejectsAboveUserQuota(t *testing.T) {
	a := newPipeAuthorizer(2, 8, 5, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	if _, err := a.RequestPages(impl.PageRequest{PipeID: "pipe-1", UserID: "alice", TargetPages: 6}); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("over quota error = %v, want ErrQuotaExceeded", err)
	}
	info, ok := a.Lookup("pipe-1")
	if !ok || info.PageLimit != 2 {
		t.Fatalf("pipe after quota rejection = %+v/%v, want limit 2", info, ok)
	}
	if quota, _ := a.Quota("alice"); quota.UsedPages != 2 {
		t.Fatalf("quota after rejection = %+v, want two pages", quota)
	}
}

func TestExpandRejectsNonOwner(t *testing.T) {
	a := newPipeAuthorizer(2, 8, 10, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	if _, err := a.RequestPages(impl.PageRequest{PipeID: "pipe-1", UserID: "bob", TargetPages: 4}); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("non owner expansion error = %v, want ErrNotOwner", err)
	}
	if _, err := a.RequestPages(impl.PageRequest{PipeID: "pipe-missing", UserID: "alice", TargetPages: 4}); !errors.Is(err, impl.ErrPipeNotFound) {
		t.Fatalf("unknown pipe request error = %v, want ErrPipeNotFound", err)
	}
	if quota, _ := a.Quota("alice"); quota.UsedPages != 2 {
		t.Fatalf("quota after non owner rejection = %+v, want two pages", quota)
	}
}

func TestShrinkRejectsWhenBufferedAboveTarget(t *testing.T) {
	a := newPipeAuthorizer(4, 8, 10, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	if n, err := a.Write("pipe-1", 3); err != nil || n != 3 {
		t.Fatalf("Write = %d/%v, want 3/nil", n, err)
	}
	if _, err := a.RequestPages(impl.PageRequest{PipeID: "pipe-1", UserID: "alice", TargetPages: 2}); !errors.Is(err, impl.ErrDataAboveTarget) {
		t.Fatalf("shrink over buffered data error = %v, want ErrDataAboveTarget", err)
	}
	info, ok := a.Lookup("pipe-1")
	if !ok || info.PageLimit != 4 || info.Buffered != 3 {
		t.Fatalf("pipe after rejected shrink = %+v/%v, want limit 4 buffered 3", info, ok)
	}
	if quota, _ := a.Quota("alice"); quota.UsedPages != 4 {
		t.Fatalf("quota after rejected shrink = %+v, want four pages", quota)
	}
}

func TestShrinkReleasesQuota(t *testing.T) {
	a := newPipeAuthorizer(4, 8, 10, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	if n, err := a.Write("pipe-1", 2); err != nil || n != 2 {
		t.Fatalf("Write = %d/%v, want 2/nil", n, err)
	}
	if n, err := a.Read("pipe-1", 2); err != nil || n != 2 {
		t.Fatalf("Read = %d/%v, want 2/nil", n, err)
	}
	info, err := a.RequestPages(impl.PageRequest{PipeID: "pipe-1", UserID: "alice", TargetPages: 2})
	if err != nil {
		t.Fatalf("shrink failed: %v", err)
	}
	if info.PageLimit != 2 || info.Buffered != 0 {
		t.Fatalf("shrunk info = %+v, want limit 2 and empty buffer", info)
	}
	if quota, _ := a.Quota("alice"); quota.UsedPages != 2 {
		t.Fatalf("quota after shrink = %+v, want two pages", quota)
	}
}

func TestWriteCapsAtPageLimit(t *testing.T) {
	a := newPipeAuthorizer(2, 8, 10, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	if n, err := a.Write("pipe-1", 3); n != 2 || !errors.Is(err, impl.ErrPipeFull) {
		t.Fatalf("Write over limit = %d/%v, want 2/ErrPipeFull", n, err)
	}
	info, ok := a.Lookup("pipe-1")
	if !ok || info.Buffered != 2 {
		t.Fatalf("pipe after capped write = %+v/%v, want buffered 2", info, ok)
	}
	if n, err := a.Write("pipe-1", 1); n != 0 || !errors.Is(err, impl.ErrPipeFull) {
		t.Fatalf("Write on full pipe = %d/%v, want 0/ErrPipeFull", n, err)
	}
	if _, err := a.Write("pipe-missing", 1); !errors.Is(err, impl.ErrPipeNotFound) {
		t.Fatalf("unknown pipe write error = %v, want ErrPipeNotFound", err)
	}
	if _, err := a.Write("pipe-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero page write error = %v, want ErrInvalidRequest", err)
	}
}

func TestReadReturnsBufferedPages(t *testing.T) {
	a := newPipeAuthorizer(4, 8, 10, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	if n, err := a.Write("pipe-1", 4); err != nil || n != 4 {
		t.Fatalf("Write = %d/%v, want 4/nil", n, err)
	}
	if n, err := a.Read("pipe-1", 1); err != nil || n != 1 {
		t.Fatalf("Read one = %d/%v, want 1/nil", n, err)
	}
	if n, err := a.Read("pipe-1", 5); err != nil || n != 3 {
		t.Fatalf("Read rest = %d/%v, want 3/nil", n, err)
	}
	if n, err := a.Read("pipe-1", 1); err != nil || n != 0 {
		t.Fatalf("Read empty = %d/%v, want 0/nil", n, err)
	}
	if _, err := a.Read("pipe-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero page read error = %v, want ErrInvalidRequest", err)
	}
	if info, _ := a.Lookup("pipe-1"); info.Buffered != 0 || info.PageLimit != 4 {
		t.Fatalf("pipe after reads = %+v, want empty buffer and limit 4", info)
	}
}

func TestCloseEndsReleasesPipeAndQuota(t *testing.T) {
	a := newPipeAuthorizer(3, 8, 10, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	if err := a.CloseEnd("pipe-1", impl.PipeReadEnd); err != nil {
		t.Fatalf("closing read end failed: %v", err)
	}
	if err := a.CloseEnd("pipe-1", impl.PipeReadEnd); err != nil {
		t.Fatalf("closing read end twice failed: %v", err)
	}
	info, ok := a.Lookup("pipe-1")
	if !ok || !info.ReaderClosed || info.WriterClosed {
		t.Fatalf("pipe after closing read end = %+v/%v, want reader closed only", info, ok)
	}
	if err := a.CloseEnd("pipe-1", impl.PipeWriteEnd); err != nil {
		t.Fatalf("closing write end failed: %v", err)
	}
	if _, ok := a.Lookup("pipe-1"); ok {
		t.Fatal("pipe still live after both ends were closed")
	}
	if quota, _ := a.Quota("alice"); quota.UsedPages != 0 {
		t.Fatalf("quota after release = %+v, want zero pages", quota)
	}
	stats := a.Stats()
	if stats.Pipes != 0 || stats.Used != 0 || stats.Released != 1 {
		t.Fatalf("stats after release = %+v, want one release and no used pages", stats)
	}
	if err := a.CloseEnd("pipe-missing", impl.PipeReadEnd); !errors.Is(err, impl.ErrPipeNotFound) {
		t.Fatalf("unknown pipe close error = %v, want ErrPipeNotFound", err)
	}
}

func TestConcurrentWritesNeverExceedLimit(t *testing.T) {
	a := newPipeAuthorizer(4, 8, 20, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	const workers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	full := 0
	other := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := a.Write("pipe-1", 1)
			mu.Lock()
			defer mu.Unlock()
			accepted += n
			switch {
			case err == nil:
			case errors.Is(err, impl.ErrPipeFull):
				full++
			default:
				other++
			}
		}()
	}
	wg.Wait()
	if other != 0 {
		t.Fatalf("unexpected concurrent write errors = %d", other)
	}
	if accepted != 4 || full != workers-4 {
		t.Fatalf("accepted=%d full=%d, want 4 and %d", accepted, full, workers-4)
	}
	info, ok := a.Lookup("pipe-1")
	if !ok || info.Buffered != 4 || info.PageLimit != 4 {
		t.Fatalf("pipe after concurrent writes = %+v/%v, want buffered 4", info, ok)
	}
}

func TestSnapshotRestorePreservesLimitsAndQuota(t *testing.T) {
	a := newPipeAuthorizer(2, 8, 10, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	if _, err := a.RequestPages(impl.PageRequest{PipeID: "pipe-1", UserID: "alice", TargetPages: 6}); err != nil {
		t.Fatalf("expansion failed: %v", err)
	}
	if n, err := a.Write("pipe-1", 3); err != nil || n != 3 {
		t.Fatalf("Write = %d/%v, want 3/nil", n, err)
	}
	if err := a.CloseEnd("pipe-1", impl.PipeReadEnd); err != nil {
		t.Fatalf("closing read end failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPipeAuthorizer(2, 8, 10, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, ok := restored.Lookup("pipe-1")
	if !ok || info.PageLimit != 6 || info.Buffered != 3 || !info.ReaderClosed || info.WriterClosed {
		t.Fatalf("restored pipe = %+v/%v, want limit 6 buffered 3 with only reader closed", info, ok)
	}
	if quota, _ := restored.Quota("alice"); quota.UsedPages != 6 {
		t.Fatalf("restored quota = %+v, want six pages", quota)
	}
	shrunk, err := restored.RequestPages(impl.PageRequest{PipeID: "pipe-1", UserID: "alice", TargetPages: 4})
	if err != nil || shrunk.PageLimit != 4 {
		t.Fatalf("shrink after restore = %+v/%v, want limit 4", shrunk, err)
	}
	if quota, _ := restored.Quota("alice"); quota.UsedPages != 4 {
		t.Fatalf("quota after restored shrink = %+v, want four pages", quota)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newPipeAuthorizer(2, 8, 10, 4)
	mustOpenPipe(t, a, "pipe-1", "alice")
	if _, err := a.RequestPages(impl.PageRequest{PipeID: "pipe-1", UserID: "alice", TargetPages: 6}); err != nil {
		t.Fatalf("expansion failed: %v", err)
	}
	if n, err := a.Write("pipe-1", 2); err != nil || n != 2 {
		t.Fatalf("Write = %d/%v, want 2/nil", n, err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := a.Lookup("pipe-1")
	if !ok || info.PageLimit != 6 || info.Buffered != 2 {
		t.Fatalf("pipe after bad restore = %+v/%v, want limit 6 buffered 2", info, ok)
	}
	if n, err := a.Write("pipe-1", 1); err != nil || n != 1 {
		t.Fatalf("write after bad restore = %d/%v, want 1/nil", n, err)
	}
	if quota, _ := a.Quota("alice"); quota.UsedPages != 6 {
		t.Fatalf("quota after bad restore = %+v, want six pages", quota)
	}
}

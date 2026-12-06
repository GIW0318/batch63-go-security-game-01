package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-sys-02"
)

func sysvipcPerm(read, write bool) impl.SysvipcPerm {
	return impl.SysvipcPerm{Read: read, Write: write}
}

func sysvipcReadAll() impl.SysvipcMode {
	return impl.SysvipcMode{
		Owner: sysvipcPerm(true, true),
		Group: sysvipcPerm(true, true),
		Other: sysvipcPerm(true, true),
	}
}

func newSysvipcGuard(maxKeys, maxObjects, maxAttachments int) *impl.SysvipcKeyReuseGuard {
	return impl.NewSysvipcKeyReuseGuard(impl.SysvipcConfig{
		MaxKeys:                 maxKeys,
		MaxObjectsPerKey:        maxObjects,
		MaxAttachmentsPerObject: maxAttachments,
	})
}

func mustSysvipcObject(t *testing.T, g *impl.SysvipcKeyReuseGuard, key int, owner, group string, mode impl.SysvipcMode) impl.SysvipcObject {
	t.Helper()
	obj, err := g.Create(key, owner, group, mode)
	if err != nil {
		t.Fatalf("Create(%d, %q) failed: %v", key, owner, err)
	}
	return obj
}

func mustSysvipcAttachment(t *testing.T, g *impl.SysvipcKeyReuseGuard, key, generation int, peer, group string) impl.SysvipcAttachment {
	t.Helper()
	att, err := g.Attach(key, generation, peer, group)
	if err != nil {
		t.Fatalf("Attach(%d, %d, %q) failed: %v", key, generation, peer, err)
	}
	return att
}

func TestCreateReturnsFirstGeneration(t *testing.T) {
	g := newSysvipcGuard(8, 4, 4)
	mode := sysvipcReadAll()
	obj := mustSysvipcObject(t, g, 1, "alice", "grp", mode)
	if obj.Key != 1 || obj.Generation != 1 {
		t.Fatalf("object = %+v, want key 1 generation 1", obj)
	}
	if obj.Owner != "alice" || obj.Group != "grp" || obj.Mode != mode || obj.Deleted || obj.Attachments != 0 {
		t.Fatalf("object = %+v, want owner alice, group grp, active and unattached", obj)
	}
	if got := g.Generations(1); len(got) != 1 || got[0] != 1 {
		t.Fatalf("Generations(1) = %v, want [1]", got)
	}
	info, ok := g.Lookup(1)
	if !ok || info.Generation != 1 {
		t.Fatalf("Lookup(1) = %+v/%v, want generation 1", info, ok)
	}
	if cfg := g.Config(); cfg.MaxKeys != 8 || cfg.MaxObjectsPerKey != 4 || cfg.MaxAttachmentsPerObject != 4 {
		t.Fatalf("Config() = %+v, want the construction bounds", cfg)
	}
}

func TestCreateRejectsInvalidKeyAndOwner(t *testing.T) {
	g := newSysvipcGuard(8, 4, 4)
	mode := sysvipcReadAll()
	if _, err := g.Create(-1, "alice", "grp", mode); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative key error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Create(8, "alice", "grp", mode); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("out of range key error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Create(1, " ", "grp", mode); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank owner error = %v, want ErrInvalidRequest", err)
	}
	if stats := g.Stats(); stats.Keys != 0 || stats.Objects != 0 {
		t.Fatalf("stats after rejected creates = %+v, want empty", stats)
	}
}

func TestCreateRejectsLiveKeyReuse(t *testing.T) {
	g := newSysvipcGuard(8, 4, 4)
	mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	if _, err := g.Create(1, "bob", "grp", sysvipcReadAll()); !errors.Is(err, impl.ErrKeyInUse) {
		t.Fatalf("second create on live key error = %v, want ErrKeyInUse", err)
	}
	info, ok := g.Lookup(1)
	if !ok || info.Owner != "alice" || info.Generation != 1 {
		t.Fatalf("object after rejected reuse = %+v/%v, want untouched owner alice", info, ok)
	}
}

func TestMarkDeletedRejectsNewAttach(t *testing.T) {
	g := newSysvipcGuard(8, 4, 4)
	obj := mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	mustSysvipcAttachment(t, g, 1, obj.Generation, "peer-1", "grp")
	if err := g.MarkDeleted(1, obj.Generation); err != nil {
		t.Fatalf("MarkDeleted failed: %v", err)
	}
	if _, err := g.Attach(1, obj.Generation, "peer-2", "grp"); !errors.Is(err, impl.ErrObjectDeleted) {
		t.Fatalf("attach after delete error = %v, want ErrObjectDeleted", err)
	}
	if err := g.MarkDeleted(1, obj.Generation); !errors.Is(err, impl.ErrObjectDeleted) {
		t.Fatalf("second mark error = %v, want ErrObjectDeleted", err)
	}
	if err := g.MarkDeleted(1, obj.Generation+1); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("wrong generation mark error = %v, want ErrGenerationMismatch", err)
	}
	if err := g.MarkDeleted(9, 1); !errors.Is(err, impl.ErrObjectNotFound) {
		t.Fatalf("unknown key mark error = %v, want ErrObjectNotFound", err)
	}
	if stats := g.Stats(); stats.Objects != 1 || stats.Deleted != 1 || stats.Attachments != 1 {
		t.Fatalf("stats after delete = %+v, want one deleted object with one attachment", stats)
	}
}

func TestReleaseAfterLastDetachAllowsReuse(t *testing.T) {
	g := newSysvipcGuard(8, 4, 4)
	obj := mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	first := mustSysvipcAttachment(t, g, 1, obj.Generation, "peer-1", "grp")
	second := mustSysvipcAttachment(t, g, 1, obj.Generation, "peer-2", "grp")
	if err := g.MarkDeleted(1, obj.Generation); err != nil {
		t.Fatalf("MarkDeleted failed: %v", err)
	}
	if err := g.Detach(first.ID); err != nil {
		t.Fatalf("first detach failed: %v", err)
	}
	info, ok := g.Lookup(1)
	if !ok || !info.Deleted || info.Attachments != 1 {
		t.Fatalf("object after first detach = %+v/%v, want deleted with one attachment", info, ok)
	}
	if err := g.Detach(second.ID); err != nil {
		t.Fatalf("second detach failed: %v", err)
	}
	if _, ok := g.Lookup(1); ok {
		t.Fatal("object still live after the last attachment exited")
	}
	if stats := g.Stats(); stats.Objects != 0 || stats.Deleted != 0 || stats.Attachments != 0 || stats.Released != 1 {
		t.Fatalf("stats after release = %+v, want one released object and no attachments", stats)
	}
	reused := mustSysvipcObject(t, g, 1, "bob", "grp", sysvipcReadAll())
	if reused.Generation != 2 {
		t.Fatalf("reused generation = %d, want 2", reused.Generation)
	}
}

func TestKeyReuseAdvancesGenerationAndInvalidatesOld(t *testing.T) {
	g := newSysvipcGuard(8, 8, 4)
	first := mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	if err := g.MarkDeleted(1, first.Generation); err != nil {
		t.Fatalf("MarkDeleted failed: %v", err)
	}
	second := mustSysvipcObject(t, g, 1, "bob", "grp", sysvipcReadAll())
	if second.Generation != 2 {
		t.Fatalf("second generation = %d, want 2", second.Generation)
	}
	if got := g.Generations(1); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("Generations(1) = %v, want [1 2]", got)
	}
	if _, err := g.Attach(1, 1, "peer-1", "grp"); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("old generation attach error = %v, want ErrGenerationMismatch", err)
	}
	if err := g.Check(1, 1, "peer-1", "grp", impl.SysvipcOpRead); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("old generation check error = %v, want ErrGenerationMismatch", err)
	}
	if _, err := g.Attach(1, 2, "peer-1", "grp"); err != nil {
		t.Fatalf("current generation attach failed: %v", err)
	}
}

func TestGenerationKeepsIncreasingAcrossSnapshot(t *testing.T) {
	g := newSysvipcGuard(8, 8, 4)
	first := mustSysvipcObject(t, g, 2, "alice", "grp", sysvipcReadAll())
	att := mustSysvipcAttachment(t, g, 2, first.Generation, "peer-1", "grp")
	if err := g.MarkDeleted(2, first.Generation); err != nil {
		t.Fatalf("MarkDeleted failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSysvipcGuard(8, 8, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := restored.Detach(att.ID); err != nil {
		t.Fatalf("detach on restored guard failed: %v", err)
	}
	reused := mustSysvipcObject(t, restored, 2, "bob", "grp", sysvipcReadAll())
	if reused.Generation != 2 {
		t.Fatalf("generation after restore = %d, want 2", reused.Generation)
	}
	if stats := restored.Stats(); stats.Released != 1 {
		t.Fatalf("released after restore = %d, want 1", stats.Released)
	}
}

func TestAttachPermissionOwnerGroupOther(t *testing.T) {
	g := newSysvipcGuard(8, 4, 8)
	mode := impl.SysvipcMode{
		Owner: sysvipcPerm(true, false),
		Group: sysvipcPerm(true, false),
		Other: sysvipcPerm(false, false),
	}
	obj := mustSysvipcObject(t, g, 1, "alice", "grp", mode)
	if _, err := g.Attach(1, obj.Generation, "alice", "grp"); err != nil {
		t.Fatalf("owner attach failed: %v", err)
	}
	if _, err := g.Attach(1, obj.Generation, "bob", "grp"); err != nil {
		t.Fatalf("group attach failed: %v", err)
	}
	if _, err := g.Attach(1, obj.Generation, "carol", "other"); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("other attach error = %v, want ErrPermissionDenied", err)
	}
	if stats := g.Stats(); stats.Attachments != 2 {
		t.Fatalf("attachments = %d, want 2", stats.Attachments)
	}
}

func TestOperateAndCheckPermissionBits(t *testing.T) {
	g := newSysvipcGuard(8, 4, 8)
	mode := impl.SysvipcMode{
		Owner: sysvipcPerm(true, true),
		Group: sysvipcPerm(true, false),
		Other: sysvipcPerm(false, false),
	}
	obj := mustSysvipcObject(t, g, 1, "alice", "grp", mode)
	ownerAtt := mustSysvipcAttachment(t, g, 1, obj.Generation, "alice", "grp")
	if err := g.Operate(ownerAtt.ID, impl.SysvipcOpRead); err != nil {
		t.Fatalf("owner read failed: %v", err)
	}
	if err := g.Operate(ownerAtt.ID, impl.SysvipcOpWrite); err != nil {
		t.Fatalf("owner write failed: %v", err)
	}
	groupAtt := mustSysvipcAttachment(t, g, 1, obj.Generation, "bob", "grp")
	if err := g.Operate(groupAtt.ID, impl.SysvipcOpRead); err != nil {
		t.Fatalf("group read failed: %v", err)
	}
	if err := g.Operate(groupAtt.ID, impl.SysvipcOpWrite); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("group write error = %v, want ErrPermissionDenied", err)
	}
	if err := g.Check(1, obj.Generation, "carol", "other", impl.SysvipcOpRead); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("other check error = %v, want ErrPermissionDenied", err)
	}
	if err := g.Check(1, obj.Generation, "alice", "grp", impl.SysvipcOp("bogus")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad operation error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Operate(9999, impl.SysvipcOpRead); !errors.Is(err, impl.ErrAttachmentNotFound) {
		t.Fatalf("unknown attachment operation error = %v, want ErrAttachmentNotFound", err)
	}
}

func TestAttachLimitCapsAttachments(t *testing.T) {
	g := newSysvipcGuard(8, 4, 2)
	obj := mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	mustSysvipcAttachment(t, g, 1, obj.Generation, "peer-1", "grp")
	mustSysvipcAttachment(t, g, 1, obj.Generation, "peer-2", "grp")
	if _, err := g.Attach(1, obj.Generation, "peer-3", "grp"); !errors.Is(err, impl.ErrAttachmentLimit) {
		t.Fatalf("over limit attach error = %v, want ErrAttachmentLimit", err)
	}
	if err := g.Detach(424242); !errors.Is(err, impl.ErrAttachmentNotFound) {
		t.Fatalf("unknown detach error = %v, want ErrAttachmentNotFound", err)
	}
	if stats := g.Stats(); stats.Attachments != 2 {
		t.Fatalf("attachments = %d, want 2", stats.Attachments)
	}
}

func TestChownUpdatesPermissionForFutureChecks(t *testing.T) {
	g := newSysvipcGuard(8, 4, 8)
	mode := impl.SysvipcMode{
		Owner: sysvipcPerm(true, true),
		Group: sysvipcPerm(false, false),
		Other: sysvipcPerm(false, false),
	}
	obj := mustSysvipcObject(t, g, 1, "alice", "grp", mode)
	if err := g.Check(1, obj.Generation, "bob", "grp", impl.SysvipcOpRead); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("bob before chown error = %v, want ErrPermissionDenied", err)
	}
	if err := g.Chown(1, obj.Generation, "bob"); err != nil {
		t.Fatalf("Chown failed: %v", err)
	}
	info, ok := g.Lookup(1)
	if !ok || info.Owner != "bob" {
		t.Fatalf("owner after chown = %+v/%v, want bob", info, ok)
	}
	if err := g.Check(1, obj.Generation, "bob", "grp", impl.SysvipcOpRead); err != nil {
		t.Fatalf("new owner check failed: %v", err)
	}
	if err := g.Check(1, obj.Generation, "alice", "grp", impl.SysvipcOpRead); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("old owner check error = %v, want ErrPermissionDenied", err)
	}
	if _, err := g.Attach(1, obj.Generation, "alice", "grp"); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("old owner attach error = %v, want ErrPermissionDenied", err)
	}
	if err := g.Chown(1, obj.Generation, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank owner chown error = %v, want ErrInvalidRequest", err)
	}
}

func TestObjectHistoryCapEvictsReleasedGenerations(t *testing.T) {
	g := newSysvipcGuard(8, 2, 4)
	first := mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	if err := g.MarkDeleted(1, first.Generation); err != nil {
		t.Fatalf("delete first failed: %v", err)
	}
	second := mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	if err := g.MarkDeleted(1, second.Generation); err != nil {
		t.Fatalf("delete second failed: %v", err)
	}
	third := mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	if got := g.Generations(1); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("Generations(1) = %v, want [2 3]", got)
	}
	if err := g.MarkDeleted(1, third.Generation); err != nil {
		t.Fatalf("delete third failed: %v", err)
	}
	fourth := mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	if fourth.Generation != 4 {
		t.Fatalf("fourth generation = %d, want 4", fourth.Generation)
	}
	if got := g.Generations(1); len(got) != 2 || got[0] != 3 || got[1] != 4 {
		t.Fatalf("Generations(1) = %v, want [3 4]", got)
	}
	if stats := g.Stats(); stats.Released != 3 {
		t.Fatalf("released = %d, want 3", stats.Released)
	}
}

func TestConcurrentMarkDeletedAndAttachStayConsistent(t *testing.T) {
	g := newSysvipcGuard(8, 4, 64)
	obj := mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	const workers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	var attached []impl.SysvipcAttachment
	var errs []error
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := g.MarkDeleted(1, obj.Generation); err != nil {
			mu.Lock()
			errs = append(errs, err)
			mu.Unlock()
		}
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			att, err := g.Attach(1, obj.Generation, "peer-"+strconv.Itoa(i), "grp")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			attached = append(attached, att)
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if !errors.Is(err, impl.ErrObjectDeleted) && !errors.Is(err, impl.ErrObjectNotFound) {
			t.Fatalf("concurrent error = %v, want ErrObjectDeleted or ErrObjectNotFound", err)
		}
	}
	for _, att := range attached {
		if err := g.Detach(att.ID); err != nil {
			t.Fatalf("detach after concurrent attach failed: %v", err)
		}
	}
	if stats := g.Stats(); stats.Attachments != 0 || stats.Deleted != 0 || stats.Released != 1 {
		t.Fatalf("stats after concurrent scenario = %+v, want everything released", stats)
	}
	if _, err := g.Attach(1, obj.Generation, "peer-late", "grp"); !errors.Is(err, impl.ErrObjectNotFound) && !errors.Is(err, impl.ErrObjectDeleted) {
		t.Fatalf("late attach error = %v, want refusal after deletion", err)
	}
	reused := mustSysvipcObject(t, g, 1, "bob", "grp", sysvipcReadAll())
	if reused.Generation != 2 {
		t.Fatalf("generation after concurrent release = %d, want 2", reused.Generation)
	}
}

func TestSnapshotRestorePreservesDeletedAndAttachments(t *testing.T) {
	g := newSysvipcGuard(8, 8, 8)
	obj := mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	att := mustSysvipcAttachment(t, g, 1, obj.Generation, "peer-1", "grp")
	if err := g.MarkDeleted(1, obj.Generation); err != nil {
		t.Fatalf("MarkDeleted failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSysvipcGuard(8, 8, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, ok := restored.Lookup(1)
	if !ok || !info.Deleted || info.Attachments != 1 {
		t.Fatalf("restored object = %+v/%v, want deleted with one attachment", info, ok)
	}
	restoredAtt, ok := restored.Attachment(att.ID)
	if !ok || restoredAtt.Peer != "peer-1" || restoredAtt.Generation != 1 {
		t.Fatalf("restored attachment = %+v/%v, want peer-1 generation 1", restoredAtt, ok)
	}
	if _, err := restored.Attach(1, obj.Generation, "peer-2", "grp"); !errors.Is(err, impl.ErrObjectDeleted) {
		t.Fatalf("attach on restored deleted object error = %v, want ErrObjectDeleted", err)
	}
	if err := restored.Detach(att.ID); err != nil {
		t.Fatalf("detach on restored object failed: %v", err)
	}
	if _, ok := restored.Lookup(1); ok {
		t.Fatal("restored object still live after the last attachment exited")
	}
	if stats := restored.Stats(); stats.Released != 1 || stats.Attachments != 0 {
		t.Fatalf("stats after restored release = %+v, want one release", stats)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newSysvipcGuard(8, 4, 4)
	obj := mustSysvipcObject(t, g, 1, "alice", "grp", sysvipcReadAll())
	mustSysvipcAttachment(t, g, 1, obj.Generation, "peer-1", "grp")
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := g.Lookup(1)
	if !ok || info.Generation != 1 || info.Attachments != 1 {
		t.Fatalf("object after bad restore = %+v/%v, want untouched generation 1", info, ok)
	}
	if _, err := g.Attach(1, obj.Generation, "peer-2", "grp"); err != nil {
		t.Fatalf("attach after bad restore failed: %v", err)
	}
	if stats := g.Stats(); stats.Attachments != 2 {
		t.Fatalf("attachments after bad restore = %d, want 2", stats.Attachments)
	}
}

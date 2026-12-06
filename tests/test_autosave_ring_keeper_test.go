package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-11"
)

func newAutosaveKeeper(slots, budget int) (*impl.AutosaveRingKeeper, *impl.MemoryMedia) {
	media := impl.NewMemoryMedia()
	k := impl.NewAutosaveRingKeeper(impl.AutosaveConfig{
		RingSlots:          slots,
		MaxCheckpointBytes: budget,
		Media:              media,
	})
	return k, media
}

func mustStage(t *testing.T, k *impl.AutosaveRingKeeper, frame int64, label string, payload []byte) int {
	t.Helper()
	id, err := k.Stage(frame, label, payload)
	if err != nil {
		t.Fatalf("Stage(%d, %q) failed: %v", frame, label, err)
	}
	return id
}

func mustCommit(t *testing.T, k *impl.AutosaveRingKeeper, id int) impl.Checkpoint {
	t.Helper()
	cp, err := k.Commit(id)
	if err != nil {
		t.Fatalf("Commit(%d) failed: %v", id, err)
	}
	return cp
}

func TestStageValidatesLabelAndByteBudget(t *testing.T) {
	k, _ := newAutosaveKeeper(3, 4)
	if _, err := k.Stage(1, "", []byte("ok")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank label error = %v, want ErrInvalidRequest", err)
	}
	if _, err := k.Stage(-1, "auto", []byte("ok")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative frame error = %v, want ErrInvalidRequest", err)
	}
	if _, err := k.Stage(1, "auto", []byte("12345")); !errors.Is(err, impl.ErrTooLarge) {
		t.Fatalf("oversized payload error = %v, want ErrTooLarge", err)
	}
	id := mustStage(t, k, 1, "auto", []byte("1234"))
	if id != 1 {
		t.Fatalf("first staging id = %d, want 1", id)
	}
	if stats := k.Stats(); stats.Occupied != 0 || stats.Discarded != 0 {
		t.Fatalf("stats after staging = %+v, want an untouched ring", stats)
	}
}

func TestCommitPublishesCurrentCheckpoint(t *testing.T) {
	k, _ := newAutosaveKeeper(3, 0)
	id := mustStage(t, k, 12, "auto-slot", []byte("state-payload"))
	cp := mustCommit(t, k, id)
	if cp.Seq != 1 || cp.Frame != 12 || cp.Label != "auto-slot" {
		t.Fatalf("checkpoint identity = %+v, want seq 1 / frame 12 / auto-slot", cp)
	}
	if cp.Size != len("state-payload") || cp.Digest == "" || cp.Protected {
		t.Fatalf("checkpoint metadata = %+v, want size, digest and no protection", cp)
	}
	current, ok := k.Current()
	if !ok || current.Seq != 1 || current.Digest != cp.Digest {
		t.Fatalf("Current = %+v/%v, want %+v", current, ok, cp)
	}
	list := k.List()
	if len(list) != 1 || list[0].Seq != 1 {
		t.Fatalf("List = %+v, want exactly sequence 1", list)
	}
	if stats := k.Stats(); stats.CurrentSeq != 1 || stats.Occupied != 1 {
		t.Fatalf("stats = %+v, want current 1 and one occupied slot", stats)
	}
}

func TestCommitsReceiveMonotonicSequences(t *testing.T) {
	k, _ := newAutosaveKeeper(4, 0)
	for i := 1; i <= 3; i++ {
		id := mustStage(t, k, int64(i), "auto", []byte{byte(i)})
		cp := mustCommit(t, k, id)
		if cp.Seq != i {
			t.Fatalf("commit %d sequence = %d, want %d", i, cp.Seq, i)
		}
	}
	current, ok := k.Current()
	if !ok || current.Seq != 3 {
		t.Fatalf("current = %+v/%v, want sequence 3", current, ok)
	}
	seqs := make([]int, 0, 3)
	for _, cp := range k.List() {
		seqs = append(seqs, cp.Seq)
	}
	if len(seqs) != 3 || seqs[0] != 1 || seqs[1] != 2 || seqs[2] != 3 {
		t.Fatalf("sequence order = %v, want 1,2,3", seqs)
	}
}

func TestAbortDiscardsStagingWithoutMovingPointer(t *testing.T) {
	k, _ := newAutosaveKeeper(3, 0)
	first := mustCommit(t, k, mustStage(t, k, 1, "keep", []byte("keep-me")))
	discard := mustStage(t, k, 2, "drop", []byte("drop-me"))
	if err := k.Abort(discard); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if _, err := k.Commit(discard); !errors.Is(err, impl.ErrStagingNotFound) {
		t.Fatalf("commit after abort error = %v, want ErrStagingNotFound", err)
	}
	if err := k.Abort(discard); !errors.Is(err, impl.ErrStagingNotFound) {
		t.Fatalf("second abort error = %v, want ErrStagingNotFound", err)
	}
	if err := k.Abort(99); !errors.Is(err, impl.ErrStagingNotFound) {
		t.Fatalf("unknown abort error = %v, want ErrStagingNotFound", err)
	}
	current, ok := k.Current()
	if !ok || current.Seq != first.Seq || current.Digest != first.Digest {
		t.Fatalf("current after abort = %+v/%v, want %+v", current, ok, first)
	}
	if stats := k.Stats(); stats.Occupied != 1 || stats.CurrentSeq != first.Seq {
		t.Fatalf("stats after abort = %+v, want one occupied slot", stats)
	}
}

func TestRingWrapsOverOldestUnprotectedCheckpoint(t *testing.T) {
	k, _ := newAutosaveKeeper(2, 0)
	mustCommit(t, k, mustStage(t, k, 1, "one", []byte("p1")))
	mustCommit(t, k, mustStage(t, k, 2, "two", []byte("p2")))
	third := mustCommit(t, k, mustStage(t, k, 3, "three", []byte("p3")))
	if third.Seq != 3 {
		t.Fatalf("third sequence = %d, want 3", third.Seq)
	}
	list := k.List()
	if len(list) != 2 {
		t.Fatalf("ring length = %d, want 2", len(list))
	}
	if list[0].Seq != 2 || list[1].Seq != 3 {
		t.Fatalf("ring sequences = %v, want 2,3", []int{list[0].Seq, list[1].Seq})
	}
	if list[0].Label != "two" || list[1].Label != "three" {
		t.Fatalf("ring labels = %q,%q, want two,three", list[0].Label, list[1].Label)
	}
	if stats := k.Stats(); stats.Occupied != 2 || stats.CurrentSeq != 3 {
		t.Fatalf("stats = %+v, want two occupied slots and current 3", stats)
	}
}

func TestProtectedCheckpointSurvivesWrap(t *testing.T) {
	k, _ := newAutosaveKeeper(2, 0)
	first := mustCommit(t, k, mustStage(t, k, 1, "pinned", []byte("pin")))
	mustCommit(t, k, mustStage(t, k, 2, "plain", []byte("plain")))
	if err := k.Protect(first.Seq); err != nil {
		t.Fatalf("Protect failed: %v", err)
	}
	third := mustCommit(t, k, mustStage(t, k, 3, "newest", []byte("newest")))
	list := k.List()
	if len(list) != 2 || list[0].Seq != first.Seq || list[1].Seq != third.Seq {
		t.Fatalf("ring after protected wrap = %+v, want sequences %d and %d", list, first.Seq, third.Seq)
	}
	if stats := k.Stats(); stats.Protected != 1 || stats.Occupied != 2 {
		t.Fatalf("stats = %+v, want one protection and two occupied slots", stats)
	}
}

func TestProtectAndUnprotectValidateSequence(t *testing.T) {
	k, _ := newAutosaveKeeper(3, 0)
	cp := mustCommit(t, k, mustStage(t, k, 1, "one", []byte("p")))
	if err := k.Protect(9); !errors.Is(err, impl.ErrCheckpointNotFound) {
		t.Fatalf("unknown protect error = %v, want ErrCheckpointNotFound", err)
	}
	if err := k.Protect(cp.Seq); err != nil {
		t.Fatalf("Protect failed: %v", err)
	}
	if err := k.Protect(cp.Seq); err != nil {
		t.Fatalf("repeated Protect failed: %v", err)
	}
	if stats := k.Stats(); stats.Protected != 1 {
		t.Fatalf("protected count = %d, want 1", stats.Protected)
	}
	if err := k.Unprotect(cp.Seq); err != nil {
		t.Fatalf("Unprotect failed: %v", err)
	}
	if stats := k.Stats(); stats.Protected != 0 {
		t.Fatalf("protected count after unprotect = %d, want 0", stats.Protected)
	}
	if err := k.Unprotect(9); !errors.Is(err, impl.ErrCheckpointNotFound) {
		t.Fatalf("unknown unprotect error = %v, want ErrCheckpointNotFound", err)
	}
}

func TestStatsReportRingOccupancy(t *testing.T) {
	k, _ := newAutosaveKeeper(3, 0)
	if stats := k.Stats(); stats.Slots != 3 || stats.Occupied != 0 || stats.CurrentSeq != 0 {
		t.Fatalf("initial stats = %+v, want three empty slots", stats)
	}
	for i := 1; i <= 4; i++ {
		mustCommit(t, k, mustStage(t, k, int64(i), "auto", []byte{byte(i)}))
	}
	if err := k.Abort(mustStage(t, k, 5, "drop", []byte("drop"))); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	stats := k.Stats()
	if stats.Slots != 3 || stats.Occupied != 3 || stats.Protected != 0 {
		t.Fatalf("stats = %+v, want three of three slots occupied", stats)
	}
	if stats.CurrentSeq != 4 || stats.Discarded != 1 {
		t.Fatalf("stats = %+v, want current 4 and one discard", stats)
	}
}

func TestRecoverReturnsVerifiedCurrentCheckpoint(t *testing.T) {
	k, _ := newAutosaveKeeper(3, 0)
	cp := mustCommit(t, k, mustStage(t, k, 8, "auto", []byte("recoverable")))
	recovered, err := k.Recover()
	if err != nil {
		t.Fatalf("Recover failed: %v", err)
	}
	if recovered.Seq != cp.Seq || recovered.Digest != cp.Digest || recovered.Size != cp.Size {
		t.Fatalf("recovered = %+v, want %+v", recovered, cp)
	}
	if current, ok := k.Current(); !ok || current.Seq != cp.Seq {
		t.Fatalf("current after recover = %+v/%v, want %+v", current, ok, cp)
	}
}

func TestSnapshotRestoreKeepsRingAndPointer(t *testing.T) {
	k, media := newAutosaveKeeper(2, 0)
	mustCommit(t, k, mustStage(t, k, 1, "one", []byte("p1")))
	mustCommit(t, k, mustStage(t, k, 2, "two", []byte("p2")))
	third := mustCommit(t, k, mustStage(t, k, 3, "three", []byte("p3")))
	if err := k.Protect(third.Seq); err != nil {
		t.Fatalf("Protect failed: %v", err)
	}
	data, err := k.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewAutosaveRingKeeper(impl.AutosaveConfig{
		RingSlots:          2,
		MaxCheckpointBytes: 0,
		Media:              media,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().RingSlots != 2 {
		t.Fatalf("restored config slots = %d, want 2", restored.Config().RingSlots)
	}
	before := k.List()
	after := restored.List()
	if len(after) != len(before) {
		t.Fatalf("restored list = %+v, want %+v", after, before)
	}
	for i := range before {
		if after[i] != before[i] {
			t.Fatalf("restored entry %d = %+v, want %+v", i, after[i], before[i])
		}
	}
	current, ok := restored.Current()
	if !ok || current.Seq != third.Seq || !current.Protected {
		t.Fatalf("restored current = %+v/%v, want protected sequence %d", current, ok, third.Seq)
	}
	recovered, err := restored.Recover()
	if err != nil || recovered.Seq != third.Seq {
		t.Fatalf("Recover after restore = %+v/%v, want sequence %d", recovered, err, third.Seq)
	}
	if restored.Stats() != k.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), k.Stats())
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	k, _ := newAutosaveKeeper(3, 0)
	cp := mustCommit(t, k, mustStage(t, k, 4, "one", []byte("payload")))
	if err := k.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := k.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	current, ok := k.Current()
	if !ok || current.Seq != cp.Seq || current.Digest != cp.Digest {
		t.Fatalf("current after bad restore = %+v/%v, want %+v", current, ok, cp)
	}
	list := k.List()
	if len(list) != 1 || list[0].Seq != cp.Seq {
		t.Fatalf("list after bad restore = %+v, want the original checkpoint", list)
	}
}

func TestConfigNormalizesBounds(t *testing.T) {
	k := impl.NewAutosaveRingKeeper(impl.AutosaveConfig{})
	cfg := k.Config()
	if cfg.RingSlots != 1 {
		t.Fatalf("normalized slots = %d, want 1", cfg.RingSlots)
	}
	if cfg.Media == nil {
		t.Fatal("normalized media is nil")
	}
	if cfg.MaxCheckpointBytes != 0 {
		t.Fatalf("normalized byte budget = %d, want unlimited", cfg.MaxCheckpointBytes)
	}
	payload := bytes.Repeat([]byte("x"), 128)
	if _, err := k.Stage(1, "auto", payload); err != nil {
		t.Fatalf("stage with unlimited budget failed: %v", err)
	}
}

func TestByteBudgetBoundary(t *testing.T) {
	k, _ := newAutosaveKeeper(2, 4)
	if _, err := k.Stage(1, "auto", []byte("1234")); err != nil {
		t.Fatalf("exact-budget stage failed: %v", err)
	}
	if _, err := k.Stage(1, "auto", []byte("12345")); !errors.Is(err, impl.ErrTooLarge) {
		t.Fatalf("over-budget stage error = %v, want ErrTooLarge", err)
	}
	if stats := k.Stats(); stats.Occupied != 0 || stats.Discarded != 0 {
		t.Fatalf("stats after budget rejection = %+v, want an untouched ring", stats)
	}
}

func TestConcurrentStageAndCommit(t *testing.T) {
	k, _ := newAutosaveKeeper(4, 0)
	const workers = 20
	var wg sync.WaitGroup
	seqs := make(chan int, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			id, err := k.Stage(int64(n), "auto", []byte{byte(n)})
			if err != nil {
				errs <- err
				return
			}
			cp, err := k.Commit(id)
			if err != nil {
				errs <- err
				return
			}
			seqs <- cp.Seq
		}(i)
	}
	wg.Wait()
	close(seqs)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent staging error = %v, want nil", err)
	}
	seen := make(map[int]bool, workers)
	count := 0
	for seq := range seqs {
		if seq < 1 || seq > workers {
			t.Fatalf("concurrent commit sequence = %d, want between 1 and %d", seq, workers)
		}
		if seen[seq] {
			t.Fatalf("duplicate sequence %d handed out concurrently", seq)
		}
		seen[seq] = true
		count++
	}
	if count != workers {
		t.Fatalf("committed checkpoints = %d, want %d", count, workers)
	}
	stats := k.Stats()
	if stats.Occupied != 4 || stats.CurrentSeq != workers || stats.Slots != 4 {
		t.Fatalf("stats after concurrent commits = %+v, want 4 occupied slots and current %d", stats, workers)
	}
	if list := k.List(); len(list) != 4 {
		t.Fatalf("ring length = %d, want 4", len(list))
	}
}

func TestEmptyKeeperReportsMissingState(t *testing.T) {
	k, _ := newAutosaveKeeper(2, 0)
	if _, ok := k.Current(); ok {
		t.Fatal("empty keeper reported a current checkpoint")
	}
	if _, err := k.Recover(); !errors.Is(err, impl.ErrCheckpointNotFound) {
		t.Fatalf("empty recover error = %v, want ErrCheckpointNotFound", err)
	}
	if list := k.List(); len(list) != 0 {
		t.Fatalf("empty list = %+v, want no checkpoints", list)
	}
	if _, err := k.Commit(1); !errors.Is(err, impl.ErrStagingNotFound) {
		t.Fatalf("empty commit error = %v, want ErrStagingNotFound", err)
	}
}

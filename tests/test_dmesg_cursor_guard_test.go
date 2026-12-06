package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-sys-06"
)

func newDmesgGuard(capacity, maxReaders, maxBatch, maxRecordSize int) *impl.DmesgCursorGuard {
	return impl.NewDmesgCursorGuard(impl.DmesgConfig{
		Capacity:      capacity,
		MaxReaders:    maxReaders,
		MaxReadBatch:  maxBatch,
		MaxRecordSize: maxRecordSize,
	})
}

func mustStartBoot(t *testing.T, g *impl.DmesgCursorGuard, generation int) {
	t.Helper()
	if err := g.StartBoot(generation); err != nil {
		t.Fatalf("StartBoot(%d) failed: %v", generation, err)
	}
}

func mustAppendRecord(t *testing.T, g *impl.DmesgCursorGuard, severity int, message string) impl.DmesgRecord {
	t.Helper()
	record, err := g.Append(severity, message)
	if err != nil {
		t.Fatalf("Append(%d, %q) failed: %v", severity, message, err)
	}
	return record
}

func mustRegisterReader(t *testing.T, g *impl.DmesgCursorGuard, readerID string) {
	t.Helper()
	if err := g.RegisterReader(readerID); err != nil {
		t.Fatalf("RegisterReader(%q) failed: %v", readerID, err)
	}
}

func mustReadView(t *testing.T, g *impl.DmesgCursorGuard, readerID string, max int) impl.DmesgReadView {
	t.Helper()
	view, err := g.Read(readerID, max)
	if err != nil {
		t.Fatalf("Read(%q, %d) failed: %v", readerID, max, err)
	}
	return view
}

func TestAppendRequiresBootAndValidMessage(t *testing.T) {
	g := newDmesgGuard(8, 4, 4, 16)
	if _, err := g.Append(6, "hello"); !errors.Is(err, impl.ErrNoBoot) {
		t.Fatalf("append before boot error = %v, want ErrNoBoot", err)
	}
	mustStartBoot(t, g, 1)
	if _, err := g.Append(-1, "hello"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative severity error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Append(8, "hello"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("high severity error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Append(6, "this-message-is-way-too-long"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("long message error = %v, want ErrInvalidRequest", err)
	}
	record := mustAppendRecord(t, g, 6, "hello")
	if record.BootGeneration != 1 || record.Seq != 1 || record.Severity != 6 || record.Message != "hello" {
		t.Fatalf("record = %+v, want boot 1 seq 1 severity 6 message hello", record)
	}
}

func TestAppendAssignsGenerationAndSequence(t *testing.T) {
	g := newDmesgGuard(8, 4, 4, 32)
	mustStartBoot(t, g, 3)
	first := mustAppendRecord(t, g, 4, "one")
	second := mustAppendRecord(t, g, 5, "two")
	third := mustAppendRecord(t, g, 6, "three")
	if first.Seq != 1 || second.Seq != 2 || third.Seq != 3 {
		t.Fatalf("sequences = %d/%d/%d, want 1/2/3", first.Seq, second.Seq, third.Seq)
	}
	for _, record := range []impl.DmesgRecord{first, second, third} {
		if record.BootGeneration != 3 {
			t.Fatalf("record %+v, want boot generation 3", record)
		}
	}
	stats := g.Stats()
	if stats.BootGeneration != 3 || stats.Buffered != 3 || stats.Records != 3 {
		t.Fatalf("stats = %+v, want boot 3 with three records", stats)
	}
}

func TestStartBootRequiresIncreasingGeneration(t *testing.T) {
	g := newDmesgGuard(8, 4, 4, 16)
	if err := g.StartBoot(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero generation error = %v, want ErrInvalidRequest", err)
	}
	mustStartBoot(t, g, 1)
	if err := g.StartBoot(1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("repeated generation error = %v, want ErrInvalidRequest", err)
	}
	mustStartBoot(t, g, 2)
	if stats := g.Stats(); stats.BootGeneration != 2 || stats.Buffered != 0 {
		t.Fatalf("stats after second boot = %+v, want boot 2 with an empty ring", stats)
	}
}

func TestStartBootClearsRingAndInvalidatesCursors(t *testing.T) {
	g := newDmesgGuard(8, 4, 4, 16)
	mustStartBoot(t, g, 1)
	mustAppendRecord(t, g, 4, "one")
	mustAppendRecord(t, g, 4, "two")
	mustRegisterReader(t, g, "ops")
	if err := g.Grant("ops"); err != nil {
		t.Fatalf("Grant failed: %v", err)
	}
	view := mustReadView(t, g, "ops", 1)
	if len(view.Records) != 1 || view.Records[0].Seq != 1 {
		t.Fatalf("first read = %+v, want sequence 1", view)
	}
	mustStartBoot(t, g, 2)
	resyncView := mustReadView(t, g, "ops", 1)
	if !resyncView.Resync || len(resyncView.Records) != 0 {
		t.Fatalf("read after new boot = %+v, want a resync result without records", resyncView)
	}
	if resyncView.BootGeneration != 2 {
		t.Fatalf("view boot = %d, want 2", resyncView.BootGeneration)
	}
	cursor, ok := g.Cursor("ops")
	if !ok || cursor.BootGeneration != 1 || cursor.NextSeq != 2 {
		t.Fatalf("cursor after new boot = %+v/%v, want the old generation at sequence 2", cursor, ok)
	}
	if stats := g.Stats(); stats.Buffered != 0 {
		t.Fatalf("buffered after new boot = %d, want 0", stats.Buffered)
	}
}

func TestRegisterReaderLimits(t *testing.T) {
	g := newDmesgGuard(8, 1, 4, 16)
	if err := g.RegisterReader("ops"); !errors.Is(err, impl.ErrNoBoot) {
		t.Fatalf("register before boot error = %v, want ErrNoBoot", err)
	}
	mustStartBoot(t, g, 1)
	if err := g.RegisterReader(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank reader error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterReader(t, g, "ops")
	if err := g.RegisterReader("ops"); !errors.Is(err, impl.ErrReaderExists) {
		t.Fatalf("duplicate reader error = %v, want ErrReaderExists", err)
	}
	if err := g.RegisterReader("peer"); !errors.Is(err, impl.ErrReaderLimit) {
		t.Fatalf("over reader limit error = %v, want ErrReaderLimit", err)
	}
	if stats := g.Stats(); stats.Readers != 1 {
		t.Fatalf("readers = %d, want 1", stats.Readers)
	}
}

func TestUnauthorizedReadReturnsRedactedSummary(t *testing.T) {
	g := newDmesgGuard(8, 4, 8, 32)
	mustStartBoot(t, g, 1)
	mustAppendRecord(t, g, 4, "secret-one")
	mustAppendRecord(t, g, 5, "secret-two")
	mustRegisterReader(t, g, "ops")
	view := mustReadView(t, g, "ops", 8)
	if view.Authorized || !view.Redacted {
		t.Fatalf("view = %+v, want an unauthorised redacted view", view)
	}
	if len(view.Records) != 2 {
		t.Fatalf("records = %d, want 2", len(view.Records))
	}
	for i, record := range view.Records {
		if record.Message == "secret-one" || record.Message == "secret-two" {
			t.Fatalf("record %d leaked the raw message %q", i, record.Message)
		}
		if record.Seq != uint64(i+1) || record.Severity != i+4 {
			t.Fatalf("record %d = %+v, want sequence and severity preserved", i, record)
		}
	}
	cursor, ok := g.Cursor("ops")
	if !ok || cursor.NextSeq != 3 || cursor.Authorized {
		t.Fatalf("cursor after redacted read = %+v/%v, want sequence 3 unauthorised", cursor, ok)
	}
	if stats := g.Stats(); stats.Reads != 1 {
		t.Fatalf("reads = %d, want 1", stats.Reads)
	}
}

func TestGrantEnablesRawRead(t *testing.T) {
	g := newDmesgGuard(8, 4, 8, 32)
	mustStartBoot(t, g, 1)
	mustAppendRecord(t, g, 4, "secret-one")
	mustAppendRecord(t, g, 5, "secret-two")
	mustRegisterReader(t, g, "ops")
	if err := g.Grant("ops"); err != nil {
		t.Fatalf("Grant failed: %v", err)
	}
	view := mustReadView(t, g, "ops", 8)
	if !view.Authorized || view.Redacted {
		t.Fatalf("view = %+v, want an authorised raw view", view)
	}
	if len(view.Records) != 2 || view.Records[0].Message != "secret-one" || view.Records[1].Message != "secret-two" {
		t.Fatalf("records = %+v, want the raw messages", view.Records)
	}
	cursor, ok := g.Cursor("ops")
	if !ok || !cursor.Authorized || cursor.NextSeq != 3 {
		t.Fatalf("cursor after grant = %+v/%v, want authorised at sequence 3", cursor, ok)
	}
}

func TestRevokeFallsBackToRedacted(t *testing.T) {
	g := newDmesgGuard(8, 4, 8, 32)
	mustStartBoot(t, g, 1)
	mustAppendRecord(t, g, 4, "secret-one")
	mustAppendRecord(t, g, 5, "secret-two")
	mustAppendRecord(t, g, 6, "secret-three")
	mustRegisterReader(t, g, "ops")
	if err := g.Grant("ops"); err != nil {
		t.Fatalf("Grant failed: %v", err)
	}
	first := mustReadView(t, g, "ops", 1)
	if len(first.Records) != 1 || first.Records[0].Message != "secret-one" || first.Redacted {
		t.Fatalf("first view = %+v, want the raw first record", first)
	}
	if err := g.Revoke("ops"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	second := mustReadView(t, g, "ops", 1)
	if second.Authorized || !second.Redacted {
		t.Fatalf("view after revoke = %+v, want a redacted view", second)
	}
	if len(second.Records) != 1 || second.Records[0].Seq != 2 || second.Records[0].Message == "secret-two" {
		t.Fatalf("view after revoke = %+v, want sequence 2 redacted", second)
	}
	cursor, ok := g.Cursor("ops")
	if !ok || cursor.NextSeq != 3 || cursor.Authorized {
		t.Fatalf("cursor after revoke = %+v/%v, want sequence 3 unauthorised", cursor, ok)
	}
}

func TestCursorAdvancesMonotonically(t *testing.T) {
	g := newDmesgGuard(8, 4, 8, 32)
	mustStartBoot(t, g, 1)
	for i := 1; i <= 3; i++ {
		mustAppendRecord(t, g, 4, "line")
	}
	mustRegisterReader(t, g, "ops")
	first := mustReadView(t, g, "ops", 2)
	if len(first.Records) != 2 || first.Records[0].Seq != 1 || first.Records[1].Seq != 2 {
		t.Fatalf("first view = %+v, want sequences 1 and 2", first)
	}
	second := mustReadView(t, g, "ops", 5)
	if len(second.Records) != 1 || second.Records[0].Seq != 3 {
		t.Fatalf("second view = %+v, want sequence 3", second)
	}
	last := mustReadView(t, g, "ops", 5)
	if len(last.Records) != 0 {
		t.Fatalf("last view = %+v, want an empty result", last)
	}
	cursor, ok := g.Cursor("ops")
	if !ok || cursor.NextSeq != 4 {
		t.Fatalf("cursor at the end = %+v/%v, want sequence 4", cursor, ok)
	}
}

func TestReadRejectsInvalidBatch(t *testing.T) {
	g := newDmesgGuard(8, 4, 2, 16)
	mustStartBoot(t, g, 1)
	mustRegisterReader(t, g, "ops")
	if _, err := g.Read("ops", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero batch error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Read("ops", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative batch error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Read("ops", 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("batch over limit error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Read("ghost", 1); !errors.Is(err, impl.ErrReaderNotFound) {
		t.Fatalf("unknown reader error = %v, want ErrReaderNotFound", err)
	}
}

func TestRingWrapInvalidatesCursor(t *testing.T) {
	g := newDmesgGuard(3, 4, 8, 16)
	mustStartBoot(t, g, 1)
	mustRegisterReader(t, g, "ops")
	if err := g.Grant("ops"); err != nil {
		t.Fatalf("Grant failed: %v", err)
	}
	for i := 0; i < 5; i++ {
		mustAppendRecord(t, g, 4, "line")
	}
	view := mustReadView(t, g, "ops", 8)
	if !view.Resync || len(view.Records) != 0 {
		t.Fatalf("view after wrap = %+v, want a resync result without records", view)
	}
	cursor, ok := g.Cursor("ops")
	if !ok || cursor.NextSeq != 1 {
		t.Fatalf("cursor after wrap = %+v/%v, want the untouched sequence 1", cursor, ok)
	}
	if stats := g.Stats(); stats.Buffered != 3 {
		t.Fatalf("buffered = %d, want 3", stats.Buffered)
	}
}

func TestResyncRealignsToOldest(t *testing.T) {
	g := newDmesgGuard(3, 4, 8, 16)
	mustStartBoot(t, g, 1)
	mustRegisterReader(t, g, "ops")
	if err := g.Grant("ops"); err != nil {
		t.Fatalf("Grant failed: %v", err)
	}
	for i := 0; i < 5; i++ {
		mustAppendRecord(t, g, 4, "line")
	}
	if err := g.Resync("ops"); err != nil {
		t.Fatalf("Resync failed: %v", err)
	}
	cursor, ok := g.Cursor("ops")
	if !ok || cursor.NextSeq != 3 || cursor.BootGeneration != 1 {
		t.Fatalf("cursor after resync = %+v/%v, want boot 1 sequence 3", cursor, ok)
	}
	view := mustReadView(t, g, "ops", 8)
	if len(view.Records) != 3 || view.Records[0].Seq != 3 || view.Records[2].Seq != 5 {
		t.Fatalf("view after resync = %+v, want sequences 3..5", view)
	}
	if err := g.Resync("ops"); !errors.Is(err, impl.ErrCursorValid) {
		t.Fatalf("second resync error = %v, want ErrCursorValid", err)
	}
	if stats := g.Stats(); stats.Resyncs != 1 {
		t.Fatalf("resyncs = %d, want 1", stats.Resyncs)
	}
}

func TestConcurrentReadsDoNotDuplicateRecords(t *testing.T) {
	g := newDmesgGuard(32, 4, 4, 16)
	mustStartBoot(t, g, 1)
	for i := 0; i < 20; i++ {
		mustAppendRecord(t, g, 4, "line")
	}
	mustRegisterReader(t, g, "ops")
	if err := g.Grant("ops"); err != nil {
		t.Fatalf("Grant failed: %v", err)
	}
	const workers = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := make(map[uint64]int)
	errs := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			view, err := g.Read("ops", 1)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs++
				return
			}
			for _, record := range view.Records {
				seen[record.Seq]++
			}
		}()
	}
	wg.Wait()
	if errs != 0 {
		t.Fatalf("concurrent read errors = %d, want 0", errs)
	}
	if len(seen) != workers {
		t.Fatalf("unique sequences = %d, want %d", len(seen), workers)
	}
	for seq, count := range seen {
		if count != 1 {
			t.Fatalf("sequence %d returned %d times, want exactly once", seq, count)
		}
	}
	if stats := g.Stats(); stats.Reads != workers {
		t.Fatalf("reads = %d, want %d", stats.Reads, workers)
	}
}

func TestSnapshotRestorePreservesCursorAndGrant(t *testing.T) {
	g := newDmesgGuard(8, 4, 8, 32)
	mustStartBoot(t, g, 1)
	for i := 0; i < 3; i++ {
		mustAppendRecord(t, g, 4, "line")
	}
	mustRegisterReader(t, g, "ops")
	if err := g.Grant("ops"); err != nil {
		t.Fatalf("Grant failed: %v", err)
	}
	first := mustReadView(t, g, "ops", 1)
	if len(first.Records) != 1 || first.Records[0].Seq != 1 {
		t.Fatalf("first view = %+v, want sequence 1", first)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDmesgGuard(8, 4, 8, 32)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	cursor, ok := restored.Cursor("ops")
	if !ok || cursor.BootGeneration != 1 || cursor.NextSeq != 2 || !cursor.Authorized {
		t.Fatalf("restored cursor = %+v/%v, want boot 1 sequence 2 authorised", cursor, ok)
	}
	view := mustReadView(t, restored, "ops", 8)
	if !view.Authorized || view.Redacted || len(view.Records) != 2 || view.Records[0].Seq != 2 {
		t.Fatalf("restored view = %+v, want raw sequences 2 and 3", view)
	}
	mustStartBoot(t, restored, 2)
	resyncView := mustReadView(t, restored, "ops", 8)
	if !resyncView.Resync || len(resyncView.Records) != 0 {
		t.Fatalf("view after restored boot = %+v, want a resync result", resyncView)
	}
	if err := restored.Resync("ops"); err != nil {
		t.Fatalf("Resync after restored boot failed: %v", err)
	}
	cursor, ok = restored.Cursor("ops")
	if !ok || cursor.BootGeneration != 2 || cursor.NextSeq != 1 {
		t.Fatalf("cursor after restored resync = %+v/%v, want boot 2 sequence 1", cursor, ok)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newDmesgGuard(8, 4, 8, 32)
	mustStartBoot(t, g, 1)
	mustAppendRecord(t, g, 4, "one")
	mustAppendRecord(t, g, 5, "two")
	mustRegisterReader(t, g, "ops")
	if err := g.Grant("ops"); err != nil {
		t.Fatalf("Grant failed: %v", err)
	}
	first := mustReadView(t, g, "ops", 1)
	if len(first.Records) != 1 || first.Records[0].Seq != 1 {
		t.Fatalf("first view = %+v, want sequence 1", first)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	cursor, ok := g.Cursor("ops")
	if !ok || cursor.NextSeq != 2 || !cursor.Authorized {
		t.Fatalf("cursor after bad restore = %+v/%v, want sequence 2 authorised", cursor, ok)
	}
	view := mustReadView(t, g, "ops", 1)
	if len(view.Records) != 1 || view.Records[0].Seq != 2 || view.Records[0].Message != "two" {
		t.Fatalf("view after bad restore = %+v, want sequence 2", view)
	}
	record := mustAppendRecord(t, g, 6, "three")
	if record.Seq != 3 {
		t.Fatalf("append after bad restore = %+v, want sequence 3", record)
	}
}

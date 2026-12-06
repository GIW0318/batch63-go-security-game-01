package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-sys-08"
)

var utmpBootTime = time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)

func newUtmpGuard(fieldLen, repairs int) *impl.UtmpAppendGuard {
	return impl.NewUtmpAppendGuard(impl.UtmpConfig{
		MaxFieldLen:          fieldLen,
		MaxActivePerTerminal: 1,
		MaxRepairs:           repairs,
	})
}

func mustBoot(t *testing.T, g *impl.UtmpAppendGuard, bootID string, at time.Time) {
	t.Helper()
	if err := g.BeginBoot(bootID, at); err != nil {
		t.Fatalf("BeginBoot(%q) failed: %v", bootID, err)
	}
}

func mustStart(t *testing.T, g *impl.UtmpAppendGuard, bootID, terminal, user, host string, at time.Time) impl.LoginRecord {
	t.Helper()
	rec, err := g.StartSession(bootID, terminal, user, host, at)
	if err != nil {
		t.Fatalf("StartSession(%q, %q, %q) failed: %v", bootID, terminal, user, err)
	}
	return rec
}

func TestBeginBootValidatesAndRejectsDuplicate(t *testing.T) {
	g := newUtmpGuard(16, 2)
	if err := g.BeginBoot("", utmpBootTime); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank boot error = %v, want ErrInvalidRequest", err)
	}
	if err := g.BeginBoot("boot-a", time.Time{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero boot time error = %v, want ErrInvalidRequest", err)
	}
	mustBoot(t, g, "boot-a", utmpBootTime)
	if err := g.BeginBoot("boot-a", utmpBootTime.Add(time.Hour)); !errors.Is(err, impl.ErrBootExists) {
		t.Fatalf("duplicate boot error = %v, want ErrBootExists", err)
	}
	if _, ok := g.Boot("boot-missing"); ok {
		t.Fatal("Boot reported an unknown boot as present")
	}
	state, ok := g.Boot("boot-a")
	if !ok || !state.BootTime.Equal(utmpBootTime) || state.Records != 0 || state.Active != 0 || state.Repairs != 0 {
		t.Fatalf("boot state = %+v/%v, want empty boot at %v", state, ok, utmpBootTime)
	}
	if stats := g.Stats(); stats.Boots != 1 || stats.Records != 0 {
		t.Fatalf("stats = %+v, want one empty boot", stats)
	}
}

func TestStartSessionAppendsStartRecord(t *testing.T) {
	g := newUtmpGuard(16, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	at := utmpBootTime.Add(time.Minute)
	rec := mustStart(t, g, "boot-a", "tty1", "alice", "host-1", at)
	if rec.BootID != "boot-a" || rec.Seq != 1 || rec.Type != impl.RecordStart {
		t.Fatalf("start record = %+v, want boot-a sequence 1 start", rec)
	}
	if rec.User != "alice" || rec.Terminal != "tty1" || rec.Host != "host-1" || !rec.Active {
		t.Fatalf("start record fields = %+v, want an active alice session on tty1", rec)
	}
	if !rec.At.Equal(at) {
		t.Fatalf("record time = %v, want %v", rec.At, at)
	}
	session, ok := g.ActiveSession("boot-a", "tty1")
	if !ok || session.User != "alice" || session.Seq != 1 || !session.Active {
		t.Fatalf("active session = %+v/%v, want alice sequence 1", session, ok)
	}
	if stats := g.Stats(); stats.Boots != 1 || stats.Records != 1 || stats.ActiveSessions != 1 {
		t.Fatalf("stats = %+v, want one record and one active session", stats)
	}
	records := g.Records("boot-a")
	if len(records) != 1 || !reflect.DeepEqual(records[0], rec) {
		t.Fatalf("records = %+v, want the returned start record", records)
	}
}

func TestStartSessionValidatesFields(t *testing.T) {
	g := newUtmpGuard(4, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	at := utmpBootTime.Add(time.Minute)
	if _, err := g.StartSession("boot-a", "", "alice", "h", at); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank terminal error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.StartSession("boot-a", "tty1", "   ", "h", at); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank user error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.StartSession("boot-a", "tty1", "alice-long", "h", at); !errors.Is(err, impl.ErrFieldTooLong) {
		t.Fatalf("long user error = %v, want ErrFieldTooLong", err)
	}
	if _, err := g.StartSession("boot-a", "terminal-long", "bob", "h", at); !errors.Is(err, impl.ErrFieldTooLong) {
		t.Fatalf("long terminal error = %v, want ErrFieldTooLong", err)
	}
	if _, err := g.StartSession("boot-a", "tty1", "bob", "host-long", at); !errors.Is(err, impl.ErrFieldTooLong) {
		t.Fatalf("long host error = %v, want ErrFieldTooLong", err)
	}
	if _, err := g.StartSession("boot-missing", "tty1", "bob", "h", at); !errors.Is(err, impl.ErrBootNotFound) {
		t.Fatalf("unknown boot error = %v, want ErrBootNotFound", err)
	}
	if stats := g.Stats(); stats.Records != 0 || stats.ActiveSessions != 0 {
		t.Fatalf("stats after rejected starts = %+v, want no records", stats)
	}
}

func TestTimeBeforeBootRejected(t *testing.T) {
	g := newUtmpGuard(16, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	if _, err := g.StartSession("boot-a", "tty1", "alice", "h", utmpBootTime.Add(-time.Second)); !errors.Is(err, impl.ErrTimeBeforeBoot) {
		t.Fatalf("early start error = %v, want ErrTimeBeforeBoot", err)
	}
	if stats := g.Stats(); stats.Records != 0 {
		t.Fatalf("records after early start = %d, want 0", stats.Records)
	}
	rec := mustStart(t, g, "boot-a", "tty1", "alice", "h", utmpBootTime)
	if !rec.At.Equal(utmpBootTime) || rec.Seq != 1 {
		t.Fatalf("start exactly at boot time = %+v, want sequence 1", rec)
	}
	if _, err := g.EndSession("boot-a", "tty1", utmpBootTime.Add(-time.Second)); !errors.Is(err, impl.ErrTimeOrder) {
		t.Fatalf("early end error = %v, want ErrTimeOrder", err)
	}
	if _, ok := g.ActiveSession("boot-a", "tty1"); !ok {
		t.Fatal("rejected early end removed the active session")
	}
}

func TestSameTerminalEndsOldSession(t *testing.T) {
	g := newUtmpGuard(16, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	mustStart(t, g, "boot-a", "tty1", "alice", "h1", utmpBootTime.Add(time.Minute))
	second := mustStart(t, g, "boot-a", "tty1", "bob", "h2", utmpBootTime.Add(2*time.Minute))
	if second.Type != impl.RecordStart || second.Seq != 3 || second.User != "bob" || !second.Active {
		t.Fatalf("second start = %+v, want bob at sequence 3", second)
	}
	records := g.Records("boot-a")
	if len(records) != 3 {
		t.Fatalf("record count = %d, want 3", len(records))
	}
	end := records[1]
	if end.Type != impl.RecordEnd || end.Seq != 2 || end.User != "alice" || end.Active {
		t.Fatalf("end record = %+v, want an inactive alice end at sequence 2", end)
	}
	if !end.At.Equal(second.At) {
		t.Fatalf("end time = %v, want the new session time %v", end.At, second.At)
	}
	session, ok := g.ActiveSession("boot-a", "tty1")
	if !ok || session.User != "bob" || session.Seq != 3 {
		t.Fatalf("active session = %+v/%v, want bob at sequence 3", session, ok)
	}
	if stats := g.Stats(); stats.ActiveSessions != 1 || stats.Records != 3 {
		t.Fatalf("stats = %+v, want three records and one active session", stats)
	}
}

func TestDifferentTerminalsHaveIndependentSessions(t *testing.T) {
	g := newUtmpGuard(16, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	mustStart(t, g, "boot-a", "tty1", "alice", "h1", utmpBootTime.Add(time.Minute))
	mustStart(t, g, "boot-a", "tty2", "bob", "h2", utmpBootTime.Add(2*time.Minute))
	first, ok := g.ActiveSession("boot-a", "tty1")
	if !ok || first.User != "alice" {
		t.Fatalf("tty1 session = %+v/%v, want alice", first, ok)
	}
	second, ok := g.ActiveSession("boot-a", "tty2")
	if !ok || second.User != "bob" {
		t.Fatalf("tty2 session = %+v/%v, want bob", second, ok)
	}
	if stats := g.Stats(); stats.Records != 2 || stats.ActiveSessions != 2 {
		t.Fatalf("stats = %+v, want two records and two sessions", stats)
	}
	if _, ok := g.ActiveSession("boot-a", "tty3"); ok {
		t.Fatal("ActiveSession reported an unused terminal as active")
	}
}

func TestEndSessionAppendsEndRecord(t *testing.T) {
	g := newUtmpGuard(16, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	mustStart(t, g, "boot-a", "tty1", "alice", "h1", utmpBootTime.Add(time.Minute))
	rec, err := g.EndSession("boot-a", "tty1", utmpBootTime.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("EndSession failed: %v", err)
	}
	if rec.Type != impl.RecordEnd || rec.Seq != 2 || rec.User != "alice" || rec.Active {
		t.Fatalf("end record = %+v, want inactive alice at sequence 2", rec)
	}
	if _, ok := g.ActiveSession("boot-a", "tty1"); ok {
		t.Fatal("ended session still reported active")
	}
	if stats := g.Stats(); stats.ActiveSessions != 0 || stats.Records != 2 {
		t.Fatalf("stats = %+v, want two records and no active session", stats)
	}
	if _, err := g.EndSession("boot-a", "tty1", utmpBootTime.Add(3*time.Minute)); !errors.Is(err, impl.ErrNoActiveSession) {
		t.Fatalf("second end error = %v, want ErrNoActiveSession", err)
	}
	if _, err := g.EndSession("boot-a", "", utmpBootTime.Add(3*time.Minute)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank terminal error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.EndSession("boot-missing", "tty1", utmpBootTime.Add(3*time.Minute)); !errors.Is(err, impl.ErrBootNotFound) {
		t.Fatalf("unknown boot end error = %v, want ErrBootNotFound", err)
	}
}

func TestEndWithoutActiveSessionFails(t *testing.T) {
	g := newUtmpGuard(16, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	if _, err := g.EndSession("boot-a", "tty1", utmpBootTime.Add(time.Minute)); !errors.Is(err, impl.ErrNoActiveSession) {
		t.Fatalf("empty end error = %v, want ErrNoActiveSession", err)
	}
	if stats := g.Stats(); stats.Records != 0 || stats.ActiveSessions != 0 {
		t.Fatalf("stats = %+v, want no records", stats)
	}
	if _, err := g.EndSession("boot-missing", "tty1", utmpBootTime); !errors.Is(err, impl.ErrBootNotFound) {
		t.Fatalf("unknown boot error = %v, want ErrBootNotFound", err)
	}
}

func TestSequenceMonotonicPerBoot(t *testing.T) {
	g := newUtmpGuard(16, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	mustBoot(t, g, "boot-b", utmpBootTime.Add(24*time.Hour))
	mustStart(t, g, "boot-a", "tty1", "alice", "h1", utmpBootTime.Add(time.Minute))
	if _, err := g.EndSession("boot-a", "tty1", utmpBootTime.Add(2*time.Minute)); err != nil {
		t.Fatalf("EndSession failed: %v", err)
	}
	mustStart(t, g, "boot-a", "tty2", "bob", "h2", utmpBootTime.Add(3*time.Minute))
	mustStart(t, g, "boot-b", "tty1", "carol", "h3", utmpBootTime.Add(24*time.Hour+time.Minute))
	recordsA := g.Records("boot-a")
	for i, rec := range recordsA {
		if rec.Seq != uint64(i+1) {
			t.Fatalf("boot-a record %d sequence = %d, want %d", i, rec.Seq, i+1)
		}
	}
	recordsB := g.Records("boot-b")
	if len(recordsB) != 1 || recordsB[0].Seq != 1 {
		t.Fatalf("boot-b records = %+v, want one sequence 1 record", recordsB)
	}
	rec, ok := g.Record("boot-a", 2)
	if !ok || rec.Type != impl.RecordEnd || rec.User != "alice" {
		t.Fatalf("Record(2) = %+v/%v, want the alice end record", rec, ok)
	}
	if _, ok := g.Record("boot-a", 4); ok {
		t.Fatal("Record returned a sequence that was never appended")
	}
	if stats := g.Stats(); stats.Boots != 2 || stats.Records != 4 || stats.ActiveSessions != 2 {
		t.Fatalf("stats = %+v, want two boots, four records and two active sessions", stats)
	}
}

func TestRecordsScopedToBoot(t *testing.T) {
	g := newUtmpGuard(16, 2)
	secondBoot := utmpBootTime.Add(24 * time.Hour)
	mustBoot(t, g, "boot-a", utmpBootTime)
	mustBoot(t, g, "boot-b", secondBoot)
	mustStart(t, g, "boot-a", "tty1", "alice", "h1", utmpBootTime.Add(time.Hour))
	mustStart(t, g, "boot-b", "tty1", "bob", "h2", secondBoot.Add(time.Hour))
	first, ok := g.ActiveSession("boot-a", "tty1")
	if !ok || first.User != "alice" {
		t.Fatalf("boot-a session = %+v/%v, want alice", first, ok)
	}
	second, ok := g.ActiveSession("boot-b", "tty1")
	if !ok || second.User != "bob" {
		t.Fatalf("boot-b session = %+v/%v, want bob", second, ok)
	}
	if records := g.Records("boot-a"); len(records) != 1 || records[0].User != "alice" {
		t.Fatalf("boot-a records = %+v, want only alice", records)
	}
	if records := g.Records("boot-b"); len(records) != 1 || records[0].User != "bob" {
		t.Fatalf("boot-b records = %+v, want only bob", records)
	}
	if _, err := g.EndSession("boot-a", "tty1", utmpBootTime.Add(2*time.Hour)); err != nil {
		t.Fatalf("EndSession failed: %v", err)
	}
	if _, ok := g.ActiveSession("boot-a", "tty1"); ok {
		t.Fatal("ending boot-a removed its own active session flag incorrectly")
	}
	if second, ok := g.ActiveSession("boot-b", "tty1"); !ok || second.User != "bob" {
		t.Fatalf("ending boot-a affected boot-b: %+v/%v", second, ok)
	}
	if stats := g.Stats(); stats.Boots != 2 || stats.Records != 3 || stats.ActiveSessions != 1 {
		t.Fatalf("stats = %+v, want two boots, three records and one session", stats)
	}
}

func TestRepairBudgetCapsMarkers(t *testing.T) {
	g := newUtmpGuard(16, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	first, err := g.Repair("boot-a", utmpBootTime.Add(time.Minute))
	if err != nil {
		t.Fatalf("first Repair failed: %v", err)
	}
	if first.Type != impl.RecordRepair || first.Active || first.BootID != "boot-a" {
		t.Fatalf("repair record = %+v, want an inactive repair marker", first)
	}
	if _, err := g.Repair("boot-a", utmpBootTime.Add(2*time.Minute)); err != nil {
		t.Fatalf("second Repair failed: %v", err)
	}
	if _, err := g.Repair("boot-a", utmpBootTime.Add(3*time.Minute)); !errors.Is(err, impl.ErrRepairBudget) {
		t.Fatalf("third Repair error = %v, want ErrRepairBudget", err)
	}
	state, _ := g.Boot("boot-a")
	if state.Repairs != 2 || state.Records != 2 {
		t.Fatalf("boot state = %+v, want two repair records", state)
	}
	if stats := g.Stats(); stats.Repairs != 2 {
		t.Fatalf("stats = %+v, want two repairs", stats)
	}
	mustBoot(t, g, "boot-b", utmpBootTime)
	if _, err := g.Repair("boot-b", utmpBootTime.Add(-time.Second)); !errors.Is(err, impl.ErrTimeBeforeBoot) {
		t.Fatalf("early repair error = %v, want ErrTimeBeforeBoot", err)
	}
}

func TestConcurrentStartSameTerminalLeavesOneActive(t *testing.T) {
	g := newUtmpGuard(16, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	const workers = 32
	at := utmpBootTime.Add(time.Minute)
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		user := "user-" + string(rune('a'+i%26))
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.StartSession("boot-a", "tty1", user, "host", at)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent start error = %v, want nil", err)
		}
	}
	session, ok := g.ActiveSession("boot-a", "tty1")
	if !ok || !session.Active {
		t.Fatalf("active session after concurrent starts = %+v/%v, want one session", session, ok)
	}
	if session.User == "" {
		t.Fatal("active session lost its user")
	}
	if stats := g.Stats(); stats.ActiveSessions != 1 || stats.Records != 2*workers-1 {
		t.Fatalf("stats = %+v, want one active session and %d records", stats, 2*workers-1)
	}
	records := g.Records("boot-a")
	if len(records) != 2*workers-1 {
		t.Fatalf("record count = %d, want %d", len(records), 2*workers-1)
	}
}

func TestSnapshotRestorePreservesChain(t *testing.T) {
	g := newUtmpGuard(16, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	mustStart(t, g, "boot-a", "tty1", "alice", "h1", utmpBootTime.Add(time.Minute))
	if _, err := g.EndSession("boot-a", "tty1", utmpBootTime.Add(2*time.Minute)); err != nil {
		t.Fatalf("EndSession failed: %v", err)
	}
	mustStart(t, g, "boot-a", "tty2", "bob", "h2", utmpBootTime.Add(3*time.Minute))
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newUtmpGuard(16, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	gotBoot, ok := restored.Boot("boot-a")
	wantBoot, _ := g.Boot("boot-a")
	if !ok || !reflect.DeepEqual(gotBoot, wantBoot) {
		t.Fatalf("restored boot = %+v/%v, want %+v", gotBoot, ok, wantBoot)
	}
	if got, want := restored.Records("boot-a"), g.Records("boot-a"); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored records = %+v, want %+v", got, want)
	}
	gotSession, ok := restored.ActiveSession("boot-a", "tty2")
	if !ok || gotSession.User != "bob" {
		t.Fatalf("restored session = %+v/%v, want bob", gotSession, ok)
	}
	next := mustStart(t, restored, "boot-a", "tty3", "carol", "h3", utmpBootTime.Add(4*time.Minute))
	if next.Seq != 4 {
		t.Fatalf("next sequence after restore = %d, want 4", next.Seq)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newUtmpGuard(16, 2)
	mustBoot(t, g, "boot-a", utmpBootTime)
	mustStart(t, g, "boot-a", "tty1", "alice", "h1", utmpBootTime.Add(time.Minute))
	beforeStats := g.Stats()
	beforeRecords := g.Records("boot-a")
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if g.Stats() != beforeStats || !reflect.DeepEqual(g.Records("boot-a"), beforeRecords) {
		t.Fatalf("bad restore changed the record chain")
	}
	if session, ok := g.ActiveSession("boot-a", "tty1"); !ok || session.User != "alice" {
		t.Fatalf("session after bad restore = %+v/%v, want alice", session, ok)
	}
}

func TestStatsCountsRecordsAndRepairs(t *testing.T) {
	g := newUtmpGuard(16, 2)
	secondBoot := utmpBootTime.Add(24 * time.Hour)
	mustBoot(t, g, "boot-a", utmpBootTime)
	mustBoot(t, g, "boot-b", secondBoot)
	mustStart(t, g, "boot-a", "tty1", "alice", "h1", utmpBootTime.Add(time.Minute))
	if _, err := g.EndSession("boot-a", "tty1", utmpBootTime.Add(2*time.Minute)); err != nil {
		t.Fatalf("EndSession failed: %v", err)
	}
	mustStart(t, g, "boot-a", "tty2", "bob", "h2", utmpBootTime.Add(3*time.Minute))
	if _, err := g.Repair("boot-a", utmpBootTime.Add(4*time.Minute)); err != nil {
		t.Fatalf("Repair failed: %v", err)
	}
	mustStart(t, g, "boot-b", "tty1", "carol", "h3", secondBoot.Add(time.Minute))
	stats := g.Stats()
	if stats.Boots != 2 || stats.Records != 5 || stats.ActiveSessions != 2 || stats.Repairs != 1 {
		t.Fatalf("stats = %+v, want two boots, five records, two sessions and one repair", stats)
	}
	bootA, _ := g.Boot("boot-a")
	if bootA.Records != 4 || bootA.Active != 1 || bootA.Repairs != 1 {
		t.Fatalf("boot-a state = %+v, want four records, one session and one repair", bootA)
	}
	bootB, _ := g.Boot("boot-b")
	if bootB.Records != 1 || bootB.Active != 1 || bootB.Repairs != 0 {
		t.Fatalf("boot-b state = %+v, want one record and one session", bootB)
	}
}

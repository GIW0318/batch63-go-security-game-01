package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-05"
)

func newCommissionBoard(t *testing.T, entries, daily, maxLocked int) *impl.CommissionBoardReroll {
	t.Helper()
	b, err := impl.NewCommissionBoardReroll(impl.BoardConfig{
		EntryCount:   entries,
		DailyRerolls: daily,
		MaxLocked:    maxLocked,
	})
	if err != nil {
		t.Fatalf("NewCommissionBoardReroll failed: %v", err)
	}
	return b
}

func mustRerollCommission(t *testing.T, b *impl.CommissionBoardReroll, requestID string) impl.RerollResult {
	t.Helper()
	result, err := b.Reroll(impl.RerollRequest{RequestID: requestID})
	if err != nil {
		t.Fatalf("Reroll(%q) failed: %v", requestID, err)
	}
	return result
}

func TestNewCommissionBoardRerollValidatesConfig(t *testing.T) {
	bad := []impl.BoardConfig{
		{EntryCount: 0, DailyRerolls: 3, MaxLocked: 2},
		{EntryCount: 4, DailyRerolls: 0, MaxLocked: 2},
		{EntryCount: 4, DailyRerolls: 3, MaxLocked: 0},
		{EntryCount: 4, DailyRerolls: 3, MaxLocked: 5},
		{EntryCount: 4, DailyRerolls: -1, MaxLocked: 2},
	}
	for _, cfg := range bad {
		if _, err := impl.NewCommissionBoardReroll(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	b, err := impl.NewCommissionBoardReroll(impl.BoardConfig{EntryCount: 4, DailyRerolls: 3, MaxLocked: 2})
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if got := b.Config(); got.EntryCount != 4 || got.DailyRerolls != 3 || got.MaxLocked != 2 {
		t.Fatalf("Config = %+v, want the constructor configuration", got)
	}
	if got := b.Day(); got != 1 {
		t.Fatalf("Day = %d, want 1", got)
	}
}

func TestInitialBoardLayout(t *testing.T) {
	b := newCommissionBoard(t, 4, 3, 2)
	entries := b.Entries()
	if len(entries) != 4 {
		t.Fatalf("Entries length = %d, want 4", len(entries))
	}
	seen := map[string]bool{}
	for i, entry := range entries {
		if entry.Slot != i+1 {
			t.Fatalf("entry %d slot = %d, want %d", i, entry.Slot, i+1)
		}
		if entry.EntryID == "" || seen[entry.EntryID] {
			t.Fatalf("entry %d id = %q, want a unique non-empty id", i, entry.EntryID)
		}
		seen[entry.EntryID] = true
		if entry.Locked || entry.Generation != 1 {
			t.Fatalf("entry %d = %+v, want unlocked generation 1", i, entry)
		}
	}
	first, ok := b.Entry(1)
	if !ok || first != entries[0] {
		t.Fatalf("Entry(1) = %+v/%v, want %+v", first, ok, entries[0])
	}
	if _, ok := b.Entry(0); ok {
		t.Fatal("Entry(0) reported an entry")
	}
	if _, ok := b.Entry(5); ok {
		t.Fatal("Entry(5) reported an entry")
	}
	stats := b.Stats()
	if stats.Day != 1 || stats.Generation != 1 || stats.Locked != 0 || stats.RerollsLeft != 3 || stats.RerollsUsed != 0 || stats.DaysAdvanced != 0 {
		t.Fatalf("stats = %+v, want a fresh board on day 1 generation 1", stats)
	}
}

func TestLockAndUnlockAreIdempotent(t *testing.T) {
	b := newCommissionBoard(t, 4, 3, 2)
	locked, err := b.Lock(2)
	if err != nil {
		t.Fatalf("Lock failed: %v", err)
	}
	if !locked.Locked || locked.Slot != 2 {
		t.Fatalf("locked entry = %+v, want slot 2 locked", locked)
	}
	if _, err := b.Lock(2); err != nil {
		t.Fatalf("repeated Lock failed: %v", err)
	}
	if stats := b.Stats(); stats.Locked != 1 || stats.RerollsLeft != 3 {
		t.Fatalf("stats after lock = %+v, want one lock and the full reroll budget", stats)
	}
	unlocked, err := b.Unlock(2)
	if err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	if unlocked.Locked {
		t.Fatalf("unlocked entry = %+v, want the lock removed", unlocked)
	}
	if _, err := b.Unlock(2); err != nil {
		t.Fatalf("repeated Unlock failed: %v", err)
	}
	if stats := b.Stats(); stats.Locked != 0 || stats.RerollsLeft != 3 {
		t.Fatalf("stats after unlock = %+v, want no lock and the full reroll budget", stats)
	}
}

func TestLockRejectsUnknownSlotsAndExcessLocks(t *testing.T) {
	b := newCommissionBoard(t, 3, 3, 1)
	if _, err := b.Lock(0); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("Lock(0) error = %v, want ErrSlotNotFound", err)
	}
	if _, err := b.Lock(4); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("Lock(4) error = %v, want ErrSlotNotFound", err)
	}
	if _, err := b.Lock(1); err != nil {
		t.Fatalf("Lock(1) failed: %v", err)
	}
	if _, err := b.Lock(2); !errors.Is(err, impl.ErrLockLimit) {
		t.Fatalf("Lock(2) error = %v, want ErrLockLimit", err)
	}
	if entry, _ := b.Entry(2); entry.Locked {
		t.Fatalf("entry 2 = %+v, want it unlocked after the rejected lock", entry)
	}
	if _, err := b.Unlock(0); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("Unlock(0) error = %v, want ErrSlotNotFound", err)
	}
	if stats := b.Stats(); stats.Locked != 1 {
		t.Fatalf("Locked = %d, want 1", stats.Locked)
	}
}

func TestRerollReplacesUnlockedEntriesAndAdvancesGeneration(t *testing.T) {
	b := newCommissionBoard(t, 4, 3, 2)
	before := b.Entries()
	result := mustRerollCommission(t, b, "reroll-1")
	if result.RequestID != "reroll-1" || result.Rejected {
		t.Fatalf("result = %+v, want a settled reroll", result)
	}
	if result.Generation != 2 || result.RerollsLeft != 2 {
		t.Fatalf("result generation/budget = %d/%d, want 2/2", result.Generation, result.RerollsLeft)
	}
	if len(result.Rerolled) != 4 {
		t.Fatalf("rerolled entries = %d, want 4", len(result.Rerolled))
	}
	after := b.Entries()
	for i := range after {
		if after[i].EntryID == before[i].EntryID {
			t.Fatalf("slot %d kept entry id %q, want a fresh entry", after[i].Slot, after[i].EntryID)
		}
		if after[i].Generation != 2 || after[i].Locked {
			t.Fatalf("entry %d = %+v, want an unlocked generation 2 entry", i, after[i])
		}
	}
	stats := b.Stats()
	if stats.Generation != 2 || stats.RerollsLeft != 2 || stats.RerollsUsed != 1 {
		t.Fatalf("stats = %+v, want generation 2 with one reroll used", stats)
	}
}

func TestRerollBudgetExhaustionKeepsBoard(t *testing.T) {
	b := newCommissionBoard(t, 3, 1, 1)
	mustRerollCommission(t, b, "reroll-1")
	before := b.Entries()
	beforeStats := b.Stats()
	if _, err := b.Reroll(impl.RerollRequest{RequestID: "reroll-2"}); !errors.Is(err, impl.ErrRerollBudget) {
		t.Fatalf("reroll beyond budget error = %v, want ErrRerollBudget", err)
	}
	if !reflect.DeepEqual(b.Entries(), before) {
		t.Fatalf("Entries after rejected reroll = %+v, want %+v", b.Entries(), before)
	}
	if stats := b.Stats(); stats != beforeStats {
		t.Fatalf("stats after rejected reroll = %+v, want %+v", stats, beforeStats)
	}
}

func TestRerollIsIdempotentByRequestID(t *testing.T) {
	b := newCommissionBoard(t, 3, 3, 1)
	first := mustRerollCommission(t, b, "reroll-1")
	before := b.Entries()
	second := mustRerollCommission(t, b, "reroll-1")
	if second.Generation != first.Generation || second.RerollsLeft != first.RerollsLeft || len(second.Rerolled) != len(first.Rerolled) {
		t.Fatalf("replayed result = %+v, want the original settlement %+v", second, first)
	}
	if !reflect.DeepEqual(b.Entries(), before) {
		t.Fatalf("Entries after replay = %+v, want %+v", b.Entries(), before)
	}
	if stats := b.Stats(); stats.RerollsUsed != 1 || stats.RerollsLeft != 2 {
		t.Fatalf("stats after replay = %+v, want a single consumed reroll", stats)
	}
}

func TestRerollRejectsBlankRequest(t *testing.T) {
	b := newCommissionBoard(t, 3, 3, 1)
	before := b.Entries()
	if _, err := b.Reroll(impl.RerollRequest{RequestID: ""}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank reroll error = %v, want ErrInvalidRequest", err)
	}
	if !reflect.DeepEqual(b.Entries(), before) {
		t.Fatalf("Entries after blank request = %+v, want %+v", b.Entries(), before)
	}
	if stats := b.Stats(); stats.Generation != 1 || stats.RerollsLeft != 3 || stats.RerollsUsed != 0 {
		t.Fatalf("stats after blank request = %+v, want an untouched board", stats)
	}
}

func TestRerollBatchAdjudicatesByRequestIDAscending(t *testing.T) {
	b := newCommissionBoard(t, 2, 1, 1)
	results, err := b.RerollBatch([]impl.RerollRequest{{RequestID: "reroll-b"}, {RequestID: "reroll-a"}})
	if err != nil {
		t.Fatalf("RerollBatch failed: %v", err)
	}
	if len(results) != 2 || results[0].RequestID != "reroll-a" || results[1].RequestID != "reroll-b" {
		t.Fatalf("results = %+v, want results ordered reroll-a then reroll-b", results)
	}
	if results[0].Rejected || results[0].Generation != 2 || results[0].RerollsLeft != 0 {
		t.Fatalf("first result = %+v, want the accepted reroll", results[0])
	}
	if !results[1].Rejected {
		t.Fatalf("second result = %+v, want the budget rejection", results[1])
	}
	if stats := b.Stats(); stats.Generation != 2 || stats.RerollsLeft != 0 || stats.RerollsUsed != 1 {
		t.Fatalf("stats after batch = %+v, want one consumed reroll", stats)
	}
	before := b.Entries()
	if _, err := b.RerollBatch([]impl.RerollRequest{{RequestID: "reroll-c"}, {RequestID: "reroll-c"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate batch error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.RerollBatch(nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty batch error = %v, want ErrInvalidRequest", err)
	}
	if !reflect.DeepEqual(b.Entries(), before) {
		t.Fatalf("Entries after rejected batches = %+v, want %+v", b.Entries(), before)
	}
}

func TestAdvanceDayRefreshesBoardAndResetsBudget(t *testing.T) {
	b := newCommissionBoard(t, 3, 2, 1)
	mustRerollCommission(t, b, "reroll-1")
	before := b.Entries()
	state, err := b.AdvanceDay()
	if err != nil {
		t.Fatalf("AdvanceDay failed: %v", err)
	}
	if state.Day != 2 || state.Generation != 3 || state.RerollsLeft != 2 {
		t.Fatalf("state = %+v, want day 2 generation 3 with a full budget", state)
	}
	if len(state.Entries) != 3 {
		t.Fatalf("state entries = %d, want 3", len(state.Entries))
	}
	for i, entry := range state.Entries {
		if entry.EntryID == before[i].EntryID {
			t.Fatalf("slot %d kept entry id %q across the day boundary", entry.Slot, entry.EntryID)
		}
		if entry.Generation != 3 || entry.Locked {
			t.Fatalf("entry %d = %+v, want an unlocked generation 3 entry", i, entry)
		}
	}
	stats := b.Stats()
	if stats.Day != 2 || stats.Generation != 3 || stats.RerollsLeft != 2 || stats.DaysAdvanced != 1 || stats.RerollsUsed != 1 {
		t.Fatalf("stats after day boundary = %+v, want day 2 with a reset reroll budget", stats)
	}
}

func TestEntryLookupFollowsSlotOrder(t *testing.T) {
	b := newCommissionBoard(t, 3, 3, 1)
	mustRerollCommission(t, b, "reroll-1")
	entries := b.Entries()
	if len(entries) != 3 || entries[0].Slot != 1 || entries[1].Slot != 2 || entries[2].Slot != 3 {
		t.Fatalf("Entries = %+v, want slots 1..3 in order", entries)
	}
	second, _ := b.Entry(2)
	if second != entries[1] {
		t.Fatalf("Entry(2) = %+v, want %+v", second, entries[1])
	}
	if _, err := b.Lock(2); err != nil {
		t.Fatalf("Lock failed: %v", err)
	}
	second, _ = b.Entry(2)
	if !second.Locked || !b.Entries()[1].Locked {
		t.Fatalf("entry 2 after lock = %+v, want the lock visible in both views", second)
	}
}

func TestStatsReportGenerationAndRerollCounters(t *testing.T) {
	b := newCommissionBoard(t, 4, 3, 2)
	mustRerollCommission(t, b, "reroll-1")
	stats := b.Stats()
	if stats.Day != 1 || stats.Generation != 2 || stats.RerollsLeft != 2 || stats.RerollsUsed != 1 || stats.Locked != 0 {
		t.Fatalf("stats after reroll = %+v, want generation 2 with one used reroll", stats)
	}
	if _, err := b.Lock(2); err != nil {
		t.Fatalf("Lock failed: %v", err)
	}
	stats = b.Stats()
	if stats.Locked != 1 || stats.Generation != 2 || stats.RerollsLeft != 2 || stats.RerollsUsed != 1 {
		t.Fatalf("stats after lock = %+v, want one lock without consuming a reroll", stats)
	}
}

func TestSaveStateRestorePreservesBoard(t *testing.T) {
	b := newCommissionBoard(t, 4, 3, 2)
	mustRerollCommission(t, b, "reroll-1")
	if _, err := b.Lock(2); err != nil {
		t.Fatalf("Lock failed: %v", err)
	}
	data, err := b.SaveState()
	if err != nil {
		t.Fatalf("SaveState failed: %v", err)
	}
	restored := newCommissionBoard(t, 4, 3, 2)
	if err := restored.LoadState(data); err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}
	if restored.Stats() != b.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), b.Stats())
	}
	if !reflect.DeepEqual(restored.Entries(), b.Entries()) {
		t.Fatalf("restored entries = %+v, want %+v", restored.Entries(), b.Entries())
	}
	locked, _ := restored.Entry(2)
	if !locked.Locked || locked.EntryID == "" {
		t.Fatalf("restored entry 2 = %+v, want the lock preserved", locked)
	}
	if got := restored.Stats(); got.Generation != 2 || got.RerollsLeft != 2 || got.Locked != 1 {
		t.Fatalf("restored counters = %+v, want generation 2 with one lock", got)
	}
}

func TestLoadStateRejectsMalformedAndKeepsBoard(t *testing.T) {
	b := newCommissionBoard(t, 3, 3, 1)
	mustRerollCommission(t, b, "reroll-1")
	before := b.Entries()
	beforeStats := b.Stats()
	if err := b.LoadState([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed load error = %v, want ErrBadSnapshot", err)
	}
	if err := b.LoadState(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil load error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(b.Entries(), before) {
		t.Fatalf("Entries after failed load = %+v, want %+v", b.Entries(), before)
	}
	if stats := b.Stats(); stats != beforeStats {
		t.Fatalf("stats after failed load = %+v, want %+v", stats, beforeStats)
	}
}

func TestConcurrentRerollConsumesBudgetOnce(t *testing.T) {
	b := newCommissionBoard(t, 4, 3, 1)
	const workers = 20
	var wg sync.WaitGroup
	results := make(chan impl.RerollResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := b.Reroll(impl.RerollRequest{RequestID: "reroll-1"})
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent reroll error = %v, want nil", err)
		}
	}
	count := 0
	for result := range results {
		count++
		if result.Generation != 2 || result.RerollsLeft != 2 {
			t.Fatalf("concurrent result = %+v, want the single settled generation 2 reroll", result)
		}
	}
	if count != workers {
		t.Fatalf("results = %d, want %d", count, workers)
	}
	stats := b.Stats()
	if stats.Generation != 2 || stats.RerollsLeft != 2 || stats.RerollsUsed != 1 {
		t.Fatalf("stats after concurrent reroll = %+v, want one consumed reroll", stats)
	}
}

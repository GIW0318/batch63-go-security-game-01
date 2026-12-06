package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-01"
)

func newSummonArbiter(t *testing.T, budget, lifetime, window int) *impl.SummonSlotArbiter {
	t.Helper()
	a, err := impl.NewSummonSlotArbiter(impl.SummonConfig{
		SlotBudget:          budget,
		LifetimeFrames:      lifetime,
		RestoreWindowFrames: window,
	})
	if err != nil {
		t.Fatalf("NewSummonSlotArbiter failed: %v", err)
	}
	return a
}

func mustSummon(t *testing.T, a *impl.SummonSlotArbiter, requestID, summonerID, summonID string, lifetime int) impl.SummonContract {
	t.Helper()
	contract, err := a.Summon(impl.SummonRequest{
		RequestID:      requestID,
		SummonerID:     summonerID,
		SummonID:       summonID,
		LifetimeFrames: lifetime,
	})
	if err != nil {
		t.Fatalf("Summon(%q) failed: %v", summonID, err)
	}
	return contract
}

func TestNewSummonSlotArbiterValidatesConfig(t *testing.T) {
	bad := []impl.SummonConfig{
		{SlotBudget: 0, LifetimeFrames: 3, RestoreWindowFrames: 1},
		{SlotBudget: 2, LifetimeFrames: 0, RestoreWindowFrames: 1},
		{SlotBudget: 2, LifetimeFrames: 3, RestoreWindowFrames: -1},
	}
	for _, cfg := range bad {
		if _, err := impl.NewSummonSlotArbiter(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	a, err := impl.NewSummonSlotArbiter(impl.SummonConfig{SlotBudget: 2, LifetimeFrames: 3, RestoreWindowFrames: 1})
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if got := a.Config(); got.SlotBudget != 2 || got.LifetimeFrames != 3 || got.RestoreWindowFrames != 1 {
		t.Fatalf("Config = %+v, want budget 2 lifetime 3 window 1", got)
	}
	a.SetFrame(7)
	if got := a.Frame(); got != 7 {
		t.Fatalf("Frame = %d, want 7", got)
	}
}

func TestSummonOccupiesLowestFreeSlotAndCapsLifetime(t *testing.T) {
	a := newSummonArbiter(t, 3, 5, 2)
	a.SetFrame(10)
	first := mustSummon(t, a, "req-1", "player-1", "summon-1", 0)
	if first.Slot != 1 || first.State != impl.SummonActive || first.RemainingFrames != 5 || first.SummonedFrame != 10 {
		t.Fatalf("first contract = %+v, want slot 1 active with 5 remaining frames", first)
	}
	second := mustSummon(t, a, "req-2", "player-1", "summon-2", 3)
	if second.Slot != 2 || second.RemainingFrames != 3 {
		t.Fatalf("second contract = %+v, want slot 2 with 3 remaining frames", second)
	}
	third := mustSummon(t, a, "req-3", "player-1", "summon-3", 90)
	if third.Slot != 3 || third.RemainingFrames != 5 {
		t.Fatalf("third contract = %+v, want slot 3 capped at 5 remaining frames", third)
	}
	stats := a.Stats()
	if stats.Active != 3 || stats.FreeSlots != 0 {
		t.Fatalf("stats = %+v, want three active contracts and no free slot", stats)
	}
}

func TestSummonIsIdempotentByRequestAndSummonIdentity(t *testing.T) {
	a := newSummonArbiter(t, 2, 5, 1)
	a.SetFrame(4)
	first := mustSummon(t, a, "req-1", "player-1", "summon-1", 5)
	replay := mustSummon(t, a, "req-1", "player-1", "summon-1", 5)
	if replay.SummonID != first.SummonID || replay.Slot != first.Slot || replay.State != impl.SummonActive {
		t.Fatalf("replay = %+v, want the original contract on slot %d", replay, first.Slot)
	}
	reused := mustSummon(t, a, "req-2", "player-1", "summon-1", 5)
	if reused.Slot != first.Slot || reused.RequestID != "req-1" {
		t.Fatalf("reused identity = %+v, want the original request and slot", reused)
	}
	stats := a.Stats()
	if stats.Active != 1 || stats.FreeSlots != 1 {
		t.Fatalf("stats = %+v, want one active contract and one free slot", stats)
	}
}

func TestSummonRejectsInvalidRequestsAndRetiredIdentity(t *testing.T) {
	a := newSummonArbiter(t, 2, 2, 1)
	bad := []impl.SummonRequest{
		{RequestID: "", SummonerID: "player-1", SummonID: "summon-1", LifetimeFrames: 1},
		{RequestID: "req-1", SummonerID: " ", SummonID: "summon-1", LifetimeFrames: 1},
		{RequestID: "req-1", SummonerID: "player-1", SummonID: "", LifetimeFrames: 1},
		{RequestID: "req-1", SummonerID: "player-1", SummonID: "summon-1", LifetimeFrames: -1},
	}
	for _, req := range bad {
		if _, err := a.Summon(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Summon(%+v) error = %v, want ErrInvalidRequest", req, err)
		}
	}
	if stats := a.Stats(); stats.Active != 0 || stats.FreeSlots != 2 {
		t.Fatalf("stats after rejected requests = %+v, want an empty arbiter", stats)
	}
	mustSummon(t, a, "req-1", "player-1", "summon-1", 1)
	if _, err := a.Advance(1); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if _, err := a.Summon(impl.SummonRequest{RequestID: "req-2", SummonerID: "player-1", SummonID: "summon-1", LifetimeFrames: 1}); !errors.Is(err, impl.ErrSummonRetired) {
		t.Fatalf("retired identity error = %v, want ErrSummonRetired", err)
	}
}

func TestSummonWithoutFreeSlotKeepsExistingContracts(t *testing.T) {
	a := newSummonArbiter(t, 1, 5, 1)
	a.SetFrame(2)
	mustSummon(t, a, "req-1", "player-1", "summon-1", 5)
	if _, err := a.Summon(impl.SummonRequest{RequestID: "req-2", SummonerID: "player-1", SummonID: "summon-2", LifetimeFrames: 5}); !errors.Is(err, impl.ErrNoSlot) {
		t.Fatalf("summon without free slot error = %v, want ErrNoSlot", err)
	}
	kept, ok := a.Lookup("summon-1")
	if !ok || kept.Slot != 1 || kept.RemainingFrames != 5 || kept.State != impl.SummonActive {
		t.Fatalf("existing contract after rejection = %+v/%v, want slot 1 with 5 remaining frames", kept, ok)
	}
	if _, ok := a.Lookup("summon-2"); ok {
		t.Fatal("rejected summon left a contract behind")
	}
	stats := a.Stats()
	if stats.Active != 1 || stats.FreeSlots != 0 {
		t.Fatalf("stats after rejection = %+v, want one active contract and no free slot", stats)
	}
}

func TestSummonBatchAdjudicatesByRequestIDAscending(t *testing.T) {
	a := newSummonArbiter(t, 2, 5, 1)
	a.SetFrame(1)
	outcomes, err := a.SummonBatch([]impl.SummonRequest{
		{RequestID: "req-b", SummonerID: "player-1", SummonID: "summon-b", LifetimeFrames: 5},
		{RequestID: "req-a", SummonerID: "player-1", SummonID: "summon-a", LifetimeFrames: 5},
	})
	if err != nil {
		t.Fatalf("SummonBatch failed: %v", err)
	}
	if len(outcomes) != 2 || outcomes[0].RequestID != "req-a" || outcomes[1].RequestID != "req-b" {
		t.Fatalf("outcomes = %+v, want results ordered req-a then req-b", outcomes)
	}
	if outcomes[0].Rejected || outcomes[1].Rejected {
		t.Fatalf("outcomes = %+v, want both requests accepted", outcomes)
	}
	if outcomes[0].Contract.Slot != 1 || outcomes[1].Contract.Slot != 2 {
		t.Fatalf("slots = %d/%d, want the lowest free slots assigned in adjudication order", outcomes[0].Contract.Slot, outcomes[1].Contract.Slot)
	}
	overflow, err := a.SummonBatch([]impl.SummonRequest{
		{RequestID: "req-d", SummonerID: "player-1", SummonID: "summon-d", LifetimeFrames: 5},
		{RequestID: "req-c", SummonerID: "player-1", SummonID: "summon-c", LifetimeFrames: 5},
	})
	if err != nil {
		t.Fatalf("overflow batch failed: %v", err)
	}
	if len(overflow) != 2 || !overflow[0].Rejected || !overflow[1].Rejected {
		t.Fatalf("overflow outcomes = %+v, want both requests rejected", overflow)
	}
	stats := a.Stats()
	if stats.Active != 2 || stats.FreeSlots != 0 {
		t.Fatalf("stats = %+v, want the two original contracts and no free slot", stats)
	}
}

func TestSummonBatchRejectsMalformedBatches(t *testing.T) {
	a := newSummonArbiter(t, 3, 5, 1)
	if _, err := a.SummonBatch(nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty batch error = %v, want ErrInvalidRequest", err)
	}
	duplicateRequest := []impl.SummonRequest{
		{RequestID: "req-1", SummonerID: "player-1", SummonID: "summon-1", LifetimeFrames: 2},
		{RequestID: "req-1", SummonerID: "player-1", SummonID: "summon-2", LifetimeFrames: 2},
	}
	if _, err := a.SummonBatch(duplicateRequest); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate request batch error = %v, want ErrInvalidRequest", err)
	}
	duplicateSummon := []impl.SummonRequest{
		{RequestID: "req-1", SummonerID: "player-1", SummonID: "summon-1", LifetimeFrames: 2},
		{RequestID: "req-2", SummonerID: "player-1", SummonID: "summon-1", LifetimeFrames: 2},
	}
	if _, err := a.SummonBatch(duplicateSummon); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate summon batch error = %v, want ErrInvalidRequest", err)
	}
	blankSummoner := []impl.SummonRequest{
		{RequestID: "req-1", SummonerID: "", SummonID: "summon-1", LifetimeFrames: 2},
	}
	if _, err := a.SummonBatch(blankSummoner); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank summoner batch error = %v, want ErrInvalidRequest", err)
	}
	stats := a.Stats()
	if stats.Active != 0 || stats.FreeSlots != 3 {
		t.Fatalf("stats after rejected batches = %+v, want an empty arbiter", stats)
	}
}

func TestAdvanceReclaimsExpiredContracts(t *testing.T) {
	a := newSummonArbiter(t, 4, 3, 1)
	a.SetFrame(5)
	mustSummon(t, a, "req-1", "player-1", "summon-1", 3)
	mustSummon(t, a, "req-2", "player-1", "summon-2", 1)
	mustSummon(t, a, "req-3", "player-1", "summon-3", 1)
	events, err := a.Advance(1)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("events = %+v, want two reclaims at frame 6", events)
	}
	if events[0].Slot != 2 || events[1].Slot != 3 || events[0].Frame != 6 || events[1].Frame != 6 {
		t.Fatalf("events = %+v, want reclaims of slot 2 and slot 3 at frame 6 in slot order", events)
	}
	if events[0].Kind != impl.SummonEventReclaimed {
		t.Fatalf("event kind = %v, want SummonEventReclaimed", events[0].Kind)
	}
	kept, _ := a.Lookup("summon-1")
	if kept.State != impl.SummonActive || kept.RemainingFrames != 2 {
		t.Fatalf("summon-1 = %+v, want active with 2 remaining frames", kept)
	}
	if gone, _ := a.Lookup("summon-2"); gone.State != impl.SummonReclaimed {
		t.Fatalf("summon-2 state = %v, want SummonReclaimed", gone.State)
	}
	second, err := a.Advance(2)
	if err != nil {
		t.Fatalf("second Advance failed: %v", err)
	}
	if len(second) != 1 || second[0].SummonID != "summon-1" || second[0].Frame != 8 {
		t.Fatalf("second events = %+v, want summon-1 reclaimed at frame 8", second)
	}
	stats := a.Stats()
	if stats.Active != 0 || stats.FreeSlots != 4 || stats.Reclaimed != 3 {
		t.Fatalf("stats = %+v, want no active contract and three reclaims", stats)
	}
}

func TestAdvanceRejectsNegativeFrames(t *testing.T) {
	a := newSummonArbiter(t, 2, 4, 1)
	a.SetFrame(3)
	mustSummon(t, a, "req-1", "player-1", "summon-1", 4)
	if _, err := a.Advance(-1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("Advance(-1) error = %v, want ErrInvalidFrame", err)
	}
	contract, ok := a.Lookup("summon-1")
	if !ok || contract.RemainingFrames != 4 || contract.State != impl.SummonActive {
		t.Fatalf("contract after failed advance = %+v/%v, want an untouched active contract", contract, ok)
	}
	if got := a.Frame(); got != 3 {
		t.Fatalf("Frame after failed advance = %d, want 3", got)
	}
	events, err := a.Advance(0)
	if err != nil || len(events) != 0 {
		t.Fatalf("Advance(0) = %v/%d, want no events and no error", err, len(events))
	}
}

func TestLeaveAreaSuspendsAndPausesLifetime(t *testing.T) {
	a := newSummonArbiter(t, 3, 5, 3)
	a.SetFrame(10)
	mustSummon(t, a, "req-1", "player-1", "summon-1", 5)
	mustSummon(t, a, "req-2", "player-1", "summon-2", 4)
	mustSummon(t, a, "req-3", "player-2", "summon-3", 5)
	if _, err := a.Advance(1); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	count, err := a.LeaveArea("player-1")
	if err != nil || count != 2 {
		t.Fatalf("LeaveArea = %d/%v, want two suspended contracts", count, err)
	}
	first, _ := a.Lookup("summon-1")
	if first.State != impl.SummonSuspended || first.RemainingFrames != 4 || first.SuspendedFrame != 11 {
		t.Fatalf("summon-1 after leave = %+v, want suspended at frame 11 with 4 remaining frames", first)
	}
	if _, err := a.Advance(2); err != nil {
		t.Fatalf("Advance during suspension failed: %v", err)
	}
	paused, _ := a.Lookup("summon-1")
	if paused.RemainingFrames != 4 || paused.SuspendedFrames != 2 {
		t.Fatalf("summon-1 during suspension = %+v, want paused lifetime and 2 suspended frames", paused)
	}
	if again, err := a.LeaveArea("player-1"); err != nil || again != 0 {
		t.Fatalf("second LeaveArea = %d/%v, want zero newly suspended contracts", again, err)
	}
	if moved, _ := a.Lookup("summon-1"); moved.SuspendedFrame != 11 {
		t.Fatalf("second LeaveArea moved the suspend frame to %d", moved.SuspendedFrame)
	}
	restored, err := a.ReturnToArea("player-1")
	if err != nil || restored != 2 {
		t.Fatalf("ReturnToArea = %d/%v, want two restored contracts", restored, err)
	}
	back, _ := a.Lookup("summon-1")
	if back.State != impl.SummonActive || back.RemainingFrames != 4 {
		t.Fatalf("summon-1 after return = %+v, want active with 4 remaining frames", back)
	}
	stats := a.Stats()
	if stats.Active != 3 || stats.Suspended != 0 {
		t.Fatalf("stats after return = %+v, want three active contracts", stats)
	}
}

func TestReturnToAreaReclaimsContractsBeyondWindow(t *testing.T) {
	a := newSummonArbiter(t, 1, 10, 2)
	a.SetFrame(1)
	mustSummon(t, a, "req-1", "player-1", "summon-1", 10)
	if count, err := a.LeaveArea("player-1"); err != nil || count != 1 {
		t.Fatalf("LeaveArea = %d/%v, want one suspended contract", count, err)
	}
	if _, err := a.Advance(2); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if contract, _ := a.Lookup("summon-1"); contract.State != impl.SummonSuspended || contract.RemainingFrames != 10 {
		t.Fatalf("contract at the window edge = %+v, want suspended with the lifetime untouched", contract)
	}
	events, err := a.Advance(1)
	if err != nil {
		t.Fatalf("Advance beyond window failed: %v", err)
	}
	if len(events) != 1 || events[0].SummonID != "summon-1" || events[0].Frame != 4 {
		t.Fatalf("events = %+v, want summon-1 reclaimed at frame 4", events)
	}
	if restored, err := a.ReturnToArea("player-1"); err != nil || restored != 0 {
		t.Fatalf("ReturnToArea beyond window = %d/%v, want no restored contract", restored, err)
	}
	stats := a.Stats()
	if stats.Active != 0 || stats.Suspended != 0 || stats.FreeSlots != 1 {
		t.Fatalf("stats after window expiry = %+v, want the slot released", stats)
	}
}

func TestDismissMarksContractDismissed(t *testing.T) {
	a := newSummonArbiter(t, 2, 5, 1)
	mustSummon(t, a, "req-1", "player-1", "summon-1", 5)
	if err := a.Dismiss("summon-1"); err != nil {
		t.Fatalf("Dismiss failed: %v", err)
	}
	contract, ok := a.Lookup("summon-1")
	if !ok || contract.State != impl.SummonDismissed {
		t.Fatalf("contract after dismiss = %+v/%v, want SummonDismissed", contract, ok)
	}
	if err := a.Dismiss("summon-1"); !errors.Is(err, impl.ErrSummonNotActive) {
		t.Fatalf("second dismiss error = %v, want ErrSummonNotActive", err)
	}
	if err := a.Dismiss("summon-unknown"); !errors.Is(err, impl.ErrSummonNotFound) {
		t.Fatalf("unknown dismiss error = %v, want ErrSummonNotFound", err)
	}
}

func TestActiveReturnsSummonerContractsInSlotOrder(t *testing.T) {
	a := newSummonArbiter(t, 4, 5, 1)
	mustSummon(t, a, "req-1", "player-1", "summon-1", 5)
	mustSummon(t, a, "req-2", "player-1", "summon-2", 5)
	mustSummon(t, a, "req-3", "player-2", "summon-3", 5)
	first := a.Active("player-1")
	if len(first) != 2 {
		t.Fatalf("Active(player-1) length = %d, want 2", len(first))
	}
	if first[0].SummonID != "summon-1" || first[1].SummonID != "summon-2" || first[0].Slot != 1 || first[1].Slot != 2 {
		t.Fatalf("Active(player-1) = %+v, want summon-1 and summon-2 in slot order", first)
	}
	second := a.Active("player-2")
	if len(second) != 1 || second[0].SummonID != "summon-3" {
		t.Fatalf("Active(player-2) = %+v, want only summon-3", second)
	}
	if other := a.Active("player-missing"); len(other) != 0 {
		t.Fatalf("Active(player-missing) = %+v, want an empty slice", other)
	}
}

func TestSnapshotRestorePreservesSuspendedContracts(t *testing.T) {
	a := newSummonArbiter(t, 3, 5, 2)
	a.SetFrame(7)
	mustSummon(t, a, "req-1", "player-1", "summon-1", 5)
	mustSummon(t, a, "req-2", "player-2", "summon-2", 4)
	if _, err := a.Advance(1); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if count, err := a.LeaveArea("player-1"); err != nil || count != 1 {
		t.Fatalf("LeaveArea = %d/%v, want one suspended contract", count, err)
	}
	if _, err := a.Advance(1); err != nil {
		t.Fatalf("second Advance failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSummonArbiter(t, 3, 5, 2)
	restored.SetFrame(100)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	first, ok := restored.Lookup("summon-1")
	if !ok || first.State != impl.SummonSuspended || first.RemainingFrames != 4 || first.SuspendedFrames != 1 {
		t.Fatalf("restored summon-1 = %+v/%v, want the suspended contract with one suspended frame", first, ok)
	}
	if second, _ := restored.Lookup("summon-2"); second.RemainingFrames != 2 {
		t.Fatalf("restored summon-2 = %+v, want 2 remaining frames", second)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after, _ := restored.Lookup("summon-2"); after.RemainingFrames != 2 {
		t.Fatalf("failed restore changed summon-2 to %+v", after)
	}
}

func TestConcurrentSummonRespectsSlotBudget(t *testing.T) {
	a := newSummonArbiter(t, 4, 10, 2)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan struct {
		contract impl.SummonContract
		err      error
	}, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			contract, err := a.Summon(impl.SummonRequest{
				RequestID:      fmt.Sprintf("req-%d", i),
				SummonerID:     "player-1",
				SummonID:       fmt.Sprintf("summon-%d", i),
				LifetimeFrames: 10,
			})
			results <- struct {
				contract impl.SummonContract
				err      error
			}{contract, err}
		}(i)
	}
	wg.Wait()
	close(results)
	accepted := 0
	slots := make(map[int]bool)
	for result := range results {
		if result.err != nil {
			if !errors.Is(result.err, impl.ErrNoSlot) {
				t.Fatalf("concurrent summon error = %v, want ErrNoSlot or nil", result.err)
			}
			continue
		}
		accepted++
		if result.contract.Slot < 1 || result.contract.Slot > 4 {
			t.Fatalf("accepted slot = %d, want a slot within the budget", result.contract.Slot)
		}
		if slots[result.contract.Slot] {
			t.Fatalf("slot %d was handed out twice", result.contract.Slot)
		}
		slots[result.contract.Slot] = true
	}
	if accepted != 4 || len(slots) != 4 {
		t.Fatalf("accepted = %d with %d slots, want exactly 4 distinct slots", accepted, len(slots))
	}
	stats := a.Stats()
	if stats.Active != 4 || stats.FreeSlots != 0 {
		t.Fatalf("stats after concurrent summon = %+v, want the budget fully occupied", stats)
	}
}

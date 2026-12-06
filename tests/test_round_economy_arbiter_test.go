package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-13"
)

func economyConfig() impl.RoundEconomyConfig {
	return impl.RoundEconomyConfig{
		StartingCredits:      10,
		CreditCap:            100,
		WinCredits:           5,
		LossCredits:          2,
		LossCompensationBase: 1,
		LossCompensationStep: 2,
		LossCompensationCap:  5,
		MaxBuysPerRound:      3,
		CarrySlots:           3,
	}
}

func newEconomy(cfg impl.RoundEconomyConfig) *impl.RoundEconomyArbiter {
	return impl.NewRoundEconomyArbiter(cfg)
}

func mustRegister(t *testing.T, a *impl.RoundEconomyArbiter, side string) {
	t.Helper()
	if err := a.RegisterSide(side); err != nil {
		t.Fatalf("RegisterSide(%q) failed: %v", side, err)
	}
}

func mustBuy(t *testing.T, a *impl.RoundEconomyArbiter, side, requestID, itemID string, cost, slots int, frame int64) impl.RoundPurchase {
	t.Helper()
	purchase, err := a.Buy(side, requestID, itemID, cost, slots, frame)
	if err != nil {
		t.Fatalf("Buy(%q, %q) failed: %v", requestID, itemID, err)
	}
	return purchase
}

func TestRegisterSideStartsFirstPurchasePhase(t *testing.T) {
	a := newEconomy(economyConfig())
	if err := a.RegisterSide(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank side error = %v, want ErrInvalidRequest", err)
	}
	mustRegister(t, a, "alpha")
	if err := a.RegisterSide("alpha"); !errors.Is(err, impl.ErrSideExists) {
		t.Fatalf("duplicate side error = %v, want ErrSideExists", err)
	}
	account, ok := a.Account("alpha")
	if !ok {
		t.Fatal("Account missed the registered side")
	}
	if account.Credits != 10 || account.Round != 1 || account.Phase != impl.PhasePurchase || account.LossStreak != 0 {
		t.Fatalf("account = %+v, want 10 credits in round 1 purchase phase", account)
	}
	if len(account.Carried) != 0 || len(account.Purchases) != 0 {
		t.Fatalf("fresh account = %+v, want no carried items or purchases", account)
	}
	if phase, ok := a.Phase("alpha"); !ok || phase != impl.PhasePurchase {
		t.Fatalf("Phase = %q/%v, want purchase", phase, ok)
	}
	if _, ok := a.Account("ghost"); ok {
		t.Fatal("Account reported an unregistered side")
	}
	if cfg := a.Config(); cfg.StartingCredits != 10 || cfg.CarrySlots != 3 {
		t.Fatalf("Config = %+v, want the configured bounds", cfg)
	}
}

func TestBuyChargesCreditsAndCarriesItem(t *testing.T) {
	a := newEconomy(economyConfig())
	mustRegister(t, a, "alpha")
	purchase := mustBuy(t, a, "alpha", "req-1", "rifle", 3, 1, 1)
	if purchase.Round != 1 || purchase.ItemID != "rifle" || purchase.Cost != 3 || purchase.Slots != 1 || purchase.Revoked {
		t.Fatalf("purchase = %+v, want a first-round rifle purchase", purchase)
	}
	account, _ := a.Account("alpha")
	if account.Credits != 7 {
		t.Fatalf("credits after buy = %d, want 7", account.Credits)
	}
	if !reflect.DeepEqual(account.Carried, []string{"rifle"}) {
		t.Fatalf("carried = %v, want [rifle]", account.Carried)
	}
	if len(account.Purchases) != 1 || account.Purchases[0] != purchase {
		t.Fatalf("purchases = %+v, want the accepted purchase", account.Purchases)
	}
	if carried := a.Carried("alpha"); !reflect.DeepEqual(carried, []string{"rifle"}) {
		t.Fatalf("Carried = %v, want [rifle]", carried)
	}
	stats := a.Stats()
	if stats.Sides != 1 || stats.TotalCredits != 7 || stats.ActivePurchases != 1 || stats.RevokedPurchases != 0 {
		t.Fatalf("stats = %+v, want one side and one active purchase", stats)
	}
}

func TestBuyIsIdempotentPerRequestID(t *testing.T) {
	a := newEconomy(economyConfig())
	mustRegister(t, a, "alpha")
	first := mustBuy(t, a, "alpha", "req-1", "rifle", 3, 1, 1)
	again := mustBuy(t, a, "alpha", "req-1", "rifle", 3, 1, 1)
	if again != first {
		t.Fatalf("repeated request = %+v, want %+v", again, first)
	}
	account, _ := a.Account("alpha")
	if account.Credits != 7 || len(account.Carried) != 1 {
		t.Fatalf("account after repeated request = %+v, want a single charge", account)
	}
	if _, err := a.Buy("alpha", "req-1", "armor", 3, 1, 1); !errors.Is(err, impl.ErrRequestConflict) {
		t.Fatalf("conflicting request error = %v, want ErrRequestConflict", err)
	}
	account, _ = a.Account("alpha")
	if account.Credits != 7 || !reflect.DeepEqual(account.Carried, []string{"rifle"}) {
		t.Fatalf("account after conflict = %+v, want the first purchase only", account)
	}
}

func TestBuyRejectsInsufficientCredits(t *testing.T) {
	cfg := economyConfig()
	cfg.StartingCredits = 2
	a := newEconomy(cfg)
	mustRegister(t, a, "alpha")
	if _, err := a.Buy("alpha", "req-1", "rifle", 3, 1, 1); !errors.Is(err, impl.ErrInsufficientCredits) {
		t.Fatalf("overdraft error = %v, want ErrInsufficientCredits", err)
	}
	account, _ := a.Account("alpha")
	if account.Credits != 2 || len(account.Carried) != 0 || len(account.Purchases) != 0 {
		t.Fatalf("account after overdraft = %+v, want untouched credits and loadout", account)
	}
	if stats := a.Stats(); stats.ActivePurchases != 0 {
		t.Fatalf("active purchases = %d, want 0", stats.ActivePurchases)
	}
}

func TestBuyRejectsExhaustedCarrySlots(t *testing.T) {
	cfg := economyConfig()
	cfg.CarrySlots = 2
	a := newEconomy(cfg)
	mustRegister(t, a, "alpha")
	mustBuy(t, a, "alpha", "req-1", "rifle", 1, 2, 1)
	if _, err := a.Buy("alpha", "req-2", "armor", 1, 1, 2); !errors.Is(err, impl.ErrSlotsExhausted) {
		t.Fatalf("slot-exhausted error = %v, want ErrSlotsExhausted", err)
	}
	account, _ := a.Account("alpha")
	if account.Credits != 9 || !reflect.DeepEqual(account.Carried, []string{"rifle"}) {
		t.Fatalf("account after slot rejection = %+v, want 9 credits and one rifle", account)
	}
}

func TestBuyRespectsPerRoundBudgetAndRevokeFreesIt(t *testing.T) {
	cfg := economyConfig()
	cfg.MaxBuysPerRound = 2
	a := newEconomy(cfg)
	mustRegister(t, a, "alpha")
	mustBuy(t, a, "alpha", "req-1", "rifle", 1, 1, 1)
	mustBuy(t, a, "alpha", "req-2", "armor", 1, 1, 2)
	if _, err := a.Buy("alpha", "req-3", "boots", 1, 1, 3); !errors.Is(err, impl.ErrBuyBudget) {
		t.Fatalf("over-budget error = %v, want ErrBuyBudget", err)
	}
	account, _ := a.Account("alpha")
	if account.Credits != 8 || len(account.Carried) != 2 {
		t.Fatalf("account at buy budget = %+v, want 8 credits and two items", account)
	}
	if _, err := a.Revoke("alpha", "req-1"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	mustBuy(t, a, "alpha", "req-3", "boots", 1, 1, 4)
	account, _ = a.Account("alpha")
	if account.Credits != 8 {
		t.Fatalf("credits after budget release = %d, want 8", account.Credits)
	}
	if !reflect.DeepEqual(account.Carried, []string{"armor", "boots"}) {
		t.Fatalf("carried = %v, want [armor boots]", account.Carried)
	}
}

func TestRevokeRefundsCreditsAndSlots(t *testing.T) {
	a := newEconomy(economyConfig())
	mustRegister(t, a, "alpha")
	mustBuy(t, a, "alpha", "req-1", "armor", 4, 2, 1)
	revoked, err := a.Revoke("alpha", "req-1")
	if err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if !revoked.Revoked || revoked.ItemID != "armor" {
		t.Fatalf("revoked purchase = %+v, want a revoked armor purchase", revoked)
	}
	account, _ := a.Account("alpha")
	if account.Credits != 10 || len(account.Carried) != 0 {
		t.Fatalf("account after revoke = %+v, want full refund and an empty loadout", account)
	}
	if _, err := a.Revoke("alpha", "req-1"); !errors.Is(err, impl.ErrAlreadyRevoked) {
		t.Fatalf("second revoke error = %v, want ErrAlreadyRevoked", err)
	}
	if _, err := a.Revoke("alpha", "req-missing"); !errors.Is(err, impl.ErrPurchaseNotFound) {
		t.Fatalf("unknown purchase error = %v, want ErrPurchaseNotFound", err)
	}
	if _, err := a.Revoke("ghost", "req-1"); !errors.Is(err, impl.ErrSideNotFound) {
		t.Fatalf("unknown side error = %v, want ErrSideNotFound", err)
	}
	stats := a.Stats()
	if stats.ActivePurchases != 0 || stats.RevokedPurchases != 1 {
		t.Fatalf("stats after revoke = %+v, want one revoked purchase", stats)
	}
}

func TestEnterCombatLocksBuysAndRevocations(t *testing.T) {
	a := newEconomy(economyConfig())
	mustRegister(t, a, "alpha")
	mustBuy(t, a, "alpha", "req-1", "rifle", 2, 1, 1)
	if err := a.EnterCombat("alpha", 5); err != nil {
		t.Fatalf("EnterCombat failed: %v", err)
	}
	if phase, _ := a.Phase("alpha"); phase != impl.PhaseCombat {
		t.Fatalf("phase = %q, want combat", phase)
	}
	if _, err := a.Buy("alpha", "req-2", "armor", 1, 1, 6); !errors.Is(err, impl.ErrPhaseLocked) {
		t.Fatalf("buy in combat error = %v, want ErrPhaseLocked", err)
	}
	if _, err := a.Revoke("alpha", "req-1"); !errors.Is(err, impl.ErrPhaseLocked) {
		t.Fatalf("revoke in combat error = %v, want ErrPhaseLocked", err)
	}
	if err := a.EnterCombat("alpha", 7); !errors.Is(err, impl.ErrPhase) {
		t.Fatalf("second EnterCombat error = %v, want ErrPhase", err)
	}
	if _, err := a.Buy("alpha", "req-3", "boots", 1, 1, 4); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward-frame buy error = %v, want ErrFrameOrder", err)
	}
	account, _ := a.Account("alpha")
	if account.Credits != 8 || !reflect.DeepEqual(account.Carried, []string{"rifle"}) {
		t.Fatalf("account after locked attempts = %+v, want 8 credits and one rifle", account)
	}
}

func TestRevokeRejectsPreviousRoundPurchase(t *testing.T) {
	a := newEconomy(economyConfig())
	mustRegister(t, a, "alpha")
	mustBuy(t, a, "alpha", "req-1", "rifle", 3, 1, 1)
	if err := a.EnterCombat("alpha", 5); err != nil {
		t.Fatalf("EnterCombat failed: %v", err)
	}
	if _, err := a.ResolveRound("alpha", true, true, 6); err != nil {
		t.Fatalf("ResolveRound failed: %v", err)
	}
	if _, err := a.Revoke("alpha", "req-1"); !errors.Is(err, impl.ErrRevokeClosed) {
		t.Fatalf("previous-round revoke error = %v, want ErrRevokeClosed", err)
	}
	account, _ := a.Account("alpha")
	if account.Round != 2 || account.Phase != impl.PhasePurchase {
		t.Fatalf("account after settlement = %+v, want round 2 purchase phase", account)
	}
	mustBuy(t, a, "alpha", "req-2", "armor", 1, 1, 7)
	account, _ = a.Account("alpha")
	if account.Credits != 11 {
		t.Fatalf("credits after new-round buy = %d, want 11", account.Credits)
	}
}

func TestResolveRoundRewardsAndReopensPurchase(t *testing.T) {
	a := newEconomy(economyConfig())
	mustRegister(t, a, "alpha")
	mustBuy(t, a, "alpha", "req-1", "rifle", 3, 1, 1)
	if err := a.EnterCombat("alpha", 5); err != nil {
		t.Fatalf("EnterCombat failed: %v", err)
	}
	summary, err := a.ResolveRound("alpha", true, true, 6)
	if err != nil {
		t.Fatalf("ResolveRound failed: %v", err)
	}
	if summary.Round != 1 || summary.Reward != 5 || summary.Compensation != 0 || summary.Credits != 12 {
		t.Fatalf("summary = %+v, want round 1 with 5 reward and 12 credits", summary)
	}
	if summary.LossStreak != 0 || summary.CarriedItems != 1 {
		t.Fatalf("summary = %+v, want no streak and one carried item", summary)
	}
	account, _ := a.Account("alpha")
	if account.Round != 2 || account.Phase != impl.PhasePurchase || account.Credits != 12 {
		t.Fatalf("account after settlement = %+v, want round 2 purchase with 12 credits", account)
	}
	if !reflect.DeepEqual(account.Carried, []string{"rifle"}) {
		t.Fatalf("carried after surviving = %v, want [rifle]", account.Carried)
	}
	if stats := a.Stats(); stats.CombatSides != 0 {
		t.Fatalf("combat sides = %d, want 0", stats.CombatSides)
	}
}

func TestLossCompensationLadderStopsAtCap(t *testing.T) {
	a := newEconomy(economyConfig())
	mustRegister(t, a, "alpha")
	wantComp := []int{1, 3, 5, 5}
	wantCredits := []int{13, 18, 25, 32}
	frame := int64(10)
	for round := 1; round <= 4; round++ {
		if err := a.EnterCombat("alpha", frame); err != nil {
			t.Fatalf("round %d EnterCombat failed: %v", round, err)
		}
		summary, err := a.ResolveRound("alpha", false, true, frame+1)
		if err != nil {
			t.Fatalf("round %d ResolveRound failed: %v", round, err)
		}
		if summary.Round != round || summary.Compensation != wantComp[round-1] {
			t.Fatalf("round %d summary = %+v, want compensation %d", round, summary, wantComp[round-1])
		}
		if summary.Credits != wantCredits[round-1] || summary.LossStreak != round {
			t.Fatalf("round %d summary = %+v, want %d credits and streak %d", round, summary, wantCredits[round-1], round)
		}
		frame += 2
	}
	account, _ := a.Account("alpha")
	if account.LossStreak != 4 || account.Credits != 32 {
		t.Fatalf("account after four losses = %+v, want streak 4 and 32 credits", account)
	}
}

func TestWinResetsLossStreak(t *testing.T) {
	a := newEconomy(economyConfig())
	mustRegister(t, a, "alpha")
	results := []struct {
		won         bool
		wantComp    int
		wantStreak  int
		wantCredits int
	}{
		{false, 1, 1, 13},
		{true, 0, 0, 18},
		{false, 1, 1, 21},
	}
	frame := int64(10)
	for round, result := range results {
		if err := a.EnterCombat("alpha", frame); err != nil {
			t.Fatalf("round %d EnterCombat failed: %v", round+1, err)
		}
		summary, err := a.ResolveRound("alpha", result.won, true, frame+1)
		if err != nil {
			t.Fatalf("round %d ResolveRound failed: %v", round+1, err)
		}
		if summary.Compensation != result.wantComp || summary.LossStreak != result.wantStreak || summary.Credits != result.wantCredits {
			t.Fatalf("round %d summary = %+v, want comp %d / streak %d / credits %d",
				round+1, summary, result.wantComp, result.wantStreak, result.wantCredits)
		}
		frame += 2
	}
	account, _ := a.Account("alpha")
	if account.LossStreak != 1 {
		t.Fatalf("final streak = %d, want 1", account.LossStreak)
	}
}

func TestCreditCapClampsSettlement(t *testing.T) {
	cfg := economyConfig()
	cfg.CreditCap = 12
	a := newEconomy(cfg)
	mustRegister(t, a, "alpha")
	if err := a.EnterCombat("alpha", 1); err != nil {
		t.Fatalf("EnterCombat failed: %v", err)
	}
	summary, err := a.ResolveRound("alpha", true, true, 2)
	if err != nil {
		t.Fatalf("ResolveRound failed: %v", err)
	}
	if summary.Credits != 12 || summary.Reward != 5 {
		t.Fatalf("summary = %+v, want the 12-credit cap", summary)
	}
	if account, _ := a.Account("alpha"); account.Credits != 12 {
		t.Fatalf("credits after capped settlement = %d, want 12", account.Credits)
	}
}

func TestSnapshotRestorePreservesEconomyState(t *testing.T) {
	cfg := economyConfig()
	a := newEconomy(cfg)
	mustRegister(t, a, "alpha")
	mustBuy(t, a, "alpha", "req-1", "rifle", 3, 1, 1)
	if err := a.EnterCombat("alpha", 2); err != nil {
		t.Fatalf("EnterCombat failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newEconomy(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	want, _ := a.Account("alpha")
	got, ok := restored.Account("alpha")
	if !ok {
		t.Fatal("restored account is missing")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restored account = %+v, want %+v", got, want)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore([]byte("not-an-economy")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	again, _ := restored.Account("alpha")
	if !reflect.DeepEqual(again, want) {
		t.Fatalf("account after bad restore = %+v, want %+v", again, want)
	}
	summary, err := restored.ResolveRound("alpha", true, true, 3)
	if err != nil {
		t.Fatalf("ResolveRound after restore failed: %v", err)
	}
	if summary.Credits != 12 || summary.Round != 1 {
		t.Fatalf("settlement after restore = %+v, want round 1 with 12 credits", summary)
	}
}

func TestConcurrentBuysNeverOverdraw(t *testing.T) {
	cfg := economyConfig()
	cfg.MaxBuysPerRound = 0
	cfg.CarrySlots = 10
	a := newEconomy(cfg)
	mustRegister(t, a, "alpha")
	const workers = 10
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	failures := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			requestID := "req-" + string(rune('a'+n))
			_, err := a.Buy("alpha", requestID, "item", 3, 1, 1)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				successes++
			} else if errors.Is(err, impl.ErrInsufficientCredits) {
				failures++
			} else {
				t.Errorf("concurrent buy error = %v, want ErrInsufficientCredits", err)
			}
		}(i)
	}
	wg.Wait()
	if successes != 3 || failures != 7 {
		t.Fatalf("concurrent buys = %d successes / %d failures, want 3 / 7", successes, failures)
	}
	account, _ := a.Account("alpha")
	if account.Credits != 1 || len(account.Carried) != 3 {
		t.Fatalf("account after concurrent buys = %+v, want 1 credit and 3 items", account)
	}
	if stats := a.Stats(); stats.ActivePurchases != 3 {
		t.Fatalf("active purchases = %d, want 3", stats.ActivePurchases)
	}
}

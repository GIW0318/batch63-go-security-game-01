package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-07"
)

func newSalvageArbiter(cfg impl.SalvageConfig) *impl.SalvageYieldArbiter {
	return impl.NewSalvageYieldArbiter(cfg)
}

func mustAddRecipe(t *testing.T, a *impl.SalvageYieldArbiter, category, quality string, yields []impl.MaterialYield) {
	t.Helper()
	if err := a.AddRecipe(category, quality, yields); err != nil {
		t.Fatalf("AddRecipe(%q, %q) error = %v, want nil", category, quality, err)
	}
}

func mustAddEquipment(t *testing.T, a *impl.SalvageYieldArbiter, itemID, category, quality string, locked, bound bool) {
	t.Helper()
	if err := a.AddEquipment(itemID, category, quality, locked, bound); err != nil {
		t.Fatalf("AddEquipment(%q) error = %v, want nil", itemID, err)
	}
}

func mustOfferSalvage(t *testing.T, a *impl.SalvageYieldArbiter, requestID string, itemIDs []string) impl.SalvageResult {
	t.Helper()
	result, err := a.OfferSalvage(requestID, itemIDs)
	if err != nil {
		t.Fatalf("OfferSalvage(%q) error = %v, want nil", requestID, err)
	}
	return result
}

func salvageYieldAmount(result impl.SalvageResult, materialID string) int {
	for _, entry := range result.Materials {
		if entry.MaterialID == materialID {
			return entry.Amount
		}
	}
	return 0
}

func TestAddRecipeValidatesAndRejectsDuplicates(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	if err := a.AddRecipe(" ", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 1}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank category error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddRecipe("sword", " ", []impl.MaterialYield{{MaterialID: "iron", Amount: 1}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank quality error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddRecipe("sword", "rare", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty yields error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddRecipe("sword", "rare", []impl.MaterialYield{{MaterialID: " ", Amount: 1}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank material error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddRecipe("sword", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 0}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero amount error = %v, want ErrInvalidRequest", err)
	}
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{
		{MaterialID: "iron", Amount: 2},
		{MaterialID: "shard", Amount: 1},
	})
	if err := a.AddRecipe("sword", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 3}}); !errors.Is(err, impl.ErrRecipeExists) {
		t.Fatalf("duplicate recipe error = %v, want ErrRecipeExists", err)
	}
	yields, ok := a.Recipe("sword", "rare")
	if !ok || len(yields) != 2 || yields[0].MaterialID != "iron" || yields[1].Amount != 1 {
		t.Fatalf("Recipe = %+v/%v, want the registered two entries", yields, ok)
	}
	if _, ok := a.Recipe("sword", "common"); ok {
		t.Fatal("unregistered category and quality reported a recipe")
	}
}

func TestAddEquipmentValidatesAndCapsBackpack(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 3, MaxGroupSize: 4, MaxYieldEntries: 3})
	if err := a.AddEquipment(" ", "sword", "rare", false, false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank item error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddEquipment("e1", " ", "rare", false, false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank category error = %v, want ErrInvalidRequest", err)
	}
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	if err := a.AddEquipment("e1", "sword", "rare", false, false); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate item error = %v, want ErrItemExists", err)
	}
	stored, ok := a.Equipment("e1")
	if !ok || stored.Category != "sword" || stored.Quality != "rare" {
		t.Fatalf("Equipment = %+v/%v, want the registered sword", stored, ok)
	}
	mustAddEquipment(t, a, "e2", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e3", "sword", "rare", false, false)
	if err := a.AddEquipment("e4", "sword", "rare", false, false); !errors.Is(err, impl.ErrBackpackFull) {
		t.Fatalf("over capacity error = %v, want ErrBackpackFull", err)
	}
	if a.EquipmentCount() != 3 || a.BackpackUsed() != 3 || a.FreeSlots() != 0 {
		t.Fatalf("occupancy = count %d used %d free %d, want 3/3/0", a.EquipmentCount(), a.BackpackUsed(), a.FreeSlots())
	}
}

func TestOfferSalvageYieldsConfiguredMaterials(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{
		{MaterialID: "iron", Amount: 2},
		{MaterialID: "shard", Amount: 1},
	})
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e2", "sword", "rare", false, false)
	result := mustOfferSalvage(t, a, "req-1", []string{"e1", "e2"})
	if result.RequestID != "req-1" || len(result.RemovedItemIDs) != 2 {
		t.Fatalf("result = %+v, want two removed items for req-1", result)
	}
	if got := salvageYieldAmount(result, "iron"); got != 4 {
		t.Fatalf("iron yield = %d, want 4", got)
	}
	if got := salvageYieldAmount(result, "shard"); got != 2 {
		t.Fatalf("shard yield = %d, want 2", got)
	}
	if a.MaterialCount("iron") != 4 || a.MaterialCount("shard") != 2 {
		t.Fatalf("material counts = iron %d shard %d, want 4/2", a.MaterialCount("iron"), a.MaterialCount("shard"))
	}
	if a.EquipmentCount() != 0 {
		t.Fatalf("equipment count = %d, want 0", a.EquipmentCount())
	}
	if used := a.BackpackUsed(); used != 2 {
		t.Fatalf("backpack used = %d, want two material entries", used)
	}
	stats := a.Stats()
	if stats.Equipment != 0 || stats.MaterialTypes != 2 || stats.SlotsUsed != 2 || stats.Requests != 1 || stats.SalvagedItems != 2 {
		t.Fatalf("stats = %+v, want two salvaged items and two material entries", stats)
	}
}

func TestLockedEquipmentRejectsWholeGroup(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 2}})
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e2", "sword", "rare", true, false)
	if _, err := a.OfferSalvage("req-lock", []string{"e1", "e2"}); !errors.Is(err, impl.ErrItemLocked) {
		t.Fatalf("locked group error = %v, want ErrItemLocked", err)
	}
	if a.EquipmentCount() != 2 || a.MaterialCount("iron") != 0 || a.BackpackUsed() != 2 {
		t.Fatalf("state after locked rejection = count %d iron %d used %d, want 2/0/2", a.EquipmentCount(), a.MaterialCount("iron"), a.BackpackUsed())
	}
	if _, ok := a.Equipment("e1"); !ok {
		t.Fatal("unlocked participant was removed by a rejected group")
	}
	if _, ok := a.Result("req-lock"); ok {
		t.Fatal("rejected group was recorded as a settled request")
	}
	stats := a.Stats()
	if stats.Requests != 0 || stats.SalvagedItems != 0 {
		t.Fatalf("stats after locked rejection = %+v, want no settled request", stats)
	}
}

func TestMissingRecipeAndUnknownItemRejectGroup(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 1}})
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e2", "dagger", "rare", false, false)
	if _, err := a.OfferSalvage("req-recipe", []string{"e1", "e2"}); !errors.Is(err, impl.ErrRecipeNotFound) {
		t.Fatalf("missing recipe error = %v, want ErrRecipeNotFound", err)
	}
	if a.EquipmentCount() != 2 || a.MaterialCount("iron") != 0 {
		t.Fatalf("state after missing recipe = count %d iron %d, want 2/0", a.EquipmentCount(), a.MaterialCount("iron"))
	}
	if _, err := a.OfferSalvage("req-ghost", []string{"e1", "ghost"}); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("unknown item error = %v, want ErrItemNotFound", err)
	}
	if _, ok := a.Equipment("e1"); !ok {
		t.Fatal("valid participant was removed by a rejected group")
	}
	if stats := a.Stats(); stats.Requests != 0 {
		t.Fatalf("stats after unknown item = %+v, want no settled request", stats)
	}
}

func TestGroupSizeBudgetRejectsWholeGroup(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 3, MaxYieldEntries: 3})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 1}})
	for _, id := range []string{"e1", "e2", "e3", "e4"} {
		mustAddEquipment(t, a, id, "sword", "rare", false, false)
	}
	if _, err := a.OfferSalvage("req-big", []string{"e1", "e2", "e3", "e4"}); !errors.Is(err, impl.ErrGroupBudget) {
		t.Fatalf("group budget error = %v, want ErrGroupBudget", err)
	}
	if a.EquipmentCount() != 4 || a.MaterialCount("iron") != 0 {
		t.Fatalf("state after group budget = count %d iron %d, want 4/0", a.EquipmentCount(), a.MaterialCount("iron"))
	}
}

func TestYieldEntryBudgetRejectsWholeGroup(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 2})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{
		{MaterialID: "iron", Amount: 1},
		{MaterialID: "shard", Amount: 1},
		{MaterialID: "dust", Amount: 1},
	})
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	if _, err := a.OfferSalvage("req-yield", []string{"e1"}); !errors.Is(err, impl.ErrYieldBudget) {
		t.Fatalf("yield budget error = %v, want ErrYieldBudget", err)
	}
	if _, ok := a.Equipment("e1"); !ok {
		t.Fatal("equipment was removed even though the yield budget was exceeded")
	}
	if a.MaterialCount("iron") != 0 || a.MaterialCount("shard") != 0 || a.MaterialCount("dust") != 0 {
		t.Fatal("materials were written even though the yield budget was exceeded")
	}
}

func TestRequestReplayReturnsFirstSettlement(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 2}})
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e2", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e3", "sword", "rare", false, false)
	first := mustOfferSalvage(t, a, "req-replay", []string{"e1", "e2"})
	second, err := a.OfferSalvage("req-replay", []string{"e3"})
	if err != nil {
		t.Fatalf("replayed salvage error = %v, want nil", err)
	}
	if len(second.RemovedItemIDs) != len(first.RemovedItemIDs) {
		t.Fatalf("replayed result = %+v, want the first settlement", second)
	}
	if _, ok := a.Equipment("e3"); !ok {
		t.Fatal("replay of a settled request consumed a new equipment piece")
	}
	if a.EquipmentCount() != 1 || a.MaterialCount("iron") != 4 {
		t.Fatalf("state after replay = count %d iron %d, want 1/4", a.EquipmentCount(), a.MaterialCount("iron"))
	}
	if stats := a.Stats(); stats.Requests != 1 || stats.SalvagedItems != 2 {
		t.Fatalf("stats after replay = %+v, want one request and two items", stats)
	}
}

func TestResultLookupReturnsSettledGroupsOnly(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 1}})
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	mustOfferSalvage(t, a, "req-1", []string{"e1"})
	stored, ok := a.Result("req-1")
	if !ok || len(stored.RemovedItemIDs) != 1 || stored.RemovedItemIDs[0] != "e1" {
		t.Fatalf("Result = %+v/%v, want the settled e1 group", stored, ok)
	}
	if _, ok := a.Result("req-unknown"); ok {
		t.Fatal("unknown request reported a settled result")
	}
}

func TestBackpackOccupancyCountsEquipmentAndMaterialEntries(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 5, MaxGroupSize: 4, MaxYieldEntries: 3})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{
		{MaterialID: "iron", Amount: 1},
		{MaterialID: "shard", Amount: 1},
	})
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e2", "sword", "rare", false, false)
	mustOfferSalvage(t, a, "req-1", []string{"e1"})
	if used := a.BackpackUsed(); used != 3 {
		t.Fatalf("backpack used = %d, want one equipment plus two material entries", used)
	}
	if free := a.FreeSlots(); free != 2 {
		t.Fatalf("free slots = %d, want 2", free)
	}
	mustAddEquipment(t, a, "e3", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e4", "sword", "rare", false, false)
	if err := a.AddEquipment("e5", "sword", "rare", false, false); !errors.Is(err, impl.ErrBackpackFull) {
		t.Fatalf("full backpack error = %v, want ErrBackpackFull", err)
	}
}

func TestSalvageSumsAcrossCategoriesAndQualities(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 1}})
	mustAddRecipe(t, a, "sword", "common", []impl.MaterialYield{
		{MaterialID: "iron", Amount: 1},
		{MaterialID: "dust", Amount: 1},
	})
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e2", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e3", "sword", "common", false, false)
	result := mustOfferSalvage(t, a, "req-mixed", []string{"e1", "e2", "e3"})
	if got := salvageYieldAmount(result, "iron"); got != 3 {
		t.Fatalf("iron yield = %d, want 3", got)
	}
	if got := salvageYieldAmount(result, "dust"); got != 1 {
		t.Fatalf("dust yield = %d, want 1", got)
	}
	if a.MaterialCount("iron") != 3 || a.MaterialCount("dust") != 1 {
		t.Fatalf("material counts = iron %d dust %d, want 3/1", a.MaterialCount("iron"), a.MaterialCount("dust"))
	}
	if stats := a.Stats(); stats.SalvagedItems != 3 || stats.MaterialTypes != 2 {
		t.Fatalf("stats = %+v, want three salvaged items and two material entries", stats)
	}
}

func TestSnapshotRestorePreservesBackpackAndRequests(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 2}})
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e2", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e3", "sword", "rare", false, false)
	mustOfferSalvage(t, a, "req-1", []string{"e1"})
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	if restored.EquipmentCount() != 2 || restored.MaterialCount("iron") != 2 || restored.BackpackUsed() != 3 {
		t.Fatalf("restored occupancy = count %d iron %d used %d, want 2/2/3", restored.EquipmentCount(), restored.MaterialCount("iron"), restored.BackpackUsed())
	}
	if _, ok := restored.Result("req-1"); !ok {
		t.Fatal("restored arbiter lost the settled request")
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	yields, ok := restored.Recipe("sword", "rare")
	if !ok || len(yields) != 1 || yields[0].Amount != 2 {
		t.Fatalf("restored recipe = %+v/%v, want the original yield table", yields, ok)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 1}})
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := a.Equipment("e1"); !ok || a.EquipmentCount() != 1 {
		t.Fatalf("state after bad restore = count %d, want the original equipment", a.EquipmentCount())
	}
	result := mustOfferSalvage(t, a, "req-1", []string{"e1"})
	if result.RequestID != "req-1" || a.MaterialCount("iron") != 1 {
		t.Fatalf("salvage after bad restore = %+v iron %d, want a settled request", result, a.MaterialCount("iron"))
	}
}

func TestEquipmentKeepsLockAndBoundFlags(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	mustAddEquipment(t, a, "e1", "sword", "rare", true, true)
	stored, ok := a.Equipment("e1")
	if !ok {
		t.Fatal("registered equipment was not found")
	}
	if !stored.Locked || !stored.Bound {
		t.Fatalf("stored equipment = %+v, want both flags preserved", stored)
	}
	if a.EquipmentCount() != 1 {
		t.Fatalf("equipment count = %d, want 1", a.EquipmentCount())
	}
}

func TestConcurrentSameRequestSettlesOnce(t *testing.T) {
	a := newSalvageArbiter(impl.SalvageConfig{SlotCapacity: 20, MaxGroupSize: 4, MaxYieldEntries: 3})
	mustAddRecipe(t, a, "sword", "rare", []impl.MaterialYield{{MaterialID: "iron", Amount: 2}})
	mustAddEquipment(t, a, "e1", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e2", "sword", "rare", false, false)
	mustAddEquipment(t, a, "e3", "sword", "rare", false, false)

	const workers = 12
	var wg sync.WaitGroup
	results := make(chan impl.SalvageResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := a.OfferSalvage("req-shared", []string{"e1", "e2"})
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent salvage error = %v, want nil", err)
		}
	}
	for result := range results {
		if result.RequestID != "req-shared" || len(result.RemovedItemIDs) != 2 {
			t.Fatalf("concurrent result = %+v, want the shared settlement", result)
		}
	}
	if a.EquipmentCount() != 1 || a.MaterialCount("iron") != 4 {
		t.Fatalf("state after concurrent salvage = count %d iron %d, want 1/4", a.EquipmentCount(), a.MaterialCount("iron"))
	}
	if stats := a.Stats(); stats.Requests != 1 || stats.SalvagedItems != 2 {
		t.Fatalf("stats after concurrent salvage = %+v, want one request and two items", stats)
	}
}

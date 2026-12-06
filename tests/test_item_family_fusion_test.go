package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-09"
)

func newFusionRegistry(cfg impl.FusionConfig) *impl.ItemFamilyFusion {
	return impl.NewItemFamilyFusion(cfg)
}

func mustSetFusionRecipe(t *testing.T, f *impl.ItemFamilyFusion, familyID string, fromStage, need int) {
	t.Helper()
	if err := f.SetRecipe(familyID, fromStage, need); err != nil {
		t.Fatalf("SetRecipe(%q, %d, %d) error = %v, want nil", familyID, fromStage, need, err)
	}
}

func mustAddFusionItem(t *testing.T, f *impl.ItemFamilyFusion, itemID, familyID string, stage int, ownerID string, locked bool) {
	t.Helper()
	if err := f.AddItem(itemID, familyID, stage, ownerID, locked); err != nil {
		t.Fatalf("AddItem(%q) error = %v, want nil", itemID, err)
	}
}

func mustSubmitFusion(t *testing.T, f *impl.ItemFamilyFusion, req impl.FusionRequest) impl.FusionResult {
	t.Helper()
	result, err := f.SubmitFusion(req)
	if err != nil {
		t.Fatalf("SubmitFusion(%q) error = %v, want nil", req.RequestID, err)
	}
	return result
}

func TestSetRecipeValidatesAndRejectsDuplicates(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	if err := f.SetRecipe(" ", 1, 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank family error = %v, want ErrInvalidRequest", err)
	}
	if err := f.SetRecipe("sword", 0, 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero source stage error = %v, want ErrInvalidRequest", err)
	}
	if err := f.SetRecipe("sword", 4, 3); !errors.Is(err, impl.ErrStageBudget) {
		t.Fatalf("target stage error = %v, want ErrStageBudget", err)
	}
	if err := f.SetRecipe("sword", 1, 1); !errors.Is(err, impl.ErrParticipantCount) {
		t.Fatalf("low threshold error = %v, want ErrParticipantCount", err)
	}
	if err := f.SetRecipe("sword", 1, 5); !errors.Is(err, impl.ErrParticipantCount) {
		t.Fatalf("high threshold error = %v, want ErrParticipantCount", err)
	}
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	if err := f.SetRecipe("sword", 1, 3); !errors.Is(err, impl.ErrRecipeExists) {
		t.Fatalf("duplicate recipe error = %v, want ErrRecipeExists", err)
	}
	recipe, ok := f.Recipe("sword", 1)
	if !ok || recipe.Need != 3 || recipe.FamilyID != "sword" || recipe.FromStage != 1 {
		t.Fatalf("Recipe = %+v/%v, want a three-part sword recipe", recipe, ok)
	}
	if _, ok := f.Recipe("sword", 2); ok {
		t.Fatal("unregistered family and stage reported a recipe")
	}
}

func TestAddItemValidatesAndCapsOwnerBag(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 2, MaxParticipants: 4, MaxStage: 3})
	if err := f.AddItem(" ", "sword", 1, "p1", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank item error = %v, want ErrInvalidRequest", err)
	}
	if err := f.AddItem("e0", " ", 1, "p1", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank family error = %v, want ErrInvalidRequest", err)
	}
	if err := f.AddItem("e0", "sword", 0, "p1", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero stage error = %v, want ErrInvalidRequest", err)
	}
	if err := f.AddItem("e0", "sword", 4, "p1", false); !errors.Is(err, impl.ErrStageBudget) {
		t.Fatalf("over stage error = %v, want ErrStageBudget", err)
	}
	if err := f.AddItem("e0", "sword", 1, " ", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank owner error = %v, want ErrInvalidRequest", err)
	}
	mustAddFusionItem(t, f, "e1", "sword", 1, "p1", false)
	mustAddFusionItem(t, f, "e2", "sword", 1, "p1", false)
	if err := f.AddItem("e1", "sword", 1, "p1", false); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate item error = %v, want ErrItemExists", err)
	}
	if err := f.AddItem("e3", "sword", 1, "p1", false); !errors.Is(err, impl.ErrBagFull) {
		t.Fatalf("full bag error = %v, want ErrBagFull", err)
	}
	if used := f.BagUsed("p1"); used != 2 {
		t.Fatalf("bag used = %d, want 2", used)
	}
	stored, ok := f.Item("e1")
	if !ok || stored.FamilyID != "sword" || stored.Stage != 1 || stored.OwnerID != "p1" {
		t.Fatalf("Item = %+v/%v, want the registered sword", stored, ok)
	}
	if owned := f.OwnedItems("p1"); len(owned) != 2 {
		t.Fatalf("owned items = %d, want 2", len(owned))
	}
}

func TestSubmitFusionProducesHigherStageItem(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	mustAddFusionItem(t, f, "e1", "sword", 1, "p1", false)
	mustAddFusionItem(t, f, "e2", "sword", 1, "p1", false)
	mustAddFusionItem(t, f, "e3", "sword", 1, "p1", false)
	result := mustSubmitFusion(t, f, impl.FusionRequest{
		RequestID: "req-1", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e2", "e3"}, InitiatorID: "p1",
	})
	if result.RequestID != "req-1" || len(result.ConsumedItemIDs) != 3 {
		t.Fatalf("result = %+v, want three consumed items for req-1", result)
	}
	if result.Item.Stage != 2 || result.Item.FamilyID != "sword" || result.Item.OwnerID != "p1" || result.Item.ItemID == "" {
		t.Fatalf("fusion output = %+v, want a stage 2 sword owned by p1", result.Item)
	}
	for _, itemID := range []string{"e1", "e2", "e3"} {
		if _, ok := f.Item(itemID); ok {
			t.Fatalf("participant %q remains after fusion", itemID)
		}
	}
	if _, ok := f.Item(result.Item.ItemID); !ok {
		t.Fatal("fusion output was not registered")
	}
	if owned := f.OwnedItems("p1"); len(owned) != 1 || owned[0].Stage != 2 {
		t.Fatalf("owned items after fusion = %+v, want the single stage 2 output", owned)
	}
	if used := f.BagUsed("p1"); used != 1 {
		t.Fatalf("bag used after fusion = %d, want 1", used)
	}
	stats := f.Stats()
	if stats.Items != 1 || stats.Recipes != 1 || stats.Fusions != 1 || stats.Requests != 1 {
		t.Fatalf("stats = %+v, want one item, one recipe and one fusion", stats)
	}
}

func TestSubmitFusionRejectsWrongParticipantCount(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	for _, id := range []string{"e1", "e2", "e3", "e4"} {
		mustAddFusionItem(t, f, id, "sword", 1, "p1", false)
	}
	if _, err := f.SubmitFusion(impl.FusionRequest{
		RequestID: "req-short", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e2"}, InitiatorID: "p1",
	}); !errors.Is(err, impl.ErrParticipantCount) {
		t.Fatalf("short group error = %v, want ErrParticipantCount", err)
	}
	if _, err := f.SubmitFusion(impl.FusionRequest{
		RequestID: "req-long", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e2", "e3", "e4"}, InitiatorID: "p1",
	}); !errors.Is(err, impl.ErrParticipantCount) {
		t.Fatalf("long group error = %v, want ErrParticipantCount", err)
	}
	for _, id := range []string{"e1", "e2", "e3", "e4"} {
		if _, ok := f.Item(id); !ok {
			t.Fatalf("participant %q was removed by a rejected group", id)
		}
	}
	if stats := f.Stats(); stats.Fusions != 0 || stats.Requests != 0 {
		t.Fatalf("stats after rejected counts = %+v, want no fusion", stats)
	}
}

func TestSubmitFusionRejectsDuplicateParticipants(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	mustAddFusionItem(t, f, "e1", "sword", 1, "p1", false)
	mustAddFusionItem(t, f, "e2", "sword", 1, "p1", false)
	if _, err := f.SubmitFusion(impl.FusionRequest{
		RequestID: "req-dup", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e1", "e2"}, InitiatorID: "p1",
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate participant error = %v, want ErrInvalidRequest", err)
	}
	if f.BagUsed("p1") != 2 {
		t.Fatalf("bag used = %d, want both items kept", f.BagUsed("p1"))
	}
}

func TestSubmitFusionRejectsMismatchedAndUnknownParticipants(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	mustAddFusionItem(t, f, "e1", "sword", 1, "p1", false)
	mustAddFusionItem(t, f, "e2", "sword", 2, "p1", false)
	mustAddFusionItem(t, f, "e3", "sword", 1, "p1", false)
	if _, err := f.SubmitFusion(impl.FusionRequest{
		RequestID: "req-mismatch", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e2", "e3"}, InitiatorID: "p1",
	}); !errors.Is(err, impl.ErrParticipantMismatch) {
		t.Fatalf("stage mismatch error = %v, want ErrParticipantMismatch", err)
	}
	if _, err := f.SubmitFusion(impl.FusionRequest{
		RequestID: "req-ghost", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e3", "ghost"}, InitiatorID: "p1",
	}); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("unknown participant error = %v, want ErrItemNotFound", err)
	}
	if f.BagUsed("p1") != 3 {
		t.Fatalf("bag used after rejected groups = %d, want 3", f.BagUsed("p1"))
	}
	if stats := f.Stats(); stats.Fusions != 0 {
		t.Fatalf("stats after rejected groups = %+v, want no fusion", stats)
	}
}

func TestResultLookupReturnsSettledFusions(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	mustAddFusionItem(t, f, "e1", "sword", 1, "p1", false)
	mustAddFusionItem(t, f, "e2", "sword", 1, "p1", false)
	mustAddFusionItem(t, f, "e3", "sword", 1, "p1", false)
	mustSubmitFusion(t, f, impl.FusionRequest{
		RequestID: "req-1", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e2", "e3"}, InitiatorID: "p1",
	})
	stored, ok := f.Result("req-1")
	if !ok || stored.Item.Stage != 2 || len(stored.ConsumedItemIDs) != 3 {
		t.Fatalf("Result = %+v/%v, want the settled stage 2 fusion", stored, ok)
	}
	if _, ok := f.Result("req-unknown"); ok {
		t.Fatal("unknown request reported a settled result")
	}
}

func TestResolveFrameOrdersRequestsByRequestID(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	for _, id := range []string{"e1", "e2", "e3", "e4"} {
		mustAddFusionItem(t, f, id, "sword", 1, "p1", false)
	}
	first := impl.FusionRequest{
		RequestID: "req-b", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e2", "e3", "e4"}, InitiatorID: "p1",
	}
	second := impl.FusionRequest{
		RequestID: "req-a", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e2", "e3"}, InitiatorID: "p1",
	}
	outcome, err := f.ResolveFrame(1, []impl.FusionRequest{first, second})
	if err != nil {
		t.Fatalf("ResolveFrame error = %v, want nil", err)
	}
	if len(outcome.Results) != 1 || outcome.Results[0].RequestID != "req-a" {
		t.Fatalf("frame results = %+v, want only req-a to settle", outcome.Results)
	}
	if len(outcome.Rejected) != 1 || outcome.Rejected[0] != "req-b" {
		t.Fatalf("frame rejections = %+v, want req-b rejected", outcome.Rejected)
	}
	if _, ok := f.Item("e4"); !ok {
		t.Fatal("req-a consumed an item that belongs to req-b")
	}
	if _, ok := f.Item("e1"); ok {
		t.Fatal("req-a did not consume e1")
	}
	if f.Stats().Fusions != 1 {
		t.Fatalf("fusions = %d, want 1", f.Stats().Fusions)
	}
}

func TestResolveFrameRejectsBackwardsFrame(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	if _, err := f.ResolveFrame(5, nil); err != nil {
		t.Fatalf("first frame error = %v, want nil", err)
	}
	if f.Frame() != 5 {
		t.Fatalf("frame = %d, want 5", f.Frame())
	}
	if _, err := f.ResolveFrame(3, nil); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("backwards frame error = %v, want ErrInvalidFrame", err)
	}
	if f.Frame() != 5 {
		t.Fatalf("frame after rejected move = %d, want 5", f.Frame())
	}
}

func TestResolveFrameSettlesIndependentRequests(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	for _, id := range []string{"e1", "e2", "e3", "e4", "e5", "e6"} {
		mustAddFusionItem(t, f, id, "sword", 1, "p1", false)
	}
	first := impl.FusionRequest{
		RequestID: "req-b", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e4", "e5", "e6"}, InitiatorID: "p1",
	}
	second := impl.FusionRequest{
		RequestID: "req-a", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e2", "e3"}, InitiatorID: "p1",
	}
	outcome, err := f.ResolveFrame(2, []impl.FusionRequest{first, second})
	if err != nil {
		t.Fatalf("ResolveFrame error = %v, want nil", err)
	}
	if len(outcome.Rejected) != 0 {
		t.Fatalf("frame rejections = %+v, want none", outcome.Rejected)
	}
	if len(outcome.Results) != 2 || outcome.Results[0].RequestID != "req-a" || outcome.Results[1].RequestID != "req-b" {
		t.Fatalf("frame results = %+v, want ascending req-a then req-b", outcome.Results)
	}
	if f.BagUsed("p1") != 2 {
		t.Fatalf("bag used = %d, want two fusion outputs", f.BagUsed("p1"))
	}
	if stats := f.Stats(); stats.Fusions != 2 || stats.Requests != 2 || stats.Frame != 2 {
		t.Fatalf("stats = %+v, want two fusions at frame 2", stats)
	}
}

func TestStatsTrackItemsRecipesAndFrame(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	for _, id := range []string{"e1", "e2", "e3"} {
		mustAddFusionItem(t, f, id, "sword", 1, "p1", false)
	}
	outcome, err := f.ResolveFrame(7, []impl.FusionRequest{{
		RequestID: "req-1", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e2", "e3"}, InitiatorID: "p1",
	}})
	if err != nil {
		t.Fatalf("ResolveFrame error = %v, want nil", err)
	}
	if len(outcome.Results) != 1 {
		t.Fatalf("frame results = %+v, want one settled fusion", outcome.Results)
	}
	stats := f.Stats()
	if stats.Items != 1 || stats.Recipes != 1 || stats.Fusions != 1 || stats.Requests != 1 || stats.Frame != 7 {
		t.Fatalf("stats = %+v, want one item, one recipe, one fusion at frame 7", stats)
	}
	if f.Frame() != 7 {
		t.Fatalf("frame = %d, want 7", f.Frame())
	}
}

func TestSnapshotRestorePreservesRegistry(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	for _, id := range []string{"e1", "e2", "e3", "e4", "e5", "e6"} {
		mustAddFusionItem(t, f, id, "sword", 1, "p1", false)
	}
	outcome, err := f.ResolveFrame(4, []impl.FusionRequest{{
		RequestID: "req-a", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e2", "e3"}, InitiatorID: "p1",
	}})
	if err != nil || len(outcome.Results) != 1 {
		t.Fatalf("first frame = %+v/%v, want one settled fusion", outcome, err)
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	if restored.Frame() != 4 || restored.BagUsed("p1") != 4 {
		t.Fatalf("restored frame and bag = %d/%d, want 4/4", restored.Frame(), restored.BagUsed("p1"))
	}
	if restored.Stats() != f.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), f.Stats())
	}
	if _, ok := restored.Result("req-a"); !ok {
		t.Fatal("restored registry lost the settled request")
	}
	recipe, ok := restored.Recipe("sword", 1)
	if !ok || recipe.Need != 3 {
		t.Fatalf("restored recipe = %+v/%v, want the original recipe", recipe, ok)
	}
	next := mustSubmitFusion(t, restored, impl.FusionRequest{
		RequestID: "req-b", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e4", "e5", "e6"}, InitiatorID: "p1",
	})
	if next.Item.Stage != 2 {
		t.Fatalf("fusion after restore = %+v, want a stage 2 output", next.Item)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	mustAddFusionItem(t, f, "e1", "sword", 1, "p1", false)
	if err := f.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := f.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := f.Item("e1"); !ok || f.BagUsed("p1") != 1 {
		t.Fatalf("state after bad restore = used %d, want the original item", f.BagUsed("p1"))
	}
	if recipe, ok := f.Recipe("sword", 1); !ok || recipe.Need != 3 {
		t.Fatalf("recipe after bad restore = %+v/%v, want the original recipe", recipe, ok)
	}
}

func TestConcurrentDistinctFusionsSettleIndependently(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 30, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	groups := make([][]string, 6)
	for g := 0; g < 6; g++ {
		for i := 0; i < 3; i++ {
			id := "e" + string(rune('a'+g)) + string(rune('a'+i))
			groups[g] = append(groups[g], id)
			mustAddFusionItem(t, f, id, "sword", 1, "p1", false)
		}
	}

	var wg sync.WaitGroup
	errs := make(chan error, len(groups))
	for g := 0; g < len(groups); g++ {
		wg.Add(1)
		go func(group int) {
			defer wg.Done()
			_, err := f.SubmitFusion(impl.FusionRequest{
				RequestID: "req-" + string(rune('a'+group)), FamilyID: "sword", FromStage: 1,
				ItemIDs: groups[group], InitiatorID: "p1",
			})
			errs <- err
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent fusion error = %v, want nil", err)
		}
	}
	if owned := f.OwnedItems("p1"); len(owned) != 6 {
		t.Fatalf("owned items = %d, want six fusion outputs", len(owned))
	}
	if stats := f.Stats(); stats.Fusions != 6 || stats.Requests != 6 || stats.Items != 6 {
		t.Fatalf("stats after concurrent fusions = %+v, want six fusions", stats)
	}
}

func TestOwnedItemsAndBagUsedFollowInitiator(t *testing.T) {
	f := newFusionRegistry(impl.FusionConfig{BagCapacity: 20, MaxParticipants: 4, MaxStage: 3})
	mustSetFusionRecipe(t, f, "sword", 1, 3)
	mustAddFusionItem(t, f, "e1", "sword", 1, "p1", false)
	mustAddFusionItem(t, f, "e2", "sword", 1, "p1", false)
	mustAddFusionItem(t, f, "e3", "sword", 1, "p1", false)
	mustAddFusionItem(t, f, "e4", "sword", 1, "p2", false)
	mustSubmitFusion(t, f, impl.FusionRequest{
		RequestID: "req-1", FamilyID: "sword", FromStage: 1,
		ItemIDs: []string{"e1", "e2", "e3"}, InitiatorID: "p1",
	})
	owned := f.OwnedItems("p1")
	if len(owned) != 1 || owned[0].OwnerID != "p1" || owned[0].Stage != 2 {
		t.Fatalf("p1 owned items = %+v, want the stage 2 output", owned)
	}
	if f.BagUsed("p1") != 1 || f.BagUsed("p2") != 1 {
		t.Fatalf("bag usage = p1 %d p2 %d, want 1/1", f.BagUsed("p1"), f.BagUsed("p2"))
	}
	if _, ok := f.Item("e4"); !ok {
		t.Fatal("another player's item was affected by the fusion")
	}
}

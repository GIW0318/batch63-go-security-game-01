package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-04"
)

func newQuestEngine(t *testing.T, slots, abandons, retention, snapshots, reward int) *impl.QuestAbandonSnapshot {
	t.Helper()
	a, err := impl.NewQuestAbandonSnapshot(impl.QuestConfig{
		SlotBudget:              slots,
		MaxAbandons:             abandons,
		SnapshotRetentionFrames: retention,
		MaxSnapshots:            snapshots,
		RewardPerQuest:          reward,
	})
	if err != nil {
		t.Fatalf("NewQuestAbandonSnapshot failed: %v", err)
	}
	return a
}

func mustAcceptQuest(t *testing.T, a *impl.QuestAbandonSnapshot, requestID, questID string, objectives ...impl.ObjectiveSpec) impl.Quest {
	t.Helper()
	quest, err := a.Accept(impl.AcceptRequest{RequestID: requestID, QuestID: questID, Objectives: objectives})
	if err != nil {
		t.Fatalf("Accept(%q) failed: %v", questID, err)
	}
	return quest
}

func mustQuestProgress(t *testing.T, a *impl.QuestAbandonSnapshot, eventID, questID, objectiveID string, delta int) impl.ProgressResult {
	t.Helper()
	result, err := a.OfferProgress(impl.ProgressEvent{
		EventID:     eventID,
		QuestID:     questID,
		ObjectiveID: objectiveID,
		Delta:       delta,
	})
	if err != nil {
		t.Fatalf("OfferProgress(%q) failed: %v", eventID, err)
	}
	return result
}

func mustAbandonQuest(t *testing.T, a *impl.QuestAbandonSnapshot, requestID, questID string) impl.AbandonResult {
	t.Helper()
	result, err := a.Abandon(impl.AbandonRequest{RequestID: requestID, QuestID: questID})
	if err != nil {
		t.Fatalf("Abandon(%q) failed: %v", questID, err)
	}
	return result
}

func TestNewQuestAbandonSnapshotValidatesConfig(t *testing.T) {
	bad := []impl.QuestConfig{
		{SlotBudget: 0, MaxAbandons: 2, SnapshotRetentionFrames: 5, MaxSnapshots: 3, RewardPerQuest: 50},
		{SlotBudget: 3, MaxAbandons: 0, SnapshotRetentionFrames: 5, MaxSnapshots: 3, RewardPerQuest: 50},
		{SlotBudget: 3, MaxAbandons: 2, SnapshotRetentionFrames: 0, MaxSnapshots: 3, RewardPerQuest: 50},
		{SlotBudget: 3, MaxAbandons: 2, SnapshotRetentionFrames: 5, MaxSnapshots: 0, RewardPerQuest: 50},
		{SlotBudget: 3, MaxAbandons: 2, SnapshotRetentionFrames: 5, MaxSnapshots: 3, RewardPerQuest: -1},
	}
	for _, cfg := range bad {
		if _, err := impl.NewQuestAbandonSnapshot(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	a, err := impl.NewQuestAbandonSnapshot(impl.QuestConfig{SlotBudget: 3, MaxAbandons: 2, SnapshotRetentionFrames: 5, MaxSnapshots: 3, RewardPerQuest: 50})
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if got := a.Config(); got.SlotBudget != 3 || got.MaxAbandons != 2 || got.SnapshotRetentionFrames != 5 || got.MaxSnapshots != 3 || got.RewardPerQuest != 50 {
		t.Fatalf("Config = %+v, want the constructor configuration", got)
	}
	a.SetFrame(9)
	if got := a.Frame(); got != 9 {
		t.Fatalf("Frame = %d, want 9", got)
	}
}

func TestAcceptCreatesQuestAndReusesActiveQuest(t *testing.T) {
	a := newQuestEngine(t, 3, 2, 5, 3, 50)
	a.SetFrame(1)
	quest := mustAcceptQuest(t, a, "acc-1", "quest-1",
		impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 3},
		impl.ObjectiveSpec{ObjectiveID: "obj-2", Required: 2},
	)
	if quest.State != impl.QuestActive || len(quest.Objectives) != 2 || quest.Abandons != 0 {
		t.Fatalf("accepted quest = %+v, want an active quest with two objectives", quest)
	}
	for _, objective := range quest.Objectives {
		if objective.Progress != 0 {
			t.Fatalf("objective = %+v, want zero progress", objective)
		}
	}
	found, ok := a.FindQuest("quest-1")
	if !ok || found.QuestID != "quest-1" || found.State != impl.QuestActive {
		t.Fatalf("FindQuest = %+v/%v, want the accepted quest", found, ok)
	}
	if quests := a.Quests(); len(quests) != 1 || quests[0].QuestID != "quest-1" {
		t.Fatalf("Quests = %+v, want one quest", quests)
	}
	again := mustAcceptQuest(t, a, "acc-2", "quest-1",
		impl.ObjectiveSpec{ObjectiveID: "obj-x", Required: 9},
	)
	if again.State != impl.QuestActive || len(again.Objectives) != 2 || again.Objectives[0].ObjectiveID != "obj-1" {
		t.Fatalf("re-accepted active quest = %+v, want the original definition unchanged", again)
	}
	if stats := a.Stats(); stats.Active != 1 || stats.FreeSlots != 2 || stats.Abandoned != 0 {
		t.Fatalf("stats = %+v, want one active quest and two free slots", stats)
	}
}

func TestAcceptRejectsInvalidQuestDefinition(t *testing.T) {
	a := newQuestEngine(t, 3, 2, 5, 3, 50)
	if _, err := a.Accept(impl.AcceptRequest{RequestID: "", QuestID: "quest-1", Objectives: []impl.ObjectiveSpec{{ObjectiveID: "obj-1", Required: 1}}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Accept(impl.AcceptRequest{RequestID: "acc-1", QuestID: "", Objectives: []impl.ObjectiveSpec{{ObjectiveID: "obj-1", Required: 1}}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank quest error = %v, want ErrInvalidRequest", err)
	}
	bad := [][]impl.ObjectiveSpec{
		nil,
		{{ObjectiveID: "", Required: 1}},
		{{ObjectiveID: "obj-1", Required: 1}, {ObjectiveID: "obj-1", Required: 2}},
		{{ObjectiveID: "obj-1", Required: 0}},
		{{ObjectiveID: "obj-1", Required: -1}},
	}
	for _, objectives := range bad {
		if _, err := a.Accept(impl.AcceptRequest{RequestID: "acc-1", QuestID: "quest-1", Objectives: objectives}); !errors.Is(err, impl.ErrInvalidQuest) && !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("objectives %+v error = %v, want a quest definition error", objectives, err)
		}
	}
	if stats := a.Stats(); stats.Active != 0 || stats.FreeSlots != 3 {
		t.Fatalf("stats after rejected accepts = %+v, want an empty engine", stats)
	}
}

func TestAcceptWithoutFreeSlotKeepsExistingQuest(t *testing.T) {
	a := newQuestEngine(t, 1, 2, 5, 3, 50)
	mustAcceptQuest(t, a, "acc-1", "quest-1", impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 2})
	if _, err := a.Accept(impl.AcceptRequest{RequestID: "acc-2", QuestID: "quest-2", Objectives: []impl.ObjectiveSpec{{ObjectiveID: "obj-1", Required: 1}}}); !errors.Is(err, impl.ErrNoSlot) {
		t.Fatalf("full slot accept error = %v, want ErrNoSlot", err)
	}
	if _, ok := a.FindQuest("quest-2"); ok {
		t.Fatal("rejected quest was created")
	}
	kept, ok := a.FindQuest("quest-1")
	if !ok || kept.State != impl.QuestActive {
		t.Fatalf("existing quest after rejection = %+v/%v, want it active", kept, ok)
	}
	if stats := a.Stats(); stats.Active != 1 || stats.FreeSlots != 0 {
		t.Fatalf("stats after rejection = %+v, want one active quest and no free slot", stats)
	}
}

func TestOfferProgressCapsAtRequired(t *testing.T) {
	a := newQuestEngine(t, 3, 2, 5, 3, 50)
	a.SetFrame(2)
	mustAcceptQuest(t, a, "acc-1", "quest-1",
		impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 3},
		impl.ObjectiveSpec{ObjectiveID: "obj-2", Required: 2},
	)
	result := mustQuestProgress(t, a, "ev-1", "quest-1", "obj-1", 5)
	if result.Progress != 3 || result.Required != 3 || !result.Completed || result.Discarded {
		t.Fatalf("progress result = %+v, want the objective capped at 3", result)
	}
	result = mustQuestProgress(t, a, "ev-2", "quest-1", "obj-1", 1)
	if result.Progress != 3 || !result.Completed {
		t.Fatalf("second progress result = %+v, want progress still capped at 3", result)
	}
	result = mustQuestProgress(t, a, "ev-3", "quest-1", "obj-2", 2)
	if result.Progress != 2 || !result.Completed {
		t.Fatalf("second objective result = %+v, want it completed at 2", result)
	}
	quest, _ := a.FindQuest("quest-1")
	if quest.Objectives[0].Progress != 3 || quest.Objectives[1].Progress != 2 {
		t.Fatalf("quest objectives = %+v, want 3 and 2", quest.Objectives)
	}
}

func TestOfferProgressIsIdempotentByEventID(t *testing.T) {
	a := newQuestEngine(t, 3, 2, 5, 3, 50)
	mustAcceptQuest(t, a, "acc-1", "quest-1", impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 10})
	first := mustQuestProgress(t, a, "ev-1", "quest-1", "obj-1", 2)
	if first.Progress != 2 {
		t.Fatalf("first progress = %d, want 2", first.Progress)
	}
	replay := mustQuestProgress(t, a, "ev-1", "quest-1", "obj-1", 2)
	if replay.Progress != 2 {
		t.Fatalf("replayed progress = %d, want the event counted once", replay.Progress)
	}
	quest, _ := a.FindQuest("quest-1")
	if quest.Objectives[0].Progress != 2 {
		t.Fatalf("quest progress = %d, want 2", quest.Objectives[0].Progress)
	}
}

func TestOfferProgressRejectsInvalidEvents(t *testing.T) {
	a := newQuestEngine(t, 3, 2, 5, 3, 50)
	mustAcceptQuest(t, a, "acc-1", "quest-1", impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 5})
	bad := []impl.ProgressEvent{
		{EventID: "", QuestID: "quest-1", ObjectiveID: "obj-1", Delta: 1},
		{EventID: "ev-1", QuestID: "", ObjectiveID: "obj-1", Delta: 1},
		{EventID: "ev-1", QuestID: "quest-1", ObjectiveID: "", Delta: 1},
		{EventID: "ev-1", QuestID: "quest-1", ObjectiveID: "obj-1", Delta: 0},
		{EventID: "ev-1", QuestID: "quest-1", ObjectiveID: "obj-1", Delta: -1},
	}
	for _, ev := range bad {
		if _, err := a.OfferProgress(ev); !errors.Is(err, impl.ErrInvalidProgress) {
			t.Fatalf("OfferProgress(%+v) error = %v, want ErrInvalidProgress", ev, err)
		}
	}
	if _, err := a.OfferProgress(impl.ProgressEvent{EventID: "ev-1", QuestID: "quest-missing", ObjectiveID: "obj-1", Delta: 1}); !errors.Is(err, impl.ErrQuestNotFound) {
		t.Fatalf("unknown quest error = %v, want ErrQuestNotFound", err)
	}
	if _, err := a.OfferProgress(impl.ProgressEvent{EventID: "ev-1", QuestID: "quest-1", ObjectiveID: "obj-missing", Delta: 1}); !errors.Is(err, impl.ErrObjectiveNotFound) {
		t.Fatalf("unknown objective error = %v, want ErrObjectiveNotFound", err)
	}
	quest, _ := a.FindQuest("quest-1")
	if quest.Objectives[0].Progress != 0 {
		t.Fatalf("quest progress after rejected events = %d, want 0", quest.Objectives[0].Progress)
	}
}

func TestAbandonFreezesProgressAndReleasesSlot(t *testing.T) {
	a := newQuestEngine(t, 3, 2, 5, 3, 50)
	a.SetFrame(2)
	mustAcceptQuest(t, a, "acc-1", "quest-1",
		impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 5},
		impl.ObjectiveSpec{ObjectiveID: "obj-2", Required: 4},
	)
	mustQuestProgress(t, a, "ev-1", "quest-1", "obj-1", 2)
	mustQuestProgress(t, a, "ev-2", "quest-1", "obj-2", 1)
	a.SetFrame(10)
	result := mustAbandonQuest(t, a, "ab-1", "quest-1")
	if !result.Released || result.AbandonCount != 1 || result.RequestID != "ab-1" {
		t.Fatalf("abandon result = %+v, want a released quest on the first abandon", result)
	}
	if result.Snapshot.FrozenFrame != 10 || result.Snapshot.ExpiresFrame != 15 {
		t.Fatalf("snapshot frames = %d/%d, want 10/15", result.Snapshot.FrozenFrame, result.Snapshot.ExpiresFrame)
	}
	if len(result.Snapshot.Objectives) != 2 || result.Snapshot.Objectives[0].Progress != 2 || result.Snapshot.Objectives[1].Progress != 1 {
		t.Fatalf("snapshot objectives = %+v, want the frozen progress 2/1", result.Snapshot.Objectives)
	}
	quest, ok := a.FindQuest("quest-1")
	if !ok || quest.State != impl.QuestAbandoned || quest.Abandons != 1 {
		t.Fatalf("quest after abandon = %+v/%v, want abandoned with one abandon", quest, ok)
	}
	frozen, ok := a.FrozenSnapshot("quest-1")
	if !ok || frozen.RequestID != "ab-1" || len(frozen.Objectives) != 2 {
		t.Fatalf("FrozenSnapshot = %+v/%v, want the stored snapshot", frozen, ok)
	}
	stats := a.Stats()
	if stats.Active != 0 || stats.Abandoned != 1 || stats.FreeSlots != 3 || stats.Snapshots != 1 {
		t.Fatalf("stats after abandon = %+v, want one abandoned quest and a released slot", stats)
	}
}

func TestAbandonIsIdempotentByRequestID(t *testing.T) {
	a := newQuestEngine(t, 3, 2, 5, 3, 50)
	a.SetFrame(2)
	mustAcceptQuest(t, a, "acc-1", "quest-1", impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 5})
	mustQuestProgress(t, a, "ev-1", "quest-1", "obj-1", 2)
	a.SetFrame(6)
	first := mustAbandonQuest(t, a, "ab-1", "quest-1")
	replay := mustAbandonQuest(t, a, "ab-1", "quest-1")
	if replay.Snapshot.FrozenFrame != first.Snapshot.FrozenFrame || replay.AbandonCount != 1 {
		t.Fatalf("replayed abandon = %+v, want the original settlement %+v", replay, first)
	}
	quest, _ := a.FindQuest("quest-1")
	if quest.Abandons != 1 {
		t.Fatalf("abandons after replay = %d, want 1", quest.Abandons)
	}
	if stats := a.Stats(); stats.Snapshots != 1 || stats.Abandoned != 1 || stats.FreeSlots != 3 {
		t.Fatalf("stats after replay = %+v, want one snapshot and one abandoned quest", stats)
	}
	if _, err := a.Abandon(impl.AbandonRequest{RequestID: "ab-2", QuestID: "quest-1"}); !errors.Is(err, impl.ErrQuestNotActive) {
		t.Fatalf("second abandon error = %v, want ErrQuestNotActive", err)
	}
}

func TestAcceptAfterAbandonRestoresSnapshotProgress(t *testing.T) {
	a := newQuestEngine(t, 3, 2, 5, 3, 50)
	a.SetFrame(2)
	mustAcceptQuest(t, a, "acc-1", "quest-1",
		impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 5},
		impl.ObjectiveSpec{ObjectiveID: "obj-2", Required: 4},
	)
	mustQuestProgress(t, a, "ev-1", "quest-1", "obj-1", 2)
	mustQuestProgress(t, a, "ev-2", "quest-1", "obj-2", 1)
	a.SetFrame(8)
	mustAbandonQuest(t, a, "ab-1", "quest-1")
	a.SetFrame(12)
	quest := mustAcceptQuest(t, a, "acc-2", "quest-1", impl.ObjectiveSpec{ObjectiveID: "obj-x", Required: 9})
	if quest.State != impl.QuestActive || quest.Abandons != 1 {
		t.Fatalf("re-accepted quest = %+v, want active with one abandon", quest)
	}
	if len(quest.Objectives) != 2 || quest.Objectives[0].ObjectiveID != "obj-1" {
		t.Fatalf("re-accepted objectives = %+v, want the snapshot definition", quest.Objectives)
	}
	if quest.Objectives[0].Progress != 2 || quest.Objectives[1].Progress != 1 {
		t.Fatalf("re-accepted progress = %+v, want the snapshot progress 2/1", quest.Objectives)
	}
	result := mustQuestProgress(t, a, "ev-3", "quest-1", "obj-1", 1)
	if result.Progress != 3 {
		t.Fatalf("progress after re-accept = %d, want 3", result.Progress)
	}
	stats := a.Stats()
	if stats.Active != 1 || stats.Abandoned != 0 || stats.FreeSlots != 2 {
		t.Fatalf("stats after re-accept = %+v, want the quest active again", stats)
	}
}

func TestAcceptAfterAbandonLimitIsRejected(t *testing.T) {
	a := newQuestEngine(t, 3, 1, 5, 3, 50)
	mustAcceptQuest(t, a, "acc-1", "quest-1", impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 5})
	mustAbandonQuest(t, a, "ab-1", "quest-1")
	if _, err := a.Accept(impl.AcceptRequest{RequestID: "acc-2", QuestID: "quest-1", Objectives: []impl.ObjectiveSpec{{ObjectiveID: "obj-1", Required: 5}}}); !errors.Is(err, impl.ErrAbandonLimit) {
		t.Fatalf("accept after limit error = %v, want ErrAbandonLimit", err)
	}
	quest, _ := a.FindQuest("quest-1")
	if quest.State != impl.QuestAbandoned || quest.Abandons != 1 {
		t.Fatalf("quest after rejected accept = %+v, want it still abandoned", quest)
	}
	if stats := a.Stats(); stats.Abandoned != 1 || stats.Active != 0 || stats.FreeSlots != 3 {
		t.Fatalf("stats after rejected accept = %+v, want the slot still free", stats)
	}
}

func TestCompleteGrantsRewardOnce(t *testing.T) {
	a := newQuestEngine(t, 3, 2, 5, 3, 50)
	a.SetFrame(4)
	mustAcceptQuest(t, a, "acc-1", "quest-1",
		impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 2},
		impl.ObjectiveSpec{ObjectiveID: "obj-2", Required: 1},
	)
	mustQuestProgress(t, a, "ev-1", "quest-1", "obj-1", 2)
	if _, err := a.Complete("quest-1"); !errors.Is(err, impl.ErrObjectiveIncomplete) {
		t.Fatalf("incomplete complete error = %v, want ErrObjectiveIncomplete", err)
	}
	mustQuestProgress(t, a, "ev-2", "quest-1", "obj-2", 1)
	a.SetFrame(9)
	reward, err := a.Complete("quest-1")
	if err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if reward.QuestID != "quest-1" || reward.Amount != 50 {
		t.Fatalf("reward = %+v, want 50 for quest-1", reward)
	}
	quest, _ := a.FindQuest("quest-1")
	if quest.State != impl.QuestCompleted {
		t.Fatalf("quest after completion = %+v, want completed", quest)
	}
	again, err := a.Complete("quest-1")
	if err != nil || again != reward {
		t.Fatalf("second Complete = %+v/%v, want the same reward record", again, err)
	}
	if rewards := a.Rewards(); len(rewards) != 1 || rewards[0] != reward {
		t.Fatalf("Rewards = %+v, want exactly one record", rewards)
	}
	if _, err := a.Abandon(impl.AbandonRequest{RequestID: "ab-1", QuestID: "quest-1"}); !errors.Is(err, impl.ErrQuestCompleted) {
		t.Fatalf("abandon completed error = %v, want ErrQuestCompleted", err)
	}
	stats := a.Stats()
	if stats.Completed != 1 || stats.Active != 0 || stats.FreeSlots != 3 || stats.Rewards != 1 {
		t.Fatalf("stats after completion = %+v, want one completed quest and one reward", stats)
	}
}

func TestStatsAndQuestListing(t *testing.T) {
	a := newQuestEngine(t, 2, 2, 5, 3, 50)
	a.SetFrame(1)
	mustAcceptQuest(t, a, "acc-1", "quest-1", impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 1})
	a.SetFrame(2)
	mustAcceptQuest(t, a, "acc-2", "quest-2", impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 1})
	if _, err := a.Accept(impl.AcceptRequest{RequestID: "acc-3", QuestID: "quest-3", Objectives: []impl.ObjectiveSpec{{ObjectiveID: "obj-1", Required: 1}}}); !errors.Is(err, impl.ErrNoSlot) {
		t.Fatalf("third accept error = %v, want ErrNoSlot", err)
	}
	quests := a.Quests()
	if len(quests) != 2 || quests[0].QuestID != "quest-1" || quests[1].QuestID != "quest-2" {
		t.Fatalf("Quests = %+v, want accept order quest-1 then quest-2", quests)
	}
	if found, ok := a.FindQuest("quest-2"); !ok || found.State != impl.QuestActive {
		t.Fatalf("FindQuest(quest-2) = %+v/%v, want the active quest", found, ok)
	}
	if _, ok := a.FindQuest("quest-missing"); ok {
		t.Fatal("FindQuest found an unknown quest")
	}
	stats := a.Stats()
	if stats.Active != 2 || stats.FreeSlots != 0 || stats.Abandoned != 0 || stats.Completed != 0 {
		t.Fatalf("stats = %+v, want two active quests and no free slot", stats)
	}
	mustQuestProgress(t, a, "ev-1", "quest-1", "obj-1", 1)
	if _, err := a.Complete("quest-1"); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	stats = a.Stats()
	if stats.Active != 1 || stats.Completed != 1 || stats.FreeSlots != 1 || stats.Rewards != 1 {
		t.Fatalf("stats after completion = %+v, want one completed and one free slot", stats)
	}
	if quests := a.Quests(); len(quests) != 2 || quests[0].QuestID != "quest-1" {
		t.Fatalf("Quests after completion = %+v, want the accept order preserved", quests)
	}
}

func TestSaveStateRestorePreservesQuestsAndSnapshots(t *testing.T) {
	a := newQuestEngine(t, 3, 2, 5, 3, 50)
	a.SetFrame(1)
	mustAcceptQuest(t, a, "acc-1", "quest-1", impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 5})
	mustQuestProgress(t, a, "ev-1", "quest-1", "obj-1", 2)
	a.SetFrame(2)
	mustAbandonQuest(t, a, "ab-1", "quest-1")
	a.SetFrame(3)
	mustAcceptQuest(t, a, "acc-2", "quest-2", impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 1})
	mustQuestProgress(t, a, "ev-2", "quest-2", "obj-1", 1)
	if _, err := a.Complete("quest-2"); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	data, err := a.SaveState()
	if err != nil {
		t.Fatalf("SaveState failed: %v", err)
	}
	restored := newQuestEngine(t, 3, 2, 5, 3, 50)
	restored.SetFrame(40)
	if err := restored.LoadState(data); err != nil {
		t.Fatalf("LoadState failed: %v", err)
	}
	if got := restored.Frame(); got != 3 {
		t.Fatalf("restored frame = %d, want 3", got)
	}
	first, ok := restored.FindQuest("quest-1")
	if !ok || first.State != impl.QuestAbandoned || first.Abandons != 1 {
		t.Fatalf("restored quest-1 = %+v/%v, want it abandoned", first, ok)
	}
	frozen, ok := restored.FrozenSnapshot("quest-1")
	if !ok || len(frozen.Objectives) != 1 || frozen.Objectives[0].Progress != 2 {
		t.Fatalf("restored snapshot = %+v/%v, want the frozen progress 2", frozen, ok)
	}
	second, ok := restored.FindQuest("quest-2")
	if !ok || second.State != impl.QuestCompleted {
		t.Fatalf("restored quest-2 = %+v/%v, want it completed", second, ok)
	}
	if rewards := restored.Rewards(); len(rewards) != 1 || rewards[0].Amount != 50 {
		t.Fatalf("restored rewards = %+v, want one reward of 50", rewards)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	if _, err := restored.Advance(-1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("Advance(-1) error = %v, want ErrInvalidFrame", err)
	}
	if err := restored.LoadState([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed load error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.LoadState(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil load error = %v, want ErrBadSnapshot", err)
	}
	if after, _ := restored.FindQuest("quest-1"); after.State != impl.QuestAbandoned {
		t.Fatalf("failed load changed quest-1 to %+v", after)
	}
}

func TestConcurrentProgressEventsAreAppliedOnce(t *testing.T) {
	a := newQuestEngine(t, 3, 2, 5, 3, 50)
	mustAcceptQuest(t, a, "acc-1", "quest-1", impl.ObjectiveSpec{ObjectiveID: "obj-1", Required: 1000})
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := a.OfferProgress(impl.ProgressEvent{
				EventID:     fmt.Sprintf("ev-%d", i),
				QuestID:     "quest-1",
				ObjectiveID: "obj-1",
				Delta:       10,
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent progress error = %v, want nil", err)
		}
	}
	quest, _ := a.FindQuest("quest-1")
	if quest.Objectives[0].Progress != 200 {
		t.Fatalf("progress after concurrent events = %d, want 200", quest.Objectives[0].Progress)
	}
	if stats := a.Stats(); stats.Active != 1 {
		t.Fatalf("stats after concurrent events = %+v, want one active quest", stats)
	}
}

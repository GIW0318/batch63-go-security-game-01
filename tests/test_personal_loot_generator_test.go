package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch63-go-game-dev-14"
)

func lootConfig() impl.LootConfig {
	return impl.LootConfig{
		MaxEntriesPerKill: 4,
		RetainFrames:      10,
		MaxSharedEntries:  3,
		TeamShare:         false,
	}
}

func newLoot(cfg impl.LootConfig) *impl.PersonalLootGenerator {
	return impl.NewPersonalLootGenerator(cfg)
}

func mustEnroll(t *testing.T, g *impl.PersonalLootGenerator, participantID string) {
	t.Helper()
	if err := g.Enroll(participantID); err != nil {
		t.Fatalf("Enroll(%q) failed: %v", participantID, err)
	}
}

func mustFeed(t *testing.T, g *impl.PersonalLootGenerator, participantID string, items []impl.LootItem) {
	t.Helper()
	if err := g.FeedStream(participantID, items); err != nil {
		t.Fatalf("FeedStream(%q) failed: %v", participantID, err)
	}
}

func mustResolve(t *testing.T, g *impl.PersonalLootGenerator, killID string, frame int64, participants []string) []impl.LootEntry {
	t.Helper()
	entries, err := g.ResolveKill(killID, frame, participants)
	if err != nil {
		t.Fatalf("ResolveKill(%q) failed: %v", killID, err)
	}
	return entries
}

func TestEnrollValidatesParticipants(t *testing.T) {
	g := newLoot(lootConfig())
	if err := g.Enroll(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank enroll error = %v, want ErrInvalidRequest", err)
	}
	mustEnroll(t, g, "alpha")
	mustEnroll(t, g, "alpha")
	if err := g.FeedStream("ghost", []impl.LootItem{{ItemID: "x", Quantity: 1}}); !errors.Is(err, impl.ErrUnknownParticipant) {
		t.Fatalf("unknown feed error = %v, want ErrUnknownParticipant", err)
	}
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "x", Quantity: 1}})
	if cfg := g.Config(); cfg.MaxEntriesPerKill != 4 || cfg.RetainFrames != 10 {
		t.Fatalf("Config = %+v, want the configured bounds", cfg)
	}
	if g.TeamShare() {
		t.Fatal("TeamShare reports sharing enabled on a fresh generator")
	}
}

func TestFeedStreamValidatesItems(t *testing.T) {
	g := newLoot(lootConfig())
	mustEnroll(t, g, "alpha")
	bad := [][]impl.LootItem{
		{{ItemID: "", Quantity: 1}},
		{{ItemID: "x", Quantity: 0}},
		{{ItemID: "x", Quantity: -1}},
	}
	for _, items := range bad {
		if err := g.FeedStream("alpha", items); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("bad personal stream %+v error = %v, want ErrInvalidRequest", items, err)
		}
		if err := g.FeedSharedStream(items); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("bad shared stream %+v error = %v, want ErrInvalidRequest", items, err)
		}
	}
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "x", Quantity: 2}})
	if err := g.FeedSharedStream([]impl.LootItem{{ItemID: "shared", Quantity: 1}}); err != nil {
		t.Fatalf("valid shared stream failed: %v", err)
	}
}

func TestResolveKillGeneratesOneEntryPerParticipant(t *testing.T) {
	g := newLoot(lootConfig())
	mustEnroll(t, g, "alpha")
	mustEnroll(t, g, "bravo")
	mustEnroll(t, g, "charlie")
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "a-item", Quantity: 1}})
	mustFeed(t, g, "bravo", []impl.LootItem{{ItemID: "b-item", Quantity: 2}})
	mustFeed(t, g, "charlie", []impl.LootItem{{ItemID: "c-item", Quantity: 3}})
	entries := mustResolve(t, g, "kill-1", 10, []string{"charlie", "alpha", "bravo"})
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	wantOwners := []string{"alpha", "bravo", "charlie"}
	for i, entry := range entries {
		if entry.OwnerID != wantOwners[i] {
			t.Fatalf("entry %d owner = %q, want %q", i, entry.OwnerID, wantOwners[i])
		}
		if entry.EntryID != "kill-1#p:"+wantOwners[i] {
			t.Fatalf("entry %d id = %q, want the participant-scoped id", i, entry.EntryID)
		}
		if entry.KillID != "kill-1" || entry.CreatedFrame != 10 || entry.Shared || entry.ClaimedBy != "" {
			t.Fatalf("entry %d = %+v, want an unclaimed personal entry", i, entry)
		}
	}
	stats := g.Stats()
	if stats.Entries != 3 || stats.Claimed != 0 || stats.Shared != 0 || stats.Kills != 1 {
		t.Fatalf("stats = %+v, want three personal entries from one kill", stats)
	}
	if entry, ok := g.Entry("kill-1#p:bravo"); !ok || entry.Item.ItemID != "b-item" || entry.Item.Quantity != 2 {
		t.Fatalf("Entry = %+v/%v, want bravo's b-item stack", entry, ok)
	}
}

func TestResolveKillRejectsDuplicateParticipants(t *testing.T) {
	g := newLoot(lootConfig())
	mustEnroll(t, g, "alpha")
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "first", Quantity: 1}, {ItemID: "second", Quantity: 1}})
	if _, err := g.ResolveKill("kill-1", 1, []string{"alpha", "alpha"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate participant error = %v, want ErrInvalidRequest", err)
	}
	if stats := g.Stats(); stats.Kills != 0 || stats.Entries != 0 {
		t.Fatalf("stats after rejected kill = %+v, want no entries", stats)
	}
	entries := mustResolve(t, g, "kill-1", 1, []string{"alpha"})
	if entries[0].Item.ItemID != "first" {
		t.Fatalf("entry item = %q, want the first fed item", entries[0].Item.ItemID)
	}
}

func TestResolveKillRejectsUnknownParticipant(t *testing.T) {
	g := newLoot(lootConfig())
	mustEnroll(t, g, "alpha")
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "first", Quantity: 1}})
	if _, err := g.ResolveKill("kill-1", 1, []string{"alpha", "ghost"}); !errors.Is(err, impl.ErrUnknownParticipant) {
		t.Fatalf("unknown participant error = %v, want ErrUnknownParticipant", err)
	}
	if stats := g.Stats(); stats.Kills != 0 || stats.Entries != 0 {
		t.Fatalf("stats after rejected kill = %+v, want no entries", stats)
	}
	mustResolve(t, g, "kill-1", 1, []string{"alpha"})
}

func TestResolveKillIsIdempotentPerKillID(t *testing.T) {
	g := newLoot(lootConfig())
	mustEnroll(t, g, "alpha")
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "first", Quantity: 1}, {ItemID: "second", Quantity: 1}})
	mustResolve(t, g, "kill-1", 1, []string{"alpha"})
	if _, err := g.ResolveKill("kill-1", 1, []string{"alpha"}); !errors.Is(err, impl.ErrKillResolved) {
		t.Fatalf("second resolution error = %v, want ErrKillResolved", err)
	}
	stats := g.Stats()
	if stats.Kills != 1 || stats.Entries != 1 {
		t.Fatalf("stats after repeated kill = %+v, want one entry", stats)
	}
	entries := mustResolve(t, g, "kill-2", 2, []string{"alpha"})
	if entries[0].Item.ItemID != "second" {
		t.Fatalf("second kill item = %q, want the next stream item", entries[0].Item.ItemID)
	}
}

func TestPersonalEntriesVisibleOnlyToOwner(t *testing.T) {
	g := newLoot(lootConfig())
	mustEnroll(t, g, "alpha")
	mustEnroll(t, g, "bravo")
	mustEnroll(t, g, "charlie")
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "a-item", Quantity: 1}})
	mustFeed(t, g, "bravo", []impl.LootItem{{ItemID: "b-item", Quantity: 1}})
	mustResolve(t, g, "kill-1", 5, []string{"alpha", "bravo"})
	if visible := g.Visible("alpha"); len(visible) != 1 || visible[0].OwnerID != "alpha" {
		t.Fatalf("alpha visible = %+v, want the alpha entry", visible)
	}
	if visible := g.Visible("bravo"); len(visible) != 1 || visible[0].OwnerID != "bravo" {
		t.Fatalf("bravo visible = %+v, want the bravo entry", visible)
	}
	if visible := g.Visible("charlie"); len(visible) != 0 {
		t.Fatalf("charlie visible = %+v, want no entries", visible)
	}
}

func TestClaimPersonalEntryByOwner(t *testing.T) {
	g := newLoot(lootConfig())
	mustEnroll(t, g, "alpha")
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "a-item", Quantity: 1}})
	mustResolve(t, g, "kill-1", 5, []string{"alpha"})
	claimed, err := g.Claim("kill-1#p:alpha", "alpha", 6)
	if err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	if claimed.ClaimedBy != "alpha" || claimed.ClaimedFrame != 6 {
		t.Fatalf("claimed entry = %+v, want claimed by alpha at frame 6", claimed)
	}
	if visible := g.Visible("alpha"); len(visible) != 0 {
		t.Fatalf("visible after claim = %+v, want no entries", visible)
	}
	if entry, ok := g.Entry("kill-1#p:alpha"); !ok || entry.ClaimedBy != "alpha" {
		t.Fatalf("Entry after claim = %+v/%v, want the claimed entry", entry, ok)
	}
	if _, err := g.Claim("kill-1#p:alpha", "alpha", 7); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("second claim error = %v, want ErrAlreadyClaimed", err)
	}
	if _, err := g.Claim("kill-missing#p:alpha", "alpha", 7); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown entry error = %v, want ErrEntryNotFound", err)
	}
	if stats := g.Stats(); stats.Claimed != 1 {
		t.Fatalf("claimed count = %d, want 1", stats.Claimed)
	}
}

func TestSharedModeGeneratesSingleTeamEntry(t *testing.T) {
	g := newLoot(lootConfig())
	mustEnroll(t, g, "alpha")
	mustEnroll(t, g, "bravo")
	mustEnroll(t, g, "charlie")
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "a-item", Quantity: 1}})
	mustFeed(t, g, "bravo", []impl.LootItem{{ItemID: "b-item", Quantity: 1}})
	mustFeed(t, g, "charlie", []impl.LootItem{{ItemID: "c-item", Quantity: 1}})
	if err := g.FeedSharedStream([]impl.LootItem{
		{ItemID: "shared-1", Quantity: 1},
		{ItemID: "shared-2", Quantity: 1},
	}); err != nil {
		t.Fatalf("FeedSharedStream failed: %v", err)
	}
	g.SetTeamShare(true)
	if !g.TeamShare() {
		t.Fatal("TeamShare did not switch on")
	}
	entries := mustResolve(t, g, "kill-1", 5, []string{"alpha", "bravo", "charlie"})
	if len(entries) != 1 {
		t.Fatalf("shared entries = %d, want 1", len(entries))
	}
	entry := entries[0]
	if !entry.Shared || entry.OwnerID != "" || entry.EntryID != "kill-1#shared" || entry.Item.ItemID != "shared-1" {
		t.Fatalf("shared entry = %+v, want one team entry using shared-1", entry)
	}
	second := mustResolve(t, g, "kill-2", 6, []string{"alpha", "bravo", "charlie"})
	if len(second) != 1 || second[0].Item.ItemID != "shared-2" {
		t.Fatalf("second shared kill = %+v, want shared-2", second)
	}
	g.SetTeamShare(false)
	personal := mustResolve(t, g, "kill-3", 7, []string{"alpha", "bravo", "charlie"})
	if len(personal) != 3 {
		t.Fatalf("personal entries after sharing = %d, want 3", len(personal))
	}
	for _, entry := range personal {
		want := map[string]string{"alpha": "a-item", "bravo": "b-item", "charlie": "c-item"}[entry.OwnerID]
		if entry.Item.ItemID != want {
			t.Fatalf("personal entry for %q = %q, want %q", entry.OwnerID, entry.Item.ItemID, want)
		}
	}
	stats := g.Stats()
	if stats.Shared != 2 || stats.Kills != 3 || stats.Entries != 5 {
		t.Fatalf("stats = %+v, want two shared entries out of five from three kills", stats)
	}
}

func TestSharedEntryClaimRecordsPicker(t *testing.T) {
	g := newLoot(lootConfig())
	mustEnroll(t, g, "alpha")
	mustEnroll(t, g, "bravo")
	if err := g.FeedSharedStream([]impl.LootItem{{ItemID: "shared-1", Quantity: 1}}); err != nil {
		t.Fatalf("FeedSharedStream failed: %v", err)
	}
	g.SetTeamShare(true)
	mustResolve(t, g, "kill-1", 5, []string{"alpha", "bravo"})
	claimed, err := g.Claim("kill-1#shared", "bravo", 6)
	if err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	if claimed.ClaimedBy != "bravo" || !claimed.Shared || claimed.ClaimedFrame != 6 {
		t.Fatalf("shared claim = %+v, want bravo recorded as picker", claimed)
	}
	if visible := g.Visible("alpha"); len(visible) != 0 {
		t.Fatalf("alpha visible after shared claim = %+v, want no entries", visible)
	}
	if stats := g.Stats(); stats.Claimed != 1 || stats.Shared != 1 {
		t.Fatalf("stats = %+v, want one claimed shared entry", stats)
	}
}

func TestEmptyStreamFailsKillAtomically(t *testing.T) {
	g := newLoot(lootConfig())
	mustEnroll(t, g, "alpha")
	mustEnroll(t, g, "bravo")
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "a-first", Quantity: 1}})
	if _, err := g.ResolveKill("kill-1", 5, []string{"alpha", "bravo"}); !errors.Is(err, impl.ErrStreamEmpty) {
		t.Fatalf("empty stream error = %v, want ErrStreamEmpty", err)
	}
	if stats := g.Stats(); stats.Kills != 0 || stats.Entries != 0 {
		t.Fatalf("stats after failed kill = %+v, want no entries", stats)
	}
	mustFeed(t, g, "bravo", []impl.LootItem{{ItemID: "b-first", Quantity: 1}})
	entries := mustResolve(t, g, "kill-1", 5, []string{"alpha", "bravo"})
	for _, entry := range entries {
		want := map[string]string{"alpha": "a-first", "bravo": "b-first"}[entry.OwnerID]
		if entry.Item.ItemID != want {
			t.Fatalf("entry for %q = %q, want the unconsumed %q", entry.OwnerID, entry.Item.ItemID, want)
		}
	}
}

func TestEntryBudgetCapsParticipants(t *testing.T) {
	cfg := lootConfig()
	cfg.MaxEntriesPerKill = 2
	g := newLoot(cfg)
	for _, id := range []string{"alpha", "bravo", "charlie"} {
		mustEnroll(t, g, id)
		mustFeed(t, g, id, []impl.LootItem{{ItemID: id + "-item", Quantity: 1}})
	}
	if _, err := g.ResolveKill("kill-1", 5, []string{"alpha", "bravo", "charlie"}); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("over-budget kill error = %v, want ErrEntryBudget", err)
	}
	if stats := g.Stats(); stats.Kills != 0 || stats.Entries != 0 {
		t.Fatalf("stats after over-budget kill = %+v, want no entries", stats)
	}
	entries := mustResolve(t, g, "kill-1", 5, []string{"alpha", "bravo"})
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
}

func TestSharedBudgetCapsActiveSharedEntries(t *testing.T) {
	cfg := lootConfig()
	cfg.MaxSharedEntries = 1
	g := newLoot(cfg)
	mustEnroll(t, g, "alpha")
	mustEnroll(t, g, "bravo")
	if err := g.FeedSharedStream([]impl.LootItem{
		{ItemID: "shared-1", Quantity: 1},
		{ItemID: "shared-2", Quantity: 1},
	}); err != nil {
		t.Fatalf("FeedSharedStream failed: %v", err)
	}
	g.SetTeamShare(true)
	mustResolve(t, g, "kill-1", 5, []string{"alpha", "bravo"})
	if _, err := g.ResolveKill("kill-2", 6, []string{"alpha", "bravo"}); !errors.Is(err, impl.ErrSharedBudget) {
		t.Fatalf("shared budget error = %v, want ErrSharedBudget", err)
	}
	stats := g.Stats()
	if stats.Kills != 1 || stats.Entries != 1 || stats.Shared != 1 {
		t.Fatalf("stats at shared budget = %+v, want one shared entry", stats)
	}
	if _, err := g.Claim("kill-1#shared", "alpha", 7); err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	second := mustResolve(t, g, "kill-2", 8, []string{"alpha", "bravo"})
	if len(second) != 1 || second[0].Item.ItemID != "shared-2" {
		t.Fatalf("second shared entry = %+v, want shared-2", second)
	}
}

func TestSnapshotRestorePreservesLootState(t *testing.T) {
	g := newLoot(lootConfig())
	mustEnroll(t, g, "alpha")
	mustEnroll(t, g, "bravo")
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "a-item", Quantity: 1}})
	mustFeed(t, g, "bravo", []impl.LootItem{{ItemID: "b-item", Quantity: 1}})
	mustResolve(t, g, "kill-1", 10, []string{"alpha", "bravo"})
	if _, err := g.Claim("kill-1#p:alpha", "alpha", 11); err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	g.SetTeamShare(true)
	if err := g.FeedSharedStream([]impl.LootItem{{ItemID: "shared-item", Quantity: 1}}); err != nil {
		t.Fatalf("FeedSharedStream failed: %v", err)
	}
	mustResolve(t, g, "kill-2", 12, []string{"alpha", "bravo"})
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLoot(lootConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if !restored.TeamShare() || !restored.Config().TeamShare {
		t.Fatal("restored generator lost the team share switch")
	}
	if !reflect.DeepEqual(restored.Visible("bravo"), g.Visible("bravo")) {
		t.Fatalf("restored visible bravo = %+v, want %+v", restored.Visible("bravo"), g.Visible("bravo"))
	}
	entry, ok := restored.Entry("kill-1#p:alpha")
	if !ok || entry.ClaimedBy != "alpha" || entry.ClaimedFrame != 11 {
		t.Fatalf("restored claimed entry = %+v/%v, want alpha's claim", entry, ok)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore([]byte("not-a-loot-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("stats after bad restore = %+v, want %+v", restored.Stats(), g.Stats())
	}
	claimed, err := restored.Claim("kill-2#shared", "bravo", 13)
	if err != nil {
		t.Fatalf("shared claim after restore failed: %v", err)
	}
	if claimed.ClaimedBy != "bravo" || !claimed.Shared {
		t.Fatalf("shared claim after restore = %+v, want bravo recorded", claimed)
	}
}

func TestAdvanceFrameIgnoresClaimedAndSharedEntries(t *testing.T) {
	cfg := lootConfig()
	cfg.RetainFrames = 5
	g := newLoot(cfg)
	mustEnroll(t, g, "alpha")
	mustFeed(t, g, "alpha", []impl.LootItem{{ItemID: "a-item", Quantity: 1}})
	mustResolve(t, g, "kill-1", 10, []string{"alpha"})
	if _, err := g.Claim("kill-1#p:alpha", "alpha", 11); err != nil {
		t.Fatalf("Claim failed: %v", err)
	}
	recycled, err := g.AdvanceFrame(100)
	if err != nil {
		t.Fatalf("AdvanceFrame failed: %v", err)
	}
	if recycled != 0 {
		t.Fatalf("recycled claimed entries = %d, want 0", recycled)
	}
	if stats := g.Stats(); stats.Expired != 0 {
		t.Fatalf("expired count = %d, want 0", stats.Expired)
	}
	if entry, ok := g.Entry("kill-1#p:alpha"); !ok || entry.ClaimedBy != "alpha" {
		t.Fatalf("claimed entry after advance = %+v/%v, want it preserved", entry, ok)
	}
	if _, err := g.AdvanceFrame(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative frame error = %v, want ErrInvalidRequest", err)
	}
}

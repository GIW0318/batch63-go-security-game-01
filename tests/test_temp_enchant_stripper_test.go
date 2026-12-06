package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-08"
)

func newEnchantStripper(cfg impl.EnchantConfig) *impl.TempEnchantStripper {
	return impl.NewTempEnchantStripper(cfg)
}

func mustAddEnchantItem(t *testing.T, s *impl.TempEnchantStripper, itemID string, slotIDs []string) {
	t.Helper()
	if err := s.AddItem(itemID, slotIDs); err != nil {
		t.Fatalf("AddItem(%q, %v) error = %v, want nil", itemID, slotIDs, err)
	}
}

func mustApplyEnchant(t *testing.T, s *impl.TempEnchantStripper, req impl.EnchantRequest) impl.EnchantSlot {
	t.Helper()
	slot, err := s.Apply(req)
	if err != nil {
		t.Fatalf("Apply(%q/%q) error = %v, want nil", req.ItemID, req.SlotID, err)
	}
	return slot
}

func TestAddItemValidatesSlotsAndRejectsDuplicates(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	if err := s.AddItem(" ", []string{"a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank item error = %v, want ErrInvalidRequest", err)
	}
	if err := s.AddItem("item-1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty slots error = %v, want ErrInvalidRequest", err)
	}
	if err := s.AddItem("item-1", []string{" "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank slot error = %v, want ErrInvalidRequest", err)
	}
	if err := s.AddItem("item-1", []string{"a", "a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate slot error = %v, want ErrInvalidRequest", err)
	}
	if err := s.AddItem("item-1", []string{"a", "b", "c"}); !errors.Is(err, impl.ErrSlotBudget) {
		t.Fatalf("over slot budget error = %v, want ErrSlotBudget", err)
	}
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	if err := s.AddItem("item-1", []string{"c"}); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate item error = %v, want ErrItemExists", err)
	}
	item, ok := s.Item("item-1")
	if !ok || len(item.SlotIDs) != 2 || item.Active != 0 {
		t.Fatalf("Item = %+v/%v, want two empty slots", item, ok)
	}
	if _, ok := s.Item("item-missing"); ok {
		t.Fatal("unknown item reported as registered")
	}
}

func TestApplyToEmptySlotWritesModifiers(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	got := mustApplyEnchant(t, s, impl.EnchantRequest{
		ItemID:      "item-1",
		SlotID:      "a",
		EnchantID:   "flame",
		SourceID:    "skin-fire",
		ExpiryFrame: 10,
		Modifiers:   map[string]int{"power": 5, "haste": 2},
		Charges:     3,
	})
	if !got.Active || got.EnchantID != "flame" || got.ExpiryFrame != 10 || got.Charges != 3 {
		t.Fatalf("applied slot = %+v, want an active flame enchant", got)
	}
	if got.Modifiers["power"] != 5 || got.Modifiers["haste"] != 2 {
		t.Fatalf("applied modifiers = %+v, want power 5 and haste 2", got.Modifiers)
	}
	stored, ok := s.Slot("item-1", "a")
	if !ok || stored.EnchantID != "flame" || stored.UsedCharges != 0 {
		t.Fatalf("Slot = %+v/%v, want the stored flame enchant", stored, ok)
	}
	if s.TotalModifier("item-1", "power") != 5 || s.TotalModifier("item-1", "haste") != 2 {
		t.Fatalf("modifier total = power %d haste %d, want 5/2", s.TotalModifier("item-1", "power"), s.TotalModifier("item-1", "haste"))
	}
	if s.TotalModifier("item-1", "crit") != 0 {
		t.Fatalf("unknown stat total = %d, want 0", s.TotalModifier("item-1", "crit"))
	}
	item, _ := s.Item("item-1")
	if item.Active != 1 {
		t.Fatalf("active enchantments = %d, want 1", item.Active)
	}
	if stats := s.Stats(); stats.Items != 1 || stats.Slots != 2 || stats.Active != 1 {
		t.Fatalf("stats = %+v, want one item, two slots and one active enchant", stats)
	}
}

func TestApplyRejectsInvalidRequests(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	bad := []impl.EnchantRequest{
		{ItemID: " ", SlotID: "a", EnchantID: "flame", SourceID: "skin", ExpiryFrame: 5, Modifiers: map[string]int{"power": 1}, Charges: 1},
		{ItemID: "item-1", SlotID: " ", EnchantID: "flame", SourceID: "skin", ExpiryFrame: 5, Modifiers: map[string]int{"power": 1}, Charges: 1},
		{ItemID: "item-1", SlotID: "a", EnchantID: " ", SourceID: "skin", ExpiryFrame: 5, Modifiers: map[string]int{"power": 1}, Charges: 1},
		{ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: " ", ExpiryFrame: 5, Modifiers: map[string]int{"power": 1}, Charges: 1},
		{ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin", ExpiryFrame: 0, Modifiers: map[string]int{"power": 1}, Charges: 1},
		{ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin", ExpiryFrame: 5, Modifiers: map[string]int{"power": 1}, Charges: 0},
		{ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin", ExpiryFrame: 5, Charges: 1},
		{ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin", ExpiryFrame: 5, Modifiers: map[string]int{" ": 1}, Charges: 1},
		{ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin", ExpiryFrame: 5, Modifiers: map[string]int{"power": 0}, Charges: 1},
	}
	for i, req := range bad {
		if _, err := s.Apply(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("bad request %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if _, err := s.Apply(impl.EnchantRequest{
		ItemID:      "item-1",
		SlotID:      "a",
		EnchantID:   "flame",
		SourceID:    "skin",
		ExpiryFrame: 5,
		Modifiers:   map[string]int{"power": 1, "haste": 1, "crit": 1},
		Charges:     1,
	}); !errors.Is(err, impl.ErrModifierBudget) {
		t.Fatalf("modifier budget error = %v, want ErrModifierBudget", err)
	}
	if _, err := s.Apply(impl.EnchantRequest{
		ItemID:      "item-missing",
		SlotID:      "a",
		EnchantID:   "flame",
		SourceID:    "skin",
		ExpiryFrame: 5,
		Modifiers:   map[string]int{"power": 1},
		Charges:     1,
	}); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("unknown item error = %v, want ErrItemNotFound", err)
	}
	if _, err := s.Apply(impl.EnchantRequest{
		ItemID:      "item-1",
		SlotID:      "missing",
		EnchantID:   "flame",
		SourceID:    "skin",
		ExpiryFrame: 5,
		Modifiers:   map[string]int{"power": 1},
		Charges:     1,
	}); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("unknown slot error = %v, want ErrSlotNotFound", err)
	}
	if stats := s.Stats(); stats.Active != 0 {
		t.Fatalf("stats after rejected applications = %+v, want no active enchant", stats)
	}
}

func TestApplyReplacementRevertsOldModifier(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	mustApplyEnchant(t, s, impl.EnchantRequest{
		ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin-fire",
		ExpiryFrame: 20, Modifiers: map[string]int{"power": 5}, Charges: 2,
	})
	got := mustApplyEnchant(t, s, impl.EnchantRequest{
		ItemID: "item-1", SlotID: "a", EnchantID: "frost", SourceID: "skin-frost",
		ExpiryFrame: 30, Modifiers: map[string]int{"power": 3}, Charges: 2,
	})
	if got.EnchantID != "frost" {
		t.Fatalf("replaced slot = %+v, want frost", got)
	}
	if total := s.TotalModifier("item-1", "power"); total != 3 {
		t.Fatalf("power total = %d, want 3 without the old flame modifier", total)
	}
	if stats := s.Stats(); stats.Replaced != 1 || stats.Active != 1 {
		t.Fatalf("stats after replacement = %+v, want one replacement and one active enchant", stats)
	}
}

func TestApplyModifierBudgetKeepsOldSlot(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	mustApplyEnchant(t, s, impl.EnchantRequest{
		ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin-fire",
		ExpiryFrame: 20, Modifiers: map[string]int{"power": 5}, Charges: 2,
	})
	if _, err := s.Apply(impl.EnchantRequest{
		ItemID: "item-1", SlotID: "a", EnchantID: "storm", SourceID: "skin-storm",
		ExpiryFrame: 30, Modifiers: map[string]int{"power": 1, "haste": 1, "crit": 1}, Charges: 2,
	}); !errors.Is(err, impl.ErrModifierBudget) {
		t.Fatalf("modifier budget error = %v, want ErrModifierBudget", err)
	}
	slot, ok := s.Slot("item-1", "a")
	if !ok || slot.EnchantID != "flame" || slot.ExpiryFrame != 20 {
		t.Fatalf("slot after rejected replacement = %+v/%v, want the original flame", slot, ok)
	}
	if total := s.TotalModifier("item-1", "power"); total != 5 {
		t.Fatalf("power total = %d, want the original 5", total)
	}
	if stats := s.Stats(); stats.Replaced != 0 {
		t.Fatalf("stats after rejected replacement = %+v, want no replacement", stats)
	}
}

func TestEnchantBudgetPerItem(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 1, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	mustApplyEnchant(t, s, impl.EnchantRequest{
		ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin-fire",
		ExpiryFrame: 20, Modifiers: map[string]int{"power": 5}, Charges: 2,
	})
	if _, err := s.Apply(impl.EnchantRequest{
		ItemID: "item-1", SlotID: "b", EnchantID: "frost", SourceID: "skin-frost",
		ExpiryFrame: 20, Modifiers: map[string]int{"power": 2}, Charges: 2,
	}); !errors.Is(err, impl.ErrEnchantBudget) {
		t.Fatalf("enchant budget error = %v, want ErrEnchantBudget", err)
	}
	if _, ok := s.Slot("item-1", "b"); ok {
		t.Fatal("slot b was written even though the enchant budget was exhausted")
	}
	if active := s.Active("item-1"); len(active) != 1 {
		t.Fatalf("active enchantments = %d, want 1", len(active))
	}
}

func TestAdvanceToExpiresAndRevertsModifier(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	mustApplyEnchant(t, s, impl.EnchantRequest{
		ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin-fire",
		ExpiryFrame: 10, Modifiers: map[string]int{"power": 5}, Charges: 2,
	})
	if err := s.AdvanceTo(10); err != nil {
		t.Fatalf("AdvanceTo error = %v, want nil", err)
	}
	if _, ok := s.Slot("item-1", "a"); ok {
		t.Fatal("expired enchant remained in the slot")
	}
	if total := s.TotalModifier("item-1", "power"); total != 0 {
		t.Fatalf("power total = %d, want 0 after expiry", total)
	}
	if stats := s.Stats(); stats.Expired != 1 || stats.Active != 0 {
		t.Fatalf("stats after expiry = %+v, want one expired and none active", stats)
	}
}

func TestAdvanceToRejectsBackwardsFrames(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	if err := s.AdvanceTo(5); err != nil {
		t.Fatalf("AdvanceTo(5) error = %v, want nil", err)
	}
	if s.Frame() != 5 {
		t.Fatalf("frame = %d, want 5", s.Frame())
	}
	if err := s.AdvanceTo(3); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("backwards frame error = %v, want ErrInvalidFrame", err)
	}
	if s.Frame() != 5 {
		t.Fatalf("frame after rejected move = %d, want 5", s.Frame())
	}
	if _, err := s.Apply(impl.EnchantRequest{
		ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin-fire",
		ExpiryFrame: 5, Modifiers: map[string]int{"power": 1}, Charges: 1,
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("expiry at current frame error = %v, want ErrInvalidRequest", err)
	}
}

func TestUseChargeConsumesLimitedCharges(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	mustApplyEnchant(t, s, impl.EnchantRequest{
		ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin-fire",
		ExpiryFrame: 20, Modifiers: map[string]int{"power": 5}, Charges: 2,
	})
	if err := s.UseCharge("item-1", "a"); err != nil {
		t.Fatalf("first charge error = %v, want nil", err)
	}
	if err := s.UseCharge("item-1", "a"); err != nil {
		t.Fatalf("second charge error = %v, want nil", err)
	}
	if err := s.UseCharge("item-1", "a"); !errors.Is(err, impl.ErrChargesExhausted) {
		t.Fatalf("third charge error = %v, want ErrChargesExhausted", err)
	}
	slot, ok := s.Slot("item-1", "a")
	if !ok || slot.UsedCharges != 2 {
		t.Fatalf("slot after charges = %+v/%v, want both charges used", slot, ok)
	}
	if stats := s.Stats(); stats.ChargesUsed != 2 {
		t.Fatalf("stats after charges = %+v, want two used charges", stats)
	}
}

func TestUseChargeRejectsUnknownSlots(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	if err := s.UseCharge("item-missing", "a"); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("unknown item charge error = %v, want ErrItemNotFound", err)
	}
	if err := s.UseCharge("item-1", "missing"); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("unknown slot charge error = %v, want ErrSlotNotFound", err)
	}
	if err := s.UseCharge("item-1", "a"); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("empty slot charge error = %v, want ErrSlotNotFound", err)
	}
}

func TestAdvanceToStripsMultipleExpiries(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	mustApplyEnchant(t, s, impl.EnchantRequest{
		ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin-fire",
		ExpiryFrame: 5, Modifiers: map[string]int{"power": 2}, Charges: 1,
	})
	mustApplyEnchant(t, s, impl.EnchantRequest{
		ItemID: "item-1", SlotID: "b", EnchantID: "frost", SourceID: "skin-frost",
		ExpiryFrame: 8, Modifiers: map[string]int{"power": 3}, Charges: 1,
	})
	if err := s.AdvanceTo(10); err != nil {
		t.Fatalf("AdvanceTo error = %v, want nil", err)
	}
	if active := s.Active("item-1"); len(active) != 0 {
		t.Fatalf("active enchantments = %+v, want none after both expiries", active)
	}
	if total := s.TotalModifier("item-1", "power"); total != 0 {
		t.Fatalf("power total = %d, want 0", total)
	}
	if stats := s.Stats(); stats.Expired != 2 || stats.Active != 0 {
		t.Fatalf("stats after expiries = %+v, want two expired", stats)
	}
}

func TestSnapshotRestorePreservesFrameAndSlots(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	mustApplyEnchant(t, s, impl.EnchantRequest{
		ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin-fire",
		ExpiryFrame: 10, Modifiers: map[string]int{"power": 5}, Charges: 3,
	})
	if err := s.UseCharge("item-1", "a"); err != nil {
		t.Fatalf("UseCharge error = %v, want nil", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	slot, ok := restored.Slot("item-1", "a")
	if !ok || slot.EnchantID != "flame" || slot.UsedCharges != 1 || slot.ExpiryFrame != 10 {
		t.Fatalf("restored slot = %+v/%v, want flame with one used charge", slot, ok)
	}
	if total := restored.TotalModifier("item-1", "power"); total != 5 {
		t.Fatalf("restored power total = %d, want 5", total)
	}
	if restored.Stats() != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
	if err := restored.AdvanceTo(10); err != nil {
		t.Fatalf("restored AdvanceTo error = %v, want nil", err)
	}
	if stats := restored.Stats(); stats.Expired != 1 || stats.Active != 0 {
		t.Fatalf("restored stats after expiry = %+v, want one expired", stats)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 2, MaxTempEnchantsPerItem: 2, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b"})
	mustApplyEnchant(t, s, impl.EnchantRequest{
		ItemID: "item-1", SlotID: "a", EnchantID: "flame", SourceID: "skin-fire",
		ExpiryFrame: 10, Modifiers: map[string]int{"power": 5}, Charges: 3,
	})
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	slot, ok := s.Slot("item-1", "a")
	if !ok || slot.EnchantID != "flame" {
		t.Fatalf("slot after bad restore = %+v/%v, want the original flame", slot, ok)
	}
	if total := s.TotalModifier("item-1", "power"); total != 5 {
		t.Fatalf("power total after bad restore = %d, want 5", total)
	}
}

func TestConcurrentApplyToDistinctSlots(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 4, MaxTempEnchantsPerItem: 4, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b", "c", "d"})

	const workers = 4
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		slotID := string(rune('a' + i))
		wg.Add(1)
		go func(slot string) {
			defer wg.Done()
			_, err := s.Apply(impl.EnchantRequest{
				ItemID: "item-1", SlotID: slot, EnchantID: "flame-" + slot, SourceID: "skin-" + slot,
				ExpiryFrame: 20, Modifiers: map[string]int{"power": 1}, Charges: 1,
			})
			errs <- err
		}(slotID)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent apply error = %v, want nil", err)
		}
	}
	if active := s.Active("item-1"); len(active) != workers {
		t.Fatalf("active enchantments = %d, want %d", len(active), workers)
	}
	if stats := s.Stats(); stats.Active != workers || stats.Items != 1 {
		t.Fatalf("stats after concurrent applies = %+v, want four active enchants", stats)
	}
}

func TestActiveReturnsOnlyLiveEnchantments(t *testing.T) {
	s := newEnchantStripper(impl.EnchantConfig{MaxSlotsPerItem: 3, MaxTempEnchantsPerItem: 3, MaxModifiersPerEnchant: 2})
	mustAddEnchantItem(t, s, "item-1", []string{"a", "b", "c"})
	for i, slotID := range []string{"a", "b", "c"} {
		mustApplyEnchant(t, s, impl.EnchantRequest{
			ItemID: "item-1", SlotID: slotID, EnchantID: "flame-" + slotID, SourceID: "skin-" + slotID,
			ExpiryFrame: 5 + i*3, Modifiers: map[string]int{"power": 1}, Charges: 1,
		})
	}
	if active := s.Active("item-1"); len(active) != 3 {
		t.Fatalf("active enchantments = %d, want 3", len(active))
	}
	if err := s.AdvanceTo(8); err != nil {
		t.Fatalf("AdvanceTo error = %v, want nil", err)
	}
	active := s.Active("item-1")
	if len(active) != 1 || active[0].SlotID != "c" {
		t.Fatalf("active enchantments after expiry = %+v, want only slot c", active)
	}
	if stats := s.Stats(); stats.Active != 1 || stats.Expired != 2 {
		t.Fatalf("stats after partial expiry = %+v, want one active and two expired", stats)
	}
}

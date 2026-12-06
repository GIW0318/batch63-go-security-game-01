package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

const (
	snapshotFormat  = "gsb/batch63-go-game-dev-08/temp-enchant-stripper"
	snapshotVersion = 1
)

// Errors reported while registering equipment and maintaining temporary
// enchantment slots.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInvalidFrame     = errors.New("frame moves backwards")
	ErrItemExists       = errors.New("item already registered")
	ErrItemNotFound     = errors.New("item not found")
	ErrSlotNotFound     = errors.New("enchantment slot not found")
	ErrSlotBudget       = errors.New("enchantment slot budget exceeded")
	ErrEnchantBudget    = errors.New("temporary enchantment budget exceeded")
	ErrModifierBudget   = errors.New("modifier entry budget exceeded")
	ErrChargesExhausted = errors.New("enchantment charges exhausted")
	ErrBadSnapshot      = errors.New("malformed enchantment snapshot")
)

// EnchantConfig carries the bounds applied to every item.
type EnchantConfig struct {
	MaxSlotsPerItem        int
	MaxTempEnchantsPerItem int
	MaxModifiersPerEnchant int
}

// EnchantRequest describes one temporary enchantment application.
type EnchantRequest struct {
	ItemID      string
	SlotID      string
	EnchantID   string
	SourceID    string
	ExpiryFrame int
	Modifiers   map[string]int
	Charges     int
}

// EnchantSlot is the current content of one enchantment slot.
type EnchantSlot struct {
	ItemID      string
	SlotID      string
	EnchantID   string
	SourceID    string
	ExpiryFrame int
	Modifiers   map[string]int
	Charges     int
	UsedCharges int
	Active      bool
}

// ItemEnchants describes one registered item and its slot occupancy.
type ItemEnchants struct {
	ItemID  string
	SlotIDs []string
	Active  int
}

// EnchantStats reports item, slot and enchantment counters.
type EnchantStats struct {
	Items       int
	Slots       int
	Active      int
	Expired     int
	Replaced    int
	ChargesUsed int
}

type snapshotItem struct {
	ItemID  string   `json:"item_id"`
	SlotIDs []string `json:"slot_ids"`
}

type snapshotEnchant struct {
	ItemID      string         `json:"item_id"`
	SlotID      string         `json:"slot_id"`
	EnchantID   string         `json:"enchant_id"`
	SourceID    string         `json:"source_id"`
	ExpiryFrame int            `json:"expiry_frame"`
	Modifiers   map[string]int `json:"modifiers"`
	Charges     int            `json:"charges"`
	UsedCharges int            `json:"used_charges"`
}

type snapshotDocument struct {
	Format      string            `json:"format"`
	Version     int               `json:"version"`
	Frame       int               `json:"frame"`
	Items       []snapshotItem    `json:"items"`
	Enchants    []snapshotEnchant `json:"enchants"`
	Expired     int               `json:"expired"`
	Replaced    int               `json:"replaced"`
	ChargesUsed int               `json:"charges_used"`
}

// TempEnchantStripper owns item slots, temporary enchantments, their expiry
// frames and modifier totals.
type TempEnchantStripper struct {
	cfg         EnchantConfig
	mu          sync.Mutex
	frame       int
	items       map[string][]string
	slots       map[string]map[string]*EnchantSlot
	expired     int
	replaced    int
	chargesUsed int
}

// NewTempEnchantStripper builds an empty stripper with the given bounds.
func NewTempEnchantStripper(cfg EnchantConfig) *TempEnchantStripper {
	return &TempEnchantStripper{
		cfg:   cfg,
		items: make(map[string][]string),
		slots: make(map[string]map[string]*EnchantSlot),
	}
}

// Config returns the bounds the stripper was built with.
func (s *TempEnchantStripper) Config() EnchantConfig {
	return s.cfg
}

// Frame returns the current logical frame.
func (s *TempEnchantStripper) Frame() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.frame
}

// AddItem registers one item with its named enchantment slots.
func (s *TempEnchantStripper) AddItem(itemID string, slotIDs []string) error {
	if isBlank(itemID) {
		return ErrInvalidRequest
	}
	if err := validateSlotIDs(slotIDs, s.cfg.MaxSlotsPerItem); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.items[itemID]; exists {
		return ErrItemExists
	}

	s.items[itemID] = cloneStringSlice(slotIDs)
	s.slots[itemID] = make(map[string]*EnchantSlot)
	return nil
}

// Item returns one registered item and its active enchantment count.
func (s *TempEnchantStripper) Item(itemID string) (ItemEnchants, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	slotIDs, ok := s.items[itemID]
	if !ok {
		return ItemEnchants{}, false
	}

	active := 0
	for _, slotID := range slotIDs {
		if s.slots[itemID][slotID] != nil {
			active++
		}
	}
	return ItemEnchants{
		ItemID:  itemID,
		SlotIDs: cloneStringSlice(slotIDs),
		Active:  active,
	}, true
}

// Apply writes one temporary enchantment, replacing the slot content when
// needed.
func (s *TempEnchantStripper) Apply(req EnchantRequest) (EnchantSlot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	modifiers, err := validateRequest(req, s.frame, s.cfg)
	if err != nil {
		return EnchantSlot{}, err
	}

	registeredSlots, ok := s.items[req.ItemID]
	if !ok {
		return EnchantSlot{}, ErrItemNotFound
	}
	if !containsString(registeredSlots, req.SlotID) {
		return EnchantSlot{}, ErrSlotNotFound
	}

	slotMap := s.slots[req.ItemID]
	current := slotMap[req.SlotID]
	if current != nil && current.EnchantID == req.EnchantID && current.SourceID == req.SourceID {
		current.ExpiryFrame = req.ExpiryFrame
		return cloneEnchantSlot(current), nil
	}

	if current == nil && len(slotMap) >= s.cfg.MaxTempEnchantsPerItem {
		return EnchantSlot{}, ErrEnchantBudget
	}

	if current != nil {
		delete(slotMap, req.SlotID)
		s.replaced++
	}

	next := &EnchantSlot{
		ItemID:      req.ItemID,
		SlotID:      req.SlotID,
		EnchantID:   req.EnchantID,
		SourceID:    req.SourceID,
		ExpiryFrame: req.ExpiryFrame,
		Modifiers:   modifiers,
		Charges:     req.Charges,
		UsedCharges: 0,
		Active:      true,
	}
	slotMap[req.SlotID] = next
	return cloneEnchantSlot(next), nil
}

// UseCharge consumes one charge of the enchantment in a slot.
func (s *TempEnchantStripper) UseCharge(itemID, slotID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.items[itemID]; !ok {
		return ErrItemNotFound
	}
	enchant := s.slots[itemID][slotID]
	if enchant == nil {
		return ErrSlotNotFound
	}
	if enchant.UsedCharges >= enchant.Charges {
		return ErrChargesExhausted
	}

	enchant.UsedCharges++
	s.chargesUsed++
	return nil
}

// TotalModifier sums the effective modifier of one stat over an item.
func (s *TempEnchantStripper) TotalModifier(itemID, stat string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	total := 0
	for _, enchant := range s.slots[itemID] {
		total += enchant.Modifiers[stat]
	}
	return total
}

// Slot returns the content of one enchantment slot.
func (s *TempEnchantStripper) Slot(itemID, slotID string) (EnchantSlot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	enchant := s.slots[itemID][slotID]
	if enchant == nil {
		return EnchantSlot{}, false
	}
	return cloneEnchantSlot(enchant), true
}

// Active returns every live enchantment of one item.
func (s *TempEnchantStripper) Active(itemID string) []EnchantSlot {
	s.mu.Lock()
	defer s.mu.Unlock()

	slotIDs, ok := s.items[itemID]
	if !ok {
		return nil
	}

	active := make([]EnchantSlot, 0, len(slotIDs))
	for _, slotID := range slotIDs {
		if enchant := s.slots[itemID][slotID]; enchant != nil {
			active = append(active, cloneEnchantSlot(enchant))
		}
	}
	return active
}

// AdvanceTo moves the logical frame forward and strips expired enchantments.
func (s *TempEnchantStripper) AdvanceTo(frame int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if frame < s.frame {
		return ErrInvalidFrame
	}

	due := make([]*EnchantSlot, 0)
	for _, slotMap := range s.slots {
		for _, enchant := range slotMap {
			if enchant.ExpiryFrame <= frame {
				due = append(due, enchant)
			}
		}
	}

	sort.SliceStable(due, func(i, j int) bool {
		left, right := due[i], due[j]
		if left.ExpiryFrame != right.ExpiryFrame {
			return left.ExpiryFrame < right.ExpiryFrame
		}
		if left.EnchantID != right.EnchantID {
			return left.EnchantID < right.EnchantID
		}
		if left.ItemID != right.ItemID {
			return left.ItemID < right.ItemID
		}
		return left.SlotID < right.SlotID
	})

	for _, enchant := range due {
		delete(s.slots[enchant.ItemID], enchant.SlotID)
		s.expired++
	}
	s.frame = frame
	return nil
}

// Stats reports item, slot and enchantment counters.
func (s *TempEnchantStripper) Stats() EnchantStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := EnchantStats{
		Expired:     s.expired,
		Replaced:    s.replaced,
		ChargesUsed: s.chargesUsed,
	}
	for itemID, slotIDs := range s.items {
		stats.Items++
		stats.Slots += len(slotIDs)
		stats.Active += len(s.slots[itemID])
	}
	return stats
}

// Snapshot exports the frame, items, slots and counters.
func (s *TempEnchantStripper) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	document := snapshotDocument{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Frame:       s.frame,
		Expired:     s.expired,
		Replaced:    s.replaced,
		ChargesUsed: s.chargesUsed,
		Items:       make([]snapshotItem, 0, len(s.items)),
		Enchants:    make([]snapshotEnchant, 0),
	}

	for itemID, slotIDs := range s.items {
		document.Items = append(document.Items, snapshotItem{
			ItemID:  itemID,
			SlotIDs: cloneStringSlice(slotIDs),
		})
	}
	for itemID, slotMap := range s.slots {
		for slotID, enchant := range slotMap {
			document.Enchants = append(document.Enchants, snapshotEnchant{
				ItemID:      itemID,
				SlotID:      slotID,
				EnchantID:   enchant.EnchantID,
				SourceID:    enchant.SourceID,
				ExpiryFrame: enchant.ExpiryFrame,
				Modifiers:   cloneModifierMap(enchant.Modifiers),
				Charges:     enchant.Charges,
				UsedCharges: enchant.UsedCharges,
			})
		}
	}

	sort.Slice(document.Items, func(i, j int) bool {
		return document.Items[i].ItemID < document.Items[j].ItemID
	})
	sort.Slice(document.Enchants, func(i, j int) bool {
		left, right := document.Enchants[i], document.Enchants[j]
		if left.ItemID != right.ItemID {
			return left.ItemID < right.ItemID
		}
		return left.SlotID < right.SlotID
	})

	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole stripper state from a snapshot.
func (s *TempEnchantStripper) Restore(data []byte) error {
	candidate, err := decodeSnapshot(data, s.cfg)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.frame = candidate.frame
	s.items = candidate.items
	s.slots = candidate.slots
	s.expired = candidate.expired
	s.replaced = candidate.replaced
	s.chargesUsed = candidate.chargesUsed
	return nil
}

func validateSlotIDs(slotIDs []string, maxSlots int) error {
	if len(slotIDs) == 0 {
		return ErrInvalidRequest
	}

	seen := make(map[string]struct{}, len(slotIDs))
	for _, slotID := range slotIDs {
		if isBlank(slotID) {
			return ErrInvalidRequest
		}
		if _, duplicate := seen[slotID]; duplicate {
			return ErrInvalidRequest
		}
		seen[slotID] = struct{}{}
	}

	if len(slotIDs) > maxSlots {
		return ErrSlotBudget
	}
	return nil
}

func validateRequest(req EnchantRequest, currentFrame int, cfg EnchantConfig) (map[string]int, error) {
	if isBlank(req.ItemID) || isBlank(req.SlotID) || isBlank(req.EnchantID) || isBlank(req.SourceID) {
		return nil, ErrInvalidRequest
	}
	if req.ExpiryFrame <= currentFrame || req.Charges <= 0 {
		return nil, ErrInvalidRequest
	}
	if len(req.Modifiers) == 0 {
		return nil, ErrInvalidRequest
	}
	if len(req.Modifiers) > cfg.MaxModifiersPerEnchant {
		return nil, ErrModifierBudget
	}

	modifiers := make(map[string]int, len(req.Modifiers))
	for stat, value := range req.Modifiers {
		if isBlank(stat) || value == 0 {
			return nil, ErrInvalidRequest
		}
		modifiers[stat] = value
	}
	return modifiers, nil
}

func decodeSnapshot(data []byte, cfg EnchantConfig) (*TempEnchantStripper, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, ErrBadSnapshot
	}

	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, ErrBadSnapshot
	}
	if document.Format != snapshotFormat || document.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if document.Frame < 0 || document.Expired < 0 || document.Replaced < 0 || document.ChargesUsed < 0 {
		return nil, ErrBadSnapshot
	}

	candidate := NewTempEnchantStripper(cfg)
	candidate.frame = document.Frame
	candidate.expired = document.Expired
	candidate.replaced = document.Replaced
	candidate.chargesUsed = document.ChargesUsed

	for _, item := range document.Items {
		if isBlank(item.ItemID) || len(item.SlotIDs) == 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := candidate.items[item.ItemID]; exists {
			return nil, ErrBadSnapshot
		}
		if err := validateSlotIDs(item.SlotIDs, cfg.MaxSlotsPerItem); err != nil {
			return nil, ErrBadSnapshot
		}
		candidate.items[item.ItemID] = cloneStringSlice(item.SlotIDs)
		candidate.slots[item.ItemID] = make(map[string]*EnchantSlot)
	}

	seenSlots := make(map[string]struct{}, len(document.Enchants))
	for _, stored := range document.Enchants {
		if isBlank(stored.ItemID) || isBlank(stored.SlotID) || isBlank(stored.EnchantID) || isBlank(stored.SourceID) {
			return nil, ErrBadSnapshot
		}
		registeredSlots, ok := candidate.items[stored.ItemID]
		if !ok || !containsString(registeredSlots, stored.SlotID) {
			return nil, ErrBadSnapshot
		}

		slotKey := stored.ItemID + "\x00" + stored.SlotID
		if _, duplicate := seenSlots[slotKey]; duplicate {
			return nil, ErrBadSnapshot
		}
		seenSlots[slotKey] = struct{}{}

		if stored.ExpiryFrame <= document.Frame || stored.Charges <= 0 || stored.UsedCharges < 0 || stored.UsedCharges > stored.Charges {
			return nil, ErrBadSnapshot
		}
		if len(stored.Modifiers) == 0 || len(stored.Modifiers) > cfg.MaxModifiersPerEnchant {
			return nil, ErrBadSnapshot
		}
		modifiers := make(map[string]int, len(stored.Modifiers))
		for stat, value := range stored.Modifiers {
			if isBlank(stat) || value == 0 {
				return nil, ErrBadSnapshot
			}
			modifiers[stat] = value
		}

		candidate.slots[stored.ItemID][stored.SlotID] = &EnchantSlot{
			ItemID:      stored.ItemID,
			SlotID:      stored.SlotID,
			EnchantID:   stored.EnchantID,
			SourceID:    stored.SourceID,
			ExpiryFrame: stored.ExpiryFrame,
			Modifiers:   modifiers,
			Charges:     stored.Charges,
			UsedCharges: stored.UsedCharges,
			Active:      true,
		}
	}

	for _, slotMap := range candidate.slots {
		if len(slotMap) > cfg.MaxTempEnchantsPerItem {
			return nil, ErrBadSnapshot
		}
	}

	return candidate, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func cloneStringSlice(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneModifierMap(values map[string]int) map[string]int {
	cloned := make(map[string]int, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}

func cloneEnchantSlot(enchant *EnchantSlot) EnchantSlot {
	copied := *enchant
	copied.Modifiers = cloneModifierMap(enchant.Modifiers)
	return copied
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

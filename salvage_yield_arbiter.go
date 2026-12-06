package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering recipes and equipment and while settling
// a salvage group.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrRecipeExists   = errors.New("recipe already exists")
	ErrRecipeNotFound = errors.New("recipe not found for category and quality")
	ErrItemExists     = errors.New("equipment already registered")
	ErrItemNotFound   = errors.New("equipment not found")
	ErrItemLocked     = errors.New("equipment is locked")
	ErrItemBound      = errors.New("equipment is bound")
	ErrGroupBudget    = errors.New("salvage group size budget exceeded")
	ErrYieldBudget    = errors.New("salvage yield entry budget exceeded")
	ErrBackpackFull   = errors.New("backpack has no free slot")
	ErrBadSnapshot    = errors.New("malformed salvage snapshot")
)

// SalvageConfig carries the bounds of the salvage arbiter.
type SalvageConfig struct {
	SlotCapacity    int
	MaxGroupSize    int
	MaxYieldEntries int
}

// MaterialYield is one material entry produced per salvaged equipment piece.
type MaterialYield struct {
	MaterialID string
	Amount     int
}

// EquipmentItem is one piece of equipment held in the backpack.
type EquipmentItem struct {
	ItemID   string
	Category string
	Quality  string
	Locked   bool
	Bound    bool
}

// SalvageResult is the settled material output of one salvage request.
type SalvageResult struct {
	RequestID      string
	RemovedItemIDs []string
	Materials      []MaterialYield
}

// SalvageStats reports backpack and request occupancy.
type SalvageStats struct {
	Equipment     int
	MaterialTypes int
	SlotsUsed     int
	Requests      int
	SalvagedItems int
}

// SalvageYieldArbiter owns the yield table, the backpack contents and the
// settled salvage requests.
type SalvageYieldArbiter struct {
	cfg           SalvageConfig
	mu            sync.Mutex
	recipes       map[string][]MaterialYield
	items         map[string]EquipmentItem
	materials     map[string]int
	results       map[string]SalvageResult
	requests      int
	salvagedItems int
}

// NewSalvageYieldArbiter builds an empty arbiter with the given bounds.
func NewSalvageYieldArbiter(cfg SalvageConfig) *SalvageYieldArbiter {
	return &SalvageYieldArbiter{
		cfg:       cfg,
		recipes:   make(map[string][]MaterialYield),
		items:     make(map[string]EquipmentItem),
		materials: make(map[string]int),
		results:   make(map[string]SalvageResult),
	}
}

// Config returns the bounds the arbiter was built with.
func (a *SalvageYieldArbiter) Config() SalvageConfig {
	return a.cfg
}

// AddRecipe registers the material output of one category and quality.
func (a *SalvageYieldArbiter) AddRecipe(category, quality string, yields []MaterialYield) error {
	return errNotImplemented
}

// Recipe returns the yields registered for one category and quality.
func (a *SalvageYieldArbiter) Recipe(category, quality string) ([]MaterialYield, bool) {
	return nil, false
}

// AddEquipment puts one equipment piece into the backpack.
func (a *SalvageYieldArbiter) AddEquipment(itemID, category, quality string, locked, bound bool) error {
	return errNotImplemented
}

// Equipment returns one registered equipment piece.
func (a *SalvageYieldArbiter) Equipment(itemID string) (EquipmentItem, bool) {
	return EquipmentItem{}, false
}

// EquipmentCount returns the number of equipment pieces in the backpack.
func (a *SalvageYieldArbiter) EquipmentCount() int {
	return 0
}

// MaterialCount returns the stored amount of one material.
func (a *SalvageYieldArbiter) MaterialCount(materialID string) int {
	return 0
}

// BackpackUsed returns equipment pieces plus distinct material entries.
func (a *SalvageYieldArbiter) BackpackUsed() int {
	return 0
}

// FreeSlots returns the remaining backpack slots.
func (a *SalvageYieldArbiter) FreeSlots() int {
	return 0
}

// OfferSalvage validates and settles one atomic salvage group.
func (a *SalvageYieldArbiter) OfferSalvage(requestID string, itemIDs []string) (SalvageResult, error) {
	return SalvageResult{}, errNotImplemented
}

// Result returns the settled result of one salvage request.
func (a *SalvageYieldArbiter) Result(requestID string) (SalvageResult, bool) {
	return SalvageResult{}, false
}

// Stats reports backpack and request counters.
func (a *SalvageYieldArbiter) Stats() SalvageStats {
	return SalvageStats{}
}

// Snapshot exports recipes, backpack contents and settled requests.
func (a *SalvageYieldArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *SalvageYieldArbiter) Restore(data []byte) error {
	return errNotImplemented
}

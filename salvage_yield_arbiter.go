package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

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
	recipes       map[recipeKey][]MaterialYield
	items         map[string]EquipmentItem
	materials     map[string]int
	results       map[string]SalvageResult
	requests      int
	salvagedItems int
}

type recipeKey struct {
	category string
	quality  string
}

const (
	snapshotMagic   = "gsb/batch63-go-game-dev-07/salvage-yield-arbiter"
	snapshotVersion = 1
)

type snapshotRecipe struct {
	Category string          `json:"category"`
	Quality  string          `json:"quality"`
	Yields   []MaterialYield `json:"yields"`
}

type salvageSnapshot struct {
	Magic     string           `json:"magic"`
	Version   int              `json:"version"`
	Recipes   []snapshotRecipe `json:"recipes"`
	Equipment []EquipmentItem  `json:"equipment"`
	Materials []MaterialYield  `json:"materials"`
	Results   []SalvageResult  `json:"results"`
}

// NewSalvageYieldArbiter builds an empty arbiter with the given bounds.
func NewSalvageYieldArbiter(cfg SalvageConfig) *SalvageYieldArbiter {
	return &SalvageYieldArbiter{
		cfg:       cfg,
		recipes:   make(map[recipeKey][]MaterialYield),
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
	if !nonBlank(category) || !nonBlank(quality) || !validYields(yields) {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	key := recipeKey{category: category, quality: quality}
	if _, ok := a.recipes[key]; ok {
		return ErrRecipeExists
	}
	a.recipes[key] = cloneYields(yields)
	return nil
}

// Recipe returns the yields registered for one category and quality.
func (a *SalvageYieldArbiter) Recipe(category, quality string) ([]MaterialYield, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	yields, ok := a.recipes[recipeKey{category: category, quality: quality}]
	if !ok {
		return nil, false
	}
	return cloneYields(yields), true
}

// AddEquipment puts one equipment piece into the backpack.
func (a *SalvageYieldArbiter) AddEquipment(itemID, category, quality string, locked, bound bool) error {
	if !nonBlank(itemID) || !nonBlank(category) || !nonBlank(quality) {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.items[itemID]; ok {
		return ErrItemExists
	}
	if a.backpackUsed() >= a.cfg.SlotCapacity {
		return ErrBackpackFull
	}
	a.items[itemID] = EquipmentItem{
		ItemID:   itemID,
		Category: category,
		Quality:  quality,
		Locked:   locked,
		Bound:    bound,
	}
	return nil
}

// Equipment returns one registered equipment piece.
func (a *SalvageYieldArbiter) Equipment(itemID string) (EquipmentItem, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	item, ok := a.items[itemID]
	return item, ok
}

// EquipmentCount returns the number of equipment pieces in the backpack.
func (a *SalvageYieldArbiter) EquipmentCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.items)
}

// MaterialCount returns the stored amount of one material.
func (a *SalvageYieldArbiter) MaterialCount(materialID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.materials[materialID]
}

// BackpackUsed returns equipment pieces plus distinct material entries.
func (a *SalvageYieldArbiter) BackpackUsed() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.backpackUsed()
}

// FreeSlots returns the remaining backpack slots.
func (a *SalvageYieldArbiter) FreeSlots() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.SlotCapacity - a.backpackUsed()
}

// OfferSalvage validates and settles one atomic salvage group.
func (a *SalvageYieldArbiter) OfferSalvage(requestID string, itemIDs []string) (SalvageResult, error) {
	if !nonBlank(requestID) {
		return SalvageResult{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if result, ok := a.results[requestID]; ok {
		return cloneResult(result), nil
	}
	if len(itemIDs) == 0 {
		return SalvageResult{}, ErrInvalidRequest
	}
	if len(itemIDs) > a.cfg.MaxGroupSize {
		return SalvageResult{}, ErrGroupBudget
	}

	seen := make(map[string]struct{}, len(itemIDs))
	removedItemIDs := make([]string, 0, len(itemIDs))
	materialOrder := make([]string, 0)
	amounts := make(map[string]int)

	for _, itemID := range itemIDs {
		if _, duplicate := seen[itemID]; duplicate {
			continue
		}
		seen[itemID] = struct{}{}

		item, ok := a.items[itemID]
		if !ok {
			return SalvageResult{}, ErrItemNotFound
		}
		if item.Locked {
			return SalvageResult{}, ErrItemLocked
		}
		if item.Bound {
			return SalvageResult{}, ErrItemBound
		}

		yields, ok := a.recipes[recipeKey{category: item.Category, quality: item.Quality}]
		if !ok {
			return SalvageResult{}, ErrRecipeNotFound
		}

		removedItemIDs = append(removedItemIDs, itemID)
		for _, yield := range yields {
			if _, exists := amounts[yield.MaterialID]; !exists {
				materialOrder = append(materialOrder, yield.MaterialID)
				amounts[yield.MaterialID] = 0
			}
			amounts[yield.MaterialID] += yield.Amount
		}
	}

	if len(materialOrder) > a.cfg.MaxYieldEntries {
		return SalvageResult{}, ErrYieldBudget
	}

	materialTypesAfter := len(a.materials)
	for _, materialID := range materialOrder {
		if _, exists := a.materials[materialID]; !exists {
			materialTypesAfter++
		}
	}
	postSalvageUsed := len(a.items) - len(removedItemIDs) + materialTypesAfter
	if postSalvageUsed > a.cfg.SlotCapacity {
		return SalvageResult{}, ErrBackpackFull
	}

	materials := make([]MaterialYield, len(materialOrder))
	for i, materialID := range materialOrder {
		materials[i] = MaterialYield{MaterialID: materialID, Amount: amounts[materialID]}
	}
	result := SalvageResult{
		RequestID:      requestID,
		RemovedItemIDs: append([]string(nil), removedItemIDs...),
		Materials:      cloneYields(materials),
	}

	for _, itemID := range removedItemIDs {
		delete(a.items, itemID)
	}
	for _, material := range materials {
		a.materials[material.MaterialID] += material.Amount
	}
	a.results[requestID] = cloneResult(result)
	a.requests++
	a.salvagedItems += len(removedItemIDs)
	return cloneResult(result), nil
}

// Result returns the settled result of one salvage request.
func (a *SalvageYieldArbiter) Result(requestID string) (SalvageResult, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	result, ok := a.results[requestID]
	if !ok {
		return SalvageResult{}, false
	}
	return cloneResult(result), true
}

// Stats reports backpack and request counters.
func (a *SalvageYieldArbiter) Stats() SalvageStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	return SalvageStats{
		Equipment:     len(a.items),
		MaterialTypes: len(a.materials),
		SlotsUsed:     a.backpackUsed(),
		Requests:      a.requests,
		SalvagedItems: a.salvagedItems,
	}
}

// Snapshot exports recipes, backpack contents and settled requests.
func (a *SalvageYieldArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := salvageSnapshot{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
	}

	for key, yields := range a.recipes {
		snapshot.Recipes = append(snapshot.Recipes, snapshotRecipe{
			Category: key.category,
			Quality:  key.quality,
			Yields:   cloneYields(yields),
		})
	}
	sort.Slice(snapshot.Recipes, func(i, j int) bool {
		if snapshot.Recipes[i].Category != snapshot.Recipes[j].Category {
			return snapshot.Recipes[i].Category < snapshot.Recipes[j].Category
		}
		return snapshot.Recipes[i].Quality < snapshot.Recipes[j].Quality
	})

	for _, item := range a.items {
		snapshot.Equipment = append(snapshot.Equipment, item)
	}
	sort.Slice(snapshot.Equipment, func(i, j int) bool {
		return snapshot.Equipment[i].ItemID < snapshot.Equipment[j].ItemID
	})

	for materialID, amount := range a.materials {
		snapshot.Materials = append(snapshot.Materials, MaterialYield{
			MaterialID: materialID,
			Amount:     amount,
		})
	}
	sort.Slice(snapshot.Materials, func(i, j int) bool {
		return snapshot.Materials[i].MaterialID < snapshot.Materials[j].MaterialID
	})

	for _, result := range a.results {
		snapshot.Results = append(snapshot.Results, cloneResult(result))
	}
	sort.Slice(snapshot.Results, func(i, j int) bool {
		return snapshot.Results[i].RequestID < snapshot.Results[j].RequestID
	})

	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *SalvageYieldArbiter) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var snapshot salvageSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	recipes := make(map[recipeKey][]MaterialYield, len(snapshot.Recipes))
	for _, recipe := range snapshot.Recipes {
		if !nonBlank(recipe.Category) || !nonBlank(recipe.Quality) || !validYields(recipe.Yields) {
			return ErrBadSnapshot
		}
		key := recipeKey{category: recipe.Category, quality: recipe.Quality}
		if _, exists := recipes[key]; exists {
			return ErrBadSnapshot
		}
		recipes[key] = cloneYields(recipe.Yields)
	}

	items := make(map[string]EquipmentItem, len(snapshot.Equipment))
	for _, item := range snapshot.Equipment {
		if !nonBlank(item.ItemID) || !nonBlank(item.Category) || !nonBlank(item.Quality) {
			return ErrBadSnapshot
		}
		if _, exists := items[item.ItemID]; exists {
			return ErrBadSnapshot
		}
		items[item.ItemID] = item
	}

	materials := make(map[string]int, len(snapshot.Materials))
	for _, material := range snapshot.Materials {
		if !nonBlank(material.MaterialID) || material.Amount <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := materials[material.MaterialID]; exists {
			return ErrBadSnapshot
		}
		materials[material.MaterialID] = material.Amount
	}

	results := make(map[string]SalvageResult, len(snapshot.Results))
	salvagedItems := 0
	for _, result := range snapshot.Results {
		if !nonBlank(result.RequestID) || !validResult(result) {
			return ErrBadSnapshot
		}
		if _, exists := results[result.RequestID]; exists {
			return ErrBadSnapshot
		}
		results[result.RequestID] = cloneResult(result)
		salvagedItems += len(result.RemovedItemIDs)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.recipes = recipes
	a.items = items
	a.materials = materials
	a.results = results
	a.requests = len(results)
	a.salvagedItems = salvagedItems
	return nil
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

func validYields(yields []MaterialYield) bool {
	if len(yields) == 0 {
		return false
	}
	for _, yield := range yields {
		if !nonBlank(yield.MaterialID) || yield.Amount <= 0 {
			return false
		}
	}
	return true
}

func validResult(result SalvageResult) bool {
	if len(result.RemovedItemIDs) == 0 || len(result.Materials) == 0 {
		return false
	}

	seenItems := make(map[string]struct{}, len(result.RemovedItemIDs))
	for _, itemID := range result.RemovedItemIDs {
		if !nonBlank(itemID) {
			return false
		}
		if _, exists := seenItems[itemID]; exists {
			return false
		}
		seenItems[itemID] = struct{}{}
	}

	seenMaterials := make(map[string]struct{}, len(result.Materials))
	for _, material := range result.Materials {
		if !nonBlank(material.MaterialID) || material.Amount <= 0 {
			return false
		}
		if _, exists := seenMaterials[material.MaterialID]; exists {
			return false
		}
		seenMaterials[material.MaterialID] = struct{}{}
	}
	return true
}

func cloneYields(yields []MaterialYield) []MaterialYield {
	if len(yields) == 0 {
		return nil
	}
	cloned := make([]MaterialYield, len(yields))
	copy(cloned, yields)
	return cloned
}

func cloneResult(result SalvageResult) SalvageResult {
	cloned := SalvageResult{
		RequestID: result.RequestID,
	}
	if len(result.RemovedItemIDs) != 0 {
		cloned.RemovedItemIDs = append([]string(nil), result.RemovedItemIDs...)
	}
	if len(result.Materials) != 0 {
		cloned.Materials = cloneYields(result.Materials)
	}
	return cloned
}

func (a *SalvageYieldArbiter) backpackUsed() int {
	return len(a.items) + len(a.materials)
}

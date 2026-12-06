package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while registering recipes and items and while settling a
// family fusion.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrRecipeExists        = errors.New("recipe already exists")
	ErrRecipeNotFound      = errors.New("recipe not found")
	ErrItemExists          = errors.New("item already registered")
	ErrItemNotFound        = errors.New("item not found")
	ErrItemLocked          = errors.New("item is locked")
	ErrParticipantCount    = errors.New("participant count does not match the recipe")
	ErrParticipantMismatch = errors.New("participant family or stage mismatch")
	ErrStageBudget         = errors.New("target stage budget exceeded")
	ErrBagFull             = errors.New("owner bag is full")
	ErrInvalidFrame        = errors.New("frame moves backwards")
	ErrBadSnapshot         = errors.New("malformed fusion snapshot")
)

const (
	snapshotFormat  = "gsb/batch63-go-game-dev-09/item-family-fusion"
	snapshotVersion = 1
)

// FusionConfig carries the bounds of the fusion registry.
type FusionConfig struct {
	BagCapacity     int
	MaxParticipants int
	MaxStage        int
}

// FusionRecipe is the fixed participant threshold of one family and stage.
type FusionRecipe struct {
	FamilyID  string
	FromStage int
	Need      int
}

// FusionItem is one owned item of a family at a stage.
type FusionItem struct {
	ItemID   string
	FamilyID string
	Stage    int
	OwnerID  string
	Locked   bool
}

// FusionRequest asks for one family fusion.
type FusionRequest struct {
	RequestID   string
	FamilyID    string
	FromStage   int
	ItemIDs     []string
	InitiatorID string
}

// FusionResult is the settled output of one fusion request.
type FusionResult struct {
	RequestID       string
	ConsumedItemIDs []string
	Item            FusionItem
	Frame           int
}

// FrameOutcome reports the settled and rejected requests of one frame.
type FrameOutcome struct {
	Frame    int
	Results  []FusionResult
	Rejected []string
}

// FusionStats reports registry counters.
type FusionStats struct {
	Items    int
	Recipes  int
	Fusions  int
	Requests int
	Frame    int
}

type recipeKey struct {
	familyID  string
	fromStage int
}

type snapshotData struct {
	Format      string         `json:"format"`
	Version     int            `json:"version"`
	Frame       int            `json:"frame"`
	NextItemSeq int            `json:"next_item_seq"`
	Fusions     int            `json:"fusions"`
	Requests    int            `json:"requests"`
	Recipes     []FusionRecipe `json:"recipes"`
	Items       []FusionItem   `json:"items"`
	Results     []FusionResult `json:"results"`
}

// ItemFamilyFusion owns recipes, owned items, settled requests and the
// logical frame used for frame ordered settlement.
type ItemFamilyFusion struct {
	cfg         FusionConfig
	mu          sync.Mutex
	frame       int
	nextItemSeq int
	recipes     map[recipeKey]FusionRecipe
	items       map[string]FusionItem
	results     map[string]FusionResult
	fusions     int
	requests    int
}

// NewItemFamilyFusion builds an empty registry with the given bounds.
func NewItemFamilyFusion(cfg FusionConfig) *ItemFamilyFusion {
	return &ItemFamilyFusion{
		cfg:     cfg,
		recipes: make(map[recipeKey]FusionRecipe),
		items:   make(map[string]FusionItem),
		results: make(map[string]FusionResult),
	}
}

// Config returns the bounds the registry was built with.
func (f *ItemFamilyFusion) Config() FusionConfig {
	return f.cfg
}

func hasText(value string) bool {
	return strings.TrimSpace(value) != ""
}

func recipeKeyFor(familyID string, fromStage int) recipeKey {
	return recipeKey{familyID: familyID, fromStage: fromStage}
}

func cloneFusionResult(result FusionResult) FusionResult {
	if result.ConsumedItemIDs != nil {
		result.ConsumedItemIDs = append([]string(nil), result.ConsumedItemIDs...)
	}
	return result
}

func (f *ItemFamilyFusion) bagUsedLocked(ownerID string) int {
	used := 0
	for _, item := range f.items {
		if item.OwnerID == ownerID {
			used++
		}
	}
	return used
}

func (f *ItemFamilyFusion) nextItemIDLocked() string {
	for {
		f.nextItemSeq++
		itemID := "fusion-output-" + strconv.Itoa(f.nextItemSeq)
		if _, exists := f.items[itemID]; !exists {
			return itemID
		}
	}
}

// SetRecipe registers the participant threshold of one family and stage.
func (f *ItemFamilyFusion) SetRecipe(familyID string, fromStage, need int) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !hasText(familyID) || fromStage <= 0 {
		return ErrInvalidRequest
	}
	if fromStage >= f.cfg.MaxStage {
		return ErrStageBudget
	}
	if need < 2 || need > f.cfg.MaxParticipants {
		return ErrParticipantCount
	}

	key := recipeKeyFor(familyID, fromStage)
	if _, exists := f.recipes[key]; exists {
		return ErrRecipeExists
	}
	f.recipes[key] = FusionRecipe{
		FamilyID:  familyID,
		FromStage: fromStage,
		Need:      need,
	}
	return nil
}

// Recipe returns the registered recipe of one family and stage.
func (f *ItemFamilyFusion) Recipe(familyID string, fromStage int) (FusionRecipe, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	recipe, ok := f.recipes[recipeKeyFor(familyID, fromStage)]
	return recipe, ok
}

// AddItem registers one owned item.
func (f *ItemFamilyFusion) AddItem(itemID, familyID string, stage int, ownerID string, locked bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if !hasText(itemID) || !hasText(familyID) || !hasText(ownerID) || stage <= 0 {
		return ErrInvalidRequest
	}
	if stage > f.cfg.MaxStage {
		return ErrStageBudget
	}
	if _, exists := f.items[itemID]; exists {
		return ErrItemExists
	}
	if f.bagUsedLocked(ownerID) >= f.cfg.BagCapacity {
		return ErrBagFull
	}

	f.items[itemID] = FusionItem{
		ItemID:   itemID,
		FamilyID: familyID,
		Stage:    stage,
		OwnerID:  ownerID,
		Locked:   locked,
	}
	return nil
}

// Item returns one registered item.
func (f *ItemFamilyFusion) Item(itemID string) (FusionItem, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	item, ok := f.items[itemID]
	return item, ok
}

// OwnedItems returns every item owned by one player.
func (f *ItemFamilyFusion) OwnedItems(ownerID string) []FusionItem {
	f.mu.Lock()
	defer f.mu.Unlock()

	owned := make([]FusionItem, 0)
	for _, item := range f.items {
		if item.OwnerID == ownerID {
			owned = append(owned, item)
		}
	}
	sort.Slice(owned, func(i, j int) bool {
		return owned[i].ItemID < owned[j].ItemID
	})
	return owned
}

// BagUsed returns the number of items owned by one player.
func (f *ItemFamilyFusion) BagUsed(ownerID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.bagUsedLocked(ownerID)
}

// SubmitFusion validates and settles one fusion request.
func (f *ItemFamilyFusion) SubmitFusion(req FusionRequest) (FusionResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.settleLocked(req, f.frame)
}

func (f *ItemFamilyFusion) settleLocked(req FusionRequest, frame int) (FusionResult, error) {
	if existing, ok := f.results[req.RequestID]; ok {
		return cloneFusionResult(existing), nil
	}

	if !hasText(req.RequestID) || !hasText(req.FamilyID) || !hasText(req.InitiatorID) || req.FromStage <= 0 {
		return FusionResult{}, ErrInvalidRequest
	}

	recipe, ok := f.recipes[recipeKeyFor(req.FamilyID, req.FromStage)]
	if !ok {
		return FusionResult{}, ErrRecipeNotFound
	}
	if len(req.ItemIDs) != recipe.Need {
		return FusionResult{}, ErrParticipantCount
	}

	seenItemIDs := make(map[string]struct{}, len(req.ItemIDs))
	for _, itemID := range req.ItemIDs {
		if _, duplicate := seenItemIDs[itemID]; duplicate {
			return FusionResult{}, ErrInvalidRequest
		}
		seenItemIDs[itemID] = struct{}{}
	}

	participants := make([]FusionItem, 0, len(req.ItemIDs))
	for _, itemID := range req.ItemIDs {
		participant, ok := f.items[itemID]
		if !ok {
			return FusionResult{}, ErrItemNotFound
		}
		if participant.FamilyID != req.FamilyID || participant.Stage != req.FromStage {
			return FusionResult{}, ErrParticipantMismatch
		}
		participants = append(participants, participant)
	}

	for _, participant := range participants {
		if participant.Locked {
			return FusionResult{}, ErrItemLocked
		}
	}

	initiatorUsed := f.bagUsedLocked(req.InitiatorID)
	releasedByInitiator := 0
	for _, participant := range participants {
		if participant.OwnerID == req.InitiatorID {
			releasedByInitiator++
		}
	}
	projectedBagUsed := initiatorUsed - releasedByInitiator + 1
	if projectedBagUsed > f.cfg.BagCapacity {
		return FusionResult{}, ErrBagFull
	}

	consumedItemIDs := append([]string(nil), req.ItemIDs...)
	for _, itemID := range consumedItemIDs {
		delete(f.items, itemID)
	}

	output := FusionItem{
		ItemID:   f.nextItemIDLocked(),
		FamilyID: recipe.FamilyID,
		Stage:    recipe.FromStage + 1,
		OwnerID:  req.InitiatorID,
		Locked:   false,
	}
	f.items[output.ItemID] = output

	result := FusionResult{
		RequestID:       req.RequestID,
		ConsumedItemIDs: consumedItemIDs,
		Item:            output,
		Frame:           frame,
	}
	f.results[req.RequestID] = result
	f.fusions++
	f.requests++

	return cloneFusionResult(result), nil
}

// ResolveFrame settles a batch of fusion requests in ascending request ID
// order within one frame.
func (f *ItemFamilyFusion) ResolveFrame(frame int, reqs []FusionRequest) (FrameOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if frame < f.frame {
		return FrameOutcome{}, ErrInvalidFrame
	}
	f.frame = frame

	orderedRequests := append([]FusionRequest(nil), reqs...)
	sort.SliceStable(orderedRequests, func(i, j int) bool {
		return orderedRequests[i].RequestID < orderedRequests[j].RequestID
	})

	outcome := FrameOutcome{
		Frame:    frame,
		Results:  make([]FusionResult, 0),
		Rejected: make([]string, 0),
	}
	for _, req := range orderedRequests {
		result, err := f.settleLocked(req, frame)
		if err != nil {
			outcome.Rejected = append(outcome.Rejected, req.RequestID)
			continue
		}
		outcome.Results = append(outcome.Results, cloneFusionResult(result))
	}

	return outcome, nil
}

// Result returns the settled output of one fusion request.
func (f *ItemFamilyFusion) Result(requestID string) (FusionResult, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	result, ok := f.results[requestID]
	if !ok {
		return FusionResult{}, false
	}
	return cloneFusionResult(result), true
}

// Stats reports registry counters.
func (f *ItemFamilyFusion) Stats() FusionStats {
	f.mu.Lock()
	defer f.mu.Unlock()

	return FusionStats{
		Items:    len(f.items),
		Recipes:  len(f.recipes),
		Fusions:  f.fusions,
		Requests: f.requests,
		Frame:    f.frame,
	}
}

// Frame returns the current logical frame.
func (f *ItemFamilyFusion) Frame() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.frame
}

// Snapshot exports recipes, items, settled requests and the frame.
func (f *ItemFamilyFusion) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	snapshot := snapshotData{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Frame:       f.frame,
		NextItemSeq: f.nextItemSeq,
		Fusions:     f.fusions,
		Requests:    f.requests,
		Recipes:     make([]FusionRecipe, 0, len(f.recipes)),
		Items:       make([]FusionItem, 0, len(f.items)),
		Results:     make([]FusionResult, 0, len(f.results)),
	}

	for _, recipe := range f.recipes {
		snapshot.Recipes = append(snapshot.Recipes, recipe)
	}
	sort.Slice(snapshot.Recipes, func(i, j int) bool {
		if snapshot.Recipes[i].FamilyID != snapshot.Recipes[j].FamilyID {
			return snapshot.Recipes[i].FamilyID < snapshot.Recipes[j].FamilyID
		}
		return snapshot.Recipes[i].FromStage < snapshot.Recipes[j].FromStage
	})

	for _, item := range f.items {
		snapshot.Items = append(snapshot.Items, item)
	}
	sort.Slice(snapshot.Items, func(i, j int) bool {
		return snapshot.Items[i].ItemID < snapshot.Items[j].ItemID
	})

	for _, result := range f.results {
		snapshot.Results = append(snapshot.Results, result)
	}
	sort.Slice(snapshot.Results, func(i, j int) bool {
		return snapshot.Results[i].RequestID < snapshot.Results[j].RequestID
	})

	return json.Marshal(snapshot)
}

// Restore replaces the whole registry state from a snapshot.
func (f *ItemFamilyFusion) Restore(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Frame < 0 || snapshot.NextItemSeq < 0 || snapshot.Fusions < 0 || snapshot.Requests < 0 {
		return ErrBadSnapshot
	}

	recipes := make(map[recipeKey]FusionRecipe, len(snapshot.Recipes))
	for _, recipe := range snapshot.Recipes {
		if !hasText(recipe.FamilyID) || recipe.FromStage <= 0 || recipe.Need < 2 {
			return ErrBadSnapshot
		}
		key := recipeKeyFor(recipe.FamilyID, recipe.FromStage)
		if _, exists := recipes[key]; exists {
			return ErrBadSnapshot
		}
		recipes[key] = recipe
	}

	items := make(map[string]FusionItem, len(snapshot.Items))
	for _, item := range snapshot.Items {
		if !hasText(item.ItemID) || !hasText(item.FamilyID) || !hasText(item.OwnerID) || item.Stage <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := items[item.ItemID]; exists {
			return ErrBadSnapshot
		}
		items[item.ItemID] = item
	}

	results := make(map[string]FusionResult, len(snapshot.Results))
	for _, result := range snapshot.Results {
		if !hasText(result.RequestID) || result.Frame < 0 {
			return ErrBadSnapshot
		}
		if _, exists := results[result.RequestID]; exists {
			return ErrBadSnapshot
		}
		output, exists := items[result.Item.ItemID]
		if !exists || output != result.Item {
			return ErrBadSnapshot
		}
		results[result.RequestID] = result
	}

	if snapshot.Fusions != len(results) || snapshot.Requests != len(results) {
		return ErrBadSnapshot
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.frame = snapshot.Frame
	f.nextItemSeq = snapshot.NextItemSeq
	f.recipes = recipes
	f.items = items
	f.results = results
	f.fusions = snapshot.Fusions
	f.requests = snapshot.Requests
	return nil
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// ItemFamilyFusion owns recipes, owned items, settled requests and the
// logical frame used for frame ordered settlement.
type ItemFamilyFusion struct {
	cfg     FusionConfig
	mu      sync.Mutex
	frame   int
	recipes map[string]FusionRecipe
	items   map[string]FusionItem
	results map[string]FusionResult
	fusions int
}

// NewItemFamilyFusion builds an empty registry with the given bounds.
func NewItemFamilyFusion(cfg FusionConfig) *ItemFamilyFusion {
	return &ItemFamilyFusion{
		cfg:     cfg,
		recipes: make(map[string]FusionRecipe),
		items:   make(map[string]FusionItem),
		results: make(map[string]FusionResult),
	}
}

// Config returns the bounds the registry was built with.
func (f *ItemFamilyFusion) Config() FusionConfig {
	return f.cfg
}

// SetRecipe registers the participant threshold of one family and stage.
func (f *ItemFamilyFusion) SetRecipe(familyID string, fromStage, need int) error {
	return errNotImplemented
}

// Recipe returns the registered recipe of one family and stage.
func (f *ItemFamilyFusion) Recipe(familyID string, fromStage int) (FusionRecipe, bool) {
	return FusionRecipe{}, false
}

// AddItem registers one owned item.
func (f *ItemFamilyFusion) AddItem(itemID, familyID string, stage int, ownerID string, locked bool) error {
	return errNotImplemented
}

// Item returns one registered item.
func (f *ItemFamilyFusion) Item(itemID string) (FusionItem, bool) {
	return FusionItem{}, false
}

// OwnedItems returns every item owned by one player.
func (f *ItemFamilyFusion) OwnedItems(ownerID string) []FusionItem {
	return nil
}

// BagUsed returns the number of items owned by one player.
func (f *ItemFamilyFusion) BagUsed(ownerID string) int {
	return 0
}

// SubmitFusion validates and settles one fusion request.
func (f *ItemFamilyFusion) SubmitFusion(req FusionRequest) (FusionResult, error) {
	return FusionResult{}, errNotImplemented
}

// ResolveFrame settles a batch of fusion requests in ascending request ID
// order within one frame.
func (f *ItemFamilyFusion) ResolveFrame(frame int, reqs []FusionRequest) (FrameOutcome, error) {
	return FrameOutcome{}, errNotImplemented
}

// Result returns the settled output of one fusion request.
func (f *ItemFamilyFusion) Result(requestID string) (FusionResult, bool) {
	return FusionResult{}, false
}

// Stats reports registry counters.
func (f *ItemFamilyFusion) Stats() FusionStats {
	return FusionStats{}
}

// Frame returns the current logical frame.
func (f *ItemFamilyFusion) Frame() int {
	return 0
}

// Snapshot exports recipes, items, settled requests and the frame.
func (f *ItemFamilyFusion) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (f *ItemFamilyFusion) Restore(data []byte) error {
	return errNotImplemented
}

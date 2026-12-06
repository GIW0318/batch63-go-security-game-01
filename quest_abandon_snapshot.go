package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while accepting, progressing, abandoning and completing
// quests, and while restoring state.
var (
	ErrInvalidConfig       = errors.New("invalid quest configuration")
	ErrInvalidRequest      = errors.New("invalid quest request")
	ErrInvalidQuest        = errors.New("invalid quest definition")
	ErrInvalidProgress     = errors.New("invalid quest progress event")
	ErrInvalidFrame        = errors.New("invalid frame count")
	ErrNoSlot              = errors.New("no free quest slot")
	ErrQuestNotFound       = errors.New("quest not found")
	ErrQuestNotActive      = errors.New("quest not active")
	ErrQuestCompleted      = errors.New("quest already completed")
	ErrObjectiveIncomplete = errors.New("quest objectives incomplete")
	ErrObjectiveNotFound   = errors.New("quest objective not found")
	ErrAbandonLimit        = errors.New("quest abandon limit reached")
	ErrSnapshotBudget      = errors.New("quest snapshot budget exhausted")
	ErrBadSnapshot         = errors.New("malformed quest snapshot")
)

// QuestConfig carries the quest slot budget, the abandon limit, the snapshot
// retention and the one-time completion reward.
type QuestConfig struct {
	SlotBudget              int
	MaxAbandons             int
	SnapshotRetentionFrames int
	MaxSnapshots            int
	RewardPerQuest          int
}

// QuestState is the phase of one quest.
type QuestState int

const (
	QuestActive QuestState = iota + 1
	QuestAbandoned
	QuestCompleted
)

// ObjectiveSpec is the definition of one objective when a quest is accepted.
type ObjectiveSpec struct {
	ObjectiveID string
	Required    int
}

// Objective is one objective with its frozen or live progress.
type Objective struct {
	ObjectiveID string
	Required    int
	Progress    int
}

// Quest is one quest slot and its objectives.
type Quest struct {
	QuestID        string
	State          QuestState
	Objectives     []Objective
	Abandons       int
	AcceptedFrame  int
	CompletedFrame int
}

// AcceptRequest asks to accept a quest and carries its objective definition.
type AcceptRequest struct {
	RequestID  string
	QuestID    string
	Objectives []ObjectiveSpec
}

// ProgressEvent is one objective progress event.
type ProgressEvent struct {
	EventID     string
	QuestID     string
	ObjectiveID string
	Delta       int
}

// ProgressResult is the verdict of one progress event.
type ProgressResult struct {
	EventID     string
	QuestID     string
	ObjectiveID string
	Progress    int
	Required    int
	Completed   bool
	Discarded   bool
}

// AbandonRequest asks to abandon one active quest.
type AbandonRequest struct {
	RequestID string
	QuestID   string
}

// AbandonSnapshot is the frozen objective progress of one abandoned quest.
type AbandonSnapshot struct {
	QuestID      string
	RequestID    string
	FrozenFrame  int
	ExpiresFrame int
	Objectives   []Objective
}

// AbandonResult is the settled verdict of one abandon request.
type AbandonResult struct {
	RequestID    string
	QuestID      string
	Snapshot     AbandonSnapshot
	AbandonCount int
	Released     bool
}

// RewardRecord is the one-time reward granted on quest completion.
type RewardRecord struct {
	QuestID      string
	Amount       int
	GrantedFrame int
}

// QuestStats summarises quest states, slot usage, snapshots and rewards.
type QuestStats struct {
	Active    int
	Abandoned int
	Completed int
	FreeSlots int
	Snapshots int
	Rewards   int
}

// QuestAbandonSnapshot owns quest slots, objective progress, abandon
// snapshots and completion rewards.
type QuestAbandonSnapshot struct {
	cfg   QuestConfig
	frame int
	mu    sync.Mutex
}

// NewQuestAbandonSnapshot builds an engine with the given configuration.
func NewQuestAbandonSnapshot(cfg QuestConfig) (*QuestAbandonSnapshot, error) {
	return &QuestAbandonSnapshot{cfg: cfg}, nil
}

// Config returns the limits the engine was built with.
func (a *QuestAbandonSnapshot) Config() QuestConfig {
	return a.cfg
}

// SetFrame moves the logical frame counter used for accept and abandon stamps.
func (a *QuestAbandonSnapshot) SetFrame(frame int) {
}

// Frame returns the current logical frame.
func (a *QuestAbandonSnapshot) Frame() int {
	return 0
}

// Accept creates a quest, re-accepts an abandoned quest or returns an active
// quest unchanged.
func (a *QuestAbandonSnapshot) Accept(req AcceptRequest) (Quest, error) {
	return Quest{}, errNotImplemented
}

// OfferProgress applies one objective progress event to an active quest.
func (a *QuestAbandonSnapshot) OfferProgress(ev ProgressEvent) (ProgressResult, error) {
	return ProgressResult{}, errNotImplemented
}

// Abandon freezes every objective of an active quest, releases its slot and
// stores the abandon snapshot.
func (a *QuestAbandonSnapshot) Abandon(req AbandonRequest) (AbandonResult, error) {
	return AbandonResult{}, errNotImplemented
}

// Complete grants the one-time reward of a quest whose objectives are met.
func (a *QuestAbandonSnapshot) Complete(questID string) (RewardRecord, error) {
	return RewardRecord{}, errNotImplemented
}

// FindQuest returns one quest by identity.
func (a *QuestAbandonSnapshot) FindQuest(questID string) (Quest, bool) {
	return Quest{}, false
}

// Quests returns every quest in accept order.
func (a *QuestAbandonSnapshot) Quests() []Quest {
	return nil
}

// FrozenSnapshot returns the live abandon snapshot of one quest.
func (a *QuestAbandonSnapshot) FrozenSnapshot(questID string) (AbandonSnapshot, bool) {
	return AbandonSnapshot{}, false
}

// Rewards returns every granted completion reward in grant order.
func (a *QuestAbandonSnapshot) Rewards() []RewardRecord {
	return nil
}

// Stats reports quest states, free slots, snapshots and rewards.
func (a *QuestAbandonSnapshot) Stats() QuestStats {
	return QuestStats{}
}

// Advance moves the frame counter and expires stale abandon snapshots.
func (a *QuestAbandonSnapshot) Advance(frames int) (int, error) {
	return 0, errNotImplemented
}

// SaveState exports quests, progress, snapshots, rewards and counters.
func (a *QuestAbandonSnapshot) SaveState() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadState replaces the whole engine state from a snapshot.
func (a *QuestAbandonSnapshot) LoadState(data []byte) error {
	return errNotImplemented
}

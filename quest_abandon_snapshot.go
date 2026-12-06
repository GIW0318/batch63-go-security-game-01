package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

const questAbandonSnapshotVersion = 1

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

type progressReceipt struct {
	ObjectiveID string
	Discarded   bool
}

// QuestAbandonSnapshot owns quest slots, objective progress, abandon
// snapshots and completion rewards.
type QuestAbandonSnapshot struct {
	cfg   QuestConfig
	frame int
	mu    sync.Mutex

	quests        map[string]*Quest
	questOrder    []string
	snapshots     map[string]AbandonSnapshot
	abandonLog    map[string]AbandonResult
	progressLog   map[string]map[string]progressReceipt
	rewards       []RewardRecord
	rewardByQuest map[string]RewardRecord
}

// NewQuestAbandonSnapshot builds an engine with the given configuration.
func NewQuestAbandonSnapshot(cfg QuestConfig) (*QuestAbandonSnapshot, error) {
	if !validQuestConfig(cfg) {
		return nil, ErrInvalidConfig
	}
	return &QuestAbandonSnapshot{
		cfg:           cfg,
		quests:        make(map[string]*Quest),
		snapshots:     make(map[string]AbandonSnapshot),
		abandonLog:    make(map[string]AbandonResult),
		progressLog:   make(map[string]map[string]progressReceipt),
		rewardByQuest: make(map[string]RewardRecord),
	}, nil
}

// Config returns the limits the engine was built with.
func (a *QuestAbandonSnapshot) Config() QuestConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetFrame moves the logical frame counter used for accept and abandon stamps.
func (a *QuestAbandonSnapshot) SetFrame(frame int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.frame = frame
}

// Frame returns the current logical frame.
func (a *QuestAbandonSnapshot) Frame() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frame
}

// Accept creates a quest, re-accepts an abandoned quest or returns an active
// quest unchanged.
func (a *QuestAbandonSnapshot) Accept(req AcceptRequest) (Quest, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if req.RequestID == "" || req.QuestID == "" {
		return Quest{}, ErrInvalidRequest
	}

	existing := a.quests[req.QuestID]
	if existing != nil {
		switch existing.State {
		case QuestActive:
			return cloneQuest(*existing), nil
		case QuestCompleted:
			return Quest{}, ErrQuestCompleted
		case QuestAbandoned:
			if existing.Abandons >= a.cfg.MaxAbandons {
				return Quest{}, ErrAbandonLimit
			}

			a.purgeExpiredSnapshotsLocked()
			if snapshot, ok := a.snapshots[req.QuestID]; ok {
				if a.activeCountLocked() >= a.cfg.SlotBudget {
					return Quest{}, ErrNoSlot
				}
				existing.Objectives = cloneObjectives(snapshot.Objectives)
				existing.State = QuestActive
				existing.AcceptedFrame = a.frame
				existing.CompletedFrame = 0
				delete(a.snapshots, req.QuestID)
				return cloneQuest(*existing), nil
			}
		default:
			return Quest{}, ErrQuestNotFound
		}
	}

	objectives, ok := objectiveSpecsToObjectives(req.Objectives)
	if !ok {
		return Quest{}, ErrInvalidQuest
	}
	if a.activeCountLocked() >= a.cfg.SlotBudget {
		return Quest{}, ErrNoSlot
	}

	if existing != nil {
		existing.Objectives = objectives
		existing.State = QuestActive
		existing.AcceptedFrame = a.frame
		existing.CompletedFrame = 0
		delete(a.snapshots, req.QuestID)
		return cloneQuest(*existing), nil
	}

	quest := &Quest{
		QuestID:       req.QuestID,
		State:         QuestActive,
		Objectives:    objectives,
		AcceptedFrame: a.frame,
	}
	a.quests[req.QuestID] = quest
	a.questOrder = append(a.questOrder, req.QuestID)
	return cloneQuest(*quest), nil
}

// OfferProgress applies one objective progress event to an active quest.
func (a *QuestAbandonSnapshot) OfferProgress(ev ProgressEvent) (ProgressResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if ev.EventID == "" || ev.QuestID == "" || ev.ObjectiveID == "" || ev.Delta <= 0 {
		return ProgressResult{}, ErrInvalidProgress
	}

	quest := a.quests[ev.QuestID]
	if quest == nil {
		return ProgressResult{}, ErrQuestNotFound
	}
	if quest.State == QuestCompleted {
		return ProgressResult{}, ErrQuestCompleted
	}

	index := objectiveIndex(quest.Objectives, ev.ObjectiveID)
	if index < 0 {
		return ProgressResult{}, ErrObjectiveNotFound
	}
	objective := &quest.Objectives[index]

	if quest.State == QuestAbandoned {
		receipts := a.progressReceiptsLocked(ev.QuestID)
		if _, seen := receipts[ev.EventID]; !seen {
			receipts[ev.EventID] = progressReceipt{ObjectiveID: ev.ObjectiveID, Discarded: true}
		}
		return progressResult(ev, *objective, true), nil
	}
	if quest.State != QuestActive {
		return ProgressResult{}, ErrQuestNotFound
	}

	receipts := a.progressReceiptsLocked(ev.QuestID)
	if receipt, seen := receipts[ev.EventID]; seen {
		discarded := receipt.Discarded || receipt.ObjectiveID != ev.ObjectiveID
		return progressResult(ev, *objective, discarded), nil
	}
	receipts[ev.EventID] = progressReceipt{ObjectiveID: ev.ObjectiveID, Discarded: false}

	if objective.Progress < objective.Required {
		if ev.Delta >= objective.Required-objective.Progress {
			objective.Progress = objective.Required
		} else {
			objective.Progress += ev.Delta
		}
	}
	return progressResult(ev, *objective, false), nil
}

// Abandon freezes every objective of an active quest, releases its slot and
// stores the abandon snapshot.
func (a *QuestAbandonSnapshot) Abandon(req AbandonRequest) (AbandonResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if req.RequestID == "" || req.QuestID == "" {
		return AbandonResult{}, ErrInvalidRequest
	}
	if result, ok := a.abandonLog[req.RequestID]; ok {
		return cloneAbandonResult(result), nil
	}

	quest := a.quests[req.QuestID]
	if quest == nil {
		return AbandonResult{}, ErrQuestNotFound
	}
	switch quest.State {
	case QuestCompleted:
		return AbandonResult{}, ErrQuestCompleted
	case QuestAbandoned:
		return AbandonResult{}, ErrQuestNotActive
	case QuestActive:
	default:
		return AbandonResult{}, ErrQuestNotFound
	}
	if quest.Abandons >= a.cfg.MaxAbandons {
		return AbandonResult{}, ErrAbandonLimit
	}

	a.purgeExpiredSnapshotsLocked()
	if len(a.snapshots) >= a.cfg.MaxSnapshots {
		return AbandonResult{}, ErrSnapshotBudget
	}

	frozen := cloneObjectives(quest.Objectives)
	for _, objective := range frozen {
		if objective.ObjectiveID == "" || objective.Required <= 0 ||
			objective.Progress < 0 || objective.Progress > objective.Required {
			return AbandonResult{}, ErrQuestNotActive
		}
	}

	snapshot := AbandonSnapshot{
		QuestID:      quest.QuestID,
		RequestID:    req.RequestID,
		FrozenFrame:  a.frame,
		ExpiresFrame: a.expiryFrameLocked(a.frame),
		Objectives:   frozen,
	}
	result := AbandonResult{
		RequestID:    req.RequestID,
		QuestID:      quest.QuestID,
		Snapshot:     cloneSnapshot(snapshot),
		AbandonCount: quest.Abandons + 1,
		Released:     true,
	}

	quest.Abandons++
	quest.State = QuestAbandoned
	a.snapshots[quest.QuestID] = snapshot
	a.abandonLog[req.RequestID] = cloneAbandonResult(result)
	return cloneAbandonResult(result), nil
}

// Complete grants the one-time reward of a quest whose objectives are met.
func (a *QuestAbandonSnapshot) Complete(questID string) (RewardRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	quest := a.quests[questID]
	if quest == nil {
		return RewardRecord{}, ErrQuestNotFound
	}
	if quest.State == QuestCompleted {
		if reward, ok := a.rewardByQuest[questID]; ok {
			return reward, nil
		}
		return RewardRecord{}, ErrQuestCompleted
	}
	if quest.State != QuestActive {
		return RewardRecord{}, ErrQuestNotActive
	}
	for _, objective := range quest.Objectives {
		if objective.Progress < objective.Required {
			return RewardRecord{}, ErrObjectiveIncomplete
		}
	}

	reward := RewardRecord{
		QuestID:      questID,
		Amount:       a.cfg.RewardPerQuest,
		GrantedFrame: a.frame,
	}
	quest.State = QuestCompleted
	quest.CompletedFrame = a.frame
	a.rewards = append(a.rewards, reward)
	a.rewardByQuest[questID] = reward
	return reward, nil
}

// FindQuest returns one quest by identity.
func (a *QuestAbandonSnapshot) FindQuest(questID string) (Quest, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	quest, ok := a.quests[questID]
	if !ok {
		return Quest{}, false
	}
	return cloneQuest(*quest), true
}

// Quests returns every quest in accept order.
func (a *QuestAbandonSnapshot) Quests() []Quest {
	a.mu.Lock()
	defer a.mu.Unlock()

	quests := make([]Quest, 0, len(a.questOrder))
	for _, questID := range a.questOrder {
		if quest, ok := a.quests[questID]; ok {
			quests = append(quests, cloneQuest(*quest))
		}
	}
	return quests
}

// FrozenSnapshot returns the live abandon snapshot of one quest.
func (a *QuestAbandonSnapshot) FrozenSnapshot(questID string) (AbandonSnapshot, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.purgeExpiredSnapshotsLocked()
	snapshot, ok := a.snapshots[questID]
	if !ok {
		return AbandonSnapshot{}, false
	}
	return cloneSnapshot(snapshot), true
}

// Rewards returns every granted completion reward in grant order.
func (a *QuestAbandonSnapshot) Rewards() []RewardRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]RewardRecord(nil), a.rewards...)
}

// Stats reports quest states, free slots, snapshots and rewards.
func (a *QuestAbandonSnapshot) Stats() QuestStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.purgeExpiredSnapshotsLocked()
	stats := QuestStats{Snapshots: len(a.snapshots), Rewards: len(a.rewards)}
	for _, quest := range a.quests {
		switch quest.State {
		case QuestActive:
			stats.Active++
		case QuestAbandoned:
			stats.Abandoned++
		case QuestCompleted:
			stats.Completed++
		}
	}
	stats.FreeSlots = a.cfg.SlotBudget - stats.Active
	if stats.FreeSlots < 0 {
		stats.FreeSlots = 0
	}
	return stats
}

// Advance moves the frame counter and expires stale abandon snapshots.
func (a *QuestAbandonSnapshot) Advance(frames int) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frames < 0 {
		return 0, ErrInvalidFrame
	}
	a.frame += frames
	a.purgeExpiredSnapshotsLocked()
	return a.frame, nil
}

type savedProgressReceipt struct {
	QuestID     string
	EventID     string
	ObjectiveID string
	Discarded   bool
}

type savedAbandonReceipt struct {
	RequestID string
	Result    AbandonResult
}

type savedQuestAbandonState struct {
	Version         int
	Config          QuestConfig
	Frame           int
	Quests          []Quest
	Snapshots       []AbandonSnapshot
	Rewards         []RewardRecord
	AbandonReceipts []savedAbandonReceipt
	ProgressRecords []savedProgressReceipt
}

// SaveState exports quests, progress, snapshots, rewards and counters.
func (a *QuestAbandonSnapshot) SaveState() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.purgeExpiredSnapshotsLocked()
	state := savedQuestAbandonState{
		Version: questAbandonSnapshotVersion,
		Config:  a.cfg,
		Frame:   a.frame,
		Quests:  make([]Quest, 0, len(a.questOrder)),
	}
	for _, questID := range a.questOrder {
		if quest, ok := a.quests[questID]; ok {
			state.Quests = append(state.Quests, cloneQuest(*quest))
		}
	}

	state.Snapshots = make([]AbandonSnapshot, 0, len(a.snapshots))
	for _, snapshot := range a.snapshots {
		state.Snapshots = append(state.Snapshots, cloneSnapshot(snapshot))
	}
	sort.Slice(state.Snapshots, func(i, j int) bool {
		if state.Snapshots[i].ExpiresFrame != state.Snapshots[j].ExpiresFrame {
			return state.Snapshots[i].ExpiresFrame < state.Snapshots[j].ExpiresFrame
		}
		return state.Snapshots[i].QuestID < state.Snapshots[j].QuestID
	})

	state.Rewards = append([]RewardRecord(nil), a.rewards...)

	requestIDs := make([]string, 0, len(a.abandonLog))
	for requestID := range a.abandonLog {
		requestIDs = append(requestIDs, requestID)
	}
	sort.Strings(requestIDs)
	state.AbandonReceipts = make([]savedAbandonReceipt, 0, len(requestIDs))
	for _, requestID := range requestIDs {
		result := cloneAbandonResult(a.abandonLog[requestID])
		state.AbandonReceipts = append(state.AbandonReceipts, savedAbandonReceipt{
			RequestID: requestID,
			Result:    result,
		})
	}

	questIDs := make([]string, 0, len(a.progressLog))
	for questID := range a.progressLog {
		questIDs = append(questIDs, questID)
	}
	sort.Strings(questIDs)
	for _, questID := range questIDs {
		eventIDs := make([]string, 0, len(a.progressLog[questID]))
		for eventID := range a.progressLog[questID] {
			eventIDs = append(eventIDs, eventID)
		}
		sort.Strings(eventIDs)
		for _, eventID := range eventIDs {
			receipt := a.progressLog[questID][eventID]
			state.ProgressRecords = append(state.ProgressRecords, savedProgressReceipt{
				QuestID:     questID,
				EventID:     eventID,
				ObjectiveID: receipt.ObjectiveID,
				Discarded:   receipt.Discarded,
			})
		}
	}

	return json.Marshal(state)
}

// LoadState replaces the whole engine state from a snapshot.
func (a *QuestAbandonSnapshot) LoadState(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var state savedQuestAbandonState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Version != questAbandonSnapshotVersion || !validQuestConfig(state.Config) {
		return ErrBadSnapshot
	}

	quests := make(map[string]*Quest, len(state.Quests))
	order := make([]string, 0, len(state.Quests))
	for _, rawQuest := range state.Quests {
		quest := cloneQuest(rawQuest)
		if !validStoredQuest(quest, state.Config) {
			return ErrBadSnapshot
		}
		if _, duplicate := quests[quest.QuestID]; duplicate {
			return ErrBadSnapshot
		}
		quests[quest.QuestID] = &quest
		order = append(order, quest.QuestID)
	}

	active := 0
	for _, quest := range quests {
		if quest.State == QuestActive {
			active++
		}
	}
	if active > state.Config.SlotBudget {
		return ErrBadSnapshot
	}

	snapshots := make(map[string]AbandonSnapshot, len(state.Snapshots))
	for _, rawSnapshot := range state.Snapshots {
		snapshot := cloneSnapshot(rawSnapshot)
		if snapshot.QuestID == "" || snapshot.RequestID == "" ||
			!validObjectives(snapshot.Objectives) {
			return ErrBadSnapshot
		}
		quest, ok := quests[snapshot.QuestID]
		if !ok || quest.State != QuestAbandoned {
			return ErrBadSnapshot
		}
		if _, duplicate := snapshots[snapshot.QuestID]; duplicate {
			return ErrBadSnapshot
		}
		snapshots[snapshot.QuestID] = snapshot
	}
	if len(snapshots) > state.Config.MaxSnapshots {
		return ErrBadSnapshot
	}

	rewardByQuest := make(map[string]RewardRecord, len(state.Rewards))
	rewards := make([]RewardRecord, 0, len(state.Rewards))
	for _, reward := range state.Rewards {
		if reward.QuestID == "" || reward.Amount != state.Config.RewardPerQuest {
			return ErrBadSnapshot
		}
		quest, ok := quests[reward.QuestID]
		if !ok || quest.State != QuestCompleted {
			return ErrBadSnapshot
		}
		if _, duplicate := rewardByQuest[reward.QuestID]; duplicate {
			return ErrBadSnapshot
		}
		rewardByQuest[reward.QuestID] = reward
		rewards = append(rewards, reward)
	}
	for _, quest := range quests {
		if quest.State == QuestCompleted {
			if _, ok := rewardByQuest[quest.QuestID]; !ok {
				return ErrBadSnapshot
			}
		}
	}

	abandonLog := make(map[string]AbandonResult, len(state.AbandonReceipts))
	for _, receipt := range state.AbandonReceipts {
		if receipt.RequestID == "" || receipt.Result.RequestID != receipt.RequestID {
			return ErrBadSnapshot
		}
		result := cloneAbandonResult(receipt.Result)
		if result.QuestID == "" {
			return ErrBadSnapshot
		}
		if _, ok := quests[result.QuestID]; !ok {
			return ErrBadSnapshot
		}
		if result.Snapshot.QuestID != result.QuestID ||
			result.Snapshot.RequestID != result.RequestID ||
			!validObjectives(result.Snapshot.Objectives) {
			return ErrBadSnapshot
		}
		if _, duplicate := abandonLog[receipt.RequestID]; duplicate {
			return ErrBadSnapshot
		}
		abandonLog[receipt.RequestID] = result
	}

	progressLog := make(map[string]map[string]progressReceipt)
	for _, record := range state.ProgressRecords {
		if record.QuestID == "" || record.EventID == "" || record.ObjectiveID == "" {
			return ErrBadSnapshot
		}
		if _, ok := quests[record.QuestID]; !ok {
			return ErrBadSnapshot
		}
		if progressLog[record.QuestID] == nil {
			progressLog[record.QuestID] = make(map[string]progressReceipt)
		}
		if _, duplicate := progressLog[record.QuestID][record.EventID]; duplicate {
			return ErrBadSnapshot
		}
		progressLog[record.QuestID][record.EventID] = progressReceipt{
			ObjectiveID: record.ObjectiveID,
			Discarded:   record.Discarded,
		}
	}

	a.cfg = state.Config
	a.frame = state.Frame
	a.quests = quests
	a.questOrder = order
	a.snapshots = snapshots
	a.abandonLog = abandonLog
	a.progressLog = progressLog
	a.rewards = rewards
	a.rewardByQuest = rewardByQuest
	return nil
}

func validQuestConfig(cfg QuestConfig) bool {
	return cfg.SlotBudget > 0 &&
		cfg.MaxAbandons > 0 &&
		cfg.SnapshotRetentionFrames > 0 &&
		cfg.MaxSnapshots > 0 &&
		cfg.RewardPerQuest >= 0
}

func objectiveSpecsToObjectives(specs []ObjectiveSpec) ([]Objective, bool) {
	if len(specs) == 0 {
		return nil, false
	}
	objectives := make([]Objective, 0, len(specs))
	seen := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		if spec.ObjectiveID == "" || spec.Required <= 0 {
			return nil, false
		}
		if _, duplicate := seen[spec.ObjectiveID]; duplicate {
			return nil, false
		}
		seen[spec.ObjectiveID] = struct{}{}
		objectives = append(objectives, Objective{
			ObjectiveID: spec.ObjectiveID,
			Required:    spec.Required,
		})
	}
	return objectives, true
}

func objectiveIndex(objectives []Objective, objectiveID string) int {
	for i := range objectives {
		if objectives[i].ObjectiveID == objectiveID {
			return i
		}
	}
	return -1
}

func progressResult(ev ProgressEvent, objective Objective, discarded bool) ProgressResult {
	return ProgressResult{
		EventID:     ev.EventID,
		QuestID:     ev.QuestID,
		ObjectiveID: ev.ObjectiveID,
		Progress:    objective.Progress,
		Required:    objective.Required,
		Completed:   objective.Progress >= objective.Required,
		Discarded:   discarded,
	}
}

func (a *QuestAbandonSnapshot) activeCountLocked() int {
	count := 0
	for _, quest := range a.quests {
		if quest.State == QuestActive {
			count++
		}
	}
	return count
}

func (a *QuestAbandonSnapshot) progressReceiptsLocked(questID string) map[string]progressReceipt {
	receipts := a.progressLog[questID]
	if receipts == nil {
		receipts = make(map[string]progressReceipt)
		a.progressLog[questID] = receipts
	}
	return receipts
}

func (a *QuestAbandonSnapshot) purgeExpiredSnapshotsLocked() {
	for questID, snapshot := range a.snapshots {
		if a.frame >= snapshot.ExpiresFrame {
			delete(a.snapshots, questID)
		}
	}
}

func (a *QuestAbandonSnapshot) expiryFrameLocked(frame int) int {
	retention := a.cfg.SnapshotRetentionFrames
	maxInt := int(^uint(0) >> 1)
	if frame > 0 && retention > 0 && frame > maxInt-retention {
		return maxInt
	}
	return frame + retention
}

func cloneQuest(quest Quest) Quest {
	quest.Objectives = cloneObjectives(quest.Objectives)
	return quest
}

func cloneObjectives(objectives []Objective) []Objective {
	if objectives == nil {
		return nil
	}
	return append([]Objective(nil), objectives...)
}

func cloneSnapshot(snapshot AbandonSnapshot) AbandonSnapshot {
	snapshot.Objectives = cloneObjectives(snapshot.Objectives)
	return snapshot
}

func cloneAbandonResult(result AbandonResult) AbandonResult {
	result.Snapshot = cloneSnapshot(result.Snapshot)
	return result
}

func validObjectives(objectives []Objective) bool {
	if len(objectives) == 0 {
		return false
	}
	seen := make(map[string]struct{}, len(objectives))
	for _, objective := range objectives {
		if objective.ObjectiveID == "" || objective.Required <= 0 ||
			objective.Progress < 0 || objective.Progress > objective.Required {
			return false
		}
		if _, duplicate := seen[objective.ObjectiveID]; duplicate {
			return false
		}
		seen[objective.ObjectiveID] = struct{}{}
	}
	return true
}

func validStoredQuest(quest Quest, cfg QuestConfig) bool {
	if quest.QuestID == "" || quest.Abandons < 0 || quest.Abandons > cfg.MaxAbandons ||
		!validObjectives(quest.Objectives) {
		return false
	}
	switch quest.State {
	case QuestActive:
		return quest.Abandons < cfg.MaxAbandons
	case QuestAbandoned, QuestCompleted:
		return true
	default:
		return false
	}
}

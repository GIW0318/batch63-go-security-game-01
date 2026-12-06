package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors reported while summoning, advancing frames and restoring state.
var (
	ErrInvalidConfig   = errors.New("invalid summon configuration")
	ErrInvalidRequest  = errors.New("invalid summon request")
	ErrInvalidFrame    = errors.New("invalid frame count")
	ErrNoSlot          = errors.New("no free summon slot")
	ErrSummonExists    = errors.New("summon identity already in use")
	ErrSummonRetired   = errors.New("summon identity already retired")
	ErrSummonNotFound  = errors.New("summon not found")
	ErrSummonNotActive = errors.New("summon not active")
	ErrBadSnapshot     = errors.New("malformed summon snapshot")
)

const (
	summonSnapshotMagic   = "gsb/batch63-go-game-dev-01/summon-slot-arbiter"
	summonSnapshotVersion = 1
)

// SummonConfig carries the summon slot budget, the per-summon lifetime cap and
// the restore window used while a summon is suspended.
type SummonConfig struct {
	SlotBudget          int
	LifetimeFrames      int
	RestoreWindowFrames int
}

// SummonState is the lifecycle phase of one summon contract.
type SummonState int

const (
	SummonPending SummonState = iota
	SummonActive
	SummonSuspended
	SummonReclaimed
	SummonDismissed
)

// SummonRequest asks to place one summon on the field.
type SummonRequest struct {
	RequestID      string
	SummonerID     string
	SummonID       string
	LifetimeFrames int
}

// SummonContract is one occupied summon slot and its remaining lifetime.
type SummonContract struct {
	RequestID       string
	SummonerID      string
	SummonID        string
	Slot            int
	State           SummonState
	RemainingFrames int
	SummonedFrame   int
	SuspendedFrame  int
	SuspendedFrames int
}

// SummonOutcome is the per-request verdict returned by a batch summon.
type SummonOutcome struct {
	RequestID string
	Contract  SummonContract
	Rejected  bool
}

// SummonEventKind classifies a frame event emitted while advancing.
type SummonEventKind int

const (
	SummonEventReclaimed SummonEventKind = iota + 1
)

// SummonEvent is one reclaim record produced by Advance.
type SummonEvent struct {
	Frame    int
	SummonID string
	Slot     int
	Kind     SummonEventKind
}

// SummonStats summarises the current occupancy of the arbiter.
type SummonStats struct {
	Active    int
	Suspended int
	FreeSlots int
	Reclaimed int
	Dismissed int
	Requests  int
}

type summonSnapshot struct {
	Magic          string            `json:"magic"`
	Version        int               `json:"version"`
	Config         SummonConfig      `json:"config"`
	Frame          int               `json:"frame"`
	Contracts      []SummonContract  `json:"contracts"`
	RequestRecords map[string]string `json:"request_records"`
	OccupiedSlots  map[int]string    `json:"occupied_slots"`
	ReclaimedTotal int               `json:"reclaimed_total"`
	DismissedTotal int               `json:"dismissed_total"`
	RequestTotal   int               `json:"request_total"`
}

// SummonSlotArbiter owns summon slots, contracts, their remaining lifetime and
// the suspended contracts of summoners that left the battle area.
type SummonSlotArbiter struct {
	cfg            SummonConfig
	frame          int
	mu             sync.Mutex
	contracts      map[string]*SummonContract
	requestRecords map[string]string
	occupiedSlots  map[int]string
	reclaimedTotal int
	dismissedTotal int
}

// NewSummonSlotArbiter builds an arbiter with the given configuration.
func NewSummonSlotArbiter(cfg SummonConfig) (*SummonSlotArbiter, error) {
	if err := validateSummonConfig(cfg); err != nil {
		return nil, err
	}
	return &SummonSlotArbiter{
		cfg:            cfg,
		contracts:      make(map[string]*SummonContract),
		requestRecords: make(map[string]string),
		occupiedSlots:  make(map[int]string),
	}, nil
}

// Config returns the limits the arbiter was built with.
func (a *SummonSlotArbiter) Config() SummonConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetFrame moves the logical frame counter used for summon and suspend stamps.
func (a *SummonSlotArbiter) SetFrame(frame int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.frame = frame
}

// Frame returns the current logical frame.
func (a *SummonSlotArbiter) Frame() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frame
}

// Summon occupies one summon slot and starts the contract lifetime.
func (a *SummonSlotArbiter) Summon(req SummonRequest) (SummonContract, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.adjudicateLocked(req)
}

// SummonBatch adjudicates several summon requests of the same frame in
// ascending request ID order.
func (a *SummonSlotArbiter) SummonBatch(reqs []SummonRequest) ([]SummonOutcome, error) {
	if len(reqs) == 0 {
		return nil, fmt.Errorf("%w: batch must not be empty", ErrInvalidRequest)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	ordered := make([]SummonRequest, len(reqs))
	copy(ordered, reqs)
	seenRequests := make(map[string]struct{}, len(ordered))
	seenSummons := make(map[string]struct{}, len(ordered))

	for _, req := range ordered {
		if err := validateSummonRequest(req); err != nil {
			return nil, err
		}
		if _, exists := seenRequests[req.RequestID]; exists {
			return nil, fmt.Errorf("%w: duplicate request ID %q", ErrInvalidRequest, req.RequestID)
		}
		if _, exists := seenSummons[req.SummonID]; exists {
			return nil, fmt.Errorf("%w: duplicate summon ID %q", ErrInvalidRequest, req.SummonID)
		}
		seenRequests[req.RequestID] = struct{}{}
		seenSummons[req.SummonID] = struct{}{}
	}

	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].RequestID < ordered[j].RequestID
	})

	outcomes := make([]SummonOutcome, 0, len(ordered))
	for _, req := range ordered {
		contract, err := a.adjudicateLocked(req)
		outcome := SummonOutcome{
			RequestID: req.RequestID,
			Contract:  contract,
		}
		if err != nil {
			outcome.Contract = SummonContract{}
			outcome.Rejected = true
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

// Advance moves the frame counter and decrements active lifetimes.
func (a *SummonSlotArbiter) Advance(frames int) ([]SummonEvent, error) {
	if frames < 0 {
		return nil, fmt.Errorf("%w: frame count must not be negative", ErrInvalidFrame)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	events := make([]SummonEvent, 0)
	for tick := 0; tick < frames; tick++ {
		a.frame++
		frame := a.frame
		frameEvents := make([]SummonEvent, 0)

		for _, contract := range a.contracts {
			if contract.State != SummonActive {
				continue
			}
			contract.RemainingFrames--
			if contract.RemainingFrames <= 0 {
				a.reclaimLocked(contract, frame, &frameEvents)
			}
		}

		for _, contract := range a.contracts {
			if contract.State != SummonSuspended {
				continue
			}
			contract.SuspendedFrames++
			if contract.SuspendedFrames > a.cfg.RestoreWindowFrames {
				a.reclaimLocked(contract, frame, &frameEvents)
			}
		}

		sort.Slice(frameEvents, func(i, j int) bool {
			return frameEvents[i].Slot < frameEvents[j].Slot
		})
		events = append(events, frameEvents...)
	}
	return events, nil
}

// LeaveArea suspends every active contract of one summoner.
func (a *SummonSlotArbiter) LeaveArea(summonerID string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	suspended := 0
	for _, contract := range a.contracts {
		if contract.SummonerID != summonerID || contract.State != SummonActive {
			continue
		}
		contract.State = SummonSuspended
		contract.SuspendedFrame = a.frame
		contract.SuspendedFrames = 0
		suspended++
	}
	return suspended, nil
}

// ReturnToArea restores suspended contracts that are still inside the restore
// window.
func (a *SummonSlotArbiter) ReturnToArea(summonerID string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	restored := 0
	for _, contract := range a.contracts {
		if contract.SummonerID != summonerID || contract.State != SummonSuspended {
			continue
		}
		if contract.SuspendedFrames > a.cfg.RestoreWindowFrames {
			continue
		}
		contract.State = SummonActive
		contract.SuspendedFrames = 0
		restored++
	}
	return restored, nil
}

// Dismiss reclaims one active or suspended contract.
func (a *SummonSlotArbiter) Dismiss(summonID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	contract, exists := a.contracts[summonID]
	if !exists {
		return fmt.Errorf("%w: %q", ErrSummonNotFound, summonID)
	}
	if contract.State != SummonActive && contract.State != SummonSuspended {
		return fmt.Errorf("%w: %q", ErrSummonNotActive, summonID)
	}

	contract.State = SummonDismissed
	delete(a.occupiedSlots, contract.Slot)
	a.dismissedTotal++
	return nil
}

// Lookup returns the current contract of one summon identity.
func (a *SummonSlotArbiter) Lookup(summonID string) (SummonContract, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	contract, exists := a.contracts[summonID]
	if !exists {
		return SummonContract{}, false
	}
	return *contract, true
}

// Active returns the active contracts of one summoner ordered by slot.
func (a *SummonSlotArbiter) Active(summonerID string) []SummonContract {
	a.mu.Lock()
	defer a.mu.Unlock()

	contracts := make([]SummonContract, 0)
	for _, contract := range a.contracts {
		if contract.SummonerID == summonerID && contract.State == SummonActive {
			contracts = append(contracts, *contract)
		}
	}
	sort.Slice(contracts, func(i, j int) bool {
		return contracts[i].Slot < contracts[j].Slot
	})
	return contracts
}

// Stats reports active, suspended, free slot, reclaimed and dismissed counts.
func (a *SummonSlotArbiter) Stats() SummonStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := SummonStats{
		FreeSlots: a.cfg.SlotBudget - len(a.occupiedSlots),
		Reclaimed: a.reclaimedTotal,
		Dismissed: a.dismissedTotal,
		Requests:  len(a.requestRecords),
	}
	for _, contract := range a.contracts {
		switch contract.State {
		case SummonActive:
			stats.Active++
		case SummonSuspended:
			stats.Suspended++
		}
	}
	return stats
}

// Snapshot exports the configuration, frame, slots, request records and
// counters.
func (a *SummonSlotArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	contracts := make([]SummonContract, 0, len(a.contracts))
	for _, contract := range a.contracts {
		contracts = append(contracts, *contract)
	}
	sort.Slice(contracts, func(i, j int) bool {
		if contracts[i].SummonID != contracts[j].SummonID {
			return contracts[i].SummonID < contracts[j].SummonID
		}
		return contracts[i].Slot < contracts[j].Slot
	})

	requestRecords := make(map[string]string, len(a.requestRecords))
	for requestID, summonID := range a.requestRecords {
		requestRecords[requestID] = summonID
	}
	occupiedSlots := make(map[int]string, len(a.occupiedSlots))
	for slot, summonID := range a.occupiedSlots {
		occupiedSlots[slot] = summonID
	}

	snapshot := summonSnapshot{
		Magic:          summonSnapshotMagic,
		Version:        summonSnapshotVersion,
		Config:         a.cfg,
		Frame:          a.frame,
		Contracts:      contracts,
		RequestRecords: requestRecords,
		OccupiedSlots:  occupiedSlots,
		ReclaimedTotal: a.reclaimedTotal,
		DismissedTotal: a.dismissedTotal,
		RequestTotal:   len(requestRecords),
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode summon snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *SummonSlotArbiter) Restore(data []byte) error {
	candidate, err := decodeSummonSnapshot(data)
	if err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = candidate.Config
	a.frame = candidate.Frame
	a.contracts = candidate.contracts
	a.requestRecords = candidate.requestRecords
	a.occupiedSlots = candidate.occupiedSlots
	a.reclaimedTotal = candidate.ReclaimedTotal
	a.dismissedTotal = candidate.DismissedTotal
	return nil
}

type restoredSummonState struct {
	Config         SummonConfig
	Frame          int
	contracts      map[string]*SummonContract
	requestRecords map[string]string
	occupiedSlots  map[int]string
	ReclaimedTotal int
	DismissedTotal int
}

func decodeSummonSnapshot(data []byte) (*restoredSummonState, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, fmt.Errorf("%w: empty payload", ErrBadSnapshot)
	}

	var snapshot summonSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, fmt.Errorf("%w: invalid JSON: %v", ErrBadSnapshot, err)
	}
	if snapshot.Magic != summonSnapshotMagic || snapshot.Version != summonSnapshotVersion {
		return nil, fmt.Errorf("%w: unrecognized snapshot", ErrBadSnapshot)
	}
	if err := validateSummonConfig(snapshot.Config); err != nil {
		return nil, fmt.Errorf("%w: invalid snapshot config", ErrBadSnapshot)
	}

	contracts := make(map[string]*SummonContract, len(snapshot.Contracts))
	occupiedSlots := make(map[int]string, len(snapshot.OccupiedSlots))
	reclaimedTotal := 0
	dismissedTotal := 0

	for index := range snapshot.Contracts {
		contract := snapshot.Contracts[index]
		if strings.TrimSpace(contract.RequestID) == "" ||
			strings.TrimSpace(contract.SummonerID) == "" ||
			strings.TrimSpace(contract.SummonID) == "" {
			return nil, fmt.Errorf("%w: contract has an empty identifier", ErrBadSnapshot)
		}
		if contract.Slot < 1 || contract.Slot > snapshot.Config.SlotBudget {
			return nil, fmt.Errorf("%w: contract slot outside budget", ErrBadSnapshot)
		}
		if _, exists := contracts[contract.SummonID]; exists {
			return nil, fmt.Errorf("%w: duplicate summon identity", ErrBadSnapshot)
		}

		switch contract.State {
		case SummonActive:
			if contract.RemainingFrames <= 0 || contract.SuspendedFrames != 0 {
				return nil, fmt.Errorf("%w: inconsistent active contract", ErrBadSnapshot)
			}
			if _, exists := occupiedSlots[contract.Slot]; exists {
				return nil, fmt.Errorf("%w: duplicate occupied slot", ErrBadSnapshot)
			}
			occupiedSlots[contract.Slot] = contract.SummonID
		case SummonSuspended:
			if contract.RemainingFrames <= 0 || contract.SuspendedFrames < 0 {
				return nil, fmt.Errorf("%w: inconsistent suspended contract", ErrBadSnapshot)
			}
			if _, exists := occupiedSlots[contract.Slot]; exists {
				return nil, fmt.Errorf("%w: duplicate occupied slot", ErrBadSnapshot)
			}
			occupiedSlots[contract.Slot] = contract.SummonID
		case SummonReclaimed:
			reclaimedTotal++
		case SummonDismissed:
			dismissedTotal++
		default:
			return nil, fmt.Errorf("%w: unknown contract state", ErrBadSnapshot)
		}

		contractCopy := contract
		contracts[contract.SummonID] = &contractCopy
	}

	requestRecords := make(map[string]string, len(snapshot.RequestRecords))
	for requestID, summonID := range snapshot.RequestRecords {
		if strings.TrimSpace(requestID) == "" || strings.TrimSpace(summonID) == "" {
			return nil, fmt.Errorf("%w: request record has an empty identifier", ErrBadSnapshot)
		}
		if _, exists := contracts[summonID]; !exists {
			return nil, fmt.Errorf("%w: request record points to missing summon", ErrBadSnapshot)
		}
		requestRecords[requestID] = summonID
	}
	for summonID, contract := range contracts {
		mappedSummonID, exists := requestRecords[contract.RequestID]
		if !exists || mappedSummonID != summonID {
			return nil, fmt.Errorf("%w: contract request record is missing", ErrBadSnapshot)
		}
	}

	if len(snapshot.OccupiedSlots) != len(occupiedSlots) {
		return nil, fmt.Errorf("%w: occupied slot map does not match contracts", ErrBadSnapshot)
	}
	for slot, summonID := range snapshot.OccupiedSlots {
		if slot < 1 || slot > snapshot.Config.SlotBudget {
			return nil, fmt.Errorf("%w: occupied slot outside budget", ErrBadSnapshot)
		}
		contract, exists := contracts[summonID]
		if !exists || contract.Slot != slot ||
			(contract.State != SummonActive && contract.State != SummonSuspended) {
			return nil, fmt.Errorf("%w: occupied slot record is inconsistent", ErrBadSnapshot)
		}
		if occupiedSlots[slot] != summonID {
			return nil, fmt.Errorf("%w: occupied slot mapping is inconsistent", ErrBadSnapshot)
		}
	}

	if snapshot.ReclaimedTotal != reclaimedTotal || snapshot.DismissedTotal != dismissedTotal {
		return nil, fmt.Errorf("%w: terminal counters do not match contracts", ErrBadSnapshot)
	}
	if snapshot.RequestTotal != len(requestRecords) {
		return nil, fmt.Errorf("%w: request counter does not match records", ErrBadSnapshot)
	}

	return &restoredSummonState{
		Config:         snapshot.Config,
		Frame:          snapshot.Frame,
		contracts:      contracts,
		requestRecords: requestRecords,
		occupiedSlots:  occupiedSlots,
		ReclaimedTotal: reclaimedTotal,
		DismissedTotal: dismissedTotal,
	}, nil
}

func validateSummonConfig(cfg SummonConfig) error {
	if cfg.SlotBudget <= 0 || cfg.LifetimeFrames <= 0 || cfg.RestoreWindowFrames < 0 {
		return ErrInvalidConfig
	}
	return nil
}

func validateSummonRequest(req SummonRequest) error {
	if strings.TrimSpace(req.RequestID) == "" ||
		strings.TrimSpace(req.SummonerID) == "" ||
		strings.TrimSpace(req.SummonID) == "" {
		return fmt.Errorf("%w: request, summoner and summon identifiers must be non-empty", ErrInvalidRequest)
	}
	if req.LifetimeFrames < 0 {
		return fmt.Errorf("%w: lifetime frames must not be negative", ErrInvalidRequest)
	}
	return nil
}

func (a *SummonSlotArbiter) adjudicateLocked(req SummonRequest) (SummonContract, error) {
	if err := validateSummonRequest(req); err != nil {
		return SummonContract{}, err
	}

	if summonID, exists := a.requestRecords[req.RequestID]; exists {
		if contract, ok := a.contracts[summonID]; ok {
			return *contract, nil
		}
	}

	if existing, exists := a.contracts[req.SummonID]; exists {
		switch existing.State {
		case SummonActive, SummonSuspended:
			a.requestRecords[req.RequestID] = req.SummonID
			return *existing, nil
		case SummonReclaimed, SummonDismissed:
			return SummonContract{}, fmt.Errorf("%w: %q", ErrSummonRetired, req.SummonID)
		default:
			return SummonContract{}, fmt.Errorf("%w: %q", ErrSummonRetired, req.SummonID)
		}
	}

	slot := a.lowestFreeSlotLocked()
	if slot == 0 {
		return SummonContract{}, fmt.Errorf("%w: budget %d is fully occupied", ErrNoSlot, a.cfg.SlotBudget)
	}

	lifetime := req.LifetimeFrames
	if lifetime == 0 {
		lifetime = a.cfg.LifetimeFrames
	}
	if lifetime > a.cfg.LifetimeFrames {
		lifetime = a.cfg.LifetimeFrames
	}

	contract := &SummonContract{
		RequestID:       req.RequestID,
		SummonerID:      req.SummonerID,
		SummonID:        req.SummonID,
		Slot:            slot,
		State:           SummonActive,
		RemainingFrames: lifetime,
		SummonedFrame:   a.frame,
	}
	a.contracts[req.SummonID] = contract
	a.requestRecords[req.RequestID] = req.SummonID
	a.occupiedSlots[slot] = req.SummonID
	return *contract, nil
}

func (a *SummonSlotArbiter) lowestFreeSlotLocked() int {
	for slot := 1; slot <= a.cfg.SlotBudget; slot++ {
		if _, occupied := a.occupiedSlots[slot]; !occupied {
			return slot
		}
	}
	return 0
}

func (a *SummonSlotArbiter) reclaimLocked(contract *SummonContract, frame int, events *[]SummonEvent) {
	contract.State = SummonReclaimed
	delete(a.occupiedSlots, contract.Slot)
	a.reclaimedTotal++
	*events = append(*events, SummonEvent{
		Frame:    frame,
		SummonID: contract.SummonID,
		Slot:     contract.Slot,
		Kind:     SummonEventReclaimed,
	})
}

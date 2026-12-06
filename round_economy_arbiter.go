package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while settling rounds, buying and revoking loadout items.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrSideExists          = errors.New("side already registered")
	ErrSideNotFound        = errors.New("side not registered")
	ErrRequestConflict     = errors.New("purchase request reused with a different payload")
	ErrInsufficientCredits = errors.New("insufficient credits")
	ErrSlotsExhausted      = errors.New("carry slots exhausted")
	ErrBuyBudget           = errors.New("per-round buy budget exhausted")
	ErrPurchaseNotFound    = errors.New("purchase not found")
	ErrAlreadyRevoked      = errors.New("purchase already revoked")
	ErrRevokeClosed        = errors.New("purchase is outside the current purchase phase")
	ErrPhaseLocked         = errors.New("purchases are locked in the combat phase")
	ErrPhase               = errors.New("side is in the wrong phase")
	ErrFrameOrder          = errors.New("frame order violated")
	ErrBadSnapshot         = errors.New("malformed economy snapshot")
)

// Phase is the per-side round phase.
type Phase string

const (
	// PhasePurchase accepts buys and revocations.
	PhasePurchase Phase = "purchase"
	// PhaseCombat locks buys and revocations.
	PhaseCombat Phase = "combat"
)

// RoundEconomyConfig carries the credit bounds, the per-round rewards and the
// losing-streak compensation ladder. Non-positive caps and budgets mean no
// limit; a non-positive CarrySlots means no carry slots.
type RoundEconomyConfig struct {
	StartingCredits      int
	CreditCap            int
	WinCredits           int
	LossCredits          int
	LossCompensationBase int
	LossCompensationStep int
	LossCompensationCap  int
	MaxBuysPerRound      int
	CarrySlots           int
}

// RoundPurchase is one accepted buy of the current round.
type RoundPurchase struct {
	RequestID string
	Round     int
	ItemID    string
	Cost      int
	Slots     int
	Revoked   bool
}

// SideAccount is a copy of one side's economy state.
type SideAccount struct {
	Side       string
	Credits    int
	LossStreak int
	Round      int
	Phase      Phase
	Carried    []string
	Purchases  []RoundPurchase
}

// RoundSummary reports the settlement of one finished round.
type RoundSummary struct {
	Round        int
	Side         string
	Reward       int
	Compensation int
	Credits      int
	LossStreak   int
	CarriedItems int
}

// EconomyStats reports the registered sides and their purchase activity.
type EconomyStats struct {
	Sides            int
	TotalCredits     int
	CombatSides      int
	ActivePurchases  int
	RevokedPurchases int
}

type sideState struct {
	side        string
	credits     int
	lossStreak  int
	round       int
	phase       Phase
	lockFrame   int64
	locked      bool
	lastFrame   int64
	hasFrame    bool
	carried     []string
	carryOwners []string
	usedSlots   int
	purchases   []RoundPurchase
	requests    map[string]int
}

type snapshotSide struct {
	Side        string          `json:"side"`
	Credits     int             `json:"credits"`
	LossStreak  int             `json:"loss_streak"`
	Round       int             `json:"round"`
	Phase       Phase           `json:"phase"`
	LockFrame   int64           `json:"lock_frame"`
	Locked      bool            `json:"locked"`
	LastFrame   int64           `json:"last_frame"`
	HasFrame    bool            `json:"has_frame"`
	Carried     []string        `json:"carried"`
	CarryOwners []string        `json:"carried_owners,omitempty"`
	UsedSlots   int             `json:"used_slots"`
	Purchases   []RoundPurchase `json:"purchases"`
}

type economySnapshot struct {
	Version int            `json:"version"`
	Sides   []snapshotSide `json:"sides"`
}

// RoundEconomyArbiter owns the per-side credit account, the purchase list of
// the current round and the carried loadout.
type RoundEconomyArbiter struct {
	mu    sync.Mutex
	cfg   RoundEconomyConfig
	sides map[string]*sideState
}

// NewRoundEconomyArbiter builds an empty arbiter with the given bounds.
func NewRoundEconomyArbiter(cfg RoundEconomyConfig) *RoundEconomyArbiter {
	return &RoundEconomyArbiter{
		cfg:   cfg,
		sides: make(map[string]*sideState),
	}
}

// Config returns the effective configuration.
func (a *RoundEconomyArbiter) Config() RoundEconomyConfig {
	return a.cfg
}

// RegisterSide starts a new side in round one with the starting credits.
func (a *RoundEconomyArbiter) RegisterSide(side string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(side) == "" {
		return ErrInvalidRequest
	}
	if _, ok := a.sides[side]; ok {
		return ErrSideExists
	}

	credits := a.cfg.StartingCredits
	if a.cfg.CreditCap > 0 && credits > a.cfg.CreditCap {
		credits = a.cfg.CreditCap
	}

	a.sides[side] = &sideState{
		side:        side,
		credits:     credits,
		lossStreak:  0,
		round:       1,
		phase:       PhasePurchase,
		purchases:   []RoundPurchase{},
		requests:    make(map[string]int),
		carried:     []string{},
		carryOwners: []string{},
	}
	return nil
}

// Account returns a copy of one side's account.
func (a *RoundEconomyArbiter) Account(side string) (SideAccount, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	st, ok := a.sides[side]
	if !ok {
		return SideAccount{}, false
	}
	return st.accountCopy(), true
}

// Phase returns the current phase of one side.
func (a *RoundEconomyArbiter) Phase(side string) (Phase, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	st, ok := a.sides[side]
	if !ok {
		return "", false
	}
	return st.phase, true
}

// Buy charges credits and carry slots in one step and records the purchase
// under its request id. A buy whose frame is not later than the combat lock
// frame is still settled as a purchase.
func (a *RoundEconomyArbiter) Buy(side, requestID, itemID string, cost, slots int, frame int64) (RoundPurchase, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	st, ok := a.sides[side]
	if !ok {
		return RoundPurchase{}, ErrSideNotFound
	}
	if strings.TrimSpace(requestID) == "" || strings.TrimSpace(itemID) == "" || cost < 0 || slots < 0 {
		return RoundPurchase{}, ErrInvalidRequest
	}

	if idx, ok := st.requests[requestID]; ok {
		purchase := st.purchases[idx]
		if purchase.ItemID == itemID && purchase.Cost == cost && purchase.Slots == slots {
			return purchase, nil
		}
		return RoundPurchase{}, ErrRequestConflict
	}

	switch st.phase {
	case PhasePurchase:
		if st.hasFrame && frame < st.lastFrame {
			return RoundPurchase{}, ErrFrameOrder
		}
		st.lastFrame = frame
		st.hasFrame = true
	case PhaseCombat:
		if frame < st.lockFrame {
			return RoundPurchase{}, ErrFrameOrder
		}
		if frame > st.lockFrame {
			return RoundPurchase{}, ErrPhaseLocked
		}
		if st.hasFrame && frame < st.lastFrame {
			return RoundPurchase{}, ErrFrameOrder
		}
	default:
		return RoundPurchase{}, ErrPhase
	}

	if a.cfg.MaxBuysPerRound > 0 {
		active := 0
		for _, purchase := range st.purchases {
			if purchase.Round == st.round && !purchase.Revoked {
				active++
			}
		}
		if active >= a.cfg.MaxBuysPerRound {
			return RoundPurchase{}, ErrBuyBudget
		}
	}

	if cost > st.credits {
		return RoundPurchase{}, ErrInsufficientCredits
	}
	if slots > 0 {
		if a.cfg.CarrySlots <= 0 || st.usedSlots > a.cfg.CarrySlots ||
			slots > a.cfg.CarrySlots-st.usedSlots {
			return RoundPurchase{}, ErrSlotsExhausted
		}
	}

	purchase := RoundPurchase{
		RequestID: requestID,
		Round:     st.round,
		ItemID:    itemID,
		Cost:      cost,
		Slots:     slots,
	}
	st.credits -= cost
	st.usedSlots += slots
	st.carried = append(st.carried, itemID)
	st.carryOwners = append(st.carryOwners, requestID)
	st.purchases = append(st.purchases, purchase)
	st.requests[requestID] = len(st.purchases) - 1
	return purchase, nil
}

// Revoke refunds one purchase of the current purchase phase.
func (a *RoundEconomyArbiter) Revoke(side, requestID string) (RoundPurchase, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	st, ok := a.sides[side]
	if !ok {
		return RoundPurchase{}, ErrSideNotFound
	}
	if st.phase != PhasePurchase {
		return RoundPurchase{}, ErrPhaseLocked
	}
	idx, ok := st.requests[requestID]
	if !ok {
		return RoundPurchase{}, ErrPurchaseNotFound
	}

	purchase := st.purchases[idx]
	if purchase.Round != st.round {
		return RoundPurchase{}, ErrRevokeClosed
	}
	if purchase.Revoked {
		return RoundPurchase{}, ErrAlreadyRevoked
	}

	st.credits += purchase.Cost
	if a.cfg.CreditCap > 0 && st.credits > a.cfg.CreditCap {
		st.credits = a.cfg.CreditCap
	}
	st.usedSlots -= purchase.Slots
	if st.usedSlots < 0 {
		st.usedSlots = 0
	}
	st.removeCarried(purchase.RequestID, purchase.ItemID)

	purchase.Revoked = true
	st.purchases[idx] = purchase
	return purchase, nil
}

// EnterCombat locks the purchase list at the given frame.
func (a *RoundEconomyArbiter) EnterCombat(side string, frame int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	st, ok := a.sides[side]
	if !ok {
		return ErrSideNotFound
	}
	if st.phase != PhasePurchase {
		return ErrPhase
	}
	if st.hasFrame && frame < st.lastFrame {
		return ErrFrameOrder
	}

	st.phase = PhaseCombat
	st.lockFrame = frame
	st.locked = true
	st.lastFrame = frame
	st.hasFrame = true
	return nil
}

// ResolveRound settles rewards and losing-streak compensation, clears the
// carried loadout when the side did not survive and opens the next purchase
// phase.
func (a *RoundEconomyArbiter) ResolveRound(side string, won, survived bool, frame int64) (RoundSummary, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	st, ok := a.sides[side]
	if !ok {
		return RoundSummary{}, ErrSideNotFound
	}
	if st.phase != PhaseCombat {
		return RoundSummary{}, ErrPhase
	}
	if st.hasFrame && frame < st.lastFrame {
		return RoundSummary{}, ErrFrameOrder
	}

	st.lastFrame = frame
	st.hasFrame = true

	reward := 0
	compensation := 0
	if won {
		reward = a.cfg.WinCredits
		st.lossStreak = 0
	} else {
		reward = a.cfg.LossCredits
		st.lossStreak++
		compensation = a.cfg.LossCompensationBase + (st.lossStreak-1)*a.cfg.LossCompensationStep
		if a.cfg.LossCompensationCap > 0 && compensation > a.cfg.LossCompensationCap {
			compensation = a.cfg.LossCompensationCap
		}
	}

	st.credits += reward + compensation
	if a.cfg.CreditCap > 0 && st.credits > a.cfg.CreditCap {
		st.credits = a.cfg.CreditCap
	}

	if !survived {
		st.carried = []string{}
		st.carryOwners = []string{}
		st.usedSlots = 0
	}

	finishedRound := st.round
	summary := RoundSummary{
		Round:        finishedRound,
		Side:         st.side,
		Reward:       reward,
		Compensation: compensation,
		Credits:      st.credits,
		LossStreak:   st.lossStreak,
		CarriedItems: len(st.carried),
	}

	st.round++
	st.phase = PhasePurchase
	st.lockFrame = 0
	st.locked = false
	return summary, nil
}

// Carried returns a copy of the currently carried loadout.
func (a *RoundEconomyArbiter) Carried(side string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	st, ok := a.sides[side]
	if !ok {
		return nil
	}
	return append([]string{}, st.carried...)
}

// Stats reports registered sides, credits and purchase activity.
func (a *RoundEconomyArbiter) Stats() EconomyStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := EconomyStats{Sides: len(a.sides)}
	for _, st := range a.sides {
		stats.TotalCredits += st.credits
		if st.phase == PhaseCombat {
			stats.CombatSides++
		}
		for _, purchase := range st.purchases {
			if purchase.Revoked {
				stats.RevokedPurchases++
			} else {
				stats.ActivePurchases++
			}
		}
	}
	return stats
}

// Snapshot exports every side's account, purchase list and phase.
func (a *RoundEconomyArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	names := make([]string, 0, len(a.sides))
	for side := range a.sides {
		names = append(names, side)
	}
	sort.Strings(names)

	snapshot := economySnapshot{
		Version: 1,
		Sides:   make([]snapshotSide, 0, len(names)),
	}
	for _, side := range names {
		st := a.sides[side]
		snapshot.Sides = append(snapshot.Sides, snapshotSide{
			Side:        st.side,
			Credits:     st.credits,
			LossStreak:  st.lossStreak,
			Round:       st.round,
			Phase:       st.phase,
			LockFrame:   st.lockFrame,
			Locked:      st.locked,
			LastFrame:   st.lastFrame,
			HasFrame:    st.hasFrame,
			Carried:     append([]string{}, st.carried...),
			CarryOwners: append([]string{}, st.carryOwners...),
			UsedSlots:   st.usedSlots,
			Purchases:   append([]RoundPurchase{}, st.purchases...),
		})
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces every side's state from a snapshot raised by Snapshot.
func (a *RoundEconomyArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot economySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != 1 {
		return ErrBadSnapshot
	}

	restored := make(map[string]*sideState, len(snapshot.Sides))
	for _, saved := range snapshot.Sides {
		if strings.TrimSpace(saved.Side) == "" || saved.Round < 1 {
			return ErrBadSnapshot
		}
		if _, exists := restored[saved.Side]; exists {
			return ErrBadSnapshot
		}
		switch saved.Phase {
		case PhasePurchase:
			if saved.Locked || saved.LockFrame != 0 {
				return ErrBadSnapshot
			}
		case PhaseCombat:
			if !saved.Locked || !saved.HasFrame {
				return ErrBadSnapshot
			}
			if saved.LastFrame < saved.LockFrame {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}
		if saved.UsedSlots < 0 {
			return ErrBadSnapshot
		}

		requests := make(map[string]int, len(saved.Purchases))
		for idx, purchase := range saved.Purchases {
			if strings.TrimSpace(purchase.RequestID) == "" ||
				purchase.Round < 1 || purchase.Round > saved.Round ||
				purchase.Cost < 0 || purchase.Slots < 0 {
				return ErrBadSnapshot
			}
			if _, exists := requests[purchase.RequestID]; exists {
				return ErrBadSnapshot
			}
			requests[purchase.RequestID] = idx
		}

		owners := append([]string{}, saved.CarryOwners...)
		if len(owners) == 0 && len(saved.Carried) > 0 {
			active := make([]string, 0, len(saved.Purchases))
			for _, purchase := range saved.Purchases {
				if !purchase.Revoked {
					active = append(active, purchase.RequestID)
				}
			}
			if len(active) < len(saved.Carried) {
				return ErrBadSnapshot
			}
			owners = append(owners, active[len(active)-len(saved.Carried):]...)
		}
		if len(owners) != len(saved.Carried) {
			return ErrBadSnapshot
		}

		restored[saved.Side] = &sideState{
			side:        saved.Side,
			credits:     saved.Credits,
			lossStreak:  saved.LossStreak,
			round:       saved.Round,
			phase:       saved.Phase,
			lockFrame:   saved.LockFrame,
			locked:      saved.Locked,
			lastFrame:   saved.LastFrame,
			hasFrame:    saved.HasFrame,
			carried:     append([]string{}, saved.Carried...),
			carryOwners: owners,
			usedSlots:   saved.UsedSlots,
			purchases:   append([]RoundPurchase{}, saved.Purchases...),
			requests:    requests,
		}
	}

	a.sides = restored
	return nil
}

func (st *sideState) accountCopy() SideAccount {
	return SideAccount{
		Side:       st.side,
		Credits:    st.credits,
		LossStreak: st.lossStreak,
		Round:      st.round,
		Phase:      st.phase,
		Carried:    append([]string{}, st.carried...),
		Purchases:  append([]RoundPurchase{}, st.purchases...),
	}
}

func (st *sideState) removeCarried(requestID, itemID string) {
	for idx, owner := range st.carryOwners {
		if owner == requestID && st.carried[idx] == itemID {
			st.carried = append(st.carried[:idx], st.carried[idx+1:]...)
			st.carryOwners = append(st.carryOwners[:idx], st.carryOwners[idx+1:]...)
			return
		}
	}
	for idx, carried := range st.carried {
		if carried == itemID {
			st.carried = append(st.carried[:idx], st.carried[idx+1:]...)
			st.carryOwners = append(st.carryOwners[:idx], st.carryOwners[idx+1:]...)
			return
		}
	}
}

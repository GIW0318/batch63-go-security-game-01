package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// RoundEconomyArbiter owns the per-side credit account, the purchase list of
// the current round and the carried loadout.
type RoundEconomyArbiter struct {
	cfg RoundEconomyConfig
}

// NewRoundEconomyArbiter builds an empty arbiter with the given bounds.
func NewRoundEconomyArbiter(cfg RoundEconomyConfig) *RoundEconomyArbiter {
	return &RoundEconomyArbiter{}
}

// Config returns the effective configuration.
func (a *RoundEconomyArbiter) Config() RoundEconomyConfig {
	return a.cfg
}

// RegisterSide starts a new side in round one with the starting credits.
func (a *RoundEconomyArbiter) RegisterSide(side string) error {
	return errNotImplemented
}

// Account returns a copy of one side's account.
func (a *RoundEconomyArbiter) Account(side string) (SideAccount, bool) {
	return SideAccount{}, false
}

// Phase returns the current phase of one side.
func (a *RoundEconomyArbiter) Phase(side string) (Phase, bool) {
	return "", false
}

// Buy charges credits and carry slots in one step and records the purchase
// under its request id. A buy whose frame is not later than the combat lock
// frame is still settled as a purchase.
func (a *RoundEconomyArbiter) Buy(side, requestID, itemID string, cost, slots int, frame int64) (RoundPurchase, error) {
	return RoundPurchase{}, errNotImplemented
}

// Revoke refunds one purchase of the current purchase phase.
func (a *RoundEconomyArbiter) Revoke(side, requestID string) (RoundPurchase, error) {
	return RoundPurchase{}, errNotImplemented
}

// EnterCombat locks the purchase list at the given frame.
func (a *RoundEconomyArbiter) EnterCombat(side string, frame int64) error {
	return errNotImplemented
}

// ResolveRound settles rewards and losing-streak compensation, clears the
// carried loadout when the side did not survive and opens the next purchase
// phase.
func (a *RoundEconomyArbiter) ResolveRound(side string, won, survived bool, frame int64) (RoundSummary, error) {
	return RoundSummary{}, errNotImplemented
}

// Carried returns a copy of the currently carried loadout.
func (a *RoundEconomyArbiter) Carried(side string) []string {
	return nil
}

// Stats reports registered sides, credits and purchase activity.
func (a *RoundEconomyArbiter) Stats() EconomyStats {
	return EconomyStats{}
}

// Snapshot exports every side's account, purchase list and phase.
func (a *RoundEconomyArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces every side's state from a snapshot raised by Snapshot.
func (a *RoundEconomyArbiter) Restore(data []byte) error {
	return errNotImplemented
}

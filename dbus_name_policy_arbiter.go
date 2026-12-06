package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering policy rules, moving name ownership and
// adjudicating calls on the message bus.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrFieldTooLong      = errors.New("policy field too long")
	ErrRuleBudget        = errors.New("policy rule budget exhausted")
	ErrRuleExists        = errors.New("policy rule already registered")
	ErrNameOwned         = errors.New("bus name already owned")
	ErrNameNotOwned      = errors.New("bus name has no active owner")
	ErrActivationPending = errors.New("bus name activation pending")
	ErrActivationDenied  = errors.New("activation denied by policy")
	ErrNotPending        = errors.New("bus name is not pending activation")
	ErrCallDenied        = errors.New("call denied by policy")
	ErrPendingBudget     = errors.New("pending call budget exhausted")
	ErrSameOwner         = errors.New("new owner equals current owner")
	ErrBadSnapshot       = errors.New("malformed name policy snapshot")
)

// ArbiterConfig carries the bounds on policy rules, pending calls and policy
// field lengths. Non-positive values mean no bound.
type ArbiterConfig struct {
	MaxRules        int
	MaxPendingCalls int
	MaxFieldLength  int
}

// NamePhase is the ownership phase of one bus name.
type NamePhase string

// Name ownership phases.
const (
	PhaseUnowned           NamePhase = "unowned"
	PhasePendingActivation NamePhase = "pending-activation"
	PhaseOwned             NamePhase = "owned"
)

// RuleClass is the policy class a rule belongs to.
type RuleClass string

// Policy rule classes.
const (
	ClassCall       RuleClass = "call"
	ClassEavesdrop  RuleClass = "eavesdrop"
	ClassActivation RuleClass = "activation"
)

// PolicyRule is one five-tuple rule of one policy class. An empty sender,
// interface, method or path is a wildcard; the receiver is always exact.
type PolicyRule struct {
	Sender    string
	Receiver  string
	Interface string
	Method    string
	Path      string
	Class     RuleClass
	Deny      bool
}

// NameOwnership is the current phase, owner and generation of one bus name.
type NameOwnership struct {
	Name       string
	Owner      string
	Phase      NamePhase
	Generation int
}

// Activation is a registered activation request that still needs confirmation.
type Activation struct {
	Name       string
	Credential string
	Generation int
}

// CallRequest is one call or eavesdrop request addressed to a bus name.
type CallRequest struct {
	Sender    string
	Receiver  string
	Interface string
	Method    string
	Path      string
	Class     RuleClass
}

// CallOutcome is one accepted call and the ownership snapshot it was decided
// against.
type CallOutcome struct {
	CallID     uint64
	Name       string
	Owner      string
	Generation int
}

// Delivery is one call handed to its owner.
type Delivery struct {
	CallID     uint64
	Name       string
	Owner      string
	Generation int
}

// ArbiterStats reports name, rule and call counters.
type ArbiterStats struct {
	Names        int
	OwnedNames   int
	PendingCalls int
	Delivered    uint64
	Rejected     uint64
	Invalidated  uint64
	Rules        int
}

// DbusNamePolicyArbiter owns bus name ownership generations, the five-tuple
// policy rule table and the pending call sequence.
type DbusNamePolicyArbiter struct {
	cfg ArbiterConfig
	mu  sync.Mutex
}

// NewDbusNamePolicyArbiter builds an empty arbiter with the given bounds.
func NewDbusNamePolicyArbiter(cfg ArbiterConfig) *DbusNamePolicyArbiter {
	return &DbusNamePolicyArbiter{cfg: cfg}
}

// Config returns the bounds the arbiter was built with.
func (a *DbusNamePolicyArbiter) Config() ArbiterConfig {
	return a.cfg
}

// AddRule registers one policy rule and returns its index.
func (a *DbusNamePolicyArbiter) AddRule(rule PolicyRule) (int, error) {
	return 0, errNotImplemented
}

// Rules returns a copy of the registered policy rules in registration order.
func (a *DbusNamePolicyArbiter) Rules() []PolicyRule {
	return nil
}

// Activate registers an activation request for an unowned bus name after
// adjudicating it against the activation rule class.
func (a *DbusNamePolicyArbiter) Activate(name, credential string) (Activation, error) {
	return Activation{}, errNotImplemented
}

// ConfirmActivation turns a pending activation into an owned name.
func (a *DbusNamePolicyArbiter) ConfirmActivation(name string) (NameOwnership, error) {
	return NameOwnership{}, errNotImplemented
}

// TransferName moves an owned name to a new owner and advances its generation.
func (a *DbusNamePolicyArbiter) TransferName(name, newOwner string) (NameOwnership, error) {
	return NameOwnership{}, errNotImplemented
}

// ReleaseName clears ownership of a name and reports how many pending calls
// were invalidated.
func (a *DbusNamePolicyArbiter) ReleaseName(name string) (int, error) {
	return 0, errNotImplemented
}

// LookupName returns the current ownership record of one name.
func (a *DbusNamePolicyArbiter) LookupName(name string) (NameOwnership, bool) {
	return NameOwnership{}, false
}

// RequestCall adjudicates one call or eavesdrop request.
func (a *DbusNamePolicyArbiter) RequestCall(req CallRequest) (CallOutcome, error) {
	return CallOutcome{}, errNotImplemented
}

// DeliverNext hands over the oldest still valid pending call.
func (a *DbusNamePolicyArbiter) DeliverNext() (Delivery, bool) {
	return Delivery{}, false
}

// Stats reports name, rule and call counters.
func (a *DbusNamePolicyArbiter) Stats() ArbiterStats {
	return ArbiterStats{}
}

// Snapshot exports rules, name ownership records, pending calls and counters.
func (a *DbusNamePolicyArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *DbusNamePolicyArbiter) Restore(data []byte) error {
	return errNotImplemented
}

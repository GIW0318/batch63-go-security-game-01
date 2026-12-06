package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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
	cfg         ArbiterConfig
	mu          sync.Mutex
	names       map[string]*nameState
	rules       []PolicyRule
	pending     []pendingCall
	nextID      uint64
	delivered   uint64
	rejected    uint64
	invalidated uint64
}

type nameState struct {
	Name       string
	Owner      string
	Phase      NamePhase
	Generation int
}

type pendingCall struct {
	CallID     uint64
	Name       string
	Owner      string
	Generation int
}

const snapshotMagic = "dbus-name-policy-arbiter/v1"

type snapshotFormat struct {
	Magic       string        `json:"magic"`
	Config      ArbiterConfig `json:"config"`
	Rules       []PolicyRule  `json:"rules"`
	Names       []nameState   `json:"names"`
	Pending     []pendingCall `json:"pending"`
	NextID      uint64        `json:"next_id"`
	Delivered   uint64        `json:"delivered"`
	Rejected    uint64        `json:"rejected"`
	Invalidated uint64        `json:"invalidated"`
}

// NewDbusNamePolicyArbiter builds an empty arbiter with the given bounds.
func NewDbusNamePolicyArbiter(cfg ArbiterConfig) *DbusNamePolicyArbiter {
	return &DbusNamePolicyArbiter{
		cfg:    cfg,
		names:  make(map[string]*nameState),
		nextID: 1,
	}
}

// Config returns the bounds the arbiter was built with.
func (a *DbusNamePolicyArbiter) Config() ArbiterConfig {
	return a.cfg
}

// AddRule registers one policy rule and returns its index.
func (a *DbusNamePolicyArbiter) AddRule(rule PolicyRule) (int, error) {
	if rule.Class != ClassCall && rule.Class != ClassEavesdrop && rule.Class != ClassActivation {
		return 0, ErrInvalidRequest
	}
	if rule.Receiver == "" {
		return 0, ErrInvalidRequest
	}
	if (rule.Class == ClassEavesdrop || rule.Class == ClassActivation) && rule.Sender == "" {
		return 0, ErrInvalidRequest
	}
	if a.fieldTooLong(rule.Sender) || a.fieldTooLong(rule.Receiver) ||
		a.fieldTooLong(rule.Interface) || a.fieldTooLong(rule.Method) || a.fieldTooLong(rule.Path) {
		return 0, ErrFieldTooLong
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.cfg.MaxRules > 0 && len(a.rules) >= a.cfg.MaxRules {
		return 0, ErrRuleBudget
	}
	for _, existing := range a.rules {
		if existing.Class == rule.Class &&
			existing.Deny == rule.Deny &&
			existing.Sender == rule.Sender &&
			existing.Receiver == rule.Receiver &&
			existing.Interface == rule.Interface &&
			existing.Method == rule.Method &&
			existing.Path == rule.Path {
			return 0, ErrRuleExists
		}
	}
	index := len(a.rules)
	a.rules = append(a.rules, rule)
	return index, nil
}

// Rules returns a copy of the registered policy rules in registration order.
func (a *DbusNamePolicyArbiter) Rules() []PolicyRule {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]PolicyRule(nil), a.rules...)
}

// Activate registers an activation request for an unowned bus name after
// adjudicating it against the activation rule class.
func (a *DbusNamePolicyArbiter) Activate(name, credential string) (Activation, error) {
	if name == "" || credential == "" {
		return Activation{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if state, ok := a.names[name]; ok {
		switch state.Phase {
		case PhaseOwned:
			return Activation{}, ErrNameOwned
		case PhasePendingActivation:
			return Activation{}, ErrActivationPending
		}
	}

	denied := false
	allowed := false
	for _, rule := range a.rules {
		if rule.Class != ClassActivation || !a.matchesActivation(rule, credential, name) {
			continue
		}
		if rule.Deny {
			denied = true
		} else {
			allowed = true
		}
	}
	if denied || !allowed {
		return Activation{}, ErrActivationDenied
	}

	state := &nameState{
		Name:       name,
		Owner:      credential,
		Phase:      PhasePendingActivation,
		Generation: 1,
	}
	a.names[name] = state
	return Activation{Name: name, Credential: credential, Generation: 1}, nil
}

// ConfirmActivation turns a pending activation into an owned name.
func (a *DbusNamePolicyArbiter) ConfirmActivation(name string) (NameOwnership, error) {
	if name == "" {
		return NameOwnership{}, ErrNotPending
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	state, ok := a.names[name]
	if !ok || state.Phase != PhasePendingActivation {
		return NameOwnership{}, ErrNotPending
	}
	state.Phase = PhaseOwned
	return NameOwnership{
		Name:       state.Name,
		Owner:      state.Owner,
		Phase:      state.Phase,
		Generation: state.Generation,
	}, nil
}

// TransferName moves an owned name to a new owner and advances its generation.
func (a *DbusNamePolicyArbiter) TransferName(name, newOwner string) (NameOwnership, error) {
	if name == "" || newOwner == "" {
		return NameOwnership{}, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	state, ok := a.names[name]
	if !ok || state.Phase != PhaseOwned {
		return NameOwnership{}, ErrNameNotOwned
	}
	if state.Owner == newOwner {
		return NameOwnership{}, ErrSameOwner
	}

	state.Generation++
	state.Owner = newOwner
	a.invalidateLocked(name)

	return NameOwnership{
		Name:       state.Name,
		Owner:      state.Owner,
		Phase:      state.Phase,
		Generation: state.Generation,
	}, nil
}

// ReleaseName clears ownership of a name and reports how many pending calls
// were invalidated.
func (a *DbusNamePolicyArbiter) ReleaseName(name string) (int, error) {
	if name == "" {
		return 0, ErrNameNotOwned
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	state, ok := a.names[name]
	if !ok || state.Phase == PhaseUnowned {
		return 0, ErrNameNotOwned
	}

	invalidated := a.invalidateLocked(name)
	state.Phase = PhaseUnowned
	state.Owner = ""
	state.Generation = 0
	return invalidated, nil
}

// LookupName returns the current ownership record of one name.
func (a *DbusNamePolicyArbiter) LookupName(name string) (NameOwnership, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state, ok := a.names[name]
	if !ok {
		return NameOwnership{}, false
	}
	return NameOwnership{
		Name:       state.Name,
		Owner:      state.Owner,
		Phase:      state.Phase,
		Generation: state.Generation,
	}, true
}

// RequestCall adjudicates one call or eavesdrop request.
func (a *DbusNamePolicyArbiter) RequestCall(req CallRequest) (CallOutcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if req.Sender == "" || req.Receiver == "" || req.Interface == "" ||
		req.Method == "" || req.Path == "" {
		a.rejected++
		return CallOutcome{}, ErrInvalidRequest
	}
	if req.Class != ClassCall && req.Class != ClassEavesdrop {
		a.rejected++
		return CallOutcome{}, ErrInvalidRequest
	}

	state, ok := a.names[req.Receiver]
	if !ok || state.Phase != PhaseOwned {
		a.rejected++
		return CallOutcome{}, ErrNameNotOwned
	}

	if a.cfg.MaxFieldLength > 0 &&
		(len(req.Sender) > a.cfg.MaxFieldLength || len(req.Receiver) > a.cfg.MaxFieldLength ||
			len(req.Interface) > a.cfg.MaxFieldLength || len(req.Method) > a.cfg.MaxFieldLength ||
			len(req.Path) > a.cfg.MaxFieldLength) {
		a.rejected++
		return CallOutcome{}, ErrFieldTooLong
	}

	if a.cfg.MaxPendingCalls > 0 && a.pendingCountLocked(req.Receiver) >= a.cfg.MaxPendingCalls {
		a.rejected++
		return CallOutcome{}, ErrPendingBudget
	}

	denied := false
	allowed := false
	for _, rule := range a.rules {
		if rule.Class != req.Class || !a.matches(rule, req.Sender, req.Receiver) {
			continue
		}
		if rule.Deny {
			denied = true
		} else {
			allowed = true
		}
	}
	if denied || !allowed {
		a.rejected++
		return CallOutcome{}, ErrCallDenied
	}

	call := pendingCall{
		CallID:     a.nextID,
		Name:       state.Name,
		Owner:      state.Owner,
		Generation: state.Generation,
	}
	a.nextID++
	a.pending = append(a.pending, call)

	return CallOutcome{
		CallID:     call.CallID,
		Name:       call.Name,
		Owner:      call.Owner,
		Generation: call.Generation,
	}, nil
}

// DeliverNext hands over the oldest still valid pending call.
func (a *DbusNamePolicyArbiter) DeliverNext() (Delivery, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	for len(a.pending) > 0 {
		call := a.pending[0]
		a.pending = a.pending[1:]

		state, ok := a.names[call.Name]
		if !ok || state.Generation != call.Generation {
			a.invalidated++
			continue
		}
		a.delivered++
		return Delivery{
			CallID:     call.CallID,
			Name:       call.Name,
			Owner:      call.Owner,
			Generation: call.Generation,
		}, true
	}
	return Delivery{}, false
}

// Stats reports name, rule and call counters.
func (a *DbusNamePolicyArbiter) Stats() ArbiterStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := ArbiterStats{
		Names:        len(a.names),
		PendingCalls: len(a.pending),
		Delivered:    a.delivered,
		Rejected:     a.rejected,
		Invalidated:  a.invalidated,
		Rules:        len(a.rules),
	}
	for _, state := range a.names {
		if state.Phase == PhaseOwned {
			stats.OwnedNames++
		}
	}
	return stats
}

// Snapshot exports rules, name ownership records, pending calls and counters.
func (a *DbusNamePolicyArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	names := make([]nameState, 0, len(a.names))
	keys := make([]string, 0, len(a.names))
	for key := range a.names {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		names = append(names, *a.names[key])
	}

	snapshot := snapshotFormat{
		Magic:       snapshotMagic,
		Config:      a.cfg,
		Rules:       append([]PolicyRule(nil), a.rules...),
		Names:       names,
		Pending:     append([]pendingCall(nil), a.pending...),
		NextID:      a.nextID,
		Delivered:   a.delivered,
		Rejected:    a.rejected,
		Invalidated: a.invalidated,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *DbusNamePolicyArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFormat
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Magic != snapshotMagic {
		return ErrBadSnapshot
	}

	names := make(map[string]*nameState, len(snapshot.Names))
	for index := range snapshot.Names {
		state := snapshot.Names[index]
		names[state.Name] = &state
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = snapshot.Config
	a.rules = append([]PolicyRule(nil), snapshot.Rules...)
	a.names = names
	a.pending = append([]pendingCall(nil), snapshot.Pending...)
	a.nextID = snapshot.NextID
	a.delivered = snapshot.Delivered
	a.rejected = snapshot.Rejected
	a.invalidated = snapshot.Invalidated
	return nil
}

func (a *DbusNamePolicyArbiter) fieldTooLong(value string) bool {
	return a.cfg.MaxFieldLength > 0 && len(value) > a.cfg.MaxFieldLength
}

func (a *DbusNamePolicyArbiter) matches(rule PolicyRule, sender, receiver string) bool {
	if rule.Receiver != receiver {
		return false
	}
	if rule.Sender != "" && rule.Sender != sender {
		return false
	}
	return true
}

func (a *DbusNamePolicyArbiter) matchesActivation(rule PolicyRule, _ string, name string) bool {
	return rule.Receiver == name
}

func (a *DbusNamePolicyArbiter) pendingCountLocked(name string) int {
	count := 0
	for _, call := range a.pending {
		if call.Name == name {
			count++
		}
	}
	return count
}

func (a *DbusNamePolicyArbiter) invalidateLocked(name string) int {
	kept := a.pending[:0]
	invalidated := 0
	for _, call := range a.pending {
		if call.Name == name {
			invalidated++
			continue
		}
		kept = append(kept, call)
	}
	a.pending = kept
	a.invalidated += uint64(invalidated)
	return invalidated
}

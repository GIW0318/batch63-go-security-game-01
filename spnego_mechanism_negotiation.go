package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors reported while starting and advancing one mechanism negotiation.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrAlreadyStarted     = errors.New("negotiation already started")
	ErrNotStarted         = errors.New("negotiation not started")
	ErrRoundOutOfOrder    = errors.New("negotiation round is out of order")
	ErrMechanismWidened   = errors.New("token adds a mechanism outside the initial set")
	ErrNoCommonMechanism  = errors.New("no common mechanism remains")
	ErrMechanismsEmpty    = errors.New("token carries no mechanism")
	ErrContradictoryFlags = errors.New("token carries both complete and continue flags")
	ErrOptimisticExcluded = errors.New("optimistic token submitted after its mechanism was excluded")
	ErrOptimisticInvalid  = errors.New("optimistic token does not name the preferred mechanism")
	ErrAmbiguousCommit    = errors.New("commit token does not identify a single mechanism")
	ErrMechanismReplaced  = errors.New("selected mechanism was replaced in a later round")
	ErrAlreadyComplete    = errors.New("negotiation already complete")
	ErrRoundBudget        = errors.New("negotiation round budget exhausted")
	ErrBadSnapshot        = errors.New("malformed negotiation snapshot")
)

// NegotiationConfig carries the bound on negotiation rounds.
type NegotiationConfig struct {
	MaxRounds int
}

// NegotiationToken is one negotiation token exchanged with the peer. Complete
// marks a commit, Continue marks a request for another round and Selected names
// the mechanism the peer believes was chosen.
type NegotiationToken struct {
	Round      int
	Mechanisms []string
	Optimistic string
	Selected   string
	Complete   bool
	Continue   bool
}

// NegotiationStats reports the current negotiation counters.
type NegotiationStats struct {
	Rounds   int
	Tokens   int
	Narrowed int
	Rejected int
	Selected string
	Done     bool
}

// SpnegoMechanismNegotiation owns the ordered candidate set, the optimistic
// token, the selected mechanism and the round counter.
type SpnegoMechanismNegotiation struct {
	cfg NegotiationConfig
	mu  sync.Mutex

	started     bool
	preferred   string
	initial     []string
	initialSet  map[string]struct{}
	candidates  []string
	selected    string
	hasSelected bool
	round       int
	done        bool
	lastToken   NegotiationToken
	hasLast     bool

	rounds   int
	tokens   int
	narrowed int
	rejected int
}

const (
	negotiationSnapshotMagic   = "spnego-mechanism-negotiation"
	negotiationSnapshotVersion = 1
)

type negotiationSnapshot struct {
	Magic        string            `json:"magic"`
	Version      int               `json:"version"`
	Config       NegotiationConfig `json:"config"`
	Started      bool              `json:"started"`
	Preferred    string            `json:"preferred"`
	Initial      []string          `json:"initial"`
	Candidates   []string          `json:"candidates"`
	Selected     string            `json:"selected"`
	HasSelected  bool              `json:"has_selected"`
	Round        int               `json:"round"`
	Done         bool              `json:"done"`
	LastToken    NegotiationToken  `json:"last_token"`
	HasLastToken bool              `json:"has_last_token"`
	Rounds       int               `json:"rounds"`
	Tokens       int               `json:"tokens"`
	Narrowed     int               `json:"narrowed"`
	Rejected     int               `json:"rejected"`
}

// NewSpnegoMechanismNegotiation builds an idle negotiation with the given
// round bound.
func NewSpnegoMechanismNegotiation(cfg NegotiationConfig) *SpnegoMechanismNegotiation {
	return &SpnegoMechanismNegotiation{cfg: cfg}
}

// Config returns the round bound the negotiation was built with.
func (n *SpnegoMechanismNegotiation) Config() NegotiationConfig {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg
}

// Start records the preferred mechanism and the ordered candidate set and
// returns the first token.
func (n *SpnegoMechanismNegotiation) Start(preferred string, candidates []string) (NegotiationToken, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.started {
		return NegotiationToken{}, ErrAlreadyStarted
	}
	if strings.TrimSpace(preferred) == "" || len(candidates) == 0 {
		return NegotiationToken{}, ErrInvalidRequest
	}

	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate) == "" {
			return NegotiationToken{}, ErrInvalidRequest
		}
		if _, exists := seen[candidate]; exists {
			return NegotiationToken{}, ErrInvalidRequest
		}
		seen[candidate] = struct{}{}
	}
	if _, exists := seen[preferred]; !exists {
		return NegotiationToken{}, ErrInvalidRequest
	}

	normalized := make([]string, 0, len(candidates))
	normalized = append(normalized, preferred)
	for _, candidate := range candidates {
		if candidate != preferred {
			normalized = append(normalized, candidate)
		}
	}

	initialSet := make(map[string]struct{}, len(normalized))
	for _, mechanism := range normalized {
		initialSet[mechanism] = struct{}{}
	}

	initialToken := NegotiationToken{
		Round:      1,
		Mechanisms: cloneStrings(normalized),
		Optimistic: preferred,
		Continue:   true,
	}

	n.started = true
	n.preferred = preferred
	n.initial = cloneStrings(normalized)
	n.initialSet = initialSet
	n.candidates = cloneStrings(normalized)
	n.selected = ""
	n.hasSelected = false
	n.round = 1
	n.done = false
	n.lastToken = cloneToken(initialToken)
	n.hasLast = true
	n.rounds = 0
	n.tokens = 0
	n.narrowed = 0
	n.rejected = 0

	return cloneToken(initialToken), nil
}

// Accept consumes one peer token and returns the next local token.
func (n *SpnegoMechanismNegotiation) Accept(peer NegotiationToken) (NegotiationToken, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	reject := func(err error) (NegotiationToken, error) {
		n.rejected++
		return NegotiationToken{}, err
	}

	if !n.started {
		return reject(ErrNotStarted)
	}
	if n.done {
		return reject(ErrAlreadyComplete)
	}
	if peer.Round != n.round {
		return reject(ErrRoundOutOfOrder)
	}
	if n.cfg.MaxRounds <= 0 || n.round >= n.cfg.MaxRounds {
		return reject(ErrRoundBudget)
	}
	if peer.Complete && peer.Continue {
		return reject(ErrContradictoryFlags)
	}
	if len(peer.Mechanisms) == 0 {
		return reject(ErrMechanismsEmpty)
	}

	for _, mechanism := range peer.Mechanisms {
		if _, ok := n.initialSet[mechanism]; !ok {
			return reject(ErrMechanismWidened)
		}
	}

	narrowedCandidates := intersect(n.candidates, peer.Mechanisms)
	if len(narrowedCandidates) == 0 {
		return reject(ErrNoCommonMechanism)
	}

	optimisticValid := false
	if peer.Optimistic != "" {
		if peer.Optimistic != n.preferred {
			return reject(ErrOptimisticInvalid)
		}
		if !containsString(narrowedCandidates, peer.Optimistic) {
			return reject(ErrOptimisticExcluded)
		}
		optimisticValid = true
	}

	nextSelected := n.selected
	hasNextSelected := n.hasSelected

	if peer.Selected != "" && !containsString(narrowedCandidates, peer.Selected) {
		if peer.Complete {
			return reject(ErrAmbiguousCommit)
		}
		return reject(ErrMechanismReplaced)
	}

	if n.hasSelected {
		if peer.Selected != "" && peer.Selected != n.selected {
			return reject(ErrMechanismReplaced)
		}
		if optimisticValid && n.preferred != n.selected {
			return reject(ErrMechanismReplaced)
		}
		if !containsString(narrowedCandidates, n.selected) {
			return reject(ErrMechanismReplaced)
		}
	} else if peer.Selected != "" {
		nextSelected = peer.Selected
		hasNextSelected = true
	}

	if optimisticValid {
		nextSelected = n.preferred
		hasNextSelected = true
	}

	completeNow := optimisticValid
	if peer.Complete {
		switch {
		case hasNextSelected:
			completeNow = true
		case len(narrowedCandidates) == 1:
			nextSelected = narrowedCandidates[0]
			hasNextSelected = true
			completeNow = true
		default:
			return reject(ErrAmbiguousCommit)
		}
	}

	finalCandidates := narrowedCandidates
	if completeNow {
		finalCandidates = []string{nextSelected}
	}

	nextRound := n.round + 1
	nextToken := NegotiationToken{
		Round:      nextRound,
		Mechanisms: cloneStrings(finalCandidates),
	}
	if completeNow {
		nextToken.Complete = true
		nextToken.Selected = nextSelected
	} else {
		nextToken.Continue = true
		if hasNextSelected {
			nextToken.Selected = nextSelected
		}
		if containsString(finalCandidates, n.preferred) {
			nextToken.Optimistic = n.preferred
		}
	}

	oldCandidateCount := len(n.candidates)
	n.candidates = cloneStrings(finalCandidates)
	n.selected = nextSelected
	n.hasSelected = hasNextSelected
	n.round = nextRound
	n.done = completeNow
	n.lastToken = cloneToken(nextToken)
	n.hasLast = true

	n.rounds++
	n.tokens++
	if len(finalCandidates) < oldCandidateCount {
		n.narrowed++
	}

	return cloneToken(nextToken), nil
}

// Candidates returns the remaining candidate mechanisms in order.
func (n *SpnegoMechanismNegotiation) Candidates() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return cloneStrings(n.candidates)
}

// Selected returns the selected mechanism once one has been fixed.
func (n *SpnegoMechanismNegotiation) Selected() (string, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.selected, n.hasSelected
}

// Round returns the current negotiation round.
func (n *SpnegoMechanismNegotiation) Round() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.round
}

// Done reports whether the negotiation has completed.
func (n *SpnegoMechanismNegotiation) Done() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.done
}

// LastToken returns the most recent token produced by the local side.
func (n *SpnegoMechanismNegotiation) LastToken() (NegotiationToken, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.hasLast {
		return NegotiationToken{}, false
	}
	return cloneToken(n.lastToken), true
}

// Stats reports rounds, accepted tokens, narrowing steps, rejections and the
// selected mechanism.
func (n *SpnegoMechanismNegotiation) Stats() NegotiationStats {
	n.mu.Lock()
	defer n.mu.Unlock()
	return NegotiationStats{
		Rounds:   n.rounds,
		Tokens:   n.tokens,
		Narrowed: n.narrowed,
		Rejected: n.rejected,
		Selected: n.selected,
		Done:     n.done,
	}
}

// Snapshot exports the candidate set, the preferred mechanism, the selection,
// the round and the last token.
func (n *SpnegoMechanismNegotiation) Snapshot() ([]byte, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	snapshot := negotiationSnapshot{
		Magic:        negotiationSnapshotMagic,
		Version:      negotiationSnapshotVersion,
		Config:       n.cfg,
		Started:      n.started,
		Preferred:    n.preferred,
		Initial:      cloneStrings(n.initial),
		Candidates:   cloneStrings(n.candidates),
		Selected:     n.selected,
		HasSelected:  n.hasSelected,
		Round:        n.round,
		Done:         n.done,
		LastToken:    cloneToken(n.lastToken),
		HasLastToken: n.hasLast,
		Rounds:       n.rounds,
		Tokens:       n.tokens,
		Narrowed:     n.narrowed,
		Rejected:     n.rejected,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole negotiation state from a snapshot.
func (n *SpnegoMechanismNegotiation) Restore(data []byte) error {
	var snapshot negotiationSnapshot
	if err := decodeNegotiationSnapshot(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateNegotiationSnapshot(snapshot); err != nil {
		return ErrBadSnapshot
	}

	initialSet := make(map[string]struct{}, len(snapshot.Initial))
	for _, mechanism := range snapshot.Initial {
		initialSet[mechanism] = struct{}{}
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	n.cfg = snapshot.Config
	n.started = snapshot.Started
	n.preferred = snapshot.Preferred
	n.initial = cloneStrings(snapshot.Initial)
	n.initialSet = initialSet
	n.candidates = cloneStrings(snapshot.Candidates)
	n.selected = snapshot.Selected
	n.hasSelected = snapshot.HasSelected
	n.round = snapshot.Round
	n.done = snapshot.Done
	n.lastToken = cloneToken(snapshot.LastToken)
	n.hasLast = snapshot.HasLastToken
	n.rounds = snapshot.Rounds
	n.tokens = snapshot.Tokens
	n.narrowed = snapshot.Narrowed
	n.rejected = snapshot.Rejected
	return nil
}

func decodeNegotiationSnapshot(data []byte, snapshot *negotiationSnapshot) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	required := []string{
		"magic", "version", "config", "started", "preferred", "initial",
		"candidates", "selected", "has_selected", "round", "done",
		"last_token", "has_last_token", "rounds", "tokens", "narrowed", "rejected",
	}
	for _, field := range required {
		if _, ok := fields[field]; !ok {
			return ErrBadSnapshot
		}
	}
	if err := json.Unmarshal(data, snapshot); err != nil {
		return err
	}
	if snapshot.Magic != negotiationSnapshotMagic || snapshot.Version != negotiationSnapshotVersion {
		return ErrBadSnapshot
	}
	return nil
}

func validateNegotiationSnapshot(snapshot negotiationSnapshot) error {
	if snapshot.Rounds < 0 || snapshot.Tokens < 0 || snapshot.Narrowed < 0 || snapshot.Rejected < 0 {
		return ErrBadSnapshot
	}

	if !snapshot.Started {
		if snapshot.Round != 0 || snapshot.Done || snapshot.HasSelected || snapshot.Selected != "" ||
			snapshot.Preferred != "" || len(snapshot.Initial) != 0 || len(snapshot.Candidates) != 0 ||
			snapshot.HasLastToken {
			return ErrBadSnapshot
		}
		return nil
	}

	if snapshot.Round < 1 || strings.TrimSpace(snapshot.Preferred) == "" || len(snapshot.Initial) == 0 ||
		len(snapshot.Candidates) == 0 || snapshot.Initial[0] != snapshot.Preferred {
		return ErrBadSnapshot
	}
	if !validUniqueStrings(snapshot.Initial) || !validUniqueStrings(snapshot.Candidates) {
		return ErrBadSnapshot
	}
	if !containsString(snapshot.Initial, snapshot.Preferred) {
		return ErrBadSnapshot
	}
	if !orderedSubset(snapshot.Initial, snapshot.Candidates) {
		return ErrBadSnapshot
	}

	if snapshot.HasSelected {
		if snapshot.Selected == "" || !containsString(snapshot.Candidates, snapshot.Selected) {
			return ErrBadSnapshot
		}
	} else if snapshot.Selected != "" {
		return ErrBadSnapshot
	}
	if snapshot.Done && !snapshot.HasSelected {
		return ErrBadSnapshot
	}
	if !snapshot.HasLastToken {
		return ErrBadSnapshot
	}
	if snapshot.LastToken.Round != snapshot.Round || snapshot.LastToken.Complete == snapshot.LastToken.Continue {
		return ErrBadSnapshot
	}
	if len(snapshot.LastToken.Mechanisms) == 0 ||
		!validUniqueStrings(snapshot.LastToken.Mechanisms) ||
		!orderedSubset(snapshot.Initial, snapshot.LastToken.Mechanisms) {
		return ErrBadSnapshot
	}
	if snapshot.LastToken.Optimistic != "" && !containsString(snapshot.Initial, snapshot.LastToken.Optimistic) {
		return ErrBadSnapshot
	}
	if snapshot.LastToken.Selected != "" && !containsString(snapshot.Initial, snapshot.LastToken.Selected) {
		return ErrBadSnapshot
	}
	if snapshot.Done {
		if !snapshot.LastToken.Complete || snapshot.LastToken.Selected != snapshot.Selected {
			return ErrBadSnapshot
		}
	} else if snapshot.LastToken.Complete {
		return ErrBadSnapshot
	}
	return nil
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneToken(token NegotiationToken) NegotiationToken {
	token.Mechanisms = cloneStrings(token.Mechanisms)
	return token
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func intersect(current, peer []string) []string {
	peerSet := make(map[string]struct{}, len(peer))
	for _, mechanism := range peer {
		peerSet[mechanism] = struct{}{}
	}
	result := make([]string, 0, len(current))
	for _, mechanism := range current {
		if _, ok := peerSet[mechanism]; ok {
			result = append(result, mechanism)
		}
	}
	return result
}

func validUniqueStrings(values []string) bool {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
		if _, ok := seen[value]; ok {
			return false
		}
		seen[value] = struct{}{}
	}
	return true
}

func orderedSubset(parent, child []string) bool {
	position := make(map[string]int, len(parent))
	for index, value := range parent {
		position[value] = index
	}
	previous := -1
	for _, value := range child {
		index, ok := position[value]
		if !ok || index <= previous {
			return false
		}
		previous = index
	}
	return true
}

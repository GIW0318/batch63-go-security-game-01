package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
}

// NewSpnegoMechanismNegotiation builds an idle negotiation with the given
// round bound.
func NewSpnegoMechanismNegotiation(cfg NegotiationConfig) *SpnegoMechanismNegotiation {
	return &SpnegoMechanismNegotiation{cfg: cfg}
}

// Config returns the round bound the negotiation was built with.
func (n *SpnegoMechanismNegotiation) Config() NegotiationConfig {
	return n.cfg
}

// Start records the preferred mechanism and the ordered candidate set and
// returns the first token.
func (n *SpnegoMechanismNegotiation) Start(preferred string, candidates []string) (NegotiationToken, error) {
	return NegotiationToken{}, errNotImplemented
}

// Accept consumes one peer token and returns the next local token.
func (n *SpnegoMechanismNegotiation) Accept(peer NegotiationToken) (NegotiationToken, error) {
	return NegotiationToken{}, errNotImplemented
}

// Candidates returns the remaining candidate mechanisms in order.
func (n *SpnegoMechanismNegotiation) Candidates() []string {
	return nil
}

// Selected returns the selected mechanism once one has been fixed.
func (n *SpnegoMechanismNegotiation) Selected() (string, bool) {
	return "", false
}

// Round returns the current negotiation round.
func (n *SpnegoMechanismNegotiation) Round() int {
	return 0
}

// Done reports whether the negotiation has completed.
func (n *SpnegoMechanismNegotiation) Done() bool {
	return false
}

// LastToken returns the most recent token produced by the local side.
func (n *SpnegoMechanismNegotiation) LastToken() (NegotiationToken, bool) {
	return NegotiationToken{}, false
}

// Stats reports rounds, accepted tokens, narrowing steps, rejections and the
// selected mechanism.
func (n *SpnegoMechanismNegotiation) Stats() NegotiationStats {
	return NegotiationStats{}
}

// Snapshot exports the candidate set, the preferred mechanism, the selection,
// the round and the last token.
func (n *SpnegoMechanismNegotiation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole negotiation state from a snapshot.
func (n *SpnegoMechanismNegotiation) Restore(data []byte) error {
	return errNotImplemented
}

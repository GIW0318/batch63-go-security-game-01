package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering players and settling late substitutions.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrPlayerExists     = errors.New("player already registered")
	ErrPlayerNotFound   = errors.New("player not found")
	ErrBenchFull        = errors.New("bench budget exceeded")
	ErrRoundActive      = errors.New("round already active")
	ErrNotInWindow      = errors.New("substitution window is not open")
	ErrInvalidRound     = errors.New("invalid round transition")
	ErrTeamMismatch     = errors.New("players belong to different teams")
	ErrPlayerNotOnField = errors.New("player is not on the field")
	ErrPlayerNotOnBench = errors.New("player is not on the bench")
	ErrSubstituteUsed   = errors.New("substitute already entered this match")
	ErrQuotaExhausted   = errors.New("substitution quota exhausted")
	ErrRoundEntryBudget = errors.New("round entry budget exhausted")
	ErrBadSnapshot      = errors.New("malformed substitution snapshot")
)

// SubstitutionConfig carries the bounds of one match.
type SubstitutionConfig struct {
	MaxSubstitutionsPerMatch int
	MaxBenchSize             int
	MaxEntriesPerRound       int
	MaxRounds                int
}

// PlayerState is the current seat and record of one player.
type PlayerState struct {
	PlayerID  string
	TeamID    string
	Role      string
	OnField   bool
	Bench     bool
	SubbedIn  bool
	SubbedOut bool
	Streak    int
}

// SubstitutionRequest asks for one substitution at a round boundary.
type SubstitutionRequest struct {
	RequestID   string
	TeamID      string
	OutPlayerID string
	InPlayerID  string
	Frame       int
}

// SubstitutionResult is the settled outcome of one substitution.
type SubstitutionResult struct {
	RequestID         string
	TeamID            string
	OutPlayerID       string
	InPlayerID        string
	Round             int
	Frame             int
	TeamScore         int
	OutgoingStreak    int
	IncomingStreak    int
	SubstitutionsLeft int
}

// WindowOutcome reports the settled and rejected requests of one window.
type WindowOutcome struct {
	Frame    int
	Results  []SubstitutionResult
	Rejected []string
}

// SubstitutionStats reports player and substitution counters.
type SubstitutionStats struct {
	Starters      int
	Substitutes   int
	OnField       int
	Substitutions int
	Round         int
	RoundActive   bool
	WindowOpen    bool
}

// LateSubstitutionArbiter owns the roster, seats, quotas, round boundary and
// settled substitutions of one match.
type LateSubstitutionArbiter struct {
	cfg     SubstitutionConfig
	mu      sync.Mutex
	players map[string]PlayerState
	scores  map[string]int
	quota   map[string]int
	bench   map[string]int
	entries map[string]int
	results map[string]SubstitutionResult
	round   int
	frame   int
	active  bool
	window  bool
}

// NewLateSubstitutionArbiter builds an empty arbiter with the given bounds.
func NewLateSubstitutionArbiter(cfg SubstitutionConfig) *LateSubstitutionArbiter {
	return &LateSubstitutionArbiter{
		cfg:     cfg,
		players: make(map[string]PlayerState),
		scores:  make(map[string]int),
		quota:   make(map[string]int),
		bench:   make(map[string]int),
		entries: make(map[string]int),
		results: make(map[string]SubstitutionResult),
	}
}

// Config returns the bounds the arbiter was built with.
func (a *LateSubstitutionArbiter) Config() SubstitutionConfig {
	return a.cfg
}

// RegisterStarter puts one starter on the field of a team.
func (a *LateSubstitutionArbiter) RegisterStarter(playerID, teamID string, streak int) error {
	return errNotImplemented
}

// RegisterSubstitute puts one substitute on the bench of a team.
func (a *LateSubstitutionArbiter) RegisterSubstitute(playerID, teamID string, streak int) error {
	return errNotImplemented
}

// StartRound opens the next round at the given frame.
func (a *LateSubstitutionArbiter) StartRound(round, frame int) error {
	return errNotImplemented
}

// FinishRound closes the active round at the given frame and opens the
// substitution window.
func (a *LateSubstitutionArbiter) FinishRound(round, frame int) error {
	return errNotImplemented
}

// Round returns the current round number.
func (a *LateSubstitutionArbiter) Round() int {
	return 0
}

// SubmitSubstitution settles one substitution request.
func (a *LateSubstitutionArbiter) SubmitSubstitution(req SubstitutionRequest) (SubstitutionResult, error) {
	return SubstitutionResult{}, errNotImplemented
}

// SubmitWindow settles a batch of substitution requests ordered by frame and
// request ID.
func (a *LateSubstitutionArbiter) SubmitWindow(reqs []SubstitutionRequest) (WindowOutcome, error) {
	return WindowOutcome{}, errNotImplemented
}

// Player returns the current state of one player.
func (a *LateSubstitutionArbiter) Player(playerID string) (PlayerState, bool) {
	return PlayerState{}, false
}

// SetTeamScore sets the score carried by one team.
func (a *LateSubstitutionArbiter) SetTeamScore(teamID string, score int) error {
	return errNotImplemented
}

// TeamScore returns the score carried by one team.
func (a *LateSubstitutionArbiter) TeamScore(teamID string) (int, error) {
	return 0, errNotImplemented
}

// Quota returns the substitutions left for one team.
func (a *LateSubstitutionArbiter) Quota(teamID string) (int, error) {
	return 0, errNotImplemented
}

// Stats reports roster, substitution and round counters.
func (a *LateSubstitutionArbiter) Stats() SubstitutionStats {
	return SubstitutionStats{}
}

// Snapshot exports seats, quotas, rounds, scores and settled requests.
func (a *LateSubstitutionArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *LateSubstitutionArbiter) Restore(data []byte) error {
	return errNotImplemented
}

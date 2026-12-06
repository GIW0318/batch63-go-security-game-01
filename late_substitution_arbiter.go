package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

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
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RegisterStarter puts one starter on the field of a team.
func (a *LateSubstitutionArbiter) RegisterStarter(playerID, teamID string, streak int) error {
	if strings.TrimSpace(playerID) == "" || strings.TrimSpace(teamID) == "" || streak < 0 {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.players[playerID]; exists {
		return ErrPlayerExists
	}
	a.ensureTeamLocked(teamID)
	a.players[playerID] = PlayerState{
		PlayerID: playerID,
		TeamID:   teamID,
		Role:     "starter",
		OnField:  true,
		Streak:   streak,
	}
	return nil
}

// RegisterSubstitute puts one substitute on the bench of a team.
func (a *LateSubstitutionArbiter) RegisterSubstitute(playerID, teamID string, streak int) error {
	if strings.TrimSpace(playerID) == "" || strings.TrimSpace(teamID) == "" || streak < 0 {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.players[playerID]; exists {
		return ErrPlayerExists
	}
	a.ensureTeamLocked(teamID)
	if a.bench[teamID] >= a.cfg.MaxBenchSize {
		return ErrBenchFull
	}
	a.players[playerID] = PlayerState{
		PlayerID: playerID,
		TeamID:   teamID,
		Role:     "substitute",
		Bench:    true,
		Streak:   streak,
	}
	a.bench[teamID]++
	return nil
}

// StartRound opens the next round at the given frame.
func (a *LateSubstitutionArbiter) StartRound(round, frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.active {
		return ErrRoundActive
	}
	if round != a.round+1 || round < 1 || round > a.cfg.MaxRounds {
		return ErrInvalidRound
	}

	a.round = round
	a.active = true
	a.window = false
	a.entries = make(map[string]int)
	return nil
}

// FinishRound closes the active round at the given frame and opens the
// substitution window.
func (a *LateSubstitutionArbiter) FinishRound(round, frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.active || round != a.round {
		return ErrInvalidRound
	}

	a.active = false
	a.window = true
	a.frame = frame
	return nil
}

// Round returns the current round number.
func (a *LateSubstitutionArbiter) Round() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.round
}

// SubmitSubstitution settles one substitution request.
func (a *LateSubstitutionArbiter) SubmitSubstitution(req SubstitutionRequest) (SubstitutionResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.submitSubstitutionLocked(req)
}

// SubmitWindow settles a batch of substitution requests ordered by frame and
// request ID.
func (a *LateSubstitutionArbiter) SubmitWindow(reqs []SubstitutionRequest) (WindowOutcome, error) {
	ordered := append([]SubstitutionRequest(nil), reqs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Frame != ordered[j].Frame {
			return ordered[i].Frame < ordered[j].Frame
		}
		return ordered[i].RequestID < ordered[j].RequestID
	})

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.active || !a.window {
		return WindowOutcome{}, ErrNotInWindow
	}

	outcome := WindowOutcome{Frame: a.frame}
	for _, req := range ordered {
		result, err := a.submitSubstitutionLocked(req)
		if err != nil {
			outcome.Rejected = append(outcome.Rejected, req.RequestID)
			continue
		}
		outcome.Results = append(outcome.Results, result)
	}
	return outcome, nil
}

// Player returns the current state of one player.
func (a *LateSubstitutionArbiter) Player(playerID string) (PlayerState, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	player, ok := a.players[playerID]
	return player, ok
}

// SetTeamScore sets the score carried by one team.
func (a *LateSubstitutionArbiter) SetTeamScore(teamID string, score int) error {
	if strings.TrimSpace(teamID) == "" || score < 0 {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.quota[teamID]; !ok {
		return ErrPlayerNotFound
	}
	a.scores[teamID] = score
	return nil
}

// TeamScore returns the score carried by one team.
func (a *LateSubstitutionArbiter) TeamScore(teamID string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.quota[teamID]; !ok {
		return 0, ErrPlayerNotFound
	}
	return a.scores[teamID], nil
}

// Quota returns the substitutions left for one team.
func (a *LateSubstitutionArbiter) Quota(teamID string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	left, ok := a.quota[teamID]
	if !ok {
		return 0, ErrPlayerNotFound
	}
	return left, nil
}

// Stats reports roster, substitution and round counters.
func (a *LateSubstitutionArbiter) Stats() SubstitutionStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := SubstitutionStats{
		Substitutions: len(a.results),
		Round:         a.round,
		RoundActive:   a.active,
		WindowOpen:    a.window,
	}
	for _, player := range a.players {
		switch player.Role {
		case "starter":
			stats.Starters++
		case "substitute":
			stats.Substitutes++
		}
		if player.OnField {
			stats.OnField++
		}
	}
	return stats
}

// Snapshot exports seats, quotas, rounds, scores and settled requests.
func (a *LateSubstitutionArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := arbiterSnapshot{
		Magic:   snapshotMagic,
		Config:  a.cfg,
		Players: a.players,
		Scores:  a.scores,
		Quota:   a.quota,
		Bench:   a.bench,
		Entries: a.entries,
		Results: a.results,
		Round:   a.round,
		Frame:   a.frame,
		Active:  a.active,
		Window:  a.window,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *LateSubstitutionArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot arbiterSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snapshot.Config
	a.players = snapshot.Players
	a.scores = snapshot.Scores
	a.quota = snapshot.Quota
	a.bench = snapshot.Bench
	a.entries = snapshot.Entries
	a.results = snapshot.Results
	a.round = snapshot.Round
	a.frame = snapshot.Frame
	a.active = snapshot.Active
	a.window = snapshot.Window
	return nil
}

const snapshotMagic = "gsb/late-substitution-arbiter/v1"

type arbiterSnapshot struct {
	Magic   string                        `json:"magic"`
	Config  SubstitutionConfig            `json:"config"`
	Players map[string]PlayerState        `json:"players"`
	Scores  map[string]int                `json:"scores"`
	Quota   map[string]int                `json:"quota"`
	Bench   map[string]int                `json:"bench"`
	Entries map[string]int                `json:"entries"`
	Results map[string]SubstitutionResult `json:"results"`
	Round   int                           `json:"round"`
	Frame   int                           `json:"frame"`
	Active  bool                          `json:"active"`
	Window  bool                          `json:"window"`
}

func (a *LateSubstitutionArbiter) ensureTeamLocked(teamID string) {
	if _, ok := a.quota[teamID]; ok {
		return
	}
	left := a.cfg.MaxSubstitutionsPerMatch
	if left < 0 {
		left = 0
	}
	a.quota[teamID] = left
}

func (a *LateSubstitutionArbiter) submitSubstitutionLocked(req SubstitutionRequest) (SubstitutionResult, error) {
	if strings.TrimSpace(req.RequestID) == "" || strings.TrimSpace(req.TeamID) == "" ||
		strings.TrimSpace(req.OutPlayerID) == "" || strings.TrimSpace(req.InPlayerID) == "" ||
		req.Frame < 0 {
		return SubstitutionResult{}, ErrInvalidRequest
	}

	if result, ok := a.results[req.RequestID]; ok {
		return result, nil
	}
	if a.active || !a.window || req.Frame < a.frame {
		return SubstitutionResult{}, ErrNotInWindow
	}

	out, ok := a.players[req.OutPlayerID]
	if !ok {
		return SubstitutionResult{}, ErrPlayerNotFound
	}
	in, ok := a.players[req.InPlayerID]
	if !ok {
		return SubstitutionResult{}, ErrPlayerNotFound
	}
	if out.TeamID != req.TeamID || in.TeamID != req.TeamID || out.TeamID != in.TeamID {
		return SubstitutionResult{}, ErrTeamMismatch
	}
	if !out.OnField {
		return SubstitutionResult{}, ErrPlayerNotOnField
	}
	if in.SubbedIn {
		return SubstitutionResult{}, ErrSubstituteUsed
	}
	if !in.Bench || in.SubbedOut {
		return SubstitutionResult{}, ErrPlayerNotOnBench
	}

	left, ok := a.quota[req.TeamID]
	if !ok {
		return SubstitutionResult{}, ErrPlayerNotFound
	}
	if left <= 0 {
		return SubstitutionResult{}, ErrQuotaExhausted
	}
	if a.entries[req.TeamID] >= a.cfg.MaxEntriesPerRound {
		return SubstitutionResult{}, ErrRoundEntryBudget
	}

	outgoingStreak := out.Streak
	teamScore := a.scores[req.TeamID]

	out.OnField = false
	out.Bench = false
	out.SubbedOut = true
	a.players[req.OutPlayerID] = out

	in.OnField = true
	in.Bench = false
	in.SubbedIn = true
	in.Streak = 0
	a.players[req.InPlayerID] = in

	if a.bench[req.TeamID] > 0 {
		a.bench[req.TeamID]--
	}
	left--
	a.quota[req.TeamID] = left
	a.entries[req.TeamID]++

	result := SubstitutionResult{
		RequestID:         req.RequestID,
		TeamID:            req.TeamID,
		OutPlayerID:       req.OutPlayerID,
		InPlayerID:        req.InPlayerID,
		Round:             a.round,
		Frame:             req.Frame,
		TeamScore:         teamScore,
		OutgoingStreak:    outgoingStreak,
		IncomingStreak:    0,
		SubstitutionsLeft: left,
	}
	a.results[req.RequestID] = result
	return result, nil
}

func validateSnapshot(snapshot *arbiterSnapshot) error {
	if snapshot.Config.MaxSubstitutionsPerMatch < 0 ||
		snapshot.Config.MaxBenchSize < 0 ||
		snapshot.Config.MaxEntriesPerRound < 0 ||
		snapshot.Config.MaxRounds < 0 {
		return ErrBadSnapshot
	}
	for _, value := range snapshot.Quota {
		if value < 0 {
			return ErrBadSnapshot
		}
	}
	for _, value := range snapshot.Bench {
		if value < 0 {
			return ErrBadSnapshot
		}
	}
	for _, value := range snapshot.Entries {
		if value < 0 {
			return ErrBadSnapshot
		}
	}

	if snapshot.Players == nil {
		snapshot.Players = make(map[string]PlayerState)
	}
	if snapshot.Scores == nil {
		snapshot.Scores = make(map[string]int)
	}
	if snapshot.Quota == nil {
		snapshot.Quota = make(map[string]int)
	}
	if snapshot.Bench == nil {
		snapshot.Bench = make(map[string]int)
	}
	if snapshot.Entries == nil {
		snapshot.Entries = make(map[string]int)
	}
	if snapshot.Results == nil {
		snapshot.Results = make(map[string]SubstitutionResult)
	}
	return nil
}

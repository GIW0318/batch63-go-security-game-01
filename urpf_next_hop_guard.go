package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading forwarding generations and checking source
// prefixes.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid configuration")
	ErrNoGeneration    = errors.New("forwarding generation not loaded")
	ErrGenerationStale = errors.New("forwarding generation is not newer")
	ErrDuplicatePrefix = errors.New("duplicate prefix in generation")
	ErrPrefixLimit     = errors.New("prefix limit reached")
	ErrNextHopLimit    = errors.New("next hop limit reached")
	ErrSourceNotFound  = errors.New("source prefix not tracked")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// UrpfMode is the verification mode of one source prefix.
type UrpfMode int

const (
	ModeStrict UrpfMode = iota
	ModeLoose
)

// UrpfConfig carries the observation windows and per-generation bounds.
// Non-positive bounds mean no bound.
type UrpfConfig struct {
	StrictDeviationWindow    int
	RecoveryWindow           int
	MaxPrefixesPerGeneration int
	MaxNextHopsPerPrefix     int
}

// NextHop is one reverse next hop of a prefix.
type NextHop struct {
	Interface string
	Address   string
	Preferred bool
}

// PrefixEntry is one prefix and its reverse next hop set.
type PrefixEntry struct {
	Prefix   string
	NextHops []NextHop
}

// ForwardingSnapshot describes the forwarding table generation currently
// readable by checks.
type ForwardingSnapshot struct {
	Generation int
	Prefixes   int
}

// CheckResult is the verdict of one reverse path check.
type CheckResult struct {
	Accepted           bool
	Mode               UrpfMode
	SnapshotGeneration int
	MatchedInterface   string
}

// SourceModeInfo reports the observation state of one source prefix.
type SourceModeInfo struct {
	Prefix     string
	Mode       UrpfMode
	Deviations int
	Alignment  int
}

// UrpfStats reports cumulative check counters.
type UrpfStats struct {
	Generations     int
	Prefixes        int
	StrictAccepts   int
	LooseAccepts    int
	Drops           int
	ModeTransitions int
	Recoveries      int
}

// UrpfNextHopGuard owns forwarding generations and per-source-prefix
// verification modes.
type UrpfNextHopGuard struct {
	cfg UrpfConfig
	mu  sync.Mutex
}

// NewUrpfNextHopGuard builds an empty guard with the given windows and bounds.
func NewUrpfNextHopGuard(cfg UrpfConfig) *UrpfNextHopGuard {
	return &UrpfNextHopGuard{cfg: cfg}
}

// Config returns the windows and bounds the guard was built with.
func (g *UrpfNextHopGuard) Config() UrpfConfig {
	return g.cfg
}

// LoadGeneration validates one forwarding generation and swaps it in.
func (g *UrpfNextHopGuard) LoadGeneration(generation int, entries []PrefixEntry) error {
	return errNotImplemented
}

// Generation returns the generation of the current forwarding snapshot.
func (g *UrpfNextHopGuard) Generation() int {
	return 0
}

// SnapshotInfo reports the generation and prefix count of the current
// snapshot.
func (g *UrpfNextHopGuard) SnapshotInfo() ForwardingSnapshot {
	return ForwardingSnapshot{}
}

// NextHops returns the next hop set of one exact prefix in the current
// snapshot.
func (g *UrpfNextHopGuard) NextHops(prefix string) ([]NextHop, bool) {
	return nil, false
}

// Check runs one reverse path check for a source prefix arriving on an
// interface.
func (g *UrpfNextHopGuard) Check(sourcePrefix, inInterface string) (CheckResult, error) {
	return CheckResult{}, errNotImplemented
}

// SourceMode reports the observation state of one tracked source prefix.
func (g *UrpfNextHopGuard) SourceMode(sourcePrefix string) (SourceModeInfo, bool) {
	return SourceModeInfo{}, false
}

// ForgetSource drops the observation state of one source prefix.
func (g *UrpfNextHopGuard) ForgetSource(sourcePrefix string) error {
	return errNotImplemented
}

// Stats reports cumulative generation, verdict and transition counters.
func (g *UrpfNextHopGuard) Stats() UrpfStats {
	return UrpfStats{}
}

// Snapshot exports the current generation, prefixes and source modes.
func (g *UrpfNextHopGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *UrpfNextHopGuard) Restore(data []byte) error {
	return errNotImplemented
}

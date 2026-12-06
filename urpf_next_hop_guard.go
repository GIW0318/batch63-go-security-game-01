package task

import (
	"encoding/json"
	"errors"
	"net/netip"
	"sort"
	"strings"
	"sync"
)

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

type forwardingEntry struct {
	prefix   string
	parsed   netip.Prefix
	nextHops []NextHop
}

type sourceState struct {
	prefix     string
	mode       UrpfMode
	deviations int
	alignment  int
}

const snapshotVersion = "urpf-next-hop-guard/v1"

type snapshotSource struct {
	Prefix     string   `json:"prefix"`
	Mode       UrpfMode `json:"mode"`
	Deviations int      `json:"deviations"`
	Alignment  int      `json:"alignment"`
}

type snapshotData struct {
	Version    string           `json:"version"`
	Config     UrpfConfig       `json:"config"`
	Generation int              `json:"generation"`
	Prefixes   []PrefixEntry    `json:"prefixes"`
	Sources    []snapshotSource `json:"sources"`
	Stats      UrpfStats        `json:"stats"`
}

// UrpfNextHopGuard owns forwarding generations and per-source-prefix
// verification modes.
type UrpfNextHopGuard struct {
	cfg        UrpfConfig
	generation int
	entries    map[string]*forwardingEntry
	sources    map[string]*sourceState
	stats      UrpfStats
	mu         sync.Mutex
}

// NewUrpfNextHopGuard builds an empty guard with the given windows and bounds.
func NewUrpfNextHopGuard(cfg UrpfConfig) *UrpfNextHopGuard {
	return &UrpfNextHopGuard{
		cfg:     cfg,
		entries: make(map[string]*forwardingEntry),
		sources: make(map[string]*sourceState),
	}
}

// Config returns the windows and bounds the guard was built with.
func (g *UrpfNextHopGuard) Config() UrpfConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

func validateConfig(cfg UrpfConfig) error {
	if cfg.StrictDeviationWindow < 1 || cfg.RecoveryWindow < 1 {
		return ErrInvalidConfig
	}
	return nil
}

func normalizePrefix(prefix string) string {
	return strings.TrimSpace(prefix)
}

func buildEntries(entries []PrefixEntry, cfg UrpfConfig) (map[string]*forwardingEntry, error) {
	if cfg.MaxPrefixesPerGeneration > 0 && len(entries) > cfg.MaxPrefixesPerGeneration {
		return nil, ErrPrefixLimit
	}

	table := make(map[string]*forwardingEntry, len(entries))
	for _, entry := range entries {
		prefix := normalizePrefix(entry.Prefix)
		if prefix == "" {
			return nil, ErrInvalidRequest
		}
		if _, exists := table[prefix]; exists {
			return nil, ErrDuplicatePrefix
		}
		if cfg.MaxNextHopsPerPrefix > 0 && len(entry.NextHops) > cfg.MaxNextHopsPerPrefix {
			return nil, ErrNextHopLimit
		}
		parsed, err := netip.ParsePrefix(prefix)
		if err != nil {
			return nil, ErrInvalidRequest
		}

		hops := make([]NextHop, len(entry.NextHops))
		for i, hop := range entry.NextHops {
			iface := strings.TrimSpace(hop.Interface)
			if iface == "" {
				return nil, ErrInvalidRequest
			}
			hops[i] = NextHop{
				Interface: iface,
				Address:   hop.Address,
				Preferred: hop.Preferred,
			}
		}

		table[prefix] = &forwardingEntry{
			prefix:   prefix,
			parsed:   parsed,
			nextHops: hops,
		}
	}
	return table, nil
}

// LoadGeneration validates one forwarding generation and swaps it in.
func (g *UrpfNextHopGuard) LoadGeneration(generation int, entries []PrefixEntry) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if generation <= 0 || generation <= g.generation {
		return ErrGenerationStale
	}
	if err := validateConfig(g.cfg); err != nil {
		return err
	}

	table, err := buildEntries(entries, g.cfg)
	if err != nil {
		return err
	}

	// The new generation is fully built before it becomes visible. Existing
	// source observations intentionally survive the table replacement.
	g.generation = generation
	g.entries = table
	g.stats.Generations++
	g.stats.Prefixes = len(table)
	return nil
}

// Generation returns the generation of the current forwarding snapshot.
func (g *UrpfNextHopGuard) Generation() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.generation
}

// SnapshotInfo reports the generation and prefix count of the current
// snapshot.
func (g *UrpfNextHopGuard) SnapshotInfo() ForwardingSnapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	return ForwardingSnapshot{Generation: g.generation, Prefixes: len(g.entries)}
}

// NextHops returns the next hop set of one exact prefix in the current
// snapshot.
func (g *UrpfNextHopGuard) NextHops(prefix string) ([]NextHop, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.entries[normalizePrefix(prefix)]
	if !ok {
		return nil, false
	}
	hops := make([]NextHop, len(entry.nextHops))
	copy(hops, entry.nextHops)
	return hops, true
}

func parseSourceAddress(source string) (netip.Addr, error) {
	if prefix, err := netip.ParsePrefix(source); err == nil {
		return prefix.Addr(), nil
	}
	if addr, err := netip.ParseAddr(source); err == nil {
		return addr, nil
	}
	return netip.Addr{}, ErrInvalidRequest
}

func longestPrefixMatch(table map[string]*forwardingEntry, addr netip.Addr) *forwardingEntry {
	var best *forwardingEntry
	bestBits := -1
	for _, entry := range table {
		if entry.parsed.Addr().BitLen() != addr.BitLen() || !entry.parsed.Contains(addr) {
			continue
		}
		if entry.parsed.Bits() > bestBits {
			best = entry
			bestBits = entry.parsed.Bits()
		}
	}
	return best
}

func matchingInterface(entry *forwardingEntry, inInterface string) string {
	for _, hop := range entry.nextHops {
		if hop.Interface == inInterface {
			return hop.Interface
		}
	}
	return ""
}

// Check runs one reverse path check for a source prefix arriving on an
// interface.
func (g *UrpfNextHopGuard) Check(sourcePrefix, inInterface string) (CheckResult, error) {
	source := normalizePrefix(sourcePrefix)
	inInterface = strings.TrimSpace(inInterface)
	if source == "" || inInterface == "" {
		return CheckResult{}, ErrInvalidRequest
	}
	addr, err := parseSourceAddress(source)
	if err != nil {
		return CheckResult{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if g.generation == 0 {
		return CheckResult{}, ErrNoGeneration
	}

	state, ok := g.sources[source]
	if !ok {
		state = &sourceState{prefix: source, mode: ModeStrict}
		g.sources[source] = state
	}

	result := CheckResult{SnapshotGeneration: g.generation}
	entry := longestPrefixMatch(g.entries, addr)
	if entry == nil || len(entry.nextHops) == 0 {
		// A missing reverse route is a drop, but it is not evidence of a
		// strict-mode deviation or loose-mode alignment.
		result.Mode = state.mode
		g.stats.Drops++
		return result, nil
	}

	if state.mode == ModeStrict {
		result.Mode = ModeStrict
		if matched := matchingInterface(entry, inInterface); matched != "" {
			state.deviations = 0
			state.alignment = 0
			result.Accepted = true
			result.MatchedInterface = matched
			g.stats.StrictAccepts++
			return result, nil
		}

		result.Accepted = false
		g.stats.Drops++
		state.deviations++
		if state.deviations >= g.cfg.StrictDeviationWindow {
			state.mode = ModeLoose
			state.deviations = 0
			state.alignment = 0
			g.stats.ModeTransitions++
		}
		// The verdict was produced in strict mode, even when this check is
		// the one that promotes the prefix to loose mode.
		return result, nil
	}

	// Loose mode only requires a reverse route. Interface matches advance
	// recovery; mismatches reset the consecutive alignment.
	result.Mode = ModeLoose
	result.Accepted = true
	g.stats.LooseAccepts++

	if matched := matchingInterface(entry, inInterface); matched != "" {
		result.MatchedInterface = matched
		state.alignment++
		if state.alignment >= g.cfg.RecoveryWindow {
			state.mode = ModeStrict
			state.deviations = 0
			state.alignment = 0
			g.stats.Recoveries++
		}
	} else {
		state.alignment = 0
	}
	return result, nil
}

// SourceMode reports the observation state of one tracked source prefix.
func (g *UrpfNextHopGuard) SourceMode(sourcePrefix string) (SourceModeInfo, bool) {
	source := normalizePrefix(sourcePrefix)
	g.mu.Lock()
	defer g.mu.Unlock()

	state, ok := g.sources[source]
	if !ok {
		return SourceModeInfo{}, false
	}
	return SourceModeInfo{
		Prefix:     state.prefix,
		Mode:       state.mode,
		Deviations: state.deviations,
		Alignment:  state.alignment,
	}, true
}

// ForgetSource drops the observation state of one source prefix.
func (g *UrpfNextHopGuard) ForgetSource(sourcePrefix string) error {
	source := normalizePrefix(sourcePrefix)
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.sources[source]; !ok {
		return ErrSourceNotFound
	}
	delete(g.sources, source)
	return nil
}

// Stats reports cumulative generation, verdict and transition counters.
func (g *UrpfNextHopGuard) Stats() UrpfStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := g.stats
	stats.Prefixes = len(g.entries)
	return stats
}

// Snapshot exports the current generation, prefixes and source modes.
func (g *UrpfNextHopGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	prefixes := make([]PrefixEntry, 0, len(g.entries))
	for _, entry := range g.entries {
		hops := make([]NextHop, len(entry.nextHops))
		copy(hops, entry.nextHops)
		prefixes = append(prefixes, PrefixEntry{Prefix: entry.prefix, NextHops: hops})
	}
	sort.Slice(prefixes, func(i, j int) bool { return prefixes[i].Prefix < prefixes[j].Prefix })

	sources := make([]snapshotSource, 0, len(g.sources))
	for _, state := range g.sources {
		sources = append(sources, snapshotSource{
			Prefix:     state.prefix,
			Mode:       state.mode,
			Deviations: state.deviations,
			Alignment:  state.alignment,
		})
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].Prefix < sources[j].Prefix })

	stats := g.stats
	stats.Prefixes = len(g.entries)
	data := snapshotData{
		Version:    snapshotVersion,
		Config:     g.cfg,
		Generation: g.generation,
		Prefixes:   prefixes,
		Sources:    sources,
		Stats:      stats,
	}
	return json.Marshal(data)
}

// Restore replaces the whole guard state from a snapshot.
func (g *UrpfNextHopGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateConfig(snapshot.Config); err != nil {
		return err
	}
	if snapshot.Generation < 0 {
		return ErrBadSnapshot
	}

	entries, err := buildEntries(snapshot.Prefixes, snapshot.Config)
	if err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Generation == 0 && len(entries) != 0 {
		return ErrBadSnapshot
	}

	sources := make(map[string]*sourceState, len(snapshot.Sources))
	for _, source := range snapshot.Sources {
		prefix := normalizePrefix(source.Prefix)
		if prefix == "" || source.Mode < ModeStrict || source.Mode > ModeLoose ||
			source.Deviations < 0 || source.Alignment < 0 {
			return ErrBadSnapshot
		}
		if _, exists := sources[prefix]; exists {
			return ErrBadSnapshot
		}
		sources[prefix] = &sourceState{
			prefix:     prefix,
			mode:       source.Mode,
			deviations: source.Deviations,
			alignment:  source.Alignment,
		}
	}

	stats := snapshot.Stats
	if stats.Generations < 0 || stats.StrictAccepts < 0 || stats.LooseAccepts < 0 ||
		stats.Drops < 0 || stats.ModeTransitions < 0 || stats.Recoveries < 0 {
		return ErrBadSnapshot
	}
	stats.Prefixes = len(entries)

	// Parsing and validation happen outside the critical section. Only a
	// fully valid snapshot is swapped in, so failures leave the guard intact.
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snapshot.Config
	g.generation = snapshot.Generation
	g.entries = entries
	g.sources = sources
	g.stats = stats
	return nil
}

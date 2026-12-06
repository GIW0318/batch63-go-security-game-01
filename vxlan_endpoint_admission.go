package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors returned by the tunnel endpoint admission module.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrEndpointExists   = errors.New("endpoint already registered")
	ErrEndpointUnknown  = errors.New("endpoint not registered")
	ErrEntryBudget      = errors.New("endpoint budget exhausted")
	ErrSourceNotAllowed = errors.New("source address not allowed")
	ErrSourceBudget     = errors.New("source address budget exhausted")
	ErrStaleGeneration  = errors.New("stale endpoint generation")
	ErrBadSnapshot      = errors.New("malformed endpoint snapshot")
)

// VxlanConfig carries the per virtual network and per entry bounds. A
// non-positive value means no bound.
type VxlanConfig struct {
	MaxEntriesPerVNI   int
	MaxSourcesPerEntry int
}

// VxlanEntry is one registered tunnel endpoint under one virtual network
// identifier.
type VxlanEntry struct {
	EndpointAddr string
	VNI          int
	Generation   int
	Sources      int
}

// VxlanPacket is one encapsulated packet offered for admission.
type VxlanPacket struct {
	EndpointAddr string
	VNI          int
	SourceAddr   string
	Generation   int
}

// VxlanDecision is the outcome recorded for one admitted packet.
type VxlanDecision struct {
	EndpointAddr string
	VNI          int
	SourceAddr   string
	Generation   int
	Admitted     bool
}

// VxlanStats reports the current endpoint admission occupancy.
type VxlanStats struct {
	Entries  int
	Sources  int
	Admitted int
	Dropped  int
	Revoked  int
}

// endpointKey identifies one entry by endpoint address and virtual network
// identifier together; the same endpoint address under different VNIs maps
// to independent entries.
type endpointKey struct {
	endpointAddr string
	vni          int
}

// endpointState is one live entry: its current generation and the source
// addresses allowed under this entry only.
type endpointState struct {
	generation int
	sources    map[string]struct{}
}

// snapshotEntry is the serialized form of one entry.
type snapshotEntry struct {
	EndpointAddr string   `json:"endpoint_addr"`
	VNI          int      `json:"vni"`
	Generation   int      `json:"generation"`
	Sources      []string `json:"sources"`
}

// snapshotDocument is the on-wire form of one full admission table.
type snapshotDocument struct {
	Entries        []snapshotEntry   `json:"entries"`
	LastGeneration []snapshotLastGen `json:"last_generation"`
	Stats          VxlanStats        `json:"stats"`
}

// snapshotLastGen remembers the generation of a removed entry so that a
// re-registration keeps advancing instead of restarting at one.
type snapshotLastGen struct {
	EndpointAddr string `json:"endpoint_addr"`
	VNI          int    `json:"vni"`
	Generation   int    `json:"generation"`
}

// VxlanEndpointAdmission owns the endpoint admission table, the allowed
// source sets and the packet counters.
type VxlanEndpointAdmission struct {
	cfg VxlanConfig
	mu  sync.Mutex

	entries        map[endpointKey]*endpointState
	lastGeneration map[endpointKey]int
	admitted       int
	dropped        int
	revoked        int
}

// NewVxlanEndpointAdmission builds an empty admission table with the given
// bounds.
func NewVxlanEndpointAdmission(cfg VxlanConfig) *VxlanEndpointAdmission {
	return &VxlanEndpointAdmission{
		cfg:            cfg,
		entries:        make(map[endpointKey]*endpointState),
		lastGeneration: make(map[endpointKey]int),
	}
}

// Config returns the bounds the admission table was built with.
func (v *VxlanEndpointAdmission) Config() VxlanConfig {
	return v.cfg
}

func validEndpointRequest(endpointAddr string, vni int) bool {
	return endpointAddr != "" && vni > 0
}

func countEntriesPerVNI(entries map[endpointKey]*endpointState, vni int) int {
	count := 0
	for key := range entries {
		if key.vni == vni {
			count++
		}
	}
	return count
}

func entryView(key endpointKey, state *endpointState) VxlanEntry {
	return VxlanEntry{
		EndpointAddr: key.endpointAddr,
		VNI:          key.vni,
		Generation:   state.generation,
		Sources:      len(state.sources),
	}
}

// RegisterEndpoint registers one endpoint under one virtual network
// identifier and returns the new entry.
func (v *VxlanEndpointAdmission) RegisterEndpoint(endpointAddr string, vni int) (VxlanEntry, error) {
	if !validEndpointRequest(endpointAddr, vni) {
		return VxlanEntry{}, ErrInvalidRequest
	}
	key := endpointKey{endpointAddr: endpointAddr, vni: vni}

	v.mu.Lock()
	defer v.mu.Unlock()

	if _, ok := v.entries[key]; ok {
		return VxlanEntry{}, ErrEndpointExists
	}
	if v.cfg.MaxEntriesPerVNI > 0 && countEntriesPerVNI(v.entries, vni) >= v.cfg.MaxEntriesPerVNI {
		return VxlanEntry{}, ErrEntryBudget
	}

	generation := 1
	if remembered, ok := v.lastGeneration[key]; ok {
		generation = remembered + 1
	}
	state := &endpointState{
		generation: generation,
		sources:    make(map[string]struct{}),
	}
	v.entries[key] = state
	return entryView(key, state), nil
}

// AllowSource adds one inner source address to an existing endpoint entry.
func (v *VxlanEndpointAdmission) AllowSource(endpointAddr string, vni int, sourceAddr string) error {
	if !validEndpointRequest(endpointAddr, vni) || sourceAddr == "" {
		return ErrInvalidRequest
	}
	key := endpointKey{endpointAddr: endpointAddr, vni: vni}

	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.entries[key]
	if !ok {
		return ErrEndpointUnknown
	}
	if _, exists := state.sources[sourceAddr]; exists {
		return nil
	}
	if v.cfg.MaxSourcesPerEntry > 0 && len(state.sources) >= v.cfg.MaxSourcesPerEntry {
		return ErrSourceBudget
	}
	state.sources[sourceAddr] = struct{}{}
	return nil
}

// RevokeEndpoint advances the entry generation and returns the new value.
func (v *VxlanEndpointAdmission) RevokeEndpoint(endpointAddr string, vni int) (int, error) {
	if !validEndpointRequest(endpointAddr, vni) {
		return 0, ErrInvalidRequest
	}
	key := endpointKey{endpointAddr: endpointAddr, vni: vni}

	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.entries[key]
	if !ok {
		return 0, ErrEndpointUnknown
	}
	state.generation++
	v.lastGeneration[key] = state.generation
	v.revoked++
	return state.generation, nil
}

// RemoveEndpoint removes an entry and remembers its last generation.
func (v *VxlanEndpointAdmission) RemoveEndpoint(endpointAddr string, vni int) error {
	if !validEndpointRequest(endpointAddr, vni) {
		return ErrInvalidRequest
	}
	key := endpointKey{endpointAddr: endpointAddr, vni: vni}

	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.entries[key]
	if !ok {
		return ErrEndpointUnknown
	}
	v.lastGeneration[key] = state.generation
	delete(v.entries, key)
	return nil
}

// LookupEndpoint returns one registered entry.
func (v *VxlanEndpointAdmission) LookupEndpoint(endpointAddr string, vni int) (VxlanEntry, bool) {
	if !validEndpointRequest(endpointAddr, vni) {
		return VxlanEntry{}, false
	}
	key := endpointKey{endpointAddr: endpointAddr, vni: vni}

	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.entries[key]
	if !ok {
		return VxlanEntry{}, false
	}
	return entryView(key, state), true
}

// AdmitPacket checks one encapsulated packet against the admission table.
func (v *VxlanEndpointAdmission) AdmitPacket(pkt VxlanPacket) (VxlanDecision, error) {
	decision := VxlanDecision{
		EndpointAddr: pkt.EndpointAddr,
		VNI:          pkt.VNI,
		SourceAddr:   pkt.SourceAddr,
		Generation:   pkt.Generation,
	}
	if !validEndpointRequest(pkt.EndpointAddr, pkt.VNI) || pkt.SourceAddr == "" {
		v.mu.Lock()
		v.dropped++
		v.mu.Unlock()
		return decision, ErrInvalidRequest
	}
	key := endpointKey{endpointAddr: pkt.EndpointAddr, vni: pkt.VNI}

	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.entries[key]
	if !ok {
		v.dropped++
		return decision, ErrEndpointUnknown
	}
	if _, allowed := state.sources[pkt.SourceAddr]; !allowed {
		v.dropped++
		return decision, ErrSourceNotAllowed
	}
	if pkt.Generation != state.generation {
		v.dropped++
		return decision, ErrStaleGeneration
	}

	v.admitted++
	decision.Admitted = true
	return decision, nil
}

// Stats reports entries, sources, admitted packets, dropped packets and
// revocations.
func (v *VxlanEndpointAdmission) Stats() VxlanStats {
	v.mu.Lock()
	defer v.mu.Unlock()

	sources := 0
	for _, state := range v.entries {
		sources += len(state.sources)
	}
	return VxlanStats{
		Entries:  len(v.entries),
		Sources:  sources,
		Admitted: v.admitted,
		Dropped:  v.dropped,
		Revoked:  v.revoked,
	}
}

// Snapshot exports entries, source sets, generations and counters.
func (v *VxlanEndpointAdmission) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	keys := make([]endpointKey, 0, len(v.entries))
	for key := range v.entries {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].vni != keys[j].vni {
			return keys[i].vni < keys[j].vni
		}
		return keys[i].endpointAddr < keys[j].endpointAddr
	})

	doc := snapshotDocument{
		Entries:        make([]snapshotEntry, 0, len(keys)),
		LastGeneration: make([]snapshotLastGen, 0, len(v.lastGeneration)),
		Stats: VxlanStats{
			Entries:  len(v.entries),
			Admitted: v.admitted,
			Dropped:  v.dropped,
			Revoked:  v.revoked,
		},
	}

	for _, key := range keys {
		state := v.entries[key]
		sourceSet := make([]string, 0, len(state.sources))
		for sourceAddr := range state.sources {
			sourceSet = append(sourceSet, sourceAddr)
		}
		sort.Strings(sourceSet)
		doc.Entries = append(doc.Entries, snapshotEntry{
			EndpointAddr: key.endpointAddr,
			VNI:          key.vni,
			Generation:   state.generation,
			Sources:      sourceSet,
		})
		doc.Stats.Sources += len(state.sources)
	}

	lastKeys := make([]endpointKey, 0, len(v.lastGeneration))
	for key := range v.lastGeneration {
		lastKeys = append(lastKeys, key)
	}
	sort.Slice(lastKeys, func(i, j int) bool {
		if lastKeys[i].vni != lastKeys[j].vni {
			return lastKeys[i].vni < lastKeys[j].vni
		}
		return lastKeys[i].endpointAddr < lastKeys[j].endpointAddr
	})
	for _, key := range lastKeys {
		doc.LastGeneration = append(doc.LastGeneration, snapshotLastGen{
			EndpointAddr: key.endpointAddr,
			VNI:          key.vni,
			Generation:   v.lastGeneration[key],
		})
	}

	return json.Marshal(&doc)
}

// Restore replaces the whole admission table from a snapshot.
func (v *VxlanEndpointAdmission) Restore(data []byte) error {
	var doc snapshotDocument
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}

	entries := make(map[endpointKey]*endpointState, len(doc.Entries))
	lastGeneration := make(map[endpointKey]int, len(doc.LastGeneration))

	for _, entry := range doc.Entries {
		if !validEndpointRequest(entry.EndpointAddr, entry.VNI) || entry.Generation < 1 {
			return ErrBadSnapshot
		}
		key := endpointKey{endpointAddr: entry.EndpointAddr, vni: entry.VNI}
		if _, duplicate := entries[key]; duplicate {
			return ErrBadSnapshot
		}
		state := &endpointState{
			generation: entry.Generation,
			sources:    make(map[string]struct{}, len(entry.Sources)),
		}
		for _, sourceAddr := range entry.Sources {
			if sourceAddr == "" {
				return ErrBadSnapshot
			}
			state.sources[sourceAddr] = struct{}{}
		}
		entries[key] = state
	}

	for _, remembered := range doc.LastGeneration {
		if !validEndpointRequest(remembered.EndpointAddr, remembered.VNI) || remembered.Generation < 1 {
			return ErrBadSnapshot
		}
		key := endpointKey{endpointAddr: remembered.EndpointAddr, vni: remembered.VNI}
		if _, duplicate := lastGeneration[key]; duplicate {
			return ErrBadSnapshot
		}
		lastGeneration[key] = remembered.Generation
	}

	if doc.Stats.Entries != len(entries) || doc.Stats.Sources < 0 ||
		doc.Stats.Admitted < 0 || doc.Stats.Dropped < 0 || doc.Stats.Revoked < 0 {
		return ErrBadSnapshot
	}
	sourceTotal := 0
	for _, state := range entries {
		sourceTotal += len(state.sources)
	}
	if doc.Stats.Sources != sourceTotal {
		return ErrBadSnapshot
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	v.entries = entries
	v.lastGeneration = lastGeneration
	v.admitted = doc.Stats.Admitted
	v.dropped = doc.Stats.Dropped
	v.revoked = doc.Stats.Revoked
	return nil
}

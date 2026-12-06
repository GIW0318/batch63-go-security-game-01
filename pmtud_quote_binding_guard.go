package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering destinations, matching quoted packets and
// running path probes.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrInvalidConfig       = errors.New("invalid configuration")
	ErrDestinationExists   = errors.New("destination already registered")
	ErrDestinationNotFound = errors.New("destination not registered")
	ErrFlowUnknown         = errors.New("flow key not cached")
	ErrPrefixMismatch      = errors.New("quoted transport prefix does not match")
	ErrInsufficientPrefix  = errors.New("quoted transport prefix is too short")
	ErrQuoteBelowFloor     = errors.New("quoted size below protocol floor")
	ErrNotSuspect          = errors.New("destination is not under black hole suspicion")
	ErrProbeLimit          = errors.New("probe limit reached")
	ErrProbeNotFound       = errors.New("probe not found")
	ErrProbeGeneration     = errors.New("stale probe generation")
	ErrFrozen              = errors.New("external notices frozen")
	ErrBadSnapshot         = errors.New("malformed snapshot")
)

// minTransportPrefix is the shortest transport header prefix that still
// carries both port fields and is therefore enough to bind a quote.
const minTransportPrefix = 4

// PmtudConfig carries the per-destination bounds, the protocol floor and the
// black hole detection parameters. Non-positive bounds mean no bound.
type PmtudConfig struct {
	MaxFlowsPerDestination  int
	MaxProbesPerDestination int
	MinEstimate             int
	BlackholeDropThreshold  int
	FreezeDuration          time.Duration
}

func (c PmtudConfig) validate() error {
	if c.MinEstimate <= 0 || c.BlackholeDropThreshold <= 0 || c.FreezeDuration <= 0 {
		return ErrInvalidConfig
	}
	return nil
}

// FlowKey identifies one transport flow.
type FlowKey struct {
	Source          string
	Destination     string
	SourcePort      int
	DestinationPort int
	Protocol        string
}

// QuoteNotice is one received size notice that quotes a packet sent earlier.
type QuoteNotice struct {
	Destination     string
	QuotedSize      int
	Flow            FlowKey
	TransportPrefix []byte
	QuotedLength    int
}

// EstimateState is the lifecycle state of one path estimate.
type EstimateState int

const (
	EstimateInitial EstimateState = iota
	EstimateConfirmed
	EstimateLowered
	EstimateSuspect
	EstimateFrozen
)

// EstimateInfo reports the estimate and state of one destination.
type EstimateInfo struct {
	Destination     string
	Size            int
	State           EstimateState
	ProbeGeneration int
	Downgrades      int
	FreezeUntil     time.Time
}

// QuoteResult reports the effect of one accepted size notice.
type QuoteResult struct {
	Destination  string
	PreviousSize int
	Size         int
	Changed      bool
	State        EstimateState
}

// ProbeStatus is the state of one path probe.
type ProbeStatus int

const (
	ProbePending ProbeStatus = iota
	ProbeSent
	ProbeConfirmed
	ProbeFailed
)

// Probe describes one no-fragmentation path probe.
type Probe struct {
	Destination string
	Generation  int
	Size        int
	Status      ProbeStatus
}

// PmtudStats reports cumulative notice and probe counters.
type PmtudStats struct {
	Destinations   int
	QuotesAccepted int
	QuotesRejected int
	Lowerings      int
	Probes         int
	ProbeFailures  int
	FreezeEvents   int
}

// cachedFlow is one recently observed flow key plus its transport prefix.
type cachedFlow struct {
	flow   FlowKey
	prefix []byte
	seq    uint64
}

// pendingProbe is one started probe awaiting confirmation.
type pendingProbe struct {
	generation int
	size       int
}

// destinationState holds every mutable fact tracked for one destination.
type destinationState struct {
	name            string
	size            int
	state           EstimateState
	downgrades      int
	probeGeneration int
	freezeUntil     time.Time
	flows           []cachedFlow
	probes          []pendingProbe
}

func (d *destinationState) info() EstimateInfo {
	return EstimateInfo{
		Destination:     d.name,
		Size:            d.size,
		State:           d.state,
		ProbeGeneration: d.probeGeneration,
		Downgrades:      d.downgrades,
		FreezeUntil:     d.freezeUntil,
	}
}

func (d *destinationState) findFlow(flow FlowKey) *cachedFlow {
	for i := range d.flows {
		if d.flows[i].flow == flow {
			return &d.flows[i]
		}
	}
	return nil
}

// PmtudQuoteBindingGuard owns per-destination estimates, quoted flow caches and
// path probes.
type PmtudQuoteBindingGuard struct {
	cfg PmtudConfig
	now time.Time
	mu  sync.Mutex

	destinations map[string]*destinationState
	nextSeq      uint64
	stats        PmtudStats
}

// NewPmtudQuoteBindingGuard builds an empty guard with the given bounds.
func NewPmtudQuoteBindingGuard(cfg PmtudConfig) *PmtudQuoteBindingGuard {
	return &PmtudQuoteBindingGuard{
		cfg:          cfg,
		destinations: make(map[string]*destinationState),
	}
}

// Config returns the bounds the guard was built with.
func (g *PmtudQuoteBindingGuard) Config() PmtudConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the module clock used for freezing and expiry decisions.
func (g *PmtudQuoteBindingGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// RegisterDestination starts tracking one destination with an initial
// estimate.
func (g *PmtudQuoteBindingGuard) RegisterDestination(destination string, initialSize int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.cfg.validate(); err != nil {
		return err
	}
	if strings.TrimSpace(destination) == "" {
		return ErrInvalidRequest
	}
	if initialSize < g.cfg.MinEstimate {
		return ErrInvalidRequest
	}
	if _, ok := g.destinations[destination]; ok {
		return ErrDestinationExists
	}
	g.destinations[destination] = &destinationState{
		name:  destination,
		size:  initialSize,
		state: EstimateInitial,
	}
	return nil
}

// ForgetDestination drops one destination and all its cached state.
func (g *PmtudQuoteBindingGuard) ForgetDestination(destination string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.cfg.validate(); err != nil {
		return err
	}
	if _, ok := g.destinations[destination]; !ok {
		return ErrDestinationNotFound
	}
	delete(g.destinations, destination)
	return nil
}

// ObserveFlow caches one recently sent flow key and its transport header
// prefix next to a destination.
func (g *PmtudQuoteBindingGuard) ObserveFlow(destination string, flow FlowKey, prefix []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.cfg.validate(); err != nil {
		return err
	}
	d, ok := g.destinations[destination]
	if !ok {
		return ErrDestinationNotFound
	}
	if flow == (FlowKey{}) {
		return ErrInvalidRequest
	}
	if len(prefix) < minTransportPrefix {
		return ErrInsufficientPrefix
	}
	if existing := d.findFlow(flow); existing != nil {
		existing.prefix = append([]byte(nil), prefix...)
		existing.seq = g.nextSeq
		g.nextSeq++
		return nil
	}
	d.flows = append(d.flows, cachedFlow{
		flow:   flow,
		prefix: append([]byte(nil), prefix...),
		seq:    g.nextSeq,
	})
	g.nextSeq++
	if g.cfg.MaxFlowsPerDestination > 0 {
		for len(d.flows) > g.cfg.MaxFlowsPerDestination {
			d.flows = d.flows[1:]
		}
	}
	return nil
}

// thawLocked lifts an expired freeze; the caller must hold g.mu.
func (g *PmtudQuoteBindingGuard) thawLocked(d *destinationState) {
	if d.state == EstimateFrozen && !g.now.Before(d.freezeUntil) {
		d.state = EstimateSuspect
		d.freezeUntil = time.Time{}
	}
}

// HandleQuote validates one size notice and lowers the destination estimate
// when the notice is admissible.
func (g *PmtudQuoteBindingGuard) HandleQuote(notice QuoteNotice) (QuoteResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.cfg.validate(); err != nil {
		return QuoteResult{}, err
	}
	d, ok := g.destinations[notice.Destination]
	if !ok {
		g.stats.QuotesRejected++
		return QuoteResult{}, ErrDestinationNotFound
	}
	g.thawLocked(d)
	if d.state == EstimateFrozen {
		g.stats.QuotesRejected++
		return QuoteResult{}, ErrFrozen
	}
	if notice.QuotedLength < minTransportPrefix || len(notice.TransportPrefix) < minTransportPrefix {
		g.stats.QuotesRejected++
		return QuoteResult{}, ErrInsufficientPrefix
	}
	flow := d.findFlow(notice.Flow)
	if flow == nil {
		g.stats.QuotesRejected++
		return QuoteResult{}, ErrFlowUnknown
	}
	if !bytes.Equal(flow.prefix[:minTransportPrefix], notice.TransportPrefix[:minTransportPrefix]) {
		g.stats.QuotesRejected++
		return QuoteResult{}, ErrPrefixMismatch
	}
	if notice.QuotedSize < g.cfg.MinEstimate {
		g.stats.QuotesRejected++
		return QuoteResult{}, ErrQuoteBelowFloor
	}
	result := QuoteResult{
		Destination:  notice.Destination,
		PreviousSize: d.size,
		Size:         d.size,
		State:        d.state,
	}
	if notice.QuotedSize >= d.size {
		d.downgrades = 0
		g.stats.QuotesAccepted++
		return result, nil
	}
	d.size = notice.QuotedSize
	d.downgrades++
	if d.downgrades >= g.cfg.BlackholeDropThreshold {
		d.state = EstimateSuspect
	} else {
		d.state = EstimateLowered
	}
	g.stats.Lowerings++
	g.stats.QuotesAccepted++
	result.Changed = true
	result.Size = d.size
	result.State = d.state
	return result, nil
}

// Estimate reports the estimate and state of one destination.
func (g *PmtudQuoteBindingGuard) Estimate(destination string) (EstimateInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	d, ok := g.destinations[destination]
	if !ok {
		return EstimateInfo{}, false
	}
	g.thawLocked(d)
	return d.info(), true
}

// StartProbe starts one no-fragmentation probe for a destination under black
// hole suspicion.
func (g *PmtudQuoteBindingGuard) StartProbe(destination string) (Probe, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.cfg.validate(); err != nil {
		return Probe{}, err
	}
	d, ok := g.destinations[destination]
	if !ok {
		return Probe{}, ErrDestinationNotFound
	}
	g.thawLocked(d)
	if d.state != EstimateSuspect {
		return Probe{}, ErrNotSuspect
	}
	if g.cfg.MaxProbesPerDestination > 0 && len(d.probes) >= g.cfg.MaxProbesPerDestination {
		return Probe{}, ErrProbeLimit
	}
	d.probeGeneration++
	d.probes = append(d.probes, pendingProbe{generation: d.probeGeneration, size: d.size})
	g.stats.Probes++
	return Probe{
		Destination: destination,
		Generation:  d.probeGeneration,
		Size:        d.size,
		Status:      ProbeSent,
	}, nil
}

// ConfirmProbe records the outcome of one probe.
func (g *PmtudQuoteBindingGuard) ConfirmProbe(destination string, generation int, success bool) (EstimateInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.cfg.validate(); err != nil {
		return EstimateInfo{}, err
	}
	d, ok := g.destinations[destination]
	if !ok {
		return EstimateInfo{}, ErrDestinationNotFound
	}
	index := -1
	for i := range d.probes {
		if d.probes[i].generation == generation {
			index = i
			break
		}
	}
	if index < 0 {
		if len(d.probes) > 0 {
			return EstimateInfo{}, ErrProbeGeneration
		}
		return EstimateInfo{}, ErrProbeNotFound
	}
	d.probes = append(d.probes[:index], d.probes[index+1:]...)
	if success {
		d.state = EstimateConfirmed
		d.downgrades = 0
	} else {
		d.size = g.cfg.MinEstimate
		d.state = EstimateFrozen
		d.freezeUntil = g.now.Add(g.cfg.FreezeDuration)
		g.stats.ProbeFailures++
		g.stats.FreezeEvents++
	}
	return d.info(), nil
}

// Stats reports destinations and cumulative notice and probe counters.
func (g *PmtudQuoteBindingGuard) Stats() PmtudStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := g.stats
	stats.Destinations = len(g.destinations)
	return stats
}

type flowSnapshot struct {
	Flow   FlowKey `json:"flow"`
	Prefix []byte  `json:"prefix"`
	Seq    uint64  `json:"seq"`
}

type probeSnapshot struct {
	Generation int `json:"generation"`
	Size       int `json:"size"`
}

type destinationSnapshot struct {
	Name            string          `json:"name"`
	Size            int             `json:"size"`
	State           EstimateState   `json:"state"`
	Downgrades      int             `json:"downgrades"`
	ProbeGeneration int             `json:"probe_generation"`
	FreezeUntilUnix int64           `json:"freeze_until_unix_nano"`
	Flows           []flowSnapshot  `json:"flows"`
	Probes          []probeSnapshot `json:"probes"`
}

type pmtudSnapshot struct {
	Config       PmtudConfig           `json:"config"`
	NowUnixNano  int64                 `json:"now_unix_nano"`
	NextSeq      uint64                `json:"next_seq"`
	Stats        PmtudStats            `json:"stats"`
	Destinations []destinationSnapshot `json:"destinations"`
}

func unixNanoOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func timeFromUnixNano(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(0, v).UTC()
}

// Snapshot exports estimates, cached flows, probes and freeze deadlines.
func (g *PmtudQuoteBindingGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := pmtudSnapshot{
		Config:      g.cfg,
		NowUnixNano: unixNanoOrZero(g.now),
		NextSeq:     g.nextSeq,
		Stats:       g.stats,
	}
	names := make([]string, 0, len(g.destinations))
	for name := range g.destinations {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		d := g.destinations[name]
		ds := destinationSnapshot{
			Name:            d.name,
			Size:            d.size,
			State:           d.state,
			Downgrades:      d.downgrades,
			ProbeGeneration: d.probeGeneration,
			FreezeUntilUnix: unixNanoOrZero(d.freezeUntil),
		}
		for _, f := range d.flows {
			ds.Flows = append(ds.Flows, flowSnapshot{
				Flow:   f.flow,
				Prefix: append([]byte(nil), f.prefix...),
				Seq:    f.seq,
			})
		}
		for _, p := range d.probes {
			ds.Probes = append(ds.Probes, probeSnapshot{Generation: p.generation, Size: p.size})
		}
		snap.Destinations = append(snap.Destinations, ds)
	}
	return json.Marshal(&snap)
}

// Restore replaces the whole guard state from a snapshot.
func (g *PmtudQuoteBindingGuard) Restore(data []byte) error {
	var snap pmtudSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := snap.Config.validate(); err != nil {
		return ErrBadSnapshot
	}
	destinations := make(map[string]*destinationState, len(snap.Destinations))
	for _, ds := range snap.Destinations {
		if strings.TrimSpace(ds.Name) == "" {
			return ErrBadSnapshot
		}
		if _, dup := destinations[ds.Name]; dup {
			return ErrBadSnapshot
		}
		if ds.Size < snap.Config.MinEstimate || ds.Downgrades < 0 || ds.ProbeGeneration < 0 {
			return ErrBadSnapshot
		}
		if ds.State < EstimateInitial || ds.State > EstimateFrozen {
			return ErrBadSnapshot
		}
		d := &destinationState{
			name:            ds.Name,
			size:            ds.Size,
			state:           ds.State,
			downgrades:      ds.Downgrades,
			probeGeneration: ds.ProbeGeneration,
			freezeUntil:     timeFromUnixNano(ds.FreezeUntilUnix),
		}
		for _, f := range ds.Flows {
			if len(f.Prefix) < minTransportPrefix {
				return ErrBadSnapshot
			}
			d.flows = append(d.flows, cachedFlow{
				flow:   f.Flow,
				prefix: append([]byte(nil), f.Prefix...),
				seq:    f.Seq,
			})
		}
		for _, p := range ds.Probes {
			if p.Generation <= 0 || p.Generation > ds.ProbeGeneration {
				return ErrBadSnapshot
			}
			d.probes = append(d.probes, pendingProbe{generation: p.Generation, size: p.Size})
		}
		destinations[ds.Name] = d
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.now = timeFromUnixNano(snap.NowUnixNano)
	g.nextSeq = snap.NextSeq
	g.stats = snap.Stats
	g.destinations = destinations
	return nil
}

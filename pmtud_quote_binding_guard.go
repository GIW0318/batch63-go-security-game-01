package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// PmtudConfig carries the per-destination bounds, the protocol floor and the
// black hole detection parameters. Non-positive bounds mean no bound.
type PmtudConfig struct {
	MaxFlowsPerDestination  int
	MaxProbesPerDestination int
	MinEstimate             int
	BlackholeDropThreshold  int
	FreezeDuration          time.Duration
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

// PmtudQuoteBindingGuard owns per-destination estimates, quoted flow caches and
// path probes.
type PmtudQuoteBindingGuard struct {
	cfg PmtudConfig
	now time.Time
	mu  sync.Mutex
}

// NewPmtudQuoteBindingGuard builds an empty guard with the given bounds.
func NewPmtudQuoteBindingGuard(cfg PmtudConfig) *PmtudQuoteBindingGuard {
	return &PmtudQuoteBindingGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *PmtudQuoteBindingGuard) Config() PmtudConfig {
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
	return errNotImplemented
}

// ForgetDestination drops one destination and all its cached state.
func (g *PmtudQuoteBindingGuard) ForgetDestination(destination string) error {
	return errNotImplemented
}

// ObserveFlow caches one recently sent flow key and its transport header
// prefix next to a destination.
func (g *PmtudQuoteBindingGuard) ObserveFlow(destination string, flow FlowKey, prefix []byte) error {
	return errNotImplemented
}

// HandleQuote validates one size notice and lowers the destination estimate
// when the notice is admissible.
func (g *PmtudQuoteBindingGuard) HandleQuote(notice QuoteNotice) (QuoteResult, error) {
	return QuoteResult{}, errNotImplemented
}

// Estimate reports the estimate and state of one destination.
func (g *PmtudQuoteBindingGuard) Estimate(destination string) (EstimateInfo, bool) {
	return EstimateInfo{}, false
}

// StartProbe starts one no-fragmentation probe for a destination under black
// hole suspicion.
func (g *PmtudQuoteBindingGuard) StartProbe(destination string) (Probe, error) {
	return Probe{}, errNotImplemented
}

// ConfirmProbe records the outcome of one probe.
func (g *PmtudQuoteBindingGuard) ConfirmProbe(destination string, generation int, success bool) (EstimateInfo, error) {
	return EstimateInfo{}, errNotImplemented
}

// Stats reports destinations and cumulative notice and probe counters.
func (g *PmtudQuoteBindingGuard) Stats() PmtudStats {
	return PmtudStats{}
}

// Snapshot exports estimates, cached flows, probes and freeze deadlines.
func (g *PmtudQuoteBindingGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *PmtudQuoteBindingGuard) Restore(data []byte) error {
	return errNotImplemented
}

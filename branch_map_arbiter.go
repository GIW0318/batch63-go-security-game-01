package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while shaping the branch map and while walking one run.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrNodeExists     = errors.New("node already exists")
	ErrNodeNotFound   = errors.New("node not found")
	ErrNodeClosed     = errors.New("node already closed")
	ErrLayerBudget    = errors.New("layer budget exhausted")
	ErrEdgeExists     = errors.New("edge already exists")
	ErrInvalidEdge    = errors.New("invalid edge")
	ErrGateExists     = errors.New("node already marked as gate")
	ErrInvalidGate    = errors.New("node has same-act outgoing edges")
	ErrNoStart        = errors.New("no start node")
	ErrAlreadyStarted = errors.New("run already started")
	ErrNotStarted     = errors.New("run not started")
	ErrRunEnded       = errors.New("run already ended")
	ErrNotAvailable   = errors.New("node not available")
	ErrNotAtGate      = errors.New("current node is not an act gate")
	ErrChoiceBudget   = errors.New("choice budget exhausted")
	ErrBadSnapshot    = errors.New("malformed map snapshot")
)

// MapConfig carries the act count, the candidate budget of one layer and the
// choice budget of one run. Non-positive values fall back to one.
type MapConfig struct {
	MaxActs          int
	MaxNodesPerLayer int
	MaxChoicesPerRun int
}

// MapNode describes one node of the branch map.
type MapNode struct {
	NodeID string
	Act    int
	Layer  int
	Gate   bool
}

// RunStatus reports where the current run stands.
type RunStatus struct {
	Started bool
	Ended   bool
	Act     int
	Layer   int
	Current string
	Choices int
	Closed  int
	AtGate  bool
}

// ChoiceResult describes one accepted node choice.
type ChoiceResult struct {
	RequestID string
	NodeID    string
	Act       int
	Layer     int
	Available []string
	Choices   int
	Ended     bool
}

// GateResult describes one act gate crossing.
type GateResult struct {
	RequestID string
	FromAct   int
	ToAct     int
	Available []string
	Ended     bool
}

// MapStats reports the map shape and the run counters.
type MapStats struct {
	Nodes   int
	Edges   int
	Closed  int
	Choices int
	Act     int
	Ended   bool
}

// BranchMapArbiter owns the map definition, the closed nodes and the current
// path of one run.
type BranchMapArbiter struct {
	cfg MapConfig
	mu  sync.Mutex
}

// NewBranchMapArbiter builds an empty arbiter with the given limits.
func NewBranchMapArbiter(cfg MapConfig) *BranchMapArbiter {
	return &BranchMapArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *BranchMapArbiter) Config() MapConfig {
	return a.cfg
}

// AddNode registers one map node.
func (a *BranchMapArbiter) AddNode(nodeID string, act, layer int) error {
	return errNotImplemented
}

// AddEdge registers one directed edge between two nodes.
func (a *BranchMapArbiter) AddEdge(fromID, toID string) error {
	return errNotImplemented
}

// MarkGate marks one node as an act gate.
func (a *BranchMapArbiter) MarkGate(nodeID string) error {
	return errNotImplemented
}

// Start begins a run at the first act.
func (a *BranchMapArbiter) Start() (RunStatus, error) {
	return RunStatus{}, errNotImplemented
}

// Choose records one node choice for the current request.
func (a *BranchMapArbiter) Choose(requestID, nodeID string) (ChoiceResult, error) {
	return ChoiceResult{}, errNotImplemented
}

// CrossGate unlocks the act gate and enters the next act.
func (a *BranchMapArbiter) CrossGate(requestID string) (GateResult, error) {
	return GateResult{}, errNotImplemented
}

// Available returns the node identifiers the next choice may pick.
func (a *BranchMapArbiter) Available() []string {
	return nil
}

// Status reports the current run position.
func (a *BranchMapArbiter) Status() RunStatus {
	return RunStatus{}
}

// Path returns the node identifiers chosen so far.
func (a *BranchMapArbiter) Path() []string {
	return nil
}

// Stats reports the map shape and the run counters.
func (a *BranchMapArbiter) Stats() MapStats {
	return MapStats{}
}

// Snapshot exports the map definition, the closed nodes and the run state.
func (a *BranchMapArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *BranchMapArbiter) Restore(data []byte) error {
	return errNotImplemented
}

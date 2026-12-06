package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering nodes, running a branch and arbitrating
// interrupts.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrNodeExists      = errors.New("node already registered")
	ErrNodeNotFound    = errors.New("node not found")
	ErrNotRunnable     = errors.New("interrupt node cannot run as a branch")
	ErrNotInterrupt    = errors.New("node is not an interrupt")
	ErrBranchRunning   = errors.New("another branch is already running")
	ErrNoBranch        = errors.New("no branch is running")
	ErrNoInterrupt     = errors.New("no interrupt is active")
	ErrInterrupted     = errors.New("the running branch is suspended by an interrupt")
	ErrFrameOrder      = errors.New("frame order violated")
	ErrInterruptBudget = errors.New("per-frame interrupt budget exhausted")
	ErrResumeDepth     = errors.New("resume depth budget exhausted")
	ErrBadSnapshot     = errors.New("malformed behavior tree snapshot")
)

// BTConfig carries the per-frame interrupt budget, the per-branch reentry
// budget and the resume depth budget. Non-positive budgets mean no limit.
type BTConfig struct {
	MaxInterruptsPerFrame int
	MaxReentriesPerBranch int
	MaxResumeDepth        int
}

// Node is one registered behavior tree node. Seq is the registration order
// used to break priority ties.
type Node struct {
	ID        string
	Parent    string
	Priority  int
	Interrupt bool
	Seq       int
}

// ResumePoint is a suspended position of a branch or an interrupt node.
type ResumePoint struct {
	NodeID    string
	Ticks     int
	Frame     int64
	Interrupt bool
}

// BranchState is a snapshot of the currently active node.
type BranchState struct {
	NodeID    string
	Ticks     int
	Reentries int
	Interrupt bool
	Frame     int64
}

// InterruptRecord reports one accepted interrupt and the arbitration result.
type InterruptRecord struct {
	NodeID      string
	Frame       int64
	Preempted   string
	Discarded   int
	ResumeDepth int
	ForcedRoot  bool
}

// BTStats reports registration and arbitration counters.
type BTStats struct {
	Nodes             int
	Interrupts        int
	DiscardedTriggers int
	ForcedRoots       int
	ResumeDepth       int
	CurrentNode       string
}

// BehaviorTreeInterruptArbiter owns the node table, the running branch, the
// suspended resume points and the reentry counters.
type BehaviorTreeInterruptArbiter struct {
	cfg BTConfig
}

// NewBehaviorTreeInterruptArbiter builds an arbiter with an idle root node.
func NewBehaviorTreeInterruptArbiter(cfg BTConfig) *BehaviorTreeInterruptArbiter {
	return &BehaviorTreeInterruptArbiter{cfg: cfg}
}

// Config returns the effective configuration.
func (a *BehaviorTreeInterruptArbiter) Config() BTConfig {
	return a.cfg
}

// AddNode registers one node under an existing parent. An empty parent means
// the root node.
func (a *BehaviorTreeInterruptArbiter) AddNode(nodeID, parent string, priority int, interrupt bool) error {
	return errNotImplemented
}

// SetBranchValid marks a branch condition valid or invalid. An invalid
// suspended branch is retried from the root instead of its resume point.
func (a *BehaviorTreeInterruptArbiter) SetBranchValid(nodeID string, valid bool) error {
	return errNotImplemented
}

// Start begins running one non-interrupt branch at its first tick.
func (a *BehaviorTreeInterruptArbiter) Start(nodeID string, frame int64) error {
	return errNotImplemented
}

// Tick advances the running branch by one tick.
func (a *BehaviorTreeInterruptArbiter) Tick(frame int64) error {
	return errNotImplemented
}

// TriggerInterrupt arbitrates the triggers of one frame by priority and
// registration order and suspends the current node.
func (a *BehaviorTreeInterruptArbiter) TriggerInterrupt(nodeIDs []string, frame int64) (InterruptRecord, error) {
	return InterruptRecord{}, errNotImplemented
}

// EndInterrupt ends the active interrupt and resumes the suspended position.
func (a *BehaviorTreeInterruptArbiter) EndInterrupt(frame int64) (ResumePoint, error) {
	return ResumePoint{}, errNotImplemented
}

// CompleteBranch finishes the running branch and discards its reentry count.
func (a *BehaviorTreeInterruptArbiter) CompleteBranch(frame int64) error {
	return errNotImplemented
}

// Current returns the currently active node, including an idle root.
func (a *BehaviorTreeInterruptArbiter) Current() (BranchState, bool) {
	return BranchState{}, false
}

// PendingResume returns the innermost suspended resume point.
func (a *BehaviorTreeInterruptArbiter) PendingResume() (ResumePoint, bool) {
	return ResumePoint{}, false
}

// Stats reports node counts, arbitration counters and the current node.
func (a *BehaviorTreeInterruptArbiter) Stats() BTStats {
	return BTStats{}
}

// Snapshot exports the node table, the running node and the resume stack.
func (a *BehaviorTreeInterruptArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the node table and runtime state from a snapshot raised by
// Snapshot.
func (a *BehaviorTreeInterruptArbiter) Restore(data []byte) error {
	return errNotImplemented
}

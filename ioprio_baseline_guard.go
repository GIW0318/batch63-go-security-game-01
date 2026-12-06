package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering control groups, creating processes and
// arbitrating priority changes.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrInvalidPriority   = errors.New("invalid priority")
	ErrGroupExists       = errors.New("group already exists")
	ErrGroupNotFound     = errors.New("group not found")
	ErrProcessExists     = errors.New("process already exists")
	ErrProcessNotFound   = errors.New("process not found")
	ErrPrivilegeRequired = errors.New("privilege required")
	ErrRaiseBudget       = errors.New("raise budget exhausted")
	ErrRealtimeBudget    = errors.New("realtime budget exhausted")
	ErrBadSnapshot       = errors.New("malformed ioprio snapshot")
)

// IOPrioClass is the scheduling class of an I/O priority. The zero value is
// the idle class.
type IOPrioClass int

const (
	IOPrioIdle IOPrioClass = iota
	IOPrioBestEffort
	IOPrioRealtime
)

// IOPriority is one class and level pair. A lower level means a higher
// priority inside the same class.
type IOPriority struct {
	Class IOPrioClass
	Level int
}

// IoprioConfig carries the per-group bounds. A non-positive bound means no
// bound.
type IoprioConfig struct {
	MaxRealtimePerGroup int
	MaxRaisePerGroup    int
}

// ProcessState is the priority state kept for one process.
type ProcessState struct {
	PID                int
	Group              string
	Baseline           IOPriority
	Current            IOPriority
	BaselineGeneration int
	Raised             bool
}

// GroupState is the accounting kept for one control group.
type GroupState struct {
	Group         string
	Baseline      IOPriority
	Processes     int
	Realtime      int
	Raised        int
	RaisesLimit   int
	RealtimeLimit int
}

// GuardStats aggregates all control groups and processes.
type GuardStats struct {
	Groups     int
	Processes  int
	Realtime   int
	Raised     int
	RaisesUsed int
}

// IoprioBaselineGuard owns control group baselines, process priorities and the
// per-group raise and realtime bounds.
type IoprioBaselineGuard struct {
	cfg IoprioConfig
}

// NewIoprioBaselineGuard builds an empty guard with the given bounds.
func NewIoprioBaselineGuard(cfg IoprioConfig) *IoprioBaselineGuard {
	return &IoprioBaselineGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *IoprioBaselineGuard) Config() IoprioConfig {
	return g.cfg
}

// CreateGroup registers one control group and its baseline priority.
func (g *IoprioBaselineGuard) CreateGroup(groupID string, baseline IOPriority) error {
	return errNotImplemented
}

// Group returns the accounting of one control group.
func (g *IoprioBaselineGuard) Group(groupID string) (GroupState, bool) {
	return GroupState{}, false
}

// Spawn creates a process in a group. The process starts at the group
// baseline.
func (g *IoprioBaselineGuard) Spawn(pid int, groupID string) (ProcessState, error) {
	return ProcessState{}, errNotImplemented
}

// SetPriority changes the current priority of a process. Lowering needs no
// privilege; any raise needs privilege and a raise above the baseline also
// needs raise budget.
func (g *IoprioBaselineGuard) SetPriority(pid int, prio IOPriority, privileged bool) error {
	return errNotImplemented
}

// Migrate moves a process to another group, recomputes the baseline and
// clamps the current priority to the new baseline.
func (g *IoprioBaselineGuard) Migrate(pid int, groupID string) (IOPriority, error) {
	return IOPriority{}, errNotImplemented
}

// Fork creates a child process that inherits the current priority of its
// parent.
func (g *IoprioBaselineGuard) Fork(parentPID, childPID int) (ProcessState, error) {
	return ProcessState{}, errNotImplemented
}

// Exec recomputes the current priority from the group baseline after a new
// program starts.
func (g *IoprioBaselineGuard) Exec(pid int) (IOPriority, error) {
	return IOPriority{}, errNotImplemented
}

// Process returns the priority state of one process.
func (g *IoprioBaselineGuard) Process(pid int) (ProcessState, bool) {
	return ProcessState{}, false
}

// Stats reports group and process totals.
func (g *IoprioBaselineGuard) Stats() GuardStats {
	return GuardStats{}
}

// Snapshot exports groups, processes and accounting counters.
func (g *IoprioBaselineGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *IoprioBaselineGuard) Restore(data []byte) error {
	return errNotImplemented
}

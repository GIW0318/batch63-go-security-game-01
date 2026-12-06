package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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

const snapshotVersion = 1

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

type guardSnapshot struct {
	Version   int            `json:"version"`
	Config    IoprioConfig   `json:"config"`
	Groups    []GroupState   `json:"groups"`
	Processes []ProcessState `json:"processes"`
}

// IoprioBaselineGuard owns control group baselines, process priorities and the
// per-group raise and realtime bounds.
type IoprioBaselineGuard struct {
	mu        sync.Mutex
	cfg       IoprioConfig
	groups    map[string]*GroupState
	processes map[int]*ProcessState
}

// NewIoprioBaselineGuard builds an empty guard with the given bounds.
func NewIoprioBaselineGuard(cfg IoprioConfig) *IoprioBaselineGuard {
	return &IoprioBaselineGuard{
		cfg:       cfg,
		groups:    make(map[string]*GroupState),
		processes: make(map[int]*ProcessState),
	}
}

// Config returns the bounds the guard was built with.
func (g *IoprioBaselineGuard) Config() IoprioConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// CreateGroup registers one control group and its baseline priority.
func (g *IoprioBaselineGuard) CreateGroup(groupID string, baseline IOPriority) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if groupID == "" {
		return ErrInvalidRequest
	}
	if err := validatePriority(baseline); err != nil {
		return err
	}
	if _, exists := g.groups[groupID]; exists {
		return ErrGroupExists
	}

	g.groups[groupID] = &GroupState{
		Group:         groupID,
		Baseline:      baseline,
		RaisesLimit:   g.cfg.MaxRaisePerGroup,
		RealtimeLimit: g.cfg.MaxRealtimePerGroup,
	}
	return nil
}

// Group returns the accounting of one control group.
func (g *IoprioBaselineGuard) Group(groupID string) (GroupState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	group, ok := g.groups[groupID]
	if !ok {
		return GroupState{}, false
	}
	return *group, true
}

// Spawn creates a process in a group. The process starts at the group
// baseline.
func (g *IoprioBaselineGuard) Spawn(pid int, groupID string) (ProcessState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if pid <= 0 {
		return ProcessState{}, ErrInvalidRequest
	}
	group, ok := g.groups[groupID]
	if !ok {
		return ProcessState{}, ErrGroupNotFound
	}
	if _, exists := g.processes[pid]; exists {
		return ProcessState{}, ErrProcessExists
	}
	if err := checkGroupCapacity(group, group.Baseline.Class == IOPrioRealtime, false); err != nil {
		return ProcessState{}, err
	}

	process := &ProcessState{
		PID:                pid,
		Group:              groupID,
		Baseline:           group.Baseline,
		Current:            group.Baseline,
		BaselineGeneration: 1,
		Raised:             false,
	}

	g.processes[pid] = process
	group.Processes++
	if process.Current.Class == IOPrioRealtime {
		group.Realtime++
	}
	return *process, nil
}

// SetPriority changes the current priority of a process. Lowering needs no
// privilege; any raise needs privilege and a raise above the baseline also
// needs raise budget.
func (g *IoprioBaselineGuard) SetPriority(pid int, prio IOPriority, privileged bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := validatePriority(prio); err != nil {
		return err
	}
	process, ok := g.processes[pid]
	if !ok {
		return ErrProcessNotFound
	}
	if prio == process.Current {
		return nil
	}
	if comparePriority(prio, process.Current) > 0 && !privileged {
		return ErrPrivilegeRequired
	}

	group := g.groups[process.Group]
	oldRealtime := process.Current.Class == IOPrioRealtime
	oldRaised := process.Raised
	newRealtime := prio.Class == IOPrioRealtime
	newRaised := isAboveBaseline(prio, process.Baseline)

	if err := checkGroupCapacity(
		group,
		newRealtime && !oldRealtime,
		newRaised && !oldRaised,
	); err != nil {
		return err
	}

	commitOccupancy(group, oldRealtime, oldRaised, newRealtime, newRaised)
	process.Current = prio
	process.Raised = newRaised
	return nil
}

// Migrate moves a process to another group, recomputes the baseline and
// clamps the current priority to the new baseline.
func (g *IoprioBaselineGuard) Migrate(pid int, groupID string) (IOPriority, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[pid]
	if !ok {
		return IOPriority{}, ErrProcessNotFound
	}
	target, ok := g.groups[groupID]
	if !ok {
		return IOPriority{}, ErrGroupNotFound
	}
	if process.Group == groupID {
		return process.Current, nil
	}

	source := g.groups[process.Group]
	newCurrent := lowerPriority(process.Current, target.Baseline)
	newRealtime := newCurrent.Class == IOPrioRealtime

	if err := checkGroupCapacity(target, newRealtime, false); err != nil {
		return IOPriority{}, err
	}

	oldRealtime := process.Current.Class == IOPrioRealtime
	oldRaised := process.Raised
	commitOccupancy(source, oldRealtime, oldRaised, false, false)
	source.Processes--

	target.Processes++
	if newRealtime {
		target.Realtime++
	}

	process.Group = groupID
	process.Baseline = target.Baseline
	process.Current = newCurrent
	process.BaselineGeneration++
	process.Raised = false
	return newCurrent, nil
}

// Fork creates a child process that inherits the current priority of its
// parent.
func (g *IoprioBaselineGuard) Fork(parentPID, childPID int) (ProcessState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if childPID <= 0 {
		return ProcessState{}, ErrInvalidRequest
	}
	parent, ok := g.processes[parentPID]
	if !ok {
		return ProcessState{}, ErrProcessNotFound
	}
	if _, exists := g.processes[childPID]; exists {
		return ProcessState{}, ErrProcessExists
	}

	group := g.groups[parent.Group]
	childCurrent := parent.Current
	childRaised := isAboveBaseline(parent.Current, parent.Baseline)
	childRealtime := childCurrent.Class == IOPrioRealtime

	if childRaised && group.RaisesLimit > 0 && group.Raised >= group.RaisesLimit {
		childCurrent = parent.Baseline
		childRaised = false
	}
	childRealtime = childCurrent.Class == IOPrioRealtime
	if err := checkGroupCapacity(group, childRealtime, childRaised); err != nil {
		return ProcessState{}, err
	}

	child := &ProcessState{
		PID:                childPID,
		Group:              parent.Group,
		Baseline:           parent.Baseline,
		Current:            childCurrent,
		BaselineGeneration: parent.BaselineGeneration,
		Raised:             childRaised,
	}

	g.processes[childPID] = child
	group.Processes++
	if childRealtime {
		group.Realtime++
	}
	if childRaised {
		group.Raised++
	}
	return *child, nil
}

// Exec recomputes the current priority from the group baseline after a new
// program starts.
func (g *IoprioBaselineGuard) Exec(pid int) (IOPriority, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[pid]
	if !ok {
		return IOPriority{}, ErrProcessNotFound
	}
	group := g.groups[process.Group]

	oldRealtime := process.Current.Class == IOPrioRealtime
	oldRaised := process.Raised
	newRealtime := process.Baseline.Class == IOPrioRealtime
	if err := checkGroupCapacity(group, newRealtime && !oldRealtime, false); err != nil {
		return IOPriority{}, err
	}

	commitOccupancy(group, oldRealtime, oldRaised, newRealtime, false)
	process.Current = process.Baseline
	process.Raised = false
	process.BaselineGeneration++
	return process.Current, nil
}

// Process returns the priority state of one process.
func (g *IoprioBaselineGuard) Process(pid int) (ProcessState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, ok := g.processes[pid]
	if !ok {
		return ProcessState{}, false
	}
	return *process, true
}

// Stats reports group and process totals.
func (g *IoprioBaselineGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GuardStats{Groups: len(g.groups)}
	for _, group := range g.groups {
		stats.Realtime += group.Realtime
		stats.Raised += group.Raised
		stats.RaisesUsed += group.Raised
	}
	stats.Processes = len(g.processes)
	return stats
}

// Snapshot exports groups, processes and accounting counters.
func (g *IoprioBaselineGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	snapshot := guardSnapshot{
		Version:   snapshotVersion,
		Config:    g.cfg,
		Groups:    make([]GroupState, 0, len(g.groups)),
		Processes: make([]ProcessState, 0, len(g.processes)),
	}
	for _, group := range g.groups {
		snapshot.Groups = append(snapshot.Groups, *group)
	}
	for _, process := range g.processes {
		snapshot.Processes = append(snapshot.Processes, *process)
	}
	g.mu.Unlock()

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot.
func (g *IoprioBaselineGuard) Restore(data []byte) error {
	var snapshot guardSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.cfg = snapshot.Config
	g.groups = make(map[string]*GroupState, len(snapshot.Groups))
	for i := range snapshot.Groups {
		group := snapshot.Groups[i]
		g.groups[group.Group] = &group
	}
	g.processes = make(map[int]*ProcessState, len(snapshot.Processes))
	for i := range snapshot.Processes {
		process := snapshot.Processes[i]
		g.processes[process.PID] = &process
	}
	return nil
}

func validatePriority(priority IOPriority) error {
	if priority.Class < IOPrioIdle || priority.Class > IOPrioRealtime {
		return ErrInvalidPriority
	}
	if priority.Level < 0 || priority.Level > 7 {
		return ErrInvalidPriority
	}
	return nil
}

func priorityClassWeight(class IOPrioClass) int {
	switch class {
	case IOPrioIdle:
		return 0
	case IOPrioBestEffort:
		return 1
	case IOPrioRealtime:
		return 2
	default:
		return -1
	}
}

// comparePriority returns 1 when left has higher priority, -1 when right has
// higher priority, and 0 when they are equal. Class rank is idle <
// best-effort < realtime; inside one class a smaller level is higher.
func comparePriority(left, right IOPriority) int {
	leftClass := priorityClassWeight(left.Class)
	rightClass := priorityClassWeight(right.Class)
	if leftClass != rightClass {
		if leftClass > rightClass {
			return 1
		}
		return -1
	}
	if left.Level == right.Level {
		return 0
	}
	if left.Level < right.Level {
		return 1
	}
	return -1
}

func isAboveBaseline(current, baseline IOPriority) bool {
	return comparePriority(current, baseline) > 0
}

func lowerPriority(left, right IOPriority) IOPriority {
	if comparePriority(left, right) <= 0 {
		return left
	}
	return right
}

func checkGroupCapacity(group *GroupState, addRealtime, addRaised bool) error {
	if addRealtime && group.RealtimeLimit > 0 && group.Realtime >= group.RealtimeLimit {
		return ErrRealtimeBudget
	}
	if addRaised && group.RaisesLimit > 0 && group.Raised >= group.RaisesLimit {
		return ErrRaiseBudget
	}
	return nil
}

func commitOccupancy(group *GroupState, oldRealtime, oldRaised, newRealtime, newRaised bool) {
	switch {
	case oldRealtime && !newRealtime:
		group.Realtime--
	case !oldRealtime && newRealtime:
		group.Realtime++
	}
	switch {
	case oldRaised && !newRaised:
		group.Raised--
	case !oldRaised && newRaised:
		group.Raised++
	}
}

func validateSnapshot(snapshot guardSnapshot) error {
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	groupIDs := make(map[string]struct{}, len(snapshot.Groups))
	for _, group := range snapshot.Groups {
		if group.Group == "" {
			return ErrBadSnapshot
		}
		if _, exists := groupIDs[group.Group]; exists {
			return ErrBadSnapshot
		}
		groupIDs[group.Group] = struct{}{}
		if err := validatePriority(group.Baseline); err != nil {
			return ErrBadSnapshot
		}
		if group.Processes < 0 || group.Realtime < 0 || group.Raised < 0 {
			return ErrBadSnapshot
		}
		if group.RaisesLimit != snapshot.Config.MaxRaisePerGroup ||
			group.RealtimeLimit != snapshot.Config.MaxRealtimePerGroup {
			return ErrBadSnapshot
		}
	}

	pids := make(map[int]struct{}, len(snapshot.Processes))
	for _, process := range snapshot.Processes {
		if process.PID <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := pids[process.PID]; exists {
			return ErrBadSnapshot
		}
		pids[process.PID] = struct{}{}
		if _, ok := groupIDs[process.Group]; !ok {
			return ErrBadSnapshot
		}
		if err := validatePriority(process.Baseline); err != nil {
			return ErrBadSnapshot
		}
		if err := validatePriority(process.Current); err != nil {
			return ErrBadSnapshot
		}
		if process.BaselineGeneration < 1 {
			return ErrBadSnapshot
		}
		if process.Raised != isAboveBaseline(process.Current, process.Baseline) {
			return ErrBadSnapshot
		}
	}
	return nil
}

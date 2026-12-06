package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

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

const (
	rootNodeID              = "root"
	behaviorTreeSnapshotVer = 1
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

// resumeEntry is an internal stack frame. ForcedRoot marks a branch whose
// reentry budget was exhausted. Such an interruption has no exposed resume
// point; ending it deterministically returns to the root.
type resumeEntry struct {
	Point         ResumePoint
	BranchRunning bool
	ForcedRoot    bool
}

// BehaviorTreeInterruptArbiter owns the node table, the running branch, the
// suspended resume points and the reentry counters.
type BehaviorTreeInterruptArbiter struct {
	cfg BTConfig

	nodes   map[string]Node
	nextSeq int
	valid   map[string]bool

	current       BranchState
	branchRunning bool
	resume        []resumeEntry
	reentries     map[string]int

	lastFrame int64
	hasFrame  bool

	interruptFrame int64
	interruptCount int

	interrupts        int
	discardedTriggers int
	forcedRoots       int
}

// NewBehaviorTreeInterruptArbiter builds an arbiter with an idle root node.
func NewBehaviorTreeInterruptArbiter(cfg BTConfig) *BehaviorTreeInterruptArbiter {
	nodes := map[string]Node{
		rootNodeID: {
			ID:  rootNodeID,
			Seq: 0,
		},
	}
	valid := map[string]bool{rootNodeID: true}
	return &BehaviorTreeInterruptArbiter{
		cfg:       cfg,
		nodes:     nodes,
		nextSeq:   1,
		valid:     valid,
		current:   BranchState{NodeID: rootNodeID},
		reentries: make(map[string]int),
		lastFrame: 0,
		hasFrame:  true,
	}
}

// Config returns the effective configuration.
func (a *BehaviorTreeInterruptArbiter) Config() BTConfig {
	return a.cfg
}

// AddNode registers one node under an existing parent. An empty parent means
// the root node.
func (a *BehaviorTreeInterruptArbiter) AddNode(nodeID, parent string, priority int, interrupt bool) error {
	if strings.TrimSpace(nodeID) == "" {
		return ErrInvalidRequest
	}
	if _, exists := a.nodes[nodeID]; exists {
		return ErrNodeExists
	}

	parentID := parent
	if strings.TrimSpace(parentID) == "" {
		parentID = rootNodeID
	}
	if _, exists := a.nodes[parentID]; !exists {
		return ErrNodeNotFound
	}

	a.nodes[nodeID] = Node{
		ID:        nodeID,
		Parent:    parentID,
		Priority:  priority,
		Interrupt: interrupt,
		Seq:       a.nextSeq,
	}
	a.nextSeq++
	a.valid[nodeID] = true
	return nil
}

// SetBranchValid marks a branch condition valid or invalid. An invalid
// suspended branch is retried from the root instead of its resume point.
func (a *BehaviorTreeInterruptArbiter) SetBranchValid(nodeID string, valid bool) error {
	if _, exists := a.nodes[nodeID]; !exists {
		return ErrNodeNotFound
	}
	a.valid[nodeID] = valid
	return nil
}

// Start begins running one non-interrupt branch at its first tick.
func (a *BehaviorTreeInterruptArbiter) Start(nodeID string, frame int64) error {
	node, exists := a.nodes[nodeID]
	if !exists {
		return ErrNodeNotFound
	}
	if node.Interrupt {
		return ErrNotRunnable
	}
	if a.branchRunning || len(a.resume) > 0 || a.current.Interrupt {
		return ErrBranchRunning
	}
	if err := a.checkFrame(frame); err != nil {
		return err
	}

	a.commitFrame(frame)
	a.current = BranchState{
		NodeID: nodeID,
		Frame:  frame,
	}
	a.branchRunning = true
	return nil
}

// Tick advances the running branch by one tick.
func (a *BehaviorTreeInterruptArbiter) Tick(frame int64) error {
	if err := a.checkFrame(frame); err != nil {
		return err
	}
	if len(a.resume) > 0 || a.current.Interrupt {
		return ErrInterrupted
	}
	if !a.branchRunning {
		return ErrNoBranch
	}

	a.commitFrame(frame)
	a.current.Ticks++
	a.current.Frame = frame
	return nil
}

// TriggerInterrupt arbitrates the triggers of one frame by priority and
// registration order and suspends the current node.
func (a *BehaviorTreeInterruptArbiter) TriggerInterrupt(nodeIDs []string, frame int64) (InterruptRecord, error) {
	if len(nodeIDs) == 0 {
		return InterruptRecord{}, ErrInvalidRequest
	}

	// Validation is deliberately complete before any runtime state is touched.
	// Existence is checked first so an unknown candidate has deterministic
	// precedence over a candidate with the wrong node kind.
	for _, nodeID := range nodeIDs {
		if _, exists := a.nodes[nodeID]; !exists {
			return InterruptRecord{}, ErrNodeNotFound
		}
	}
	for _, nodeID := range nodeIDs {
		if !a.nodes[nodeID].Interrupt {
			return InterruptRecord{}, ErrNotInterrupt
		}
	}
	if err := a.checkFrame(frame); err != nil {
		return InterruptRecord{}, err
	}

	winner := a.nodes[nodeIDs[0]]
	for _, nodeID := range nodeIDs[1:] {
		candidate := a.nodes[nodeID]
		if candidate.Priority > winner.Priority ||
			(candidate.Priority == winner.Priority && candidate.Seq < winner.Seq) {
			winner = candidate
		}
	}

	frameCount := a.interruptCountForFrame(frame)
	if a.cfg.MaxInterruptsPerFrame > 0 && frameCount+1 > a.cfg.MaxInterruptsPerFrame {
		return InterruptRecord{}, ErrInterruptBudget
	}

	depth := a.resumeDepth()
	forceRoot := false
	nextReentries := 0
	if a.current.NodeID != rootNodeID && !a.current.Interrupt {
		nextReentries = a.reentries[a.current.NodeID] + 1
		forceRoot = a.cfg.MaxReentriesPerBranch > 0 &&
			nextReentries > a.cfg.MaxReentriesPerBranch
	}
	if !forceRoot && a.cfg.MaxResumeDepth > 0 && depth+1 > a.cfg.MaxResumeDepth {
		return InterruptRecord{}, ErrResumeDepth
	}

	preempted := a.current.NodeID
	discarded := len(nodeIDs) - 1

	// Commit the suspension and enter the winner as one atomic transition.
	a.commitFrame(frame)
	a.interruptFrame = frame
	a.interruptCount = frameCount + 1
	a.interrupts++
	a.discardedTriggers += discarded

	if forceRoot {
		a.reentries[preempted] = nextReentries
		a.resume = []resumeEntry{{
			Point: ResumePoint{
				NodeID: rootNodeID,
				Frame:  frame,
			},
			ForcedRoot: true,
		}}
		a.branchRunning = false
		a.forcedRoots++
	} else {
		if a.current.NodeID != rootNodeID && !a.current.Interrupt {
			a.reentries[preempted] = nextReentries
		}
		a.resume = append(a.resume, resumeEntry{
			Point: ResumePoint{
				NodeID:    a.current.NodeID,
				Ticks:     a.current.Ticks,
				Frame:     a.current.Frame,
				Interrupt: a.current.Interrupt,
			},
			BranchRunning: a.branchRunning,
		})
	}

	a.current = BranchState{
		NodeID:    winner.ID,
		Interrupt: true,
		Frame:     frame,
	}

	record := InterruptRecord{
		NodeID:      winner.ID,
		Frame:       frame,
		Preempted:   preempted,
		Discarded:   discarded,
		ResumeDepth: a.resumeDepth(),
		ForcedRoot:  forceRoot,
	}
	return record, nil
}

// EndInterrupt ends the active interrupt and resumes the suspended position.
func (a *BehaviorTreeInterruptArbiter) EndInterrupt(frame int64) (ResumePoint, error) {
	if len(a.resume) == 0 {
		return ResumePoint{}, ErrNoInterrupt
	}
	if err := a.checkFrame(frame); err != nil {
		return ResumePoint{}, err
	}

	entry := a.resume[len(a.resume)-1]
	a.resume = a.resume[:len(a.resume)-1]
	a.commitFrame(frame)

	if entry.ForcedRoot {
		a.current = BranchState{NodeID: rootNodeID, Frame: frame}
		a.branchRunning = false
		a.resume = nil
		return ResumePoint{NodeID: rootNodeID, Frame: frame}, nil
	}

	point := entry.Point
	if !a.valid[point.NodeID] {
		// A condition that became invalid while suspended invalidates every
		// nested continuation; selection restarts at the root.
		a.current = BranchState{NodeID: rootNodeID, Frame: frame}
		a.branchRunning = false
		a.resume = nil
		return ResumePoint{NodeID: rootNodeID, Frame: frame}, nil
	}

	a.current = BranchState{
		NodeID:    point.NodeID,
		Ticks:     point.Ticks,
		Interrupt: point.Interrupt,
		Frame:     frame,
	}
	a.branchRunning = entry.BranchRunning
	return point, nil
}

// CompleteBranch finishes the running branch and discards its reentry count.
func (a *BehaviorTreeInterruptArbiter) CompleteBranch(frame int64) error {
	if err := a.checkFrame(frame); err != nil {
		return err
	}
	if !a.branchRunning || a.current.Interrupt || len(a.resume) > 0 {
		return ErrNoBranch
	}

	a.reentries[a.current.NodeID] = 0
	a.commitFrame(frame)
	a.current = BranchState{NodeID: rootNodeID, Frame: frame}
	a.branchRunning = false
	a.resume = nil
	return nil
}

// Current returns the currently active node, including an idle root.
func (a *BehaviorTreeInterruptArbiter) Current() (BranchState, bool) {
	current := a.current
	current.Reentries = a.reentries[current.NodeID]
	return current, true
}

// PendingResume returns the innermost suspended resume point.
func (a *BehaviorTreeInterruptArbiter) PendingResume() (ResumePoint, bool) {
	if len(a.resume) == 0 {
		return ResumePoint{}, false
	}
	entry := a.resume[len(a.resume)-1]
	if entry.ForcedRoot {
		return ResumePoint{}, false
	}
	return entry.Point, true
}

// Stats reports node counts, arbitration counters and the current node.
func (a *BehaviorTreeInterruptArbiter) Stats() BTStats {
	return BTStats{
		Nodes:             len(a.nodes),
		Interrupts:        a.interrupts,
		DiscardedTriggers: a.discardedTriggers,
		ForcedRoots:       a.forcedRoots,
		ResumeDepth:       a.resumeDepth(),
		CurrentNode:       a.current.NodeID,
	}
}

type snapshotResume struct {
	Point         ResumePoint `json:"point"`
	BranchRunning bool        `json:"branch_running"`
	ForcedRoot    bool        `json:"forced_root,omitempty"`
}

type arbiterSnapshot struct {
	Version           int              `json:"version"`
	Nodes             []Node           `json:"nodes"`
	NextSeq           int              `json:"next_seq"`
	Valid             map[string]bool  `json:"valid"`
	Current           BranchState      `json:"current"`
	BranchRunning     bool             `json:"branch_running"`
	Resume            []snapshotResume `json:"resume"`
	Reentries         map[string]int   `json:"reentries"`
	LastFrame         int64            `json:"last_frame"`
	HasFrame          bool             `json:"has_frame"`
	InterruptFrame    int64            `json:"interrupt_frame"`
	InterruptCount    int              `json:"interrupt_count"`
	Interrupts        int              `json:"interrupts"`
	DiscardedTriggers int              `json:"discarded_triggers"`
	ForcedRoots       int              `json:"forced_roots"`
}

// Snapshot exports the node table, the running node and the resume stack.
func (a *BehaviorTreeInterruptArbiter) Snapshot() ([]byte, error) {
	nodes := make([]Node, 0, len(a.nodes))
	for _, node := range a.nodes {
		nodes = append(nodes, node)
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Seq == nodes[j].Seq {
			return nodes[i].ID < nodes[j].ID
		}
		return nodes[i].Seq < nodes[j].Seq
	})

	valid := make(map[string]bool, len(a.valid))
	for nodeID, branchValid := range a.valid {
		valid[nodeID] = branchValid
	}
	reentries := make(map[string]int, len(a.reentries))
	for nodeID, count := range a.reentries {
		reentries[nodeID] = count
	}
	resume := make([]snapshotResume, len(a.resume))
	for i, entry := range a.resume {
		resume[i] = snapshotResume{
			Point:         entry.Point,
			BranchRunning: entry.BranchRunning,
			ForcedRoot:    entry.ForcedRoot,
		}
	}
	current := a.current
	current.Reentries = a.reentries[current.NodeID]

	snapshot := arbiterSnapshot{
		Version:           behaviorTreeSnapshotVer,
		Nodes:             nodes,
		NextSeq:           a.nextSeq,
		Valid:             valid,
		Current:           current,
		BranchRunning:     a.branchRunning,
		Resume:            resume,
		Reentries:         reentries,
		LastFrame:         a.lastFrame,
		HasFrame:          a.hasFrame,
		InterruptFrame:    a.interruptFrame,
		InterruptCount:    a.interruptCount,
		Interrupts:        a.interrupts,
		DiscardedTriggers: a.discardedTriggers,
		ForcedRoots:       a.forcedRoots,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the node table and runtime state from a snapshot raised by
// Snapshot.
func (a *BehaviorTreeInterruptArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot arbiterSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	state, ok := a.validateSnapshot(snapshot)
	if !ok {
		return ErrBadSnapshot
	}

	a.nodes = state.nodes
	a.nextSeq = state.nextSeq
	a.valid = state.valid
	a.current = state.current
	a.branchRunning = state.branchRunning
	a.resume = state.resume
	a.reentries = state.reentries
	a.lastFrame = state.lastFrame
	a.hasFrame = state.hasFrame
	a.interruptFrame = state.interruptFrame
	a.interruptCount = state.interruptCount
	a.interrupts = state.interrupts
	a.discardedTriggers = state.discardedTriggers
	a.forcedRoots = state.forcedRoots
	return nil
}

type validatedState struct {
	nodes             map[string]Node
	nextSeq           int
	valid             map[string]bool
	current           BranchState
	branchRunning     bool
	resume            []resumeEntry
	reentries         map[string]int
	lastFrame         int64
	hasFrame          bool
	interruptFrame    int64
	interruptCount    int
	interrupts        int
	discardedTriggers int
	forcedRoots       int
}

func (a *BehaviorTreeInterruptArbiter) validateSnapshot(snapshot arbiterSnapshot) (validatedState, bool) {
	if snapshot.Version != behaviorTreeSnapshotVer || len(snapshot.Nodes) == 0 {
		return validatedState{}, false
	}
	if snapshot.NextSeq != len(snapshot.Nodes) || snapshot.Interrupts < 0 ||
		snapshot.DiscardedTriggers < 0 || snapshot.ForcedRoots < 0 ||
		snapshot.InterruptCount < 0 {
		return validatedState{}, false
	}

	nodes := make(map[string]Node, len(snapshot.Nodes))
	seqs := make(map[int]bool, len(snapshot.Nodes))
	for _, node := range snapshot.Nodes {
		if strings.TrimSpace(node.ID) == "" || node.Seq < 0 {
			return validatedState{}, false
		}
		if _, exists := nodes[node.ID]; exists || seqs[node.Seq] {
			return validatedState{}, false
		}
		nodes[node.ID] = node
		seqs[node.Seq] = true
	}
	root, exists := nodes[rootNodeID]
	if !exists || root.Parent != "" || root.Interrupt || root.Priority != 0 || root.Seq != 0 {
		return validatedState{}, false
	}
	for seq := 0; seq < len(nodes); seq++ {
		if !seqs[seq] {
			return validatedState{}, false
		}
	}
	for nodeID, node := range nodes {
		if nodeID == rootNodeID {
			continue
		}
		parent, exists := nodes[node.Parent]
		if !exists || parent.ID == node.ID {
			return validatedState{}, false
		}
	}
	// Reject parent cycles and detached node graphs.
	for nodeID := range nodes {
		seen := make(map[string]bool)
		for cursor := nodeID; cursor != rootNodeID; {
			if seen[cursor] {
				return validatedState{}, false
			}
			seen[cursor] = true
			node := nodes[cursor]
			if node.Parent == "" {
				return validatedState{}, false
			}
			cursor = node.Parent
		}
	}

	valid := make(map[string]bool, len(nodes))
	for nodeID := range nodes {
		branchValid, exists := snapshot.Valid[nodeID]
		if !exists {
			return validatedState{}, false
		}
		valid[nodeID] = branchValid
	}
	if len(snapshot.Valid) != len(nodes) {
		return validatedState{}, false
	}

	reentries := make(map[string]int, len(snapshot.Reentries))
	for nodeID, count := range snapshot.Reentries {
		if _, exists := nodes[nodeID]; !exists || count < 0 {
			return validatedState{}, false
		}
		reentries[nodeID] = count
	}

	current := snapshot.Current
	currentNode, exists := nodes[current.NodeID]
	if !exists || current.Ticks < 0 || current.Frame < 0 || current.Reentries < 0 {
		return validatedState{}, false
	}
	if current.Reentries != reentries[current.NodeID] {
		return validatedState{}, false
	}
	if !snapshot.HasFrame {
		if snapshot.LastFrame != 0 || snapshot.InterruptFrame != 0 ||
			snapshot.InterruptCount != 0 || current.Frame != 0 {
			return validatedState{}, false
		}
	} else if snapshot.LastFrame < 0 || current.Frame != snapshot.LastFrame ||
		snapshot.InterruptFrame > snapshot.LastFrame {
		return validatedState{}, false
	}

	activeInterrupt := len(snapshot.Resume) > 0
	if current.Interrupt != activeInterrupt || currentNode.Interrupt != current.Interrupt {
		return validatedState{}, false
	}
	if !current.Interrupt && !snapshot.BranchRunning && current.NodeID != rootNodeID {
		return validatedState{}, false
	}

	resume := make([]resumeEntry, len(snapshot.Resume))
	regularDepth := 0
	for i, entry := range snapshot.Resume {
		point := entry.Point
		pointNode, exists := nodes[point.NodeID]
		if !exists || point.Ticks < 0 || point.Frame < 0 ||
			point.Interrupt != pointNode.Interrupt {
			return validatedState{}, false
		}
		if snapshot.HasFrame && point.Frame > snapshot.LastFrame {
			return validatedState{}, false
		}
		if entry.ForcedRoot {
			if i != 0 || point.NodeID != rootNodeID || point.Ticks != 0 ||
				point.Interrupt || entry.BranchRunning {
				return validatedState{}, false
			}
		} else {
			regularDepth++
		}
		resume[i] = resumeEntry{
			Point:         point,
			BranchRunning: entry.BranchRunning,
			ForcedRoot:    entry.ForcedRoot,
		}
	}
	if snapshot.Interrupts < regularDepth {
		return validatedState{}, false
	}

	currentNodeID := current.NodeID
	return validatedState{
		nodes:             nodes,
		nextSeq:           snapshot.NextSeq,
		valid:             valid,
		current:           BranchState{NodeID: currentNodeID, Ticks: current.Ticks, Interrupt: current.Interrupt, Frame: current.Frame},
		branchRunning:     snapshot.BranchRunning,
		resume:            resume,
		reentries:         reentries,
		lastFrame:         snapshot.LastFrame,
		hasFrame:          snapshot.HasFrame,
		interruptFrame:    snapshot.InterruptFrame,
		interruptCount:    snapshot.InterruptCount,
		interrupts:        snapshot.Interrupts,
		discardedTriggers: snapshot.DiscardedTriggers,
		forcedRoots:       snapshot.ForcedRoots,
	}, true
}

func (a *BehaviorTreeInterruptArbiter) checkFrame(frame int64) error {
	if frame < 0 || (a.hasFrame && frame < a.lastFrame) {
		return ErrFrameOrder
	}
	return nil
}

func (a *BehaviorTreeInterruptArbiter) commitFrame(frame int64) {
	a.lastFrame = frame
	a.hasFrame = true
}

func (a *BehaviorTreeInterruptArbiter) interruptCountForFrame(frame int64) int {
	if frame == a.interruptFrame {
		return a.interruptCount
	}
	return 0
}

func (a *BehaviorTreeInterruptArbiter) resumeDepth() int {
	depth := 0
	for _, entry := range a.resume {
		if !entry.ForcedRoot {
			depth++
		}
	}
	return depth
}

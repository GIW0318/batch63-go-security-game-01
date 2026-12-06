package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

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

type edgeKey struct {
	from string
	to   string
}

// BranchMapArbiter owns the map definition, the closed nodes and the current
// path of one run.
type BranchMapArbiter struct {
	cfg MapConfig
	mu  sync.Mutex

	nodes     map[string]MapNode
	nodeOrder []string
	outgoing  map[string][]string
	edges     map[edgeKey]struct{}
	closed    map[string]struct{}

	started bool
	ended   bool
	act     int
	layer   int
	current string
	atGate  bool
	path    []string
	choices int

	choiceRequests map[string]ChoiceResult
	gateRequests   map[string]GateResult
}

// NewBranchMapArbiter builds an empty arbiter with the given limits.
func NewBranchMapArbiter(cfg MapConfig) *BranchMapArbiter {
	cfg = normalizeMapConfig(cfg)
	return &BranchMapArbiter{
		cfg:            cfg,
		nodes:          make(map[string]MapNode),
		outgoing:       make(map[string][]string),
		edges:          make(map[edgeKey]struct{}),
		closed:         make(map[string]struct{}),
		choiceRequests: make(map[string]ChoiceResult),
		gateRequests:   make(map[string]GateResult),
	}
}

func normalizeMapConfig(cfg MapConfig) MapConfig {
	if cfg.MaxActs <= 0 {
		cfg.MaxActs = 1
	}
	if cfg.MaxNodesPerLayer <= 0 {
		cfg.MaxNodesPerLayer = 1
	}
	if cfg.MaxChoicesPerRun <= 0 {
		cfg.MaxChoicesPerRun = 1
	}
	return cfg
}

// Config returns the limits the arbiter was built with.
func (a *BranchMapArbiter) Config() MapConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// AddNode registers one map node.
func (a *BranchMapArbiter) AddNode(nodeID string, act, layer int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.addNodeLocked(nodeID, act, layer)
}

func (a *BranchMapArbiter) addNodeLocked(nodeID string, act, layer int) error {
	if strings.TrimSpace(nodeID) == "" || act < 1 || act > a.cfg.MaxActs || layer < 0 {
		return ErrInvalidRequest
	}
	if _, ok := a.nodes[nodeID]; ok {
		return ErrNodeExists
	}
	count := 0
	for _, node := range a.nodes {
		if node.Act == act && node.Layer == layer {
			count++
		}
	}
	if count >= a.cfg.MaxNodesPerLayer {
		return ErrLayerBudget
	}
	a.nodes[nodeID] = MapNode{NodeID: nodeID, Act: act, Layer: layer}
	a.nodeOrder = append(a.nodeOrder, nodeID)
	return nil
}

// AddEdge registers one directed edge between two nodes.
func (a *BranchMapArbiter) AddEdge(fromID, toID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.addEdgeLocked(fromID, toID)
}

func (a *BranchMapArbiter) addEdgeLocked(fromID, toID string) error {
	from, ok := a.nodes[fromID]
	if !ok {
		return ErrNodeNotFound
	}
	to, ok := a.nodes[toID]
	if !ok {
		return ErrNodeNotFound
	}
	if !validEdgeShape(from, to) {
		return ErrInvalidEdge
	}
	key := edgeKey{from: fromID, to: toID}
	if _, ok := a.edges[key]; ok {
		return ErrEdgeExists
	}
	a.edges[key] = struct{}{}
	a.outgoing[fromID] = append(a.outgoing[fromID], toID)
	return nil
}

func validEdgeShape(from, to MapNode) bool {
	if from.Gate {
		return to.Act == from.Act+1 && to.Layer == 0
	}
	return to.Act == from.Act && to.Layer == from.Layer+1
}

// MarkGate marks one node as an act gate.
func (a *BranchMapArbiter) MarkGate(nodeID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	node, ok := a.nodes[nodeID]
	if !ok {
		return ErrNodeNotFound
	}
	if node.Gate {
		return ErrGateExists
	}
	for _, targetID := range a.outgoing[nodeID] {
		target := a.nodes[targetID]
		if target.Act == node.Act {
			return ErrInvalidGate
		}
	}
	node.Gate = true
	a.nodes[nodeID] = node
	return nil
}

// Start begins a run at the first act.
func (a *BranchMapArbiter) Start() (RunStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.started {
		return RunStatus{}, ErrAlreadyStarted
	}
	if len(a.candidatesLocked(1, 0)) == 0 {
		return RunStatus{}, ErrNoStart
	}
	a.started = true
	a.ended = false
	a.act = 1
	a.layer = 0
	a.current = ""
	a.atGate = false
	a.path = nil
	a.choices = 0
	a.closed = make(map[string]struct{})
	a.choiceRequests = make(map[string]ChoiceResult)
	a.gateRequests = make(map[string]GateResult)
	return a.statusLocked(), nil
}

// Choose records one node choice for the current request.
func (a *BranchMapArbiter) Choose(requestID, nodeID string) (ChoiceResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(requestID) == "" {
		return ChoiceResult{}, ErrInvalidRequest
	}
	if previous, ok := a.choiceRequests[requestID]; ok {
		return copyChoiceResult(previous), nil
	}
	if !a.started {
		return ChoiceResult{}, ErrNotStarted
	}
	if a.ended {
		return ChoiceResult{}, ErrRunEnded
	}
	node, ok := a.nodes[nodeID]
	if !ok {
		return ChoiceResult{}, ErrNodeNotFound
	}
	if _, closed := a.closed[nodeID]; closed {
		return ChoiceResult{}, ErrNodeClosed
	}
	if !a.nodeAvailableLocked(nodeID) {
		return ChoiceResult{}, ErrNotAvailable
	}
	if a.choices >= a.cfg.MaxChoicesPerRun {
		return ChoiceResult{}, ErrChoiceBudget
	}

	for _, siblingID := range a.nodeOrder {
		sibling := a.nodes[siblingID]
		if siblingID != nodeID && sibling.Act == node.Act && sibling.Layer == node.Layer {
			a.closed[siblingID] = struct{}{}
		}
	}
	a.path = append(a.path, nodeID)
	a.choices++
	a.current = nodeID
	a.layer = node.Layer
	a.atGate = node.Gate

	var available []string
	if node.Gate {
		a.ended = false
	} else {
		available = a.successorsLocked(nodeID)
		a.ended = len(available) == 0
	}

	result := ChoiceResult{
		RequestID: requestID,
		NodeID:    nodeID,
		Act:       node.Act,
		Layer:     node.Layer,
		Available: copyStrings(available),
		Choices:   a.choices,
		Ended:     a.ended,
	}
	a.choiceRequests[requestID] = copyChoiceResult(result)
	return result, nil
}

// CrossGate unlocks the act gate and enters the next act.
func (a *BranchMapArbiter) CrossGate(requestID string) (GateResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(requestID) == "" {
		return GateResult{}, ErrInvalidRequest
	}
	if previous, ok := a.gateRequests[requestID]; ok {
		return copyGateResult(previous), nil
	}
	if !a.started {
		return GateResult{}, ErrNotStarted
	}
	if a.ended {
		return GateResult{}, ErrRunEnded
	}
	node, ok := a.nodes[a.current]
	if !ok || !a.atGate || !node.Gate {
		return GateResult{}, ErrNotAtGate
	}

	fromAct := a.act
	toAct := fromAct + 1
	a.act = toAct
	a.layer = 0
	a.current = ""
	a.atGate = false

	var available []string
	if toAct > a.cfg.MaxActs {
		a.ended = true
	} else {
		available = a.candidatesLocked(toAct, 0)
		a.ended = len(available) == 0
	}

	result := GateResult{
		RequestID: requestID,
		FromAct:   fromAct,
		ToAct:     toAct,
		Available: copyStrings(available),
		Ended:     a.ended,
	}
	a.gateRequests[requestID] = copyGateResult(result)
	return result, nil
}

// Available returns the node identifiers the next choice may pick.
func (a *BranchMapArbiter) Available() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return copyStrings(a.availableLocked())
}

func (a *BranchMapArbiter) availableLocked() []string {
	if !a.started || a.ended {
		return nil
	}
	return a.nextCandidatesLocked()
}

func (a *BranchMapArbiter) nextCandidatesLocked() []string {
	if a.current == "" {
		return a.candidatesLocked(a.act, a.layer)
	}
	node, ok := a.nodes[a.current]
	if !ok || node.Gate {
		return nil
	}
	return a.successorsLocked(a.current)
}

func (a *BranchMapArbiter) candidatesLocked(act, layer int) []string {
	var available []string
	for _, nodeID := range a.nodeOrder {
		node := a.nodes[nodeID]
		if node.Act == act && node.Layer == layer {
			if _, closed := a.closed[nodeID]; !closed {
				available = append(available, nodeID)
			}
		}
	}
	return available
}

func (a *BranchMapArbiter) successorsLocked(nodeID string) []string {
	var available []string
	for _, targetID := range a.outgoing[nodeID] {
		if _, closed := a.closed[targetID]; !closed {
			available = append(available, targetID)
		}
	}
	return available
}

func (a *BranchMapArbiter) nodeAvailableLocked(nodeID string) bool {
	for _, availableID := range a.availableLocked() {
		if availableID == nodeID {
			return true
		}
	}
	return false
}

// Status reports the current run position.
func (a *BranchMapArbiter) Status() RunStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statusLocked()
}

func (a *BranchMapArbiter) statusLocked() RunStatus {
	return RunStatus{
		Started: a.started,
		Ended:   a.ended,
		Act:     a.act,
		Layer:   a.layer,
		Current: a.current,
		Choices: a.choices,
		Closed:  len(a.closed),
		AtGate:  a.atGate,
	}
}

// Path returns the node identifiers chosen so far.
func (a *BranchMapArbiter) Path() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return copyStrings(a.path)
}

// Stats reports the map shape and the run counters.
func (a *BranchMapArbiter) Stats() MapStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statsLocked()
}

func (a *BranchMapArbiter) statsLocked() MapStats {
	act := 0
	if a.started {
		act = a.act
	}
	return MapStats{
		Nodes:   len(a.nodes),
		Edges:   len(a.edges),
		Closed:  len(a.closed),
		Choices: a.choices,
		Act:     act,
		Ended:   a.ended,
	}
}

func copyStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func copyChoiceResult(result ChoiceResult) ChoiceResult {
	result.Available = copyStrings(result.Available)
	return result
}

func copyGateResult(result GateResult) GateResult {
	result.Available = copyStrings(result.Available)
	return result
}

const (
	mapSnapshotFormat  = "branch-map-arbiter"
	mapSnapshotVersion = 1
)

type mapEdgeSnapshot struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type mapSnapshot struct {
	Format         string            `json:"format"`
	Version        int               `json:"version"`
	Config         MapConfig         `json:"config"`
	Nodes          []MapNode         `json:"nodes"`
	Edges          []mapEdgeSnapshot `json:"edges"`
	Closed         []string          `json:"closed"`
	Started        bool              `json:"started"`
	Ended          bool              `json:"ended"`
	Act            int               `json:"act"`
	Layer          int               `json:"layer"`
	Current        string            `json:"current"`
	AtGate         bool              `json:"at_gate"`
	Path           []string          `json:"path"`
	Choices        int               `json:"choices"`
	ChoiceRequests []ChoiceResult    `json:"choice_requests"`
	GateRequests   []GateResult      `json:"gate_requests"`
}

// Snapshot exports the map definition, the closed nodes and the run state.
func (a *BranchMapArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := mapSnapshot{
		Format:  mapSnapshotFormat,
		Version: mapSnapshotVersion,
		Config:  a.cfg,
		Nodes:   make([]MapNode, 0, len(a.nodes)),
		Edges:   make([]mapEdgeSnapshot, 0, len(a.edges)),
		Closed:  make([]string, 0, len(a.closed)),
		Started: a.started,
		Ended:   a.ended,
		Act:     a.act,
		Layer:   a.layer,
		Current: a.current,
		AtGate:  a.atGate,
		Path:    copyStrings(a.path),
		Choices: a.choices,
	}
	for _, nodeID := range a.nodeOrder {
		snapshot.Nodes = append(snapshot.Nodes, a.nodes[nodeID])
		if _, closed := a.closed[nodeID]; closed {
			snapshot.Closed = append(snapshot.Closed, nodeID)
		}
		for _, targetID := range a.outgoing[nodeID] {
			snapshot.Edges = append(snapshot.Edges, mapEdgeSnapshot{From: nodeID, To: targetID})
		}
	}

	choiceIDs := make([]string, 0, len(a.choiceRequests))
	for requestID := range a.choiceRequests {
		choiceIDs = append(choiceIDs, requestID)
	}
	sort.Strings(choiceIDs)
	snapshot.ChoiceRequests = make([]ChoiceResult, 0, len(choiceIDs))
	for _, requestID := range choiceIDs {
		snapshot.ChoiceRequests = append(snapshot.ChoiceRequests, copyChoiceResult(a.choiceRequests[requestID]))
	}

	gateIDs := make([]string, 0, len(a.gateRequests))
	for requestID := range a.gateRequests {
		gateIDs = append(gateIDs, requestID)
	}
	sort.Strings(gateIDs)
	snapshot.GateRequests = make([]GateResult, 0, len(gateIDs))
	for _, requestID := range gateIDs {
		snapshot.GateRequests = append(snapshot.GateRequests, copyGateResult(a.gateRequests[requestID]))
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *BranchMapArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot mapSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Format != mapSnapshotFormat || snapshot.Version != mapSnapshotVersion {
		return ErrBadSnapshot
	}

	restored, err := buildMapArbiter(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = restored.cfg
	a.nodes = restored.nodes
	a.nodeOrder = restored.nodeOrder
	a.outgoing = restored.outgoing
	a.edges = restored.edges
	a.closed = restored.closed
	a.started = restored.started
	a.ended = restored.ended
	a.act = restored.act
	a.layer = restored.layer
	a.current = restored.current
	a.atGate = restored.atGate
	a.path = restored.path
	a.choices = restored.choices
	a.choiceRequests = restored.choiceRequests
	a.gateRequests = restored.gateRequests
	return nil
}

func buildMapArbiter(snapshot mapSnapshot) (*BranchMapArbiter, error) {
	if snapshot.Config.MaxActs <= 0 || snapshot.Config.MaxNodesPerLayer <= 0 || snapshot.Config.MaxChoicesPerRun <= 0 {
		return nil, ErrBadSnapshot
	}
	a := NewBranchMapArbiter(snapshot.Config)

	for _, node := range snapshot.Nodes {
		if err := a.addNodeLocked(node.NodeID, node.Act, node.Layer); err != nil {
			return nil, err
		}
		if node.Gate {
			current := a.nodes[node.NodeID]
			current.Gate = true
			a.nodes[node.NodeID] = current
		}
	}
	for _, edge := range snapshot.Edges {
		if err := a.addEdgeLocked(edge.From, edge.To); err != nil {
			return nil, err
		}
	}
	for _, nodeID := range snapshot.Closed {
		if _, ok := a.nodes[nodeID]; !ok {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := a.closed[nodeID]; duplicate {
			return nil, ErrBadSnapshot
		}
		a.closed[nodeID] = struct{}{}
	}
	if snapshot.Current != "" {
		if _, ok := a.nodes[snapshot.Current]; !ok {
			return nil, ErrBadSnapshot
		}
	}
	a.started = snapshot.Started
	a.ended = snapshot.Ended
	a.act = snapshot.Act
	a.layer = snapshot.Layer
	a.current = snapshot.Current
	a.atGate = snapshot.AtGate
	a.path = copyStrings(snapshot.Path)
	a.choices = snapshot.Choices

	if !a.started {
		if a.ended || a.act != 0 || a.layer != 0 || a.current != "" || a.atGate || len(a.path) != 0 || a.choices != 0 ||
			len(a.closed) != 0 || len(snapshot.ChoiceRequests) != 0 || len(snapshot.GateRequests) != 0 {
			return nil, ErrBadSnapshot
		}
	} else {
		if a.act < 1 || a.layer < 0 || a.choices < 0 || a.choices > a.cfg.MaxChoicesPerRun {
			return nil, ErrBadSnapshot
		}
		if a.act > a.cfg.MaxActs+1 {
			return nil, ErrBadSnapshot
		}
		if len(a.path) != a.choices {
			return nil, ErrBadSnapshot
		}
		if a.current == "" && a.layer != 0 {
			return nil, ErrBadSnapshot
		}
		if a.current != "" && len(a.path) == 0 {
			return nil, ErrBadSnapshot
		}
		if a.current != "" && a.path[len(a.path)-1] != a.current {
			return nil, ErrBadSnapshot
		}
		expectedAtGate := false
		if a.current != "" && !a.ended {
			node := a.nodes[a.current]
			expectedAtGate = node.Gate
		}
		if a.atGate != expectedAtGate {
			return nil, ErrBadSnapshot
		}
		if a.ended {
			if a.atGate {
				return nil, ErrBadSnapshot
			}
			if a.current != "" && a.nodes[a.current].Gate {
				return nil, ErrBadSnapshot
			}
			if len(a.nextCandidatesLocked()) != 0 {
				return nil, ErrBadSnapshot
			}
		} else {
			available := a.nextCandidatesLocked()
			if a.current == "" && len(available) == 0 {
				return nil, ErrBadSnapshot
			}
			if a.current != "" && !a.atGate && len(available) == 0 {
				return nil, ErrBadSnapshot
			}
		}
	}

	for _, requestID := range a.path {
		if _, ok := a.nodes[requestID]; !ok {
			return nil, ErrBadSnapshot
		}
		if _, closed := a.closed[requestID]; closed {
			return nil, ErrBadSnapshot
		}
	}
	if len(snapshot.ChoiceRequests) != a.choices {
		return nil, ErrBadSnapshot
	}
	inPath := make(map[string]struct{}, len(a.path))
	for _, nodeID := range a.path {
		inPath[nodeID] = struct{}{}
	}
	for _, result := range snapshot.ChoiceRequests {
		if strings.TrimSpace(result.RequestID) == "" {
			return nil, ErrBadSnapshot
		}
		node, ok := a.nodes[result.NodeID]
		if !ok {
			return nil, ErrBadSnapshot
		}
		if result.Act != node.Act || result.Layer != node.Layer {
			return nil, ErrBadSnapshot
		}
		if _, ok := inPath[result.NodeID]; !ok {
			return nil, ErrBadSnapshot
		}
		if result.Choices < 1 || result.Choices > a.choices {
			return nil, ErrBadSnapshot
		}
		if result.Ended && (!a.ended || result.Choices != a.choices) {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := a.choiceRequests[result.RequestID]; duplicate {
			return nil, ErrBadSnapshot
		}
		a.choiceRequests[result.RequestID] = copyChoiceResult(result)
	}
	for _, result := range snapshot.GateRequests {
		if strings.TrimSpace(result.RequestID) == "" {
			return nil, ErrBadSnapshot
		}
		if result.FromAct < 1 || result.ToAct != result.FromAct+1 {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := a.gateRequests[result.RequestID]; duplicate {
			return nil, ErrBadSnapshot
		}
		a.gateRequests[result.RequestID] = copyGateResult(result)
	}

	return a, nil
}

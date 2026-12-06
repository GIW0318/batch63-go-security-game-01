package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// Errors reported while building the chain and while solving its links.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrInvalidConfig  = errors.New("invalid node mass")
	ErrInvalidNode    = errors.New("invalid node")
	ErrNodePinned     = errors.New("node is pinned")
	ErrNodeBudget     = errors.New("node budget exhausted")
	ErrInvalidLink    = errors.New("invalid link")
	ErrLinkExists     = errors.New("link already exists")
	ErrLinkBudget     = errors.New("link budget exhausted")
	ErrTensionLimit   = errors.New("tension limit above the configured cap")
	ErrBadSnapshot    = errors.New("malformed rope snapshot")
)

const (
	ropeSnapshotMagic   = "gsb-rope-link-solver"
	ropeSnapshotVersion = 1
)

// Vec2 is one planar position.
type Vec2 struct {
	X float64
	Y float64
}

// RopeConfig carries the per-step iteration budget, the node and link scale
// limits, and the cap for one link tension limit. Non-positive scale values
// fall back to one, except that the node scale never falls below two.
type RopeConfig struct {
	IterationsPerStep int
	MaxNodes          int
	MaxLinks          int
	MaxTensionLimit   float64
}

// NodeInfo describes one chain node.
type NodeInfo struct {
	Index  int
	Pos    Vec2
	Mass   float64
	Pinned bool
}

// LinkStatus describes one chain link and its accumulated tension.
type LinkStatus struct {
	Index        int
	A            int
	B            int
	MaxLength    float64
	TensionLimit float64
	Tension      float64
	Broken       bool
}

// StepReport describes the work done by one simulation step.
type StepReport struct {
	Step        int
	Corrections int
	Broken      []int
	Chains      int
	Residual    float64
}

// RopeStats reports the chain occupancy and the cumulative counters.
type RopeStats struct {
	Nodes  int
	Links  int
	Broken int
	Chains int
	Steps  int
}

type ropeNode struct {
	mass   float64
	pos    Vec2
	pinned bool
}

type ropeLink struct {
	a            int
	b            int
	maxLength    float64
	tensionLimit float64
	tension      float64
	broken       bool
}

// RopeLinkSolver owns the nodes, the links and the accumulated link tension.
type RopeLinkSolver struct {
	cfg RopeConfig
	mu  sync.Mutex

	nodes []ropeNode
	links []ropeLink
	steps int
}

// NewRopeLinkSolver builds an empty solver with the given limits.
func NewRopeLinkSolver(cfg RopeConfig) *RopeLinkSolver {
	return &RopeLinkSolver{cfg: normalizedConfig(cfg)}
}

// Config returns the limits the solver was built with.
func (s *RopeLinkSolver) Config() RopeConfig {
	return s.cfg
}

// AddNode appends one node and returns its index.
func (s *RopeLinkSolver) AddNode(mass float64, pos Vec2) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !(mass > 0) || math.IsInf(mass, 0) {
		return 0, ErrInvalidConfig
	}
	if len(s.nodes) >= s.cfg.MaxNodes {
		return 0, ErrNodeBudget
	}

	index := len(s.nodes)
	s.nodes = append(s.nodes, ropeNode{mass: mass, pos: pos})
	return index, nil
}

// PinNode marks one node as fixed.
func (s *RopeLinkSolver) PinNode(index int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.validNodeIndex(index) {
		return ErrInvalidNode
	}
	s.nodes[index].pinned = true
	return nil
}

// AddLink connects two nodes and returns the link index.
func (s *RopeLinkSolver) AddLink(a, b int, maxLength, tensionLimit float64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.validNodeIndex(a) || !s.validNodeIndex(b) || a == b {
		return 0, ErrInvalidLink
	}
	if s.linkExistsLocked(a, b) {
		return 0, ErrLinkExists
	}
	if !(maxLength > 0) || math.IsInf(maxLength, 0) ||
		!(tensionLimit > 0) || math.IsInf(tensionLimit, 0) {
		return 0, ErrInvalidLink
	}
	if exceedsTensionCap(tensionLimit, s.cfg.MaxTensionLimit) {
		return 0, ErrTensionLimit
	}
	if len(s.links) >= s.cfg.MaxLinks {
		return 0, ErrLinkBudget
	}

	index := len(s.links)
	s.links = append(s.links, ropeLink{
		a:            a,
		b:            b,
		maxLength:    maxLength,
		tensionLimit: tensionLimit,
	})
	return index, nil
}

// ApplyOffset moves one node before the next step.
func (s *RopeLinkSolver) ApplyOffset(index int, delta Vec2) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.validNodeIndex(index) {
		return ErrInvalidNode
	}
	if s.nodes[index].pinned {
		return ErrNodePinned
	}
	s.nodes[index].pos.X += delta.X
	s.nodes[index].pos.Y += delta.Y
	return nil
}

// Step runs the configured number of length-correction iterations.
func (s *RopeLinkSolver) Step() StepReport {
	s.mu.Lock()
	defer s.mu.Unlock()

	nextStep := s.steps + 1
	report := StepReport{Step: nextStep}
	rollback := func() StepReport {
		report.Corrections = 0
		report.Broken = nil
		s.steps = nextStep
		report.Chains = len(s.chainsLocked())
		report.Residual = s.residualLocked()
		return report
	}

	nodes := append([]ropeNode(nil), s.nodes...)
	links := append([]ropeLink(nil), s.links...)

	if !validNodeState(nodes) || !validLinkState(links, s.cfg) {
		// A malformed state cannot produce a meaningful correction. The step
		// still counts, but no partial state is retained.
		return rollback()
	}

	for iteration := 0; iteration < s.cfg.IterationsPerStep; iteration++ {
		for index := range links {
			link := &links[index]
			if link.broken {
				continue
			}

			a := &nodes[link.a]
			b := &nodes[link.b]
			dx := b.pos.X - a.pos.X
			dy := b.pos.Y - a.pos.Y
			length := math.Hypot(dx, dy)
			if math.IsNaN(length) || math.IsInf(length, 0) {
				return rollback()
			}

			excess := lengthExcess(length, link.maxLength)
			if excess <= 0 {
				continue
			}

			invA := 0.0
			invB := 0.0
			if !a.pinned {
				invA = 1 / a.mass
			}
			if !b.pinned {
				invB = 1 / b.mass
			}
			weight := invA + invB
			if weight == 0 || math.IsNaN(weight) || math.IsInf(weight, 0) {
				// Two pinned ends cannot absorb the excess.
				continue
			}

			ux := dx / length
			uy := dy / length
			aMove := excess * invA / weight
			bMove := excess * invB / weight

			newAX := a.pos.X + ux*aMove
			newAY := a.pos.Y + uy*aMove
			newBX := b.pos.X - ux*bMove
			newBY := b.pos.Y - uy*bMove
			if !finiteVec(newAX, newAY) || !finiteVec(newBX, newBY) {
				return rollback()
			}

			a.pos.X = newAX
			a.pos.Y = newAY
			b.pos.X = newBX
			b.pos.Y = newBY

			report.Corrections++
			link.tension += excess
			if math.IsNaN(link.tension) || math.IsInf(link.tension, 0) {
				return rollback()
			}
			if link.tension > link.tensionLimit {
				link.broken = true
				report.Broken = append(report.Broken, index)
			}
		}
	}

	s.nodes = nodes
	s.links = links
	s.steps = nextStep

	report.Chains = len(s.chainsLocked())
	report.Residual = s.residualLocked()
	return report
}

// NodePosition returns the current position of one node.
func (s *RopeLinkSolver) NodePosition(index int) (Vec2, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.validNodeIndex(index) {
		return Vec2{}, false
	}
	return s.nodes[index].pos, true
}

// LinkStatus returns the state of one link.
func (s *RopeLinkSolver) LinkStatus(index int) (LinkStatus, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if index < 0 || index >= len(s.links) {
		return LinkStatus{}, false
	}
	return s.linkStatusLocked(index), true
}

// Chains returns the connected components formed by unbroken links.
func (s *RopeLinkSolver) Chains() [][]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.chainsLocked()
}

// Stats reports the chain counters.
func (s *RopeLinkSolver) Stats() RopeStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	broken := 0
	for index := range s.links {
		if s.links[index].broken {
			broken++
		}
	}
	return RopeStats{
		Nodes:  len(s.nodes),
		Links:  len(s.links),
		Broken: broken,
		Chains: len(s.chainsLocked()),
		Steps:  s.steps,
	}
}

// Snapshot exports nodes, links, tensions and counters.
func (s *RopeLinkSolver) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !validNodeState(s.nodes) || !validLinkState(s.links, s.cfg) {
		return nil, ErrBadSnapshot
	}

	nodes := make([]NodeInfo, len(s.nodes))
	for index := range s.nodes {
		nodes[index] = NodeInfo{
			Index:  index,
			Pos:    s.nodes[index].pos,
			Mass:   s.nodes[index].mass,
			Pinned: s.nodes[index].pinned,
		}
	}

	links := make([]LinkStatus, len(s.links))
	for index := range s.links {
		links[index] = s.linkStatusLocked(index)
	}

	payload := struct {
		Magic   string       `json:"magic"`
		Version int          `json:"version"`
		Nodes   []NodeInfo   `json:"nodes"`
		Links   []LinkStatus `json:"links"`
		Steps   int          `json:"steps"`
	}{
		Magic:   ropeSnapshotMagic,
		Version: ropeSnapshotVersion,
		Nodes:   nodes,
		Links:   links,
		Steps:   s.steps,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole solver state from a snapshot.
func (s *RopeLinkSolver) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload struct {
		Magic   string       `json:"magic"`
		Version int          `json:"version"`
		Nodes   []NodeInfo   `json:"nodes"`
		Links   []LinkStatus `json:"links"`
		Steps   int          `json:"steps"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != ropeSnapshotMagic || payload.Version != ropeSnapshotVersion {
		return ErrBadSnapshot
	}
	if payload.Nodes == nil || payload.Links == nil {
		return ErrBadSnapshot
	}
	if payload.Steps < 0 || len(payload.Nodes) > s.cfg.MaxNodes || len(payload.Links) > s.cfg.MaxLinks {
		return ErrBadSnapshot
	}

	nodes := make([]ropeNode, len(payload.Nodes))
	for index := range payload.Nodes {
		info := payload.Nodes[index]
		if info.Index != index || !(info.Mass > 0) || math.IsInf(info.Mass, 0) ||
			!finiteVec(info.Pos.X, info.Pos.Y) {
			return ErrBadSnapshot
		}
		nodes[index] = ropeNode{mass: info.Mass, pos: info.Pos, pinned: info.Pinned}
	}

	links := make([]ropeLink, len(payload.Links))
	for index := range payload.Links {
		status := payload.Links[index]
		if status.Index != index ||
			!s.validNodeIndexFor(status.A, len(nodes)) ||
			!s.validNodeIndexFor(status.B, len(nodes)) ||
			status.A == status.B ||
			!(status.MaxLength > 0) || math.IsInf(status.MaxLength, 0) ||
			!(status.TensionLimit > 0) || math.IsInf(status.TensionLimit, 0) ||
			(status.Tension < 0) || math.IsNaN(status.Tension) || math.IsInf(status.Tension, 0) ||
			exceedsTensionCap(status.TensionLimit, s.cfg.MaxTensionLimit) {
			return ErrBadSnapshot
		}
		links[index] = ropeLink{
			a:            status.A,
			b:            status.B,
			maxLength:    status.MaxLength,
			tensionLimit: status.TensionLimit,
			tension:      status.Tension,
			broken:       status.Broken,
		}
	}

	for i := range links {
		for j := 0; j < i; j++ {
			if samePair(links[i].a, links[i].b, links[j].a, links[j].b) {
				return ErrBadSnapshot
			}
		}
		if !links[i].broken && links[i].tension > links[i].tensionLimit {
			return ErrBadSnapshot
		}
	}

	s.nodes = nodes
	s.links = links
	s.steps = payload.Steps
	return nil
}

func normalizedConfig(cfg RopeConfig) RopeConfig {
	if cfg.IterationsPerStep <= 0 {
		cfg.IterationsPerStep = 1
	}
	if cfg.MaxNodes < 2 {
		cfg.MaxNodes = 2
	}
	if cfg.MaxLinks <= 0 {
		cfg.MaxLinks = 1
	}
	return cfg
}

func (s *RopeLinkSolver) validNodeIndex(index int) bool {
	return index >= 0 && index < len(s.nodes)
}

func (s *RopeLinkSolver) validNodeIndexFor(index, count int) bool {
	return index >= 0 && index < count
}

func (s *RopeLinkSolver) linkExistsLocked(a, b int) bool {
	for index := range s.links {
		if samePair(a, b, s.links[index].a, s.links[index].b) {
			return true
		}
	}
	return false
}

func (s *RopeLinkSolver) linkStatusLocked(index int) LinkStatus {
	link := s.links[index]
	return LinkStatus{
		Index:        index,
		A:            link.a,
		B:            link.b,
		MaxLength:    link.maxLength,
		TensionLimit: link.tensionLimit,
		Tension:      link.tension,
		Broken:       link.broken,
	}
}

func (s *RopeLinkSolver) chainsLocked() [][]int {
	nodes := len(s.nodes)
	adjacency := make([][]int, nodes)
	for index := range s.links {
		link := &s.links[index]
		if link.broken {
			continue
		}
		adjacency[link.a] = append(adjacency[link.a], link.b)
		adjacency[link.b] = append(adjacency[link.b], link.a)
	}

	seen := make([]bool, nodes)
	components := make([][]int, 0)
	for start := 0; start < nodes; start++ {
		if seen[start] {
			continue
		}
		component := make([]int, 0)
		queue := []int{start}
		seen[start] = true
		for head := 0; head < len(queue); head++ {
			node := queue[head]
			component = append(component, node)
			for _, next := range adjacency[node] {
				if !seen[next] {
					seen[next] = true
					queue = append(queue, next)
				}
			}
		}
		sort.Ints(component)
		components = append(components, component)
	}
	sort.Slice(components, func(i, j int) bool {
		return components[i][0] < components[j][0]
	})
	return components
}

func (s *RopeLinkSolver) residualLocked() float64 {
	residual := 0.0
	for index := range s.links {
		link := &s.links[index]
		if link.broken {
			continue
		}
		a := &s.nodes[link.a]
		b := &s.nodes[link.b]
		length := math.Hypot(b.pos.X-a.pos.X, b.pos.Y-a.pos.Y)
		excess := lengthExcess(length, link.maxLength)
		if excess > 0 {
			residual += excess
		}
	}
	return residual
}

func lengthExcess(length, maxLength float64) float64 {
	excess := length - maxLength
	if excess <= 0 || math.IsNaN(excess) || math.IsInf(excess, 0) {
		return 0
	}

	// Treat only round-off-sized excess as resolved. This keeps a link that
	// was corrected to its target length from being corrected again solely
	// because of floating-point cancellation.
	scale := math.Max(math.Abs(length), math.Abs(maxLength))
	tolerance := 32 * (math.Nextafter(1, 2) - 1) * scale
	if excess <= tolerance {
		return 0
	}
	return excess
}

func validNodeState(nodes []ropeNode) bool {
	for index := range nodes {
		node := &nodes[index]
		if !(node.mass > 0) || math.IsInf(node.mass, 0) ||
			!finiteVec(node.pos.X, node.pos.Y) {
			return false
		}
	}
	return true
}

func validLinkState(links []ropeLink, cfg RopeConfig) bool {
	for index := range links {
		link := &links[index]
		if link.a < 0 || link.b < 0 || link.a == link.b ||
			!(link.maxLength > 0) || math.IsInf(link.maxLength, 0) ||
			!(link.tensionLimit > 0) || math.IsInf(link.tensionLimit, 0) ||
			link.tension < 0 || math.IsNaN(link.tension) || math.IsInf(link.tension, 0) ||
			exceedsTensionCap(link.tensionLimit, cfg.MaxTensionLimit) {
			return false
		}
		if !link.broken && link.tension > link.tensionLimit {
			return false
		}
	}
	return true
}

func finiteVec(x, y float64) bool {
	return !math.IsNaN(x) && !math.IsInf(x, 0) && !math.IsNaN(y) && !math.IsInf(y, 0)
}

func samePair(a, b, c, d int) bool {
	return (a == c && b == d) || (a == d && b == c)
}

func exceedsTensionCap(tensionLimit, cap float64) bool {
	if cap == 0 {
		return false
	}
	if math.IsNaN(cap) {
		return true
	}
	return tensionLimit > cap
}

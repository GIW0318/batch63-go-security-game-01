package task

import (
	"encoding/json"
	"errors"
)

// Errors reported while driving frame state and moving the filter through a
// snapshot.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBadSnapshot    = errors.New("malformed deblock snapshot")
	ErrFrameActive    = errors.New("frame already active")
	ErrNoActiveFrame  = errors.New("no active frame")
)

// DeblockConfig carries the per-frame edge budget, the fixed sample count per
// side, the QP difference threshold and the strength cap.
type DeblockConfig struct {
	EdgeBudget      int
	SamplesPerSide  int
	QPDiffThreshold int
	MaxStrength     int
}

// BlockEdge is one block boundary submitted for deblocking.
type BlockEdge struct {
	EdgeID         int
	FrameBoundary  bool
	Intra          bool
	MotionBoundary bool
	QPLeft         int
	QPRight        int
	Samples        []int
}

// EdgePlan reports what the filter did with one boundary.
type EdgePlan struct {
	EdgeID          int
	Strength        int
	Samples         []int
	Adjusted        bool
	Deferred        bool
	SkippedZero     bool
	SkippedBoundary bool
}

// DeblockFrameResult reports one sealed frame.
type DeblockFrameResult struct {
	FrameID         int
	Plans           []EdgePlan
	Processed       int
	Deferred        int
	SkippedZero     int
	SkippedBoundary int
}

// DeblockStats counts frames, edge and the dispositions applied to edges.
type DeblockStats struct {
	Frames          int
	Processed       int
	Deferred        int
	SkippedZero     int
	SkippedBoundary int
}

// snapshotPayload is the on-wire form of a filter snapshot.
type snapshotPayload struct {
	Version         int          `json:"version"`
	Active          bool         `json:"active"`
	FrameID         int          `json:"frame_id"`
	Cursor          int          `json:"cursor"`
	BudgetRemaining int          `json:"budget_remaining"`
	Plans           []EdgePlan   `json:"plans"`
	Pending         []BlockEdge  `json:"pending"`
	Stats           DeblockStats `json:"stats"`
}

const snapshotVersion = 1

// DeblockEdgeFilter computes boundary strengths and applies bounded sample
// corrections under a per-frame edge budget.
type DeblockEdgeFilter struct {
	cfg             DeblockConfig
	active          bool
	frameID         int
	cursor          int
	budgetRemaining int
	plans           []EdgePlan
	pending         []BlockEdge
	stats           DeblockStats
}

// NewDeblockEdgeFilter builds a filter from the supplied bounds.
func NewDeblockEdgeFilter(cfg DeblockConfig) (*DeblockEdgeFilter, error) {
	if cfg.EdgeBudget < 0 || cfg.SamplesPerSide <= 0 || cfg.QPDiffThreshold < 0 || cfg.MaxStrength < 0 {
		return nil, ErrInvalidRequest
	}
	return &DeblockEdgeFilter{
		cfg:             cfg,
		budgetRemaining: cfg.EdgeBudget,
	}, nil
}

// Config returns the bounds the filter was built with.
func (f *DeblockEdgeFilter) Config() DeblockConfig {
	return f.cfg
}

// BeginFrame opens a frame and restores the edge budget.
func (f *DeblockEdgeFilter) BeginFrame(frameID int) error {
	if f.active {
		return ErrFrameActive
	}
	if frameID < 0 {
		return ErrInvalidRequest
	}
	f.active = true
	f.frameID = frameID
	f.cursor = 0
	f.budgetRemaining = f.cfg.EdgeBudget
	f.plans = nil
	f.stats.Frames++
	return nil
}

// SubmitEdge computes the strength of one boundary and applies the bounded
// correction when the edge budget allows it.
func (f *DeblockEdgeFilter) SubmitEdge(edge BlockEdge) (EdgePlan, error) {
	if !f.active {
		return EdgePlan{}, ErrNoActiveFrame
	}
	if err := validateQP(edge.QPLeft, edge.QPRight); err != nil {
		return EdgePlan{}, err
	}

	plan := EdgePlan{
		EdgeID:  edge.EdgeID,
		Samples: copyInts(edge.Samples),
	}
	f.cursor++

	if edge.FrameBoundary {
		plan.SkippedBoundary = true
		f.stats.SkippedBoundary++
		f.plans = append(f.plans, plan)
		return plan, nil
	}

	strength := f.StrengthFor(edge)
	plan.Strength = strength
	if strength == 0 {
		plan.SkippedZero = true
		f.stats.SkippedZero++
		f.plans = append(f.plans, plan)
		return plan, nil
	}

	if err := validateSamples(edge.Samples, f.cfg.SamplesPerSide); err != nil {
		return EdgePlan{}, err
	}

	if f.budgetRemaining <= 0 {
		plan.Deferred = true
		f.pending = append(f.pending, copyEdge(edge))
		f.stats.Deferred++
		f.plans = append(f.plans, plan)
		return plan, nil
	}

	corrected, err := f.CorrectSamples(edge, strength)
	if err != nil {
		return EdgePlan{}, err
	}
	plan.Samples = corrected
	plan.Adjusted = !equalInts(corrected, edge.Samples)
	f.budgetRemaining--
	f.stats.Processed++
	f.plans = append(f.plans, plan)
	return plan, nil
}

// EndFrame seals the active frame and returns its summary.
func (f *DeblockEdgeFilter) EndFrame() (DeblockFrameResult, error) {
	if !f.active {
		return DeblockFrameResult{}, ErrNoActiveFrame
	}
	result := DeblockFrameResult{
		FrameID: f.frameID,
		Plans:   make([]EdgePlan, len(f.plans)),
	}
	for i, plan := range f.plans {
		result.Plans[i] = plan
		switch {
		case plan.Adjusted:
			result.Processed++
		case plan.Deferred:
			result.Deferred++
		case plan.SkippedZero:
			result.SkippedZero++
		case plan.SkippedBoundary:
			result.SkippedBoundary++
		}
	}
	f.active = false
	f.frameID = 0
	f.cursor = 0
	f.plans = nil
	f.budgetRemaining = f.cfg.EdgeBudget
	return result, nil
}

// StrengthFor returns the boundary strength derived from the two side QPs and
// the edge flags.
func (f *DeblockEdgeFilter) StrengthFor(edge BlockEdge) int {
	qp := edge.QPLeft
	if edge.QPRight < qp {
		qp = edge.QPRight
	}
	strength := qp / 16
	if edge.Intra {
		strength += 2
	}
	if edge.MotionBoundary {
		strength++
	}
	diff := edge.QPLeft - edge.QPRight
	if diff < 0 {
		diff = -diff
	}
	if diff > f.cfg.QPDiffThreshold {
		strength++
	}
	if strength > f.cfg.MaxStrength {
		strength = f.cfg.MaxStrength
	}
	if strength < 0 {
		strength = 0
	}
	return strength
}

// CorrectSamples applies the bounded correction to a copy of the edge samples.
func (f *DeblockEdgeFilter) CorrectSamples(edge BlockEdge, strength int) ([]int, error) {
	if strength < 0 {
		return nil, ErrInvalidRequest
	}
	if err := validateQP(edge.QPLeft, edge.QPRight); err != nil {
		return nil, err
	}
	if err := validateSamples(edge.Samples, f.cfg.SamplesPerSide); err != nil {
		return nil, err
	}
	corrected := copyInts(edge.Samples)
	if strength == 0 {
		return corrected, nil
	}
	sum := 0
	for _, value := range corrected {
		sum += value
	}
	mean := sum / len(corrected)
	for i, value := range corrected {
		delta := mean - value
		if delta > strength {
			delta = strength
		} else if delta < -strength {
			delta = -strength
		}
		value += delta
		if value < 0 {
			value = 0
		} else if value > 255 {
			value = 255
		}
		corrected[i] = value
	}
	return corrected, nil
}

// PendingEdges returns the edges deferred by the edge budget.
func (f *DeblockEdgeFilter) PendingEdges() []BlockEdge {
	pending := make([]BlockEdge, len(f.pending))
	for i, edge := range f.pending {
		pending[i] = copyEdge(edge)
	}
	return pending
}

// BudgetRemaining returns the remaining edge budget of the active frame.
func (f *DeblockEdgeFilter) BudgetRemaining() int {
	return f.budgetRemaining
}

// ActiveFrame returns the open frame identifier.
func (f *DeblockEdgeFilter) ActiveFrame() (int, bool) {
	return f.frameID, f.active
}

// Stats reports frame, edge and disposition counters.
func (f *DeblockEdgeFilter) Stats() DeblockStats {
	return f.stats
}

// Reset closes the active frame, clears deferred edges and statistics and
// restores the edge budget.
func (f *DeblockEdgeFilter) Reset() {
	f.active = false
	f.frameID = 0
	f.cursor = 0
	f.budgetRemaining = f.cfg.EdgeBudget
	f.plans = nil
	f.pending = nil
	f.stats = DeblockStats{}
}

// Snapshot exports the active frame, edge cursor, corrected samples, budget
// remainder and statistics.
func (f *DeblockEdgeFilter) Snapshot() ([]byte, error) {
	payload := snapshotPayload{
		Version:         snapshotVersion,
		Active:          f.active,
		FrameID:         f.frameID,
		Cursor:          f.cursor,
		BudgetRemaining: f.budgetRemaining,
		Plans:           make([]EdgePlan, len(f.plans)),
		Pending:         make([]BlockEdge, len(f.pending)),
		Stats:           f.stats,
	}
	for i, plan := range f.plans {
		payload.Plans[i] = EdgePlan{
			EdgeID:          plan.EdgeID,
			Strength:        plan.Strength,
			Samples:         copyInts(plan.Samples),
			Adjusted:        plan.Adjusted,
			Deferred:        plan.Deferred,
			SkippedZero:     plan.SkippedZero,
			SkippedBoundary: plan.SkippedBoundary,
		}
	}
	for i, edge := range f.pending {
		payload.Pending[i] = copyEdge(edge)
	}
	return json.Marshal(payload)
}

// Restore replaces filter state from a snapshot.
func (f *DeblockEdgeFilter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	plans := make([]EdgePlan, len(payload.Plans))
	for i, plan := range payload.Plans {
		plans[i] = EdgePlan{
			EdgeID:          plan.EdgeID,
			Strength:        plan.Strength,
			Samples:         copyInts(plan.Samples),
			Adjusted:        plan.Adjusted,
			Deferred:        plan.Deferred,
			SkippedZero:     plan.SkippedZero,
			SkippedBoundary: plan.SkippedBoundary,
		}
	}
	pending := make([]BlockEdge, len(payload.Pending))
	for i, edge := range payload.Pending {
		pending[i] = copyEdge(edge)
	}
	f.active = payload.Active
	f.frameID = payload.FrameID
	f.cursor = payload.Cursor
	f.budgetRemaining = payload.BudgetRemaining
	f.plans = plans
	f.pending = pending
	f.stats = payload.Stats
	return nil
}

func validateQP(qpLeft, qpRight int) error {
	if qpLeft < 0 || qpLeft > 63 || qpRight < 0 || qpRight > 63 {
		return ErrInvalidRequest
	}
	return nil
}

func validateSamples(samples []int, samplesPerSide int) error {
	if len(samples) != samplesPerSide*2 {
		return ErrInvalidRequest
	}
	for _, value := range samples {
		if value < 0 || value > 255 {
			return ErrInvalidRequest
		}
	}
	return nil
}

func copyInts(values []int) []int {
	if values == nil {
		return nil
	}
	copied := make([]int, len(values))
	copy(copied, values)
	return copied
}

func copyEdge(edge BlockEdge) BlockEdge {
	edge.Samples = copyInts(edge.Samples)
	return edge
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

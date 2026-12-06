package task

import (
	"encoding/json"
	"errors"
)

// Errors reported while building matrices, driving frame state and moving the
// planner through a snapshot.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBadSnapshot    = errors.New("malformed quantization snapshot")
	ErrMatrixExists   = errors.New("matrix already registered")
	ErrMatrixNotFound = errors.New("matrix not found")
	ErrFrameActive    = errors.New("frame already active")
	ErrNoActiveFrame  = errors.New("no active frame")
	ErrBlockCommitted = errors.New("block already committed")
)

// QPClass names the content class assigned to one block.
type QPClass string

const (
	QPClassFlat    QPClass = "flat"
	QPClassTexture QPClass = "texture"
	QPClassEdge    QPClass = "edge"
	QPClassNeutral QPClass = "neutral"
)

// QPConfig carries the allowed QP interval, block class thresholds, per-class
// offsets and the per-frame adjustment budget.
type QPConfig struct {
	MinQP            int
	MaxQP            int
	FlatThreshold    int
	TextureThreshold int
	FlatOffset       int
	TextureOffset    int
	EdgeOffset       int
	AdjustBudget     int
}

// QuantMatrix is one frequency scaling table bound to an image type and a
// resolution class.
type QuantMatrix struct {
	Name            string
	ImageType       string
	ResolutionClass string
	Weights         []int
}

// QPFrameHeader opens one frame with its matrix key and base QP.
type QPFrameHeader struct {
	FrameID         int
	ImageType       string
	ResolutionClass string
	BaseQP          int
}

// QPBlock describes one block waiting for its effective QP.
type QPBlock struct {
	BlockID   int
	Activity  int
	Edge      bool
	Frequency int
}

// QPBlockPlan reports the class, offset and effective QP of one block.
type QPBlockPlan struct {
	BlockID         int
	Class           QPClass
	Offset          int
	EffectiveQP     int
	Weight          int
	Adjusted        bool
	Clamped         bool
	BudgetExhausted bool
}

// QPFrameSummary reports one sealed frame.
type QPFrameSummary struct {
	FrameID         int
	Matrix          string
	BaseQP          int
	Blocks          []QPBlockPlan
	Adjusted        int
	Clamped         int
	BudgetExhausted int
}

// QPStats counts frames, blocks and the dispositions applied to blocks.
type QPStats struct {
	Frames          int
	Blocks          int
	Adjusted        int
	Clamped         int
	BudgetExhausted int
	Switches        int
}

const quantizationSnapshotVersion = 1

type matrixKey struct {
	ImageType       string
	ResolutionClass string
}

type quantizationSnapshot struct {
	Version        int           `json:"version"`
	Matrices       []QuantMatrix `json:"matrices"`
	CurrentMatrix  string        `json:"current_matrix"`
	PendingSwitch  string        `json:"pending_switch"`
	Active         bool          `json:"active"`
	Header         QPFrameHeader `json:"header"`
	SelectedMatrix QuantMatrix   `json:"selected_matrix"`
	Cursor         int           `json:"cursor"`
	BudgetUsed     int           `json:"budget_used"`
	Plans          []QPBlockPlan `json:"plans"`
	CommittedQP    map[int]int   `json:"committed_qp"`
	Stats          QPStats       `json:"stats"`
}

// QuantizationMatrixPlanner selects a quantization matrix per frame and assigns
// per-block QP offsets under a per-frame budget.
type QuantizationMatrixPlanner struct {
	cfg QPConfig

	matrices     []QuantMatrix
	matrixByName map[string]int
	matrixByKey  map[matrixKey]int

	currentMatrix string
	pendingSwitch string
	active        bool
	header        QPFrameHeader
	matrix        QuantMatrix

	cursor     int
	budgetUsed int
	plans      []QPBlockPlan
	committed  map[int]int
	stats      QPStats
}

// NewQuantizationMatrixPlanner builds a planner from the supplied bounds.
func NewQuantizationMatrixPlanner(cfg QPConfig) (*QuantizationMatrixPlanner, error) {
	if !validQPConfig(cfg) {
		return nil, ErrInvalidRequest
	}
	return &QuantizationMatrixPlanner{
		cfg:          cfg,
		matrixByName: make(map[string]int),
		matrixByKey:  make(map[matrixKey]int),
		committed:    make(map[int]int),
	}, nil
}

// Config returns the bounds the planner was built with.
func (p *QuantizationMatrixPlanner) Config() QPConfig {
	return p.cfg
}

// RegisterMatrix adds one quantization matrix to the planner.
func (p *QuantizationMatrixPlanner) RegisterMatrix(matrix QuantMatrix) error {
	if matrix.Name == "" || matrix.ImageType == "" || matrix.ResolutionClass == "" || len(matrix.Weights) == 0 {
		return ErrInvalidRequest
	}
	if _, exists := p.matrixByName[matrix.Name]; exists {
		return ErrMatrixExists
	}

	stored := cloneQuantMatrix(matrix)
	index := len(p.matrices)
	p.matrices = append(p.matrices, stored)
	p.matrixByName[stored.Name] = index
	key := matrixKey{ImageType: stored.ImageType, ResolutionClass: stored.ResolutionClass}
	if _, exists := p.matrixByKey[key]; !exists {
		p.matrixByKey[key] = index
	}
	return nil
}

// MatrixFor returns the matrix registered for an image type and resolution
// class.
func (p *QuantizationMatrixPlanner) MatrixFor(imageType, resolutionClass string) (QuantMatrix, bool) {
	index, ok := p.matrixByKey[matrixKey{ImageType: imageType, ResolutionClass: resolutionClass}]
	if !ok {
		return QuantMatrix{}, false
	}
	return cloneQuantMatrix(p.matrices[index]), true
}

// RequestMatrixSwitch queues a matrix override for the next frame.
func (p *QuantizationMatrixPlanner) RequestMatrixSwitch(name string) error {
	if _, ok := p.matrixByName[name]; !ok {
		return ErrMatrixNotFound
	}
	p.pendingSwitch = name
	return nil
}

// CurrentMatrix returns the matrix name used by the current or most recent
// frame.
func (p *QuantizationMatrixPlanner) CurrentMatrix() string {
	return p.currentMatrix
}

// BeginFrame opens a frame at a matrix boundary.
func (p *QuantizationMatrixPlanner) BeginFrame(header QPFrameHeader) error {
	if p.active {
		return ErrFrameActive
	}
	if header.FrameID < 0 || header.BaseQP < 0 || header.BaseQP > 63 {
		return ErrInvalidRequest
	}

	selected, err := p.selectFrameMatrix(header)
	if err != nil {
		return err
	}

	p.active = true
	p.header = header
	p.matrix = selected
	p.currentMatrix = selected.Name
	if p.pendingSwitch != "" {
		p.pendingSwitch = ""
		p.stats.Switches++
	}
	p.cursor = 0
	p.budgetUsed = 0
	p.plans = nil
	p.committed = make(map[int]int)
	p.stats.Frames++
	return nil
}

// PlanBlock classifies one block and commits its effective QP.
func (p *QuantizationMatrixPlanner) PlanBlock(block QPBlock) (QPBlockPlan, error) {
	if !p.active {
		return QPBlockPlan{}, ErrNoActiveFrame
	}
	if _, exists := p.committed[block.BlockID]; exists {
		return QPBlockPlan{}, ErrBlockCommitted
	}

	class, requestedOffset := classifyBlock(block, p.cfg)
	adjusted := false
	budgetExhausted := false
	appliedOffset := 0
	if requestedOffset != 0 {
		if p.budgetUsed < p.cfg.AdjustBudget {
			adjusted = true
			appliedOffset = requestedOffset
			p.budgetUsed++
		} else {
			budgetExhausted = true
		}
	}

	effectiveQP, clamped := clampQP(p.header.BaseQP+appliedOffset, p.cfg.MinQP, p.cfg.MaxQP)
	plan := QPBlockPlan{
		BlockID:         block.BlockID,
		Class:           class,
		Offset:          requestedOffset,
		EffectiveQP:     effectiveQP,
		Weight:          weightForBlock(p.matrix, block),
		Adjusted:        adjusted,
		Clamped:         clamped,
		BudgetExhausted: budgetExhausted,
	}

	p.plans = append(p.plans, plan)
	p.committed[block.BlockID] = effectiveQP
	p.cursor++
	p.stats.Blocks++
	if adjusted {
		p.stats.Adjusted++
	}
	if clamped {
		p.stats.Clamped++
	}
	if budgetExhausted {
		p.stats.BudgetExhausted++
	}
	return plan, nil
}

// EndFrame seals the active frame and returns its summary.
func (p *QuantizationMatrixPlanner) EndFrame() (QPFrameSummary, error) {
	if !p.active {
		return QPFrameSummary{}, ErrNoActiveFrame
	}

	summary := QPFrameSummary{
		FrameID: p.header.FrameID,
		Matrix:  p.currentMatrix,
		BaseQP:  p.header.BaseQP,
		Blocks:  clonePlans(p.plans),
	}
	for _, plan := range p.plans {
		if plan.Adjusted {
			summary.Adjusted++
		}
		if plan.Clamped {
			summary.Clamped++
		}
		if plan.BudgetExhausted {
			summary.BudgetExhausted++
		}
	}

	p.active = false
	return summary, nil
}

// CommittedQP returns the QP committed for a block in the current or most
// recent frame.
func (p *QuantizationMatrixPlanner) CommittedQP(blockID int) (int, bool) {
	qp, ok := p.committed[blockID]
	return qp, ok
}

// Stats reports frame, block and disposition counters.
func (p *QuantizationMatrixPlanner) Stats() QPStats {
	return p.stats
}

// Reset clears the active frame, committed blocks and statistics.
func (p *QuantizationMatrixPlanner) Reset() {
	p.active = false
	p.header = QPFrameHeader{}
	p.matrix = QuantMatrix{}
	p.currentMatrix = ""
	p.pendingSwitch = ""
	p.cursor = 0
	p.budgetUsed = 0
	p.plans = nil
	p.committed = make(map[int]int)
	p.stats = QPStats{}
}

// Snapshot exports matrices, the active frame cursor, committed QPs and
// statistics.
func (p *QuantizationMatrixPlanner) Snapshot() ([]byte, error) {
	payload := quantizationSnapshot{
		Version:        quantizationSnapshotVersion,
		Matrices:       cloneMatrices(p.matrices),
		CurrentMatrix:  p.currentMatrix,
		PendingSwitch:  p.pendingSwitch,
		Active:         p.active,
		Header:         p.header,
		SelectedMatrix: cloneQuantMatrix(p.matrix),
		Cursor:         p.cursor,
		BudgetUsed:     p.budgetUsed,
		Plans:          clonePlans(p.plans),
		CommittedQP:    cloneIntMap(p.committed),
		Stats:          p.stats,
	}
	return json.Marshal(payload)
}

// Restore replaces planner state from a snapshot.
func (p *QuantizationMatrixPlanner) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload quantizationSnapshot
	if err := json.Unmarshal(data, &payload); err != nil || payload.Version != quantizationSnapshotVersion {
		return ErrBadSnapshot
	}
	if !validSnapshot(payload, p.cfg) {
		return ErrBadSnapshot
	}

	matrices := cloneMatrices(payload.Matrices)
	byName := make(map[string]int, len(matrices))
	byKey := make(map[matrixKey]int, len(matrices))
	for index, matrix := range matrices {
		if _, exists := byName[matrix.Name]; exists {
			return ErrBadSnapshot
		}
		byName[matrix.Name] = index
		key := matrixKey{ImageType: matrix.ImageType, ResolutionClass: matrix.ResolutionClass}
		if _, exists := byKey[key]; !exists {
			byKey[key] = index
		}
	}

	committed := cloneIntMap(payload.CommittedQP)
	plans := clonePlans(payload.Plans)

	p.matrices = matrices
	p.matrixByName = byName
	p.matrixByKey = byKey
	p.currentMatrix = payload.CurrentMatrix
	p.pendingSwitch = payload.PendingSwitch
	p.active = payload.Active
	p.header = payload.Header
	p.matrix = cloneQuantMatrix(payload.SelectedMatrix)
	p.cursor = payload.Cursor
	p.budgetUsed = payload.BudgetUsed
	p.plans = plans
	p.committed = committed
	p.stats = payload.Stats
	return nil
}

func (p *QuantizationMatrixPlanner) selectFrameMatrix(header QPFrameHeader) (QuantMatrix, error) {
	if p.pendingSwitch != "" {
		index, ok := p.matrixByName[p.pendingSwitch]
		if !ok {
			return QuantMatrix{}, ErrMatrixNotFound
		}
		return cloneQuantMatrix(p.matrices[index]), nil
	}

	index, ok := p.matrixByKey[matrixKey{ImageType: header.ImageType, ResolutionClass: header.ResolutionClass}]
	if !ok {
		return QuantMatrix{}, ErrMatrixNotFound
	}
	return cloneQuantMatrix(p.matrices[index]), nil
}

func validQPConfig(cfg QPConfig) bool {
	return cfg.MinQP >= 0 &&
		cfg.MaxQP <= 63 &&
		cfg.MinQP <= cfg.MaxQP &&
		cfg.AdjustBudget >= 0 &&
		cfg.FlatThreshold <= cfg.TextureThreshold
}

func classifyBlock(block QPBlock, cfg QPConfig) (QPClass, int) {
	switch {
	case block.Edge:
		return QPClassEdge, cfg.EdgeOffset
	case block.Activity <= cfg.FlatThreshold:
		return QPClassFlat, cfg.FlatOffset
	case block.Activity > cfg.TextureThreshold:
		return QPClassTexture, cfg.TextureOffset
	default:
		return QPClassNeutral, 0
	}
}

func clampQP(qp, minQP, maxQP int) (int, bool) {
	if qp < minQP {
		return minQP, true
	}
	if qp > maxQP {
		return maxQP, true
	}
	return qp, false
}

func weightForBlock(matrix QuantMatrix, block QPBlock) int {
	weights := matrix.Weights
	if len(weights) == 0 {
		return 0
	}
	index := block.Frequency
	if index < 0 {
		index = 0
	}
	if index >= len(weights) {
		index = len(weights) - 1
	}
	return weights[index]
}

func validSnapshot(payload quantizationSnapshot, cfg QPConfig) bool {
	if payload.BudgetUsed < 0 || payload.BudgetUsed > cfg.AdjustBudget {
		return false
	}
	if payload.Cursor < 0 || payload.Cursor != len(payload.Plans) {
		return false
	}
	if payload.Active && (payload.Header.FrameID < 0 || payload.Header.BaseQP < 0 || payload.Header.BaseQP > 63) {
		return false
	}

	matrixNames := make(map[string]struct{}, len(payload.Matrices))
	for _, matrix := range payload.Matrices {
		if matrix.Name == "" || matrix.ImageType == "" || matrix.ResolutionClass == "" || len(matrix.Weights) == 0 {
			return false
		}
		if _, exists := matrixNames[matrix.Name]; exists {
			return false
		}
		matrixNames[matrix.Name] = struct{}{}
	}

	if payload.CurrentMatrix != "" {
		if _, ok := matrixNames[payload.CurrentMatrix]; !ok {
			return false
		}
	}
	if payload.PendingSwitch != "" {
		if _, ok := matrixNames[payload.PendingSwitch]; !ok {
			return false
		}
	}
	if len(payload.SelectedMatrix.Weights) > 0 {
		if _, ok := matrixNames[payload.SelectedMatrix.Name]; !ok {
			return false
		}
		if payload.CurrentMatrix != payload.SelectedMatrix.Name {
			return false
		}
	}

	seenBlocks := make(map[int]struct{}, len(payload.Plans))
	for _, plan := range payload.Plans {
		if _, exists := seenBlocks[plan.BlockID]; exists {
			return false
		}
		seenBlocks[plan.BlockID] = struct{}{}
		committedQP, ok := payload.CommittedQP[plan.BlockID]
		if !ok || committedQP != plan.EffectiveQP {
			return false
		}
	}
	for blockID, qp := range payload.CommittedQP {
		if qp < cfg.MinQP || qp > cfg.MaxQP {
			return false
		}
		if _, ok := seenBlocks[blockID]; !ok {
			return false
		}
	}
	return true
}

func cloneQuantMatrix(matrix QuantMatrix) QuantMatrix {
	matrix.Weights = append([]int(nil), matrix.Weights...)
	return matrix
}

func cloneMatrices(matrices []QuantMatrix) []QuantMatrix {
	if matrices == nil {
		return nil
	}
	result := make([]QuantMatrix, len(matrices))
	for index, matrix := range matrices {
		result[index] = cloneQuantMatrix(matrix)
	}
	return result
}

func clonePlans(plans []QPBlockPlan) []QPBlockPlan {
	if plans == nil {
		return nil
	}
	return append([]QPBlockPlan(nil), plans...)
}

func cloneIntMap(values map[int]int) map[int]int {
	result := make(map[int]int, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}

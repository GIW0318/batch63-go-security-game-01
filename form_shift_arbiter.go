package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

// Errors reported while shifting forms, using skills and restoring state.
var (
	ErrInvalidConfig  = errors.New("invalid form configuration")
	ErrInvalidRequest = errors.New("invalid form request")
	ErrInvalidFrame   = errors.New("invalid frame count")
	ErrInvalidForm    = errors.New("invalid form identifier")
	ErrSkillExists    = errors.New("skill already registered")
	ErrSkillNotFound  = errors.New("skill not found")
	ErrSkillLocked    = errors.New("skill locked to another form")
	ErrResourceShort  = errors.New("form resource insufficient")
	ErrSameForm       = errors.New("target form is the current form")
	ErrMorphLocked    = errors.New("morph window still running")
	ErrNotMorphing    = errors.New("not inside a morph window")
	ErrBadSnapshot    = errors.New("malformed form snapshot")
)

// FormID identifies one of the two forms of the character.
type FormID string

const (
	FormAlpha FormID = "alpha"
	FormBeta  FormID = "beta"
)

// ShiftConfig carries the pool cap, the carry percentage, the switch cost, the
// morph window length and the per-frame regeneration budget.
type ShiftConfig struct {
	PoolCap       int
	CarryPercent  int
	SwitchCost    int
	MorphFrames   int
	RegenPerFrame int
}

// FormState is the visible state of the character.
type FormState struct {
	Form      FormID
	Pool      int
	MorphLeft int
}

// SkillRequest registers a form-locked skill and its resource cost.
type SkillRequest struct {
	SkillID string
	Form    FormID
	Cost    int
}

// SkillUse is the result of one successful skill use.
type SkillUse struct {
	SkillID   string
	Form      FormID
	Cost      int
	PoolAfter int
}

// ShiftRequest asks to switch to the target form.
type ShiftRequest struct {
	RequestID string
	Target    FormID
}

// ShiftOutcome is the settled verdict of one switch request.
type ShiftOutcome struct {
	RequestID  string
	Form       FormID
	Pool       int
	TargetPool int
	MorphLeft  int
	Switched   bool
	Rejected   bool
}

// FormStats summarises pools, morph window and settlement counters.
type FormStats struct {
	Form      FormID
	PoolAlpha int
	PoolBeta  int
	MorphLeft int
	Shifts    int
	Rejected  int
	Skills    int
}

// FormShiftArbiter owns both form pools, the form-locked skills and the morph
// window that guards consecutive switches.
type FormShiftArbiter struct {
	cfg ShiftConfig

	mu        sync.Mutex
	frame     int
	form      FormID
	alphaPool int
	betaPool  int
	morphLeft int
	skills    map[string]SkillRequest
	requests  map[string]shiftSettlement
	shifts    int
	rejected  int
}

type shiftSettlement struct {
	outcome ShiftOutcome
	err     error
}

const (
	snapshotMagic   = "gsb.batch63-go-game-dev-03/form-shift-arbiter"
	snapshotVersion = 1

	settlementErrorShort = "resource_short"
	settlementErrorMorph = "morph_locked"
	settlementErrorSame  = "same_form"
)

type formShiftSnapshot struct {
	Magic     string                   `json:"magic"`
	Version   int                      `json:"version"`
	Form      FormID                   `json:"form"`
	AlphaPool int                      `json:"alpha_pool"`
	BetaPool  int                      `json:"beta_pool"`
	MorphLeft int                      `json:"morph_left"`
	Frame     int                      `json:"frame"`
	Skills    map[string]SkillRequest  `json:"skills"`
	Requests  map[string]snapshotShift `json:"requests"`
	Shifts    int                      `json:"shifts"`
	Rejected  int                      `json:"rejected"`
}

type snapshotShift struct {
	Outcome   ShiftOutcome `json:"outcome"`
	ErrorCode string       `json:"error_code,omitempty"`
}

// NewFormShiftArbiter builds an arbiter with the given configuration.
func NewFormShiftArbiter(cfg ShiftConfig) (*FormShiftArbiter, error) {
	if cfg.PoolCap <= 0 ||
		cfg.CarryPercent < 0 || cfg.CarryPercent > 100 ||
		cfg.SwitchCost < 0 ||
		cfg.MorphFrames <= 0 ||
		cfg.RegenPerFrame < 0 {
		return nil, ErrInvalidConfig
	}

	return &FormShiftArbiter{
		cfg:      cfg,
		form:     FormAlpha,
		skills:   make(map[string]SkillRequest),
		requests: make(map[string]shiftSettlement),
	}, nil
}

// Config returns the limits the arbiter was built with.
func (a *FormShiftArbiter) Config() ShiftConfig {
	return a.cfg
}

// SetFrame moves the logical frame counter.
func (a *FormShiftArbiter) SetFrame(frame int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.frame = frame
}

// Frame returns the current logical frame.
func (a *FormShiftArbiter) Frame() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frame
}

// Grant adds resource to one form pool up to the pool cap and returns the new
// amount.
func (a *FormShiftArbiter) Grant(form FormID, amount int) (int, error) {
	if !validForm(form) {
		return 0, ErrInvalidForm
	}
	if amount <= 0 {
		return 0, ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if form == FormAlpha {
		if room := a.cfg.PoolCap - a.alphaPool; amount > room {
			amount = room
		}
		a.alphaPool += amount
		return a.alphaPool, nil
	}

	if room := a.cfg.PoolCap - a.betaPool; amount > room {
		amount = room
	}
	a.betaPool += amount
	return a.betaPool, nil
}

// CurrentForm returns the active form, its pool and the morph frames left.
func (a *FormShiftArbiter) CurrentForm() FormState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.currentFormLocked()
}

// Pool returns the resource amount of one form.
func (a *FormShiftArbiter) Pool(form FormID) (int, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !validForm(form) {
		return 0, false
	}
	return a.poolLocked(form), true
}

// RegisterSkill registers a skill that is locked to one form.
func (a *FormShiftArbiter) RegisterSkill(req SkillRequest) error {
	if req.SkillID == "" || req.Cost < 0 {
		return ErrInvalidRequest
	}
	if !validForm(req.Form) {
		return ErrInvalidForm
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.skills[req.SkillID]; exists {
		return ErrSkillExists
	}
	a.skills[req.SkillID] = req
	return nil
}

// UseSkill consumes resource from the pool of the form that owns the skill.
func (a *FormShiftArbiter) UseSkill(skillID string) (SkillUse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	skill, ok := a.skills[skillID]
	if !ok {
		return SkillUse{}, ErrSkillNotFound
	}
	if skill.Form != a.form {
		return SkillUse{}, ErrSkillLocked
	}
	if a.poolLocked(skill.Form) < skill.Cost {
		return SkillUse{}, ErrResourceShort
	}

	if skill.Form == FormAlpha {
		a.alphaPool -= skill.Cost
	} else {
		a.betaPool -= skill.Cost
	}
	return SkillUse{
		SkillID:   skill.SkillID,
		Form:      skill.Form,
		Cost:      skill.Cost,
		PoolAfter: a.poolLocked(skill.Form),
	}, nil
}

// RequestShift settles one switch request, carrying converted resource to the
// target form and paying the switch cost.
func (a *FormShiftArbiter) RequestShift(req ShiftRequest) (ShiftOutcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if req.RequestID == "" {
		return ShiftOutcome{}, ErrInvalidRequest
	}
	if settled, ok := a.requests[req.RequestID]; ok {
		return settled.outcome, settled.err
	}
	if !validForm(req.Target) {
		return ShiftOutcome{}, ErrInvalidForm
	}

	outcome := ShiftOutcome{
		RequestID:  req.RequestID,
		Form:       a.form,
		Pool:       a.poolLocked(a.form),
		TargetPool: a.poolLocked(req.Target),
		MorphLeft:  a.morphLeft,
	}

	if a.morphLeft > 0 {
		outcome.Rejected = true
		return a.rememberShift(outcome, ErrMorphLocked)
	}
	if req.Target == a.form {
		outcome.Rejected = true
		return a.rememberShift(outcome, ErrSameForm)
	}

	sourceAfterCost := a.poolLocked(a.form) - a.cfg.SwitchCost
	if sourceAfterCost < 0 {
		outcome.Rejected = true
		return a.rememberShift(outcome, ErrResourceShort)
	}

	carried := carryAmount(sourceAfterCost, a.cfg.CarryPercent)
	targetPool := a.poolLocked(req.Target)
	if room := a.cfg.PoolCap - targetPool; carried > room {
		carried = room
	}
	targetPool += carried

	if a.form == FormAlpha {
		a.alphaPool = 0
	} else {
		a.betaPool = 0
	}
	if req.Target == FormAlpha {
		a.alphaPool = targetPool
	} else {
		a.betaPool = targetPool
	}
	a.form = req.Target
	a.morphLeft = a.cfg.MorphFrames
	a.shifts++

	outcome.Form = req.Target
	outcome.Pool = 0
	outcome.TargetPool = targetPool
	outcome.MorphLeft = a.morphLeft
	outcome.Switched = true
	a.requests[req.RequestID] = shiftSettlement{outcome: outcome}
	return outcome, nil
}

// Advance moves the frame counter, decreases the morph window and regenerates
// both pools.
func (a *FormShiftArbiter) Advance(frames int) (FormState, error) {
	if frames < 0 {
		return FormState{}, ErrInvalidFrame
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	for i := 0; i < frames; i++ {
		a.frame++
		if a.morphLeft > 0 {
			a.morphLeft--
		}
		a.regenerateLocked()
	}
	return a.currentFormLocked(), nil
}

// Defeat resets the character to the starting form when it is defeated inside
// the morph window.
func (a *FormShiftArbiter) Defeat() (FormState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.morphLeft == 0 {
		return FormState{}, ErrNotMorphing
	}
	a.form = FormAlpha
	a.betaPool = 0
	a.morphLeft = 0
	return a.currentFormLocked(), nil
}

// Stats reports both pools, the morph window and settlement counters.
func (a *FormShiftArbiter) Stats() FormStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return FormStats{
		Form:      a.form,
		PoolAlpha: a.alphaPool,
		PoolBeta:  a.betaPool,
		MorphLeft: a.morphLeft,
		Shifts:    a.shifts,
		Rejected:  a.rejected,
		Skills:    len(a.skills),
	}
}

// Snapshot exports the form, pools, morph window, skills and request records.
func (a *FormShiftArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := formShiftSnapshot{
		Magic:     snapshotMagic,
		Version:   snapshotVersion,
		Form:      a.form,
		AlphaPool: a.alphaPool,
		BetaPool:  a.betaPool,
		MorphLeft: a.morphLeft,
		Frame:     a.frame,
		Skills:    make(map[string]SkillRequest, len(a.skills)),
		Requests:  make(map[string]snapshotShift, len(a.requests)),
		Shifts:    a.shifts,
		Rejected:  a.rejected,
	}
	for id, skill := range a.skills {
		snapshot.Skills[id] = skill
	}
	for id, settled := range a.requests {
		snapshot.Requests[id] = snapshotShift{
			Outcome:   settled.outcome,
			ErrorCode: settlementErrorCode(settled.err),
		}
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *FormShiftArbiter) Restore(data []byte) error {
	snapshot, err := decodeFormShiftSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	skills, requests, err := a.validateSnapshot(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.form = snapshot.Form
	a.alphaPool = snapshot.AlphaPool
	a.betaPool = snapshot.BetaPool
	a.morphLeft = snapshot.MorphLeft
	a.frame = snapshot.Frame
	a.skills = skills
	a.requests = requests
	a.shifts = snapshot.Shifts
	a.rejected = snapshot.Rejected
	return nil
}

func validForm(form FormID) bool {
	return form == FormAlpha || form == FormBeta
}

func (a *FormShiftArbiter) poolLocked(form FormID) int {
	if form == FormAlpha {
		return a.alphaPool
	}
	return a.betaPool
}

func (a *FormShiftArbiter) currentFormLocked() FormState {
	return FormState{
		Form:      a.form,
		Pool:      a.poolLocked(a.form),
		MorphLeft: a.morphLeft,
	}
}

func (a *FormShiftArbiter) rememberShift(outcome ShiftOutcome, err error) (ShiftOutcome, error) {
	a.rejected++
	a.requests[outcome.RequestID] = shiftSettlement{outcome: outcome, err: err}
	return outcome, err
}

func (a *FormShiftArbiter) regenerateLocked() {
	if a.cfg.RegenPerFrame == 0 {
		return
	}
	if amount := a.cfg.RegenPerFrame; amount > a.cfg.PoolCap-a.alphaPool {
		a.alphaPool = a.cfg.PoolCap
	} else {
		a.alphaPool += amount
	}
	if amount := a.cfg.RegenPerFrame; amount > a.cfg.PoolCap-a.betaPool {
		a.betaPool = a.cfg.PoolCap
	} else {
		a.betaPool += amount
	}
}

func carryAmount(amount, percent int) int {
	if amount <= 0 || percent <= 0 {
		return 0
	}
	quotient := amount / 100
	remainder := amount % 100
	return quotient*percent + remainder*percent/100
}

func settlementErrorCode(err error) string {
	switch err {
	case nil:
		return ""
	case ErrResourceShort:
		return settlementErrorShort
	case ErrMorphLocked:
		return settlementErrorMorph
	case ErrSameForm:
		return settlementErrorSame
	default:
		return ""
	}
}

func settlementError(code string) (error, bool) {
	switch code {
	case "":
		return nil, true
	case settlementErrorShort:
		return ErrResourceShort, true
	case settlementErrorMorph:
		return ErrMorphLocked, true
	case settlementErrorSame:
		return ErrSameForm, true
	default:
		return nil, false
	}
}

func decodeFormShiftSnapshot(data []byte) (*formShiftSnapshot, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snapshot formShiftSnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	return &snapshot, nil
}

func (a *FormShiftArbiter) validateSnapshot(snapshot *formShiftSnapshot) (map[string]SkillRequest, map[string]shiftSettlement, error) {
	if !validForm(snapshot.Form) ||
		snapshot.AlphaPool < 0 || snapshot.AlphaPool > a.cfg.PoolCap ||
		snapshot.BetaPool < 0 || snapshot.BetaPool > a.cfg.PoolCap ||
		snapshot.MorphLeft < 0 || snapshot.MorphLeft > a.cfg.MorphFrames ||
		snapshot.Shifts < 0 || snapshot.Rejected < 0 {
		return nil, nil, ErrBadSnapshot
	}

	skills := make(map[string]SkillRequest, len(snapshot.Skills))
	for id, skill := range snapshot.Skills {
		if id == "" || skill.SkillID != id || !validForm(skill.Form) || skill.Cost < 0 {
			return nil, nil, ErrBadSnapshot
		}
		skills[id] = skill
	}

	requests := make(map[string]shiftSettlement, len(snapshot.Requests))
	successes := 0
	rejections := 0
	for id, recorded := range snapshot.Requests {
		settledErr, ok := settlementError(recorded.ErrorCode)
		if !ok || id == "" || recorded.Outcome.RequestID != id || !validForm(recorded.Outcome.Form) ||
			recorded.Outcome.Pool < 0 || recorded.Outcome.Pool > a.cfg.PoolCap ||
			recorded.Outcome.TargetPool < 0 || recorded.Outcome.TargetPool > a.cfg.PoolCap ||
			recorded.Outcome.MorphLeft < 0 || recorded.Outcome.MorphLeft > a.cfg.MorphFrames {
			return nil, nil, ErrBadSnapshot
		}
		if settledErr == nil {
			if !recorded.Outcome.Switched || recorded.Outcome.Rejected {
				return nil, nil, ErrBadSnapshot
			}
			successes++
		} else {
			if recorded.Outcome.Switched || !recorded.Outcome.Rejected {
				return nil, nil, ErrBadSnapshot
			}
			rejections++
		}
		requests[id] = shiftSettlement{outcome: recorded.Outcome, err: settledErr}
	}
	if snapshot.Shifts != successes || snapshot.Rejected != rejections {
		return nil, nil, ErrBadSnapshot
	}
	return skills, requests, nil
}

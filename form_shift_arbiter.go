package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg   ShiftConfig
	frame int
	mu    sync.Mutex
}

// NewFormShiftArbiter builds an arbiter with the given configuration.
func NewFormShiftArbiter(cfg ShiftConfig) (*FormShiftArbiter, error) {
	return &FormShiftArbiter{cfg: cfg}, nil
}

// Config returns the limits the arbiter was built with.
func (a *FormShiftArbiter) Config() ShiftConfig {
	return a.cfg
}

// SetFrame moves the logical frame counter.
func (a *FormShiftArbiter) SetFrame(frame int) {
}

// Frame returns the current logical frame.
func (a *FormShiftArbiter) Frame() int {
	return 0
}

// Grant adds resource to one form pool up to the pool cap and returns the new
// amount.
func (a *FormShiftArbiter) Grant(form FormID, amount int) (int, error) {
	return 0, errNotImplemented
}

// CurrentForm returns the active form, its pool and the morph frames left.
func (a *FormShiftArbiter) CurrentForm() FormState {
	return FormState{}
}

// Pool returns the resource amount of one form.
func (a *FormShiftArbiter) Pool(form FormID) (int, bool) {
	return 0, false
}

// RegisterSkill registers a skill that is locked to one form.
func (a *FormShiftArbiter) RegisterSkill(req SkillRequest) error {
	return errNotImplemented
}

// UseSkill consumes resource from the pool of the form that owns the skill.
func (a *FormShiftArbiter) UseSkill(skillID string) (SkillUse, error) {
	return SkillUse{}, errNotImplemented
}

// RequestShift settles one switch request, carrying converted resource to the
// target form and paying the switch cost.
func (a *FormShiftArbiter) RequestShift(req ShiftRequest) (ShiftOutcome, error) {
	return ShiftOutcome{}, errNotImplemented
}

// Advance moves the frame counter, decreases the morph window and regenerates
// both pools.
func (a *FormShiftArbiter) Advance(frames int) (FormState, error) {
	return FormState{}, errNotImplemented
}

// Defeat resets the character to the starting form when it is defeated inside
// the morph window.
func (a *FormShiftArbiter) Defeat() (FormState, error) {
	return FormState{}, errNotImplemented
}

// Stats reports both pools, the morph window and settlement counters.
func (a *FormShiftArbiter) Stats() FormStats {
	return FormStats{}
}

// Snapshot exports the form, pools, morph window, skills and request records.
func (a *FormShiftArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *FormShiftArbiter) Restore(data []byte) error {
	return errNotImplemented
}

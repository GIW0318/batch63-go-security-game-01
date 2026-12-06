package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while tightening the formatting policy and rendering kernel
// pointers.
var (
	ErrInvalidStrength = errors.New("unknown policy strength")
	ErrStrengthRelax   = errors.New("policy strength cannot be relaxed")
	ErrInvalidRequest  = errors.New("invalid format request")
	ErrBadSnapshot     = errors.New("malformed pointer format snapshot")
)

// KptrConfig carries the bounds on salt length, request context length and the
// number of format calls in one boot. Non-positive values mean no bound.
type KptrConfig struct {
	MaxSaltLength    int
	MaxContextLength int
	MaxFormatCalls   int
}

// PolicyStrength is the monotonic formatting policy strength of one boot.
type PolicyStrength int

// Policy strengths from the loosest to the strictest.
const (
	StrengthPermissive PolicyStrength = iota
	StrengthRestricted
	StrengthStrict
)

// OutputMode is one pointer rendering mode.
type OutputMode string

// Pointer output modes.
const (
	ModePlaintext OutputMode = "plaintext"
	ModeHashed    OutputMode = "hashed"
	ModeHidden    OutputMode = "hidden"
)

// FormatRequest is one pointer formatting request.
type FormatRequest struct {
	Pointer       uint64
	Privilege     int
	WantPlaintext bool
	Context       string
}

// FormatResult is the fixed width rendering of one pointer.
type FormatResult struct {
	Mode     OutputMode
	Rendered string
}

// KptrStats reports boot salt, policy and rendering counters.
type KptrStats struct {
	BootSaltLength int
	Strength       PolicyStrength
	HiddenMarks    int
	Formatted      uint64
	Plaintext      uint64
	Hashed         uint64
	Hidden         uint64
	Refused        uint64
}

// KptrFormatPolicyGuard owns the per-boot salt, the monotonic policy strength,
// the hidden pointer set and the rendering counters.
type KptrFormatPolicyGuard struct {
	salt string
	cfg  KptrConfig
	mu   sync.Mutex
}

// NewKptrFormatPolicyGuard builds a guard for one boot with the given salt.
func NewKptrFormatPolicyGuard(bootSalt string, cfg KptrConfig) *KptrFormatPolicyGuard {
	return &KptrFormatPolicyGuard{salt: bootSalt, cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *KptrFormatPolicyGuard) Config() KptrConfig {
	return g.cfg
}

// BootSalt returns the effective salt of this boot.
func (g *KptrFormatPolicyGuard) BootSalt() string {
	return ""
}

// Strength returns the policy strength currently in force.
func (g *KptrFormatPolicyGuard) Strength() PolicyStrength {
	return StrengthPermissive
}

// Tighten raises the policy strength; relaxing it is rejected.
func (g *KptrFormatPolicyGuard) Tighten(to PolicyStrength) error {
	return errNotImplemented
}

// Hide marks one pointer so that every rendering of it is hidden.
func (g *KptrFormatPolicyGuard) Hide(pointer uint64) error {
	return errNotImplemented
}

// IsHidden reports whether one pointer is marked hidden.
func (g *KptrFormatPolicyGuard) IsHidden(pointer uint64) bool {
	return false
}

// ModeFor reports the mode Format would use, without rendering or counting.
func (g *KptrFormatPolicyGuard) ModeFor(req FormatRequest) OutputMode {
	return OutputMode("")
}

// Format renders one pointer with fixed width output.
func (g *KptrFormatPolicyGuard) Format(req FormatRequest) (FormatResult, error) {
	return FormatResult{}, errNotImplemented
}

// HashOf returns the boot scoped hash of one pointer without counting a format
// call.
func (g *KptrFormatPolicyGuard) HashOf(pointer uint64) string {
	return ""
}

// Stats reports salt, policy and rendering counters.
func (g *KptrFormatPolicyGuard) Stats() KptrStats {
	return KptrStats{}
}

// Snapshot exports salt, strength, hidden pointers and counters.
func (g *KptrFormatPolicyGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *KptrFormatPolicyGuard) Restore(data []byte) error {
	return errNotImplemented
}

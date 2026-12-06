package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while setting poses and driving camera transitions.
var (
	ErrInvalidPose       = errors.New("invalid camera pose")
	ErrInvalidTransition = errors.New("invalid transition")
	ErrNoPose            = errors.New("no current pose")
	ErrNoTransition      = errors.New("no active transition")
	ErrBadSnapshot       = errors.New("malformed camera snapshot")
)

// Vec3 is one point or direction in world space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// Quat is a rotation quaternion in W, X, Y, Z order.
type Quat struct {
	W float64
	X float64
	Y float64
	Z float64
}

// CameraPose is the full camera state: position, rotation, field of view and
// clip planes.
type CameraPose struct {
	Position   Vec3
	Rotation   Quat
	FOVDegrees float64
	Near       float64
	Far        float64
}

// TransitionConfig carries the transition frame bound, the minimum clip gap
// and the fallback axis used for half-turn rotations.
type TransitionConfig struct {
	MaxTransitionFrames int
	MinClipGap          float64
	FallbackAxis        Vec3
}

// BlendState is the transition state of the blender.
type BlendState int

// Transition states.
const (
	BlendIdle BlendState = iota
	BlendTransitioning
)

// TransitionReport describes an accepted transition request.
type TransitionReport struct {
	Total   int
	Clamped bool
}

// AdvanceReport describes one advanced frame.
type AdvanceReport struct {
	Frame     int
	Total     int
	Remaining int
	Committed bool
}

// BlendStats reports camera transition counters.
type BlendStats struct {
	Transitions   int
	Interruptions int
	Committed     int
	Advanced      int
}

// CameraPoseBlender owns the current pose, the transition target and the
// transition progress.
type CameraPoseBlender struct {
	cfg TransitionConfig
	mu  sync.Mutex
}

// NewCameraPoseBlender builds an idle blender with the given configuration.
func NewCameraPoseBlender(cfg TransitionConfig) *CameraPoseBlender {
	return &CameraPoseBlender{cfg: cfg}
}

// QuatFromAxisAngle converts an axis and an angle in radians into a unit
// quaternion following the right-hand rule.
func QuatFromAxisAngle(axis Vec3, radians float64) (Quat, error) {
	return Quat{}, errNotImplemented
}

// QuatAngleBetween returns the shortest rotation angle in radians between two
// unit quaternions.
func QuatAngleBetween(a, b Quat) float64 {
	return 0
}

// Config returns the configuration the blender was created with.
func (b *CameraPoseBlender) Config() TransitionConfig {
	return b.cfg
}

// SetFallbackAxis replaces the axis used to disambiguate half-turn rotations.
func (b *CameraPoseBlender) SetFallbackAxis(axis Vec3) error {
	return errNotImplemented
}

// SetCurrent registers the initial camera pose.
func (b *CameraPoseBlender) SetCurrent(pose CameraPose) error {
	return errNotImplemented
}

// Current returns the pose currently exposed to renderers.
func (b *CameraPoseBlender) Current() CameraPose {
	return CameraPose{}
}

// RequestTransition registers a new target pose and transition length.
func (b *CameraPoseBlender) RequestTransition(target CameraPose, frames int) (TransitionReport, error) {
	return TransitionReport{}, errNotImplemented
}

// Advance moves the transition forward by one frame and returns the exposed
// pose.
func (b *CameraPoseBlender) Advance() (CameraPose, AdvanceReport, error) {
	return CameraPose{}, AdvanceReport{}, errNotImplemented
}

// State returns the current transition state.
func (b *CameraPoseBlender) State() BlendState {
	return BlendIdle
}

// Progress returns the elapsed and total transition frames.
func (b *CameraPoseBlender) Progress() (elapsed int, total int) {
	return 0, 0
}

// Stats reports transition counters.
func (b *CameraPoseBlender) Stats() BlendStats {
	return BlendStats{}
}

// Snapshot exports the transition start, current pose, target, frame counters
// and state.
func (b *CameraPoseBlender) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the blender state from a snapshot.
func (b *CameraPoseBlender) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops the current pose and any active transition.
func (b *CameraPoseBlender) Reset() {
}

package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
)

// Errors reported while submitting pitch frames and while moving scheduler
// state through a snapshot.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBadSnapshot    = errors.New("malformed pitch snapshot")
)

// PitchPhase names one stage of the per-frame pitch correction pipeline.
type PitchPhase string

const (
	PhaseSilence PitchPhase = "silence"
	PhaseAttack  PitchPhase = "attack"
	PhaseDetect  PitchPhase = "detect"
	PhaseSnap    PitchPhase = "snap"
	PhaseCorrect PitchPhase = "correct"
	PhaseHold    PitchPhase = "hold"
	PhaseRelease PitchPhase = "release"
)

// PitchConfig carries the reference pitch, confidence gate, glide bound,
// analysis window budget and the pitch range of one scheduler.
type PitchConfig struct {
	ReferenceHz         float64
	ConfidenceThreshold float64
	MaxGlideSemitones   float64
	AnalysisBudget      int
	LowSemitone         float64
	HighSemitone        float64
	ReleaseFrames       int
}

// PitchFrame is one analysis window aggregate submitted for correction.
type PitchFrame struct {
	FrameID    int
	BaseHz     float64
	Confidence float64
	Windows    int
}

// PitchDecision reports what the scheduler did with one frame.
type PitchDecision struct {
	FrameID             int
	Phase               PitchPhase
	DetectedSemitones   float64
	TargetSemitones     float64
	CorrectionSemitones float64
	OctaveShift         int
	Bypassed            bool
	BudgetClipped       bool
}

// PitchStats counts frames and the dispositions applied to them.
type PitchStats struct {
	Frames    int
	Corrected int
	Bypassed  int
	Clipped   int
	Releases  int
}

// PitchCorrectionScheduler turns a sequence of per-frame pitch measurements
// into snapped targets and bounded glide corrections.
type PitchCorrectionScheduler struct {
	cfg PitchConfig

	target       float64
	current      float64
	correction   float64
	hasTarget    bool
	phase        PitchPhase
	silenceCount int
	released     bool
	stats        PitchStats
}

// NewPitchCorrectionScheduler builds a scheduler from the supplied bounds.
func NewPitchCorrectionScheduler(cfg PitchConfig) *PitchCorrectionScheduler {
	scheduler := &PitchCorrectionScheduler{cfg: cfg}
	scheduler.Reset()
	return scheduler
}

// Config returns the bounds the scheduler was built with.
func (s *PitchCorrectionScheduler) Config() PitchConfig {
	return s.cfg
}

// Reset clears the target, glide position, release counter and statistics.
func (s *PitchCorrectionScheduler) Reset() {
	s.target = 0
	s.current = 0
	s.correction = 0
	s.hasTarget = false
	s.phase = PhaseSilence
	s.silenceCount = 0
	s.released = false
	s.stats = PitchStats{}
}

// SubmitFrame processes one aggregated analysis window group.
func (s *PitchCorrectionScheduler) SubmitFrame(frame PitchFrame) (PitchDecision, error) {
	if err := validatePitchFrame(frame); err != nil {
		return PitchDecision{}, err
	}

	if frame.BaseHz == 0 {
		return s.submitSilence(frame), nil
	}

	detected, err := s.HzToSemitone(frame.BaseHz)
	if err != nil {
		return PitchDecision{}, ErrInvalidRequest
	}

	s.stats.Frames++
	s.silenceCount = 0
	s.released = false

	decision := PitchDecision{
		FrameID:           frame.FrameID,
		DetectedSemitones: detected,
	}

	lowConfidence := frame.Confidence < s.cfg.ConfidenceThreshold
	overBudget := frame.Windows > s.cfg.AnalysisBudget
	if lowConfidence || overBudget {
		if lowConfidence {
			decision.Bypassed = true
			s.stats.Bypassed++
		}
		if overBudget {
			decision.BudgetClipped = true
			s.stats.Clipped++
		}

		decision.Phase = PhaseDetect
		decision.TargetSemitones = s.visibleTarget()
		decision.CorrectionSemitones = 0
		s.phase = decision.Phase
		s.correction = 0
		return decision, nil
	}

	target, octaveShift := s.octaveNormalizedTarget(detected)
	s.stats.Corrected++

	decision.TargetSemitones = target
	decision.OctaveShift = octaveShift

	if !s.hasTarget {
		s.hasTarget = true
		s.target = target
		s.current = detected
		s.correction = 0
		s.phase = PhaseAttack
	} else {
		s.target = target
		delta := target - s.current
		if maxGlide := s.cfg.MaxGlideSemitones; maxGlide >= 0 {
			if delta > maxGlide {
				delta = maxGlide
			} else if delta < -maxGlide {
				delta = -maxGlide
			}
		} else {
			delta = 0
		}
		s.current += delta
		if nearlyEqual(s.current, target) {
			s.current = target
		}
		s.correction = s.current - target
		if nearlyEqual(s.current, target) {
			s.correction = 0
			s.phase = PhaseHold
		} else {
			s.phase = PhaseCorrect
		}
	}

	decision.Phase = s.phase
	decision.CorrectionSemitones = s.correction
	return decision, nil
}

// CurrentTarget returns the snapped target pitch in semitones relative to the
// reference frequency.
func (s *PitchCorrectionScheduler) CurrentTarget() (float64, bool) {
	if !s.hasTarget {
		return 0, false
	}
	return s.target, true
}

// CurrentPitch returns the glide position reached by the scheduler.
func (s *PitchCorrectionScheduler) CurrentPitch() (float64, bool) {
	if !s.hasTarget {
		return 0, false
	}
	return s.current, true
}

// CurrentCorrection returns the correction amount applied to the last valid
// frame in semitones.
func (s *PitchCorrectionScheduler) CurrentCorrection() float64 {
	if !s.hasTarget {
		return 0
	}
	return s.correction
}

// Phase returns the phase reached after the most recent frame.
func (s *PitchCorrectionScheduler) Phase() PitchPhase {
	return s.phase
}

// SilenceCount returns the number of consecutive unvoiced frames.
func (s *PitchCorrectionScheduler) SilenceCount() int {
	return s.silenceCount
}

// Stats reports frame and disposition counters.
func (s *PitchCorrectionScheduler) Stats() PitchStats {
	return s.stats
}

// HzToSemitone converts a measured fundamental frequency into semitones
// relative to the configured reference frequency.
func (s *PitchCorrectionScheduler) HzToSemitone(hz float64) (float64, error) {
	if !isFinite(hz) || hz <= 0 || !isFinite(s.cfg.ReferenceHz) || s.cfg.ReferenceHz <= 0 {
		return 0, ErrInvalidRequest
	}
	semitones := 12 * math.Log2(hz/s.cfg.ReferenceHz)
	if !isFinite(semitones) {
		return 0, ErrInvalidRequest
	}
	return semitones, nil
}

// SnapSemitone pulls a semitone position onto the nearest semitone grid.
func (s *PitchCorrectionScheduler) SnapSemitone(semitones float64) float64 {
	if !isFinite(semitones) {
		return semitones
	}
	lower := math.Floor(semitones)
	if semitones-lower > 0.5 {
		return lower + 1
	}
	return lower
}

// Snapshot exports the target, glide position, correction amount, silence
// counter and statistics.
func (s *PitchCorrectionScheduler) Snapshot() ([]byte, error) {
	wire := pitchSnapshotWire{
		Version:      pointerOf(snapshotVersion),
		HasTarget:    pointerOf(s.hasTarget),
		Target:       pointerOf(s.target),
		Current:      pointerOf(s.current),
		Correction:   pointerOf(s.correction),
		SilenceCount: pointerOf(s.silenceCount),
		Stats:        pointerOf(s.stats),
		Phase:        pointerOf(s.phase),
		Released:     pointerOf(s.released),
	}
	return json.Marshal(wire)
}

// Restore replaces scheduler state from a snapshot.
func (s *PitchCorrectionScheduler) Restore(data []byte) error {
	if len(data) == 0 || !json.Valid(data) {
		return ErrBadSnapshot
	}

	var wire pitchSnapshotWire
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return ErrBadSnapshot
	}
	if wire.Version == nil || wire.HasTarget == nil || wire.Target == nil ||
		wire.Current == nil || wire.Correction == nil || wire.SilenceCount == nil ||
		wire.Stats == nil || wire.Phase == nil || wire.Released == nil {
		return ErrBadSnapshot
	}
	if *wire.Version != snapshotVersion || !validPitchPhase(*wire.Phase) {
		return ErrBadSnapshot
	}
	if !isFinite(*wire.Target) || !isFinite(*wire.Current) || !isFinite(*wire.Correction) {
		return ErrBadSnapshot
	}
	if *wire.SilenceCount < 0 || !validPitchStats(*wire.Stats) {
		return ErrBadSnapshot
	}
	if !*wire.HasTarget && (*wire.Target != 0 || *wire.Current != 0 || *wire.Correction != 0) {
		return ErrBadSnapshot
	}

	s.target = *wire.Target
	s.current = *wire.Current
	s.correction = *wire.Correction
	s.hasTarget = *wire.HasTarget
	s.silenceCount = *wire.SilenceCount
	s.stats = *wire.Stats
	s.phase = *wire.Phase
	s.released = *wire.Released
	return nil
}

const snapshotVersion = 1

type pitchSnapshotWire struct {
	Version      *int        `json:"version"`
	HasTarget    *bool       `json:"has_target"`
	Target       *float64    `json:"target_semitone"`
	Current      *float64    `json:"current_semitone"`
	Correction   *float64    `json:"correction_semitone"`
	SilenceCount *int        `json:"silence_count"`
	Stats        *PitchStats `json:"stats"`
	Phase        *PitchPhase `json:"phase"`
	Released     *bool       `json:"released"`
}

func pointerOf[T any](value T) *T {
	return &value
}

func validatePitchFrame(frame PitchFrame) error {
	if frame.FrameID < 0 || frame.Windows < 0 ||
		!isFinite(frame.BaseHz) || frame.BaseHz < 0 ||
		!isFinite(frame.Confidence) || frame.Confidence < 0 || frame.Confidence > 1 {
		return ErrInvalidRequest
	}
	return nil
}

func (s *PitchCorrectionScheduler) submitSilence(frame PitchFrame) PitchDecision {
	s.stats.Frames++
	s.silenceCount++
	s.correction = 0

	if s.silenceCount >= s.cfg.ReleaseFrames && !s.released {
		s.released = true
		s.hasTarget = false
		s.target = 0
		s.current = 0
		s.correction = 0
		s.stats.Releases++
	}

	if s.released {
		s.phase = PhaseRelease
	} else {
		s.phase = PhaseSilence
	}

	return PitchDecision{
		FrameID:             frame.FrameID,
		Phase:               s.phase,
		DetectedSemitones:   0,
		TargetSemitones:     s.visibleTarget(),
		CorrectionSemitones: 0,
	}
}

func (s *PitchCorrectionScheduler) visibleTarget() float64 {
	if !s.hasTarget {
		return 0
	}
	return s.target
}

func (s *PitchCorrectionScheduler) octaveNormalizedTarget(detected float64) (float64, int) {
	target := s.SnapSemitone(detected)
	low, high := s.cfg.LowSemitone, s.cfg.HighSemitone
	if !isFinite(low) || !isFinite(high) || low > high {
		return target, 0
	}

	const maxOctaveSteps = 128
	octaveShift := 0
	for target > high && octaveShift > -maxOctaveSteps {
		target -= 12
		octaveShift--
	}
	for target < low && octaveShift < maxOctaveSteps {
		target += 12
		octaveShift++
	}
	return target, octaveShift
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func nearlyEqual(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9
}

func validPitchPhase(phase PitchPhase) bool {
	switch phase {
	case PhaseSilence, PhaseAttack, PhaseDetect, PhaseSnap, PhaseCorrect, PhaseHold, PhaseRelease:
		return true
	default:
		return false
	}
}

func validPitchStats(stats PitchStats) bool {
	return stats.Frames >= 0 && stats.Corrected >= 0 && stats.Bypassed >= 0 &&
		stats.Clipped >= 0 && stats.Releases >= 0
}

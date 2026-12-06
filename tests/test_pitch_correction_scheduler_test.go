package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch63-go-game-av-01"
)

func basePitchConfig() impl.PitchConfig {
	return impl.PitchConfig{
		ReferenceHz:         440,
		ConfidenceThreshold: 0.6,
		MaxGlideSemitones:   1,
		AnalysisBudget:      4,
		LowSemitone:         -12,
		HighSemitone:        12,
		ReleaseFrames:       2,
	}
}

func hzAt(reference, semitones float64) float64 {
	return reference * math.Pow(2, semitones/12)
}

func mustDecision(t *testing.T, s *impl.PitchCorrectionScheduler, frame impl.PitchFrame) impl.PitchDecision {
	t.Helper()
	decision, err := s.SubmitFrame(frame)
	if err != nil {
		t.Fatalf("SubmitFrame(%+v) failed: %v", frame, err)
	}
	return decision
}

func TestConfigAndReset(t *testing.T) {
	cfg := basePitchConfig()
	s := impl.NewPitchCorrectionScheduler(cfg)
	if got := s.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	mustDecision(t, s, impl.PitchFrame{FrameID: 0, BaseHz: 440, Confidence: 0.9, Windows: 1})
	if _, ok := s.CurrentTarget(); !ok {
		t.Fatal("CurrentTarget() missed the target of a valid frame")
	}
	s.Reset()
	if _, ok := s.CurrentTarget(); ok {
		t.Fatal("Reset() kept the target")
	}
	if phase := s.Phase(); phase != impl.PhaseSilence {
		t.Fatalf("Phase() after reset = %q, want %q", phase, impl.PhaseSilence)
	}
	if stats := s.Stats(); stats != (impl.PitchStats{}) {
		t.Fatalf("Stats() after reset = %+v, want zero value", stats)
	}
}

func TestSubmitFrameRejectsInvalidInput(t *testing.T) {
	s := impl.NewPitchCorrectionScheduler(basePitchConfig())
	bad := []impl.PitchFrame{
		{FrameID: -1, BaseHz: 440, Confidence: 0.9},
		{FrameID: 0, BaseHz: -1, Confidence: 0.9},
		{FrameID: 0, BaseHz: 440, Confidence: 1.5},
		{FrameID: 0, BaseHz: 440, Confidence: -0.1},
		{FrameID: 0, BaseHz: 440, Confidence: 0.9, Windows: -2},
		{FrameID: 0, BaseHz: math.NaN(), Confidence: 0.9},
	}
	for _, frame := range bad {
		if _, err := s.SubmitFrame(frame); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("SubmitFrame(%+v) error = %v, want ErrInvalidRequest", frame, err)
		}
	}
	if stats := s.Stats(); stats != (impl.PitchStats{}) {
		t.Fatalf("Stats() after rejected frames = %+v, want zero value", stats)
	}
}

func TestHzToSemitoneRelativeToReference(t *testing.T) {
	s := impl.NewPitchCorrectionScheduler(basePitchConfig())
	cases := []struct {
		hz   float64
		want float64
	}{
		{220, -12},
		{440, 0},
		{880, 12},
		{554.3652619537442, 4},
	}
	for _, c := range cases {
		got, err := s.HzToSemitone(c.hz)
		if err != nil {
			t.Fatalf("HzToSemitone(%v) failed: %v", c.hz, err)
		}
		if math.Abs(got-c.want) > 1e-6 {
			t.Fatalf("HzToSemitone(%v) = %v, want %v", c.hz, got, c.want)
		}
	}
	for _, hz := range []float64{0, -10, math.Inf(1)} {
		if _, err := s.HzToSemitone(hz); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("HzToSemitone(%v) error = %v, want ErrInvalidRequest", hz, err)
		}
	}
}

func TestSnapSemitonePicksNearestGrid(t *testing.T) {
	s := impl.NewPitchCorrectionScheduler(basePitchConfig())
	cases := []struct {
		in   float64
		want float64
	}{
		{2.2, 2},
		{2.8, 3},
		{-2.2, -2},
		{-2.8, -3},
		{7.1, 7},
	}
	for _, c := range cases {
		if got := s.SnapSemitone(c.in); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("SnapSemitone(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestFirstValidFrameAttacksDetectedPitch(t *testing.T) {
	s := impl.NewPitchCorrectionScheduler(basePitchConfig())
	decision := mustDecision(t, s, impl.PitchFrame{FrameID: 0, BaseHz: 440, Confidence: 0.9, Windows: 1})
	if decision.Phase != impl.PhaseAttack {
		t.Fatalf("phase = %q, want %q", decision.Phase, impl.PhaseAttack)
	}
	if math.Abs(decision.TargetSemitones) > 1e-9 {
		t.Fatalf("target = %v semitones, want 0", decision.TargetSemitones)
	}
	if math.Abs(decision.CorrectionSemitones) > 1e-9 {
		t.Fatalf("correction = %v semitones, want 0", decision.CorrectionSemitones)
	}
	current, ok := s.CurrentPitch()
	if !ok || math.Abs(current) > 1e-9 {
		t.Fatalf("CurrentPitch() = %v/%v, want 0/true", current, ok)
	}
}

func TestGlideMovesOneSemitonePerFrame(t *testing.T) {
	s := impl.NewPitchCorrectionScheduler(basePitchConfig())
	mustDecision(t, s, impl.PitchFrame{FrameID: 0, BaseHz: 440, Confidence: 0.9, Windows: 1})

	first := mustDecision(t, s, impl.PitchFrame{FrameID: 1, BaseHz: hzAt(440, 3), Confidence: 0.9, Windows: 1})
	if math.Abs(first.CorrectionSemitones-(-2)) > 1e-6 {
		t.Fatalf("first correction = %v, want -2", first.CorrectionSemitones)
	}
	if current, _ := s.CurrentPitch(); math.Abs(current-1) > 1e-6 {
		t.Fatalf("pitch after first glide frame = %v, want 1", current)
	}

	second := mustDecision(t, s, impl.PitchFrame{FrameID: 2, BaseHz: hzAt(440, 3), Confidence: 0.9, Windows: 1})
	if math.Abs(second.CorrectionSemitones-(-1)) > 1e-6 {
		t.Fatalf("second correction = %v, want -1", second.CorrectionSemitones)
	}

	third := mustDecision(t, s, impl.PitchFrame{FrameID: 3, BaseHz: hzAt(440, 3), Confidence: 0.9, Windows: 1})
	if math.Abs(third.CorrectionSemitones) > 1e-6 {
		t.Fatalf("third correction = %v, want 0", third.CorrectionSemitones)
	}
	if third.Phase != impl.PhaseHold {
		t.Fatalf("phase after reaching target = %q, want %q", third.Phase, impl.PhaseHold)
	}
}

func TestLowConfidenceFrameBypassesCorrection(t *testing.T) {
	s := impl.NewPitchCorrectionScheduler(basePitchConfig())
	mustDecision(t, s, impl.PitchFrame{FrameID: 0, BaseHz: hzAt(440, 3), Confidence: 0.9, Windows: 1})

	decision := mustDecision(t, s, impl.PitchFrame{FrameID: 1, BaseHz: hzAt(440, 8), Confidence: 0.2, Windows: 1})
	if !decision.Bypassed {
		t.Fatal("low confidence frame was not marked bypassed")
	}
	if decision.BudgetClipped {
		t.Fatal("low confidence frame was marked budget clipped")
	}
	if math.Abs(decision.CorrectionSemitones) > 1e-9 {
		t.Fatalf("correction = %v, want 0 for a bypassed frame", decision.CorrectionSemitones)
	}
	if stats := s.Stats(); stats.Bypassed != 1 {
		t.Fatalf("bypassed count = %d, want 1", stats.Bypassed)
	}
}

func TestBudgetClippedFrameDoesNotAdvance(t *testing.T) {
	cfg := basePitchConfig()
	cfg.AnalysisBudget = 2
	s := impl.NewPitchCorrectionScheduler(cfg)
	mustDecision(t, s, impl.PitchFrame{FrameID: 0, BaseHz: 440, Confidence: 0.9, Windows: 1})

	decision := mustDecision(t, s, impl.PitchFrame{FrameID: 1, BaseHz: hzAt(440, 4), Confidence: 0.9, Windows: 3})
	if !decision.BudgetClipped {
		t.Fatal("frame above the analysis budget was not marked clipped")
	}
	if math.Abs(decision.CorrectionSemitones) > 1e-9 {
		t.Fatalf("correction = %v, want 0 for a clipped frame", decision.CorrectionSemitones)
	}
	if current, _ := s.CurrentPitch(); math.Abs(current) > 1e-9 {
		t.Fatalf("pitch after clipped frame = %v, want 0", current)
	}
	if stats := s.Stats(); stats.Clipped != 1 {
		t.Fatalf("clipped count = %d, want 1", stats.Clipped)
	}
}

func TestOctaveShiftBringsTargetIntoRange(t *testing.T) {
	cfg := basePitchConfig()
	cfg.LowSemitone = -12
	cfg.HighSemitone = 12
	s := impl.NewPitchCorrectionScheduler(cfg)
	mustDecision(t, s, impl.PitchFrame{FrameID: 0, BaseHz: 440, Confidence: 0.9, Windows: 1})

	decision := mustDecision(t, s, impl.PitchFrame{FrameID: 1, BaseHz: hzAt(440, 25), Confidence: 0.9, Windows: 1})
	if math.Abs(decision.TargetSemitones-1) > 1e-6 {
		t.Fatalf("target after octave shift = %v, want 1", decision.TargetSemitones)
	}
	if decision.OctaveShift != -2 {
		t.Fatalf("octave shift = %d, want -2", decision.OctaveShift)
	}
}

func TestUnvoicedFramesReleaseTarget(t *testing.T) {
	s := impl.NewPitchCorrectionScheduler(basePitchConfig())
	mustDecision(t, s, impl.PitchFrame{FrameID: 0, BaseHz: 440, Confidence: 0.9, Windows: 1})

	first := mustDecision(t, s, impl.PitchFrame{FrameID: 1, BaseHz: 0, Confidence: 0, Windows: 0})
	if first.Phase != impl.PhaseSilence {
		t.Fatalf("first unvoiced phase = %q, want %q", first.Phase, impl.PhaseSilence)
	}
	second := mustDecision(t, s, impl.PitchFrame{FrameID: 2, BaseHz: 0, Confidence: 0, Windows: 0})
	if second.Phase != impl.PhaseRelease {
		t.Fatalf("second unvoiced phase = %q, want %q", second.Phase, impl.PhaseRelease)
	}
	if _, ok := s.CurrentTarget(); ok {
		t.Fatal("CurrentTarget() still reports a target after release")
	}
	if stats := s.Stats(); stats.Releases != 1 {
		t.Fatalf("release count = %d, want 1", stats.Releases)
	}
}

func TestDeterministicDecisionsForSameSequence(t *testing.T) {
	frames := []impl.PitchFrame{
		{FrameID: 0, BaseHz: 440, Confidence: 0.9, Windows: 1},
		{FrameID: 1, BaseHz: hzAt(440, 3), Confidence: 0.9, Windows: 1},
		{FrameID: 2, BaseHz: hzAt(440, 3), Confidence: 0.9, Windows: 1},
		{FrameID: 3, BaseHz: hzAt(440, 3), Confidence: 0.9, Windows: 1},
		{FrameID: 4, BaseHz: hzAt(440, -5), Confidence: 0.9, Windows: 1},
	}
	first := impl.NewPitchCorrectionScheduler(basePitchConfig())
	second := impl.NewPitchCorrectionScheduler(basePitchConfig())
	for _, frame := range frames {
		a := mustDecision(t, first, frame)
		b := mustDecision(t, second, frame)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("decisions diverge for frame %d: %+v vs %+v", frame.FrameID, a, b)
		}
	}
	if !reflect.DeepEqual(first.Stats(), second.Stats()) {
		t.Fatalf("stats diverge: %+v vs %+v", first.Stats(), second.Stats())
	}
}

func TestSnapshotRestoreContinuesGlide(t *testing.T) {
	cfg := basePitchConfig()
	s := impl.NewPitchCorrectionScheduler(cfg)
	mustDecision(t, s, impl.PitchFrame{FrameID: 0, BaseHz: 440, Confidence: 0.9, Windows: 1})
	mustDecision(t, s, impl.PitchFrame{FrameID: 1, BaseHz: hzAt(440, 3), Confidence: 0.9, Windows: 1})

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := impl.NewPitchCorrectionScheduler(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if current, ok := restored.CurrentPitch(); !ok || math.Abs(current-1) > 1e-6 {
		t.Fatalf("restored pitch = %v/%v, want 1/true", current, ok)
	}
	decision := mustDecision(t, restored, impl.PitchFrame{FrameID: 2, BaseHz: hzAt(440, 3), Confidence: 0.9, Windows: 1})
	if math.Abs(decision.CorrectionSemitones-(-1)) > 1e-6 {
		t.Fatalf("correction after restore = %v, want -1", decision.CorrectionSemitones)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := impl.NewPitchCorrectionScheduler(basePitchConfig())
	mustDecision(t, s, impl.PitchFrame{FrameID: 0, BaseHz: 440, Confidence: 0.9, Windows: 1})
	before, ok := s.CurrentPitch()
	if !ok {
		t.Fatal("CurrentPitch() missed the initial glide position")
	}
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte(`{"version":99}`)} {
		if err := s.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	after, ok := s.CurrentPitch()
	if !ok || after != before {
		t.Fatalf("CurrentPitch() after rejected restores = %v/%v, want %v/true", after, ok, before)
	}
}

func TestStatsCountFramesAndDispositions(t *testing.T) {
	cfg := basePitchConfig()
	cfg.AnalysisBudget = 1
	s := impl.NewPitchCorrectionScheduler(cfg)
	mustDecision(t, s, impl.PitchFrame{FrameID: 0, BaseHz: 440, Confidence: 0.9, Windows: 1})
	mustDecision(t, s, impl.PitchFrame{FrameID: 1, BaseHz: 440, Confidence: 0.2, Windows: 1})
	mustDecision(t, s, impl.PitchFrame{FrameID: 2, BaseHz: hzAt(440, 2), Confidence: 0.9, Windows: 2})
	stats := s.Stats()
	if stats.Frames != 3 {
		t.Fatalf("frames = %d, want 3", stats.Frames)
	}
	if stats.Bypassed != 1 {
		t.Fatalf("bypassed = %d, want 1", stats.Bypassed)
	}
	if stats.Clipped != 1 {
		t.Fatalf("clipped = %d, want 1", stats.Clipped)
	}
}

func TestCurrentAccessorsFollowTarget(t *testing.T) {
	s := impl.NewPitchCorrectionScheduler(basePitchConfig())
	mustDecision(t, s, impl.PitchFrame{FrameID: 0, BaseHz: hzAt(440, 2), Confidence: 0.9, Windows: 1})
	target, ok := s.CurrentTarget()
	if !ok || math.Abs(target-2) > 1e-6 {
		t.Fatalf("CurrentTarget() = %v/%v, want 2/true", target, ok)
	}
	current, ok := s.CurrentPitch()
	if !ok || math.Abs(current-2) > 1e-6 {
		t.Fatalf("CurrentPitch() = %v/%v, want 2/true", current, ok)
	}
	if correction := s.CurrentCorrection(); math.Abs(correction) > 1e-9 {
		t.Fatalf("CurrentCorrection() = %v, want 0", correction)
	}
	if phase := s.Phase(); phase != impl.PhaseAttack {
		t.Fatalf("Phase() = %q, want %q", phase, impl.PhaseAttack)
	}
	if silence := s.SilenceCount(); silence != 0 {
		t.Fatalf("SilenceCount() = %d, want 0", silence)
	}
}

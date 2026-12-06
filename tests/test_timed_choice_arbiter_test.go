package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-06"
)

func newTimedChoiceArbiter() *impl.TimedChoiceArbiter {
	return impl.NewTimedChoiceArbiter(impl.TimedChoiceConfig{
		MaxCountdownFrames:   60,
		MaxOptionsPerSegment: 4,
		MaxPauseFrames:       30,
	})
}

func mustBeginSegment(t *testing.T, a *impl.TimedChoiceArbiter, segmentID string, frames int, branch string) {
	t.Helper()
	if err := a.BeginSegment(segmentID, frames, branch); err != nil {
		t.Fatalf("BeginSegment(%q, %d) error = %v, want nil", segmentID, frames, err)
	}
}

func mustAddOption(t *testing.T, a *impl.TimedChoiceArbiter, segmentID, optionID, label string) {
	t.Helper()
	if err := a.AddOption(segmentID, optionID, label); err != nil {
		t.Fatalf("AddOption(%q, %q) error = %v, want nil", segmentID, optionID, err)
	}
}

func mustStartCountdown(t *testing.T, a *impl.TimedChoiceArbiter, segmentID string) {
	t.Helper()
	if err := a.StartCountdown(segmentID); err != nil {
		t.Fatalf("StartCountdown(%q) error = %v, want nil", segmentID, err)
	}
}

func mustSubmitChoice(t *testing.T, a *impl.TimedChoiceArbiter, segmentID, optionID, requestID string) impl.ChoiceOutcome {
	t.Helper()
	outcome, err := a.SubmitChoice(segmentID, optionID, requestID)
	if err != nil {
		t.Fatalf("SubmitChoice(%q, %q, %q) error = %v, want nil", segmentID, optionID, requestID, err)
	}
	return outcome
}

func TestBeginSegmentValidatesAndRejectsDuplicates(t *testing.T) {
	a := newTimedChoiceArbiter()
	if err := a.BeginSegment(" ", 30, "branch-night"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank segment error = %v, want ErrInvalidRequest", err)
	}
	if err := a.BeginSegment("seg-1", 0, "branch-night"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero countdown error = %v, want ErrInvalidRequest", err)
	}
	if err := a.BeginSegment("seg-1", 30, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank default branch error = %v, want ErrInvalidRequest", err)
	}
	if err := a.BeginSegment("seg-over", 61, "branch-night"); !errors.Is(err, impl.ErrCountdownBudget) {
		t.Fatalf("over budget countdown error = %v, want ErrCountdownBudget", err)
	}
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	if err := a.BeginSegment("seg-1", 20, "branch-other"); !errors.Is(err, impl.ErrSegmentExists) {
		t.Fatalf("duplicate segment error = %v, want ErrSegmentExists", err)
	}
	if _, err := a.SegmentState("seg-missing"); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("unknown segment state error = %v, want ErrSegmentNotFound", err)
	}
}

func TestAddOptionValidatesAndCapsSegment(t *testing.T) {
	a := impl.NewTimedChoiceArbiter(impl.TimedChoiceConfig{
		MaxCountdownFrames:   60,
		MaxOptionsPerSegment: 3,
		MaxPauseFrames:       30,
	})
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	if err := a.AddOption("seg-1", " ", "A"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank option error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddOption("seg-1", "opt-a", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank label error = %v, want ErrInvalidRequest", err)
	}
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	if err := a.AddOption("seg-1", "opt-a", "Repeat"); !errors.Is(err, impl.ErrOptionExists) {
		t.Fatalf("duplicate option error = %v, want ErrOptionExists", err)
	}
	mustAddOption(t, a, "seg-1", "opt-b", "Stay silent")
	mustAddOption(t, a, "seg-1", "opt-c", "Leave")
	if err := a.AddOption("seg-1", "opt-d", "Extra"); !errors.Is(err, impl.ErrOptionsBudget) {
		t.Fatalf("fourth option error = %v, want ErrOptionsBudget", err)
	}
	options, err := a.Options("seg-1")
	if err != nil {
		t.Fatalf("Options error = %v, want nil", err)
	}
	if len(options) != 3 || options[0].OptionID != "opt-a" || options[2].Label != "Leave" {
		t.Fatalf("Options = %+v, want three options in insertion order", options)
	}
	if err := a.AddOption("seg-missing", "opt-x", "X"); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("unknown segment option error = %v, want ErrSegmentNotFound", err)
	}
}

func TestStartCountdownRequiresOptionsAndPendingState(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	if err := a.StartCountdown("seg-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("start without options error = %v, want ErrInvalidRequest", err)
	}
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	mustStartCountdown(t, a, "seg-1")
	state, err := a.SegmentState("seg-1")
	if err != nil {
		t.Fatalf("SegmentState error = %v, want nil", err)
	}
	if state.Status != impl.ChoiceCountdown || state.RemainingFrames != 30 || state.OptionCount != 1 {
		t.Fatalf("state = %+v, want countdown with 30 frames and one option", state)
	}
	if err := a.StartCountdown("seg-1"); !errors.Is(err, impl.ErrNotInteractive) {
		t.Fatalf("restart error = %v, want ErrNotInteractive", err)
	}
}

func TestSubmitChoiceResolvesPlayerBranch(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	mustAddOption(t, a, "seg-1", "opt-b", "Stay silent")
	mustStartCountdown(t, a, "seg-1")
	outcome := mustSubmitChoice(t, a, "seg-1", "opt-a", "req-1")
	if outcome.Status != impl.ChoiceSelected || outcome.ChosenOptionID != "opt-a" || outcome.ByDefault {
		t.Fatalf("outcome = %+v, want a player selection of opt-a", outcome)
	}
	if outcome.RequestID != "req-1" || outcome.DefaultBranch != "branch-night" {
		t.Fatalf("outcome identity = %+v, want request req-1 and branch-night", outcome)
	}
	stored, ok := a.Outcome("seg-1")
	if !ok || stored.ChosenOptionID != "opt-a" {
		t.Fatalf("Outcome = %+v/%v, want the resolved opt-a choice", stored, ok)
	}
	stats := a.Stats()
	if stats.PlayerChoices != 1 || stats.DefaultBranches != 0 || stats.Active != 0 {
		t.Fatalf("stats = %+v, want one player choice and no active segment", stats)
	}
}

func TestSubmitChoiceRejectsInvalidInput(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	mustStartCountdown(t, a, "seg-1")
	if _, err := a.SubmitChoice("seg-1", "opt-missing", "req-1"); !errors.Is(err, impl.ErrOptionNotFound) {
		t.Fatalf("unknown option error = %v, want ErrOptionNotFound", err)
	}
	if _, err := a.SubmitChoice("seg-1", "opt-a", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.SubmitChoice(" ", "opt-a", "req-2"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank segment error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.SubmitChoice("seg-missing", "opt-a", "req-3"); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("unknown segment error = %v, want ErrSegmentNotFound", err)
	}
	if stats := a.Stats(); stats.PlayerChoices != 0 {
		t.Fatalf("stats after rejected submissions = %+v, want no player choices", stats)
	}
}

func TestSubmitChoiceBeforeStartOrAfterEndIsRejected(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	if _, err := a.SubmitChoice("seg-1", "opt-a", "req-1"); !errors.Is(err, impl.ErrNotInteractive) {
		t.Fatalf("pending submission error = %v, want ErrNotInteractive", err)
	}
	if err := a.EndSegment("seg-1"); err != nil {
		t.Fatalf("EndSegment error = %v, want nil", err)
	}
	if _, ok := a.Outcome("seg-1"); ok {
		t.Fatal("ended segment reported a settled outcome")
	}
	if _, err := a.SubmitChoice("seg-1", "opt-a", "req-2"); !errors.Is(err, impl.ErrNotInteractive) {
		t.Fatalf("ended submission error = %v, want ErrNotInteractive", err)
	}
}

func TestDuplicateRequestReturnsFirstOutcome(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	mustAddOption(t, a, "seg-1", "opt-b", "Stay silent")
	mustStartCountdown(t, a, "seg-1")
	first := mustSubmitChoice(t, a, "seg-1", "opt-a", "req-dup")
	second := mustSubmitChoice(t, a, "seg-1", "opt-b", "req-dup")
	if second.ChosenOptionID != first.ChosenOptionID || second.ChosenOptionID != "opt-a" {
		t.Fatalf("replayed outcome = %+v, want the first choice opt-a", second)
	}
	if stats := a.Stats(); stats.PlayerChoices != 1 {
		t.Fatalf("stats after replay = %+v, want exactly one player choice", stats)
	}
}

func TestAdvanceFramesToZeroUsesDefaultBranch(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 5, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	mustStartCountdown(t, a, "seg-1")
	if err := a.AdvanceFrames("seg-1", 5); err != nil {
		t.Fatalf("AdvanceFrames error = %v, want nil", err)
	}
	outcome, ok := a.Outcome("seg-1")
	if !ok {
		t.Fatal("exhausted countdown did not settle an outcome")
	}
	if !outcome.ByDefault || outcome.Status != impl.ChoiceDefaulted || outcome.ChosenOptionID != "" {
		t.Fatalf("outcome = %+v, want a default settlement without a player option", outcome)
	}
	if outcome.DefaultBranch != "branch-night" || outcome.RequestID != "" {
		t.Fatalf("default outcome = %+v, want branch-night without a request", outcome)
	}
	stats := a.Stats()
	if stats.DefaultBranches != 1 {
		t.Fatalf("stats = %+v, want one default branch", stats)
	}
	if _, err := a.SubmitChoice("seg-1", "opt-a", "req-late"); !errors.Is(err, impl.ErrNotInteractive) {
		t.Fatalf("submission after default error = %v, want ErrNotInteractive", err)
	}
}

func TestAdvanceFramesRejectsInvalidCountsAndStates(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	if err := a.AdvanceFrames("seg-1", 1); !errors.Is(err, impl.ErrNotInteractive) {
		t.Fatalf("advance pending error = %v, want ErrNotInteractive", err)
	}
	mustStartCountdown(t, a, "seg-1")
	if err := a.AdvanceFrames("seg-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero advance error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AdvanceFrames("seg-1", -2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative advance error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AdvanceFrames("seg-missing", 1); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("unknown segment advance error = %v, want ErrSegmentNotFound", err)
	}
	mustSubmitChoice(t, a, "seg-1", "opt-a", "req-1")
	if err := a.AdvanceFrames("seg-1", 1); !errors.Is(err, impl.ErrNotInteractive) {
		t.Fatalf("advance after selection error = %v, want ErrNotInteractive", err)
	}
}

func TestPauseAndResumeReturnToCountdown(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	mustStartCountdown(t, a, "seg-1")
	if err := a.Pause("seg-1", 10); err != nil {
		t.Fatalf("Pause error = %v, want nil", err)
	}
	state, err := a.SegmentState("seg-1")
	if err != nil {
		t.Fatalf("SegmentState after pause error = %v", err)
	}
	if state.Status != impl.ChoiceFrozen || state.PauseFramesUsed != 10 {
		t.Fatalf("paused state = %+v, want frozen with 10 pause frames used", state)
	}
	if err := a.Pause("seg-1", 5); !errors.Is(err, impl.ErrNotInteractive) {
		t.Fatalf("second pause error = %v, want ErrNotInteractive", err)
	}
	if err := a.Resume("seg-1"); err != nil {
		t.Fatalf("Resume error = %v, want nil", err)
	}
	state, err = a.SegmentState("seg-1")
	if err != nil {
		t.Fatalf("SegmentState after resume error = %v", err)
	}
	if state.Status != impl.ChoiceCountdown {
		t.Fatalf("resumed state = %+v, want countdown", state)
	}
	outcome := mustSubmitChoice(t, a, "seg-1", "opt-a", "req-1")
	if outcome.ChosenOptionID != "opt-a" {
		t.Fatalf("outcome after resume = %+v, want opt-a", outcome)
	}
	if stats := a.Stats(); stats.PauseFramesUsed != 10 {
		t.Fatalf("stats after pause = %+v, want 10 pause frames", stats)
	}
}

func TestPauseBudgetRejectsFurtherPauses(t *testing.T) {
	a := impl.NewTimedChoiceArbiter(impl.TimedChoiceConfig{
		MaxCountdownFrames:   60,
		MaxOptionsPerSegment: 4,
		MaxPauseFrames:       12,
	})
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	mustStartCountdown(t, a, "seg-1")
	if err := a.Pause("seg-1", 8); err != nil {
		t.Fatalf("first pause error = %v, want nil", err)
	}
	if err := a.Resume("seg-1"); err != nil {
		t.Fatalf("resume error = %v, want nil", err)
	}
	if err := a.Pause("seg-1", 5); !errors.Is(err, impl.ErrPauseBudget) {
		t.Fatalf("over budget pause error = %v, want ErrPauseBudget", err)
	}
	state, err := a.SegmentState("seg-1")
	if err != nil {
		t.Fatalf("SegmentState after rejected pause error = %v", err)
	}
	if state.Status != impl.ChoiceCountdown || state.RemainingFrames != 30 {
		t.Fatalf("state after rejected pause = %+v, want countdown with 30 frames", state)
	}
	if err := a.AdvanceFrames("seg-1", 1); err != nil {
		t.Fatalf("AdvanceFrames after rejected pause error = %v, want nil", err)
	}
	state, err = a.SegmentState("seg-1")
	if err != nil {
		t.Fatalf("SegmentState after advance error = %v", err)
	}
	if state.RemainingFrames != 29 {
		t.Fatalf("remaining frames = %d, want 29", state.RemainingFrames)
	}
	if stats := a.Stats(); stats.PauseFramesUsed != 8 {
		t.Fatalf("stats after budget rejection = %+v, want 8 pause frames", stats)
	}
}

func TestEndSegmentClearsUnresolvedOptions(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	mustAddOption(t, a, "seg-1", "opt-b", "Stay silent")
	if err := a.EndSegment("seg-1"); err != nil {
		t.Fatalf("EndSegment error = %v, want nil", err)
	}
	options, err := a.Options("seg-1")
	if err != nil {
		t.Fatalf("Options after end error = %v, want nil", err)
	}
	if len(options) != 0 {
		t.Fatalf("options after end = %+v, want none", options)
	}
	state, err := a.SegmentState("seg-1")
	if err != nil {
		t.Fatalf("SegmentState after end error = %v", err)
	}
	if state.Status != impl.ChoiceEnded || state.OptionCount != 0 {
		t.Fatalf("ended state = %+v, want ended without options", state)
	}
	if err := a.EndSegment("seg-1"); !errors.Is(err, impl.ErrNotInteractive) {
		t.Fatalf("second end error = %v, want ErrNotInteractive", err)
	}
	if stats := a.Stats(); stats.Active != 0 || stats.Segments != 1 {
		t.Fatalf("stats after end = %+v, want one segment and no active segment", stats)
	}
}

func TestSnapshotRestorePreservesCountdownAndOutcome(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	mustAddOption(t, a, "seg-1", "opt-b", "Stay silent")
	mustStartCountdown(t, a, "seg-1")
	if err := a.AdvanceFrames("seg-1", 2); err != nil {
		t.Fatalf("AdvanceFrames error = %v, want nil", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := newTimedChoiceArbiter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	state, err := restored.SegmentState("seg-1")
	if err != nil {
		t.Fatalf("restored SegmentState error = %v", err)
	}
	if state.Status != impl.ChoiceCountdown || state.RemainingFrames != 28 || state.OptionCount != 2 {
		t.Fatalf("restored state = %+v, want countdown with 28 frames and two options", state)
	}
	outcome := mustSubmitChoice(t, restored, "seg-1", "opt-b", "req-restored")
	if outcome.ChosenOptionID != "opt-b" {
		t.Fatalf("restored outcome = %+v, want opt-b", outcome)
	}
	if stats := restored.Stats(); stats.PlayerChoices != 1 || stats.Segments != 1 {
		t.Fatalf("restored stats = %+v, want one segment and one player choice", stats)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	mustStartCountdown(t, a, "seg-1")
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	state, err := a.SegmentState("seg-1")
	if err != nil {
		t.Fatalf("SegmentState after bad restore error = %v", err)
	}
	if state.Status != impl.ChoiceCountdown || state.RemainingFrames != 30 {
		t.Fatalf("state after bad restore = %+v, want unchanged countdown", state)
	}
	outcome := mustSubmitChoice(t, a, "seg-1", "opt-a", "req-1")
	if outcome.ChosenOptionID != "opt-a" {
		t.Fatalf("outcome after bad restore = %+v, want opt-a", outcome)
	}
}

func TestConcurrentSubmitSettlesOneChoice(t *testing.T) {
	a := newTimedChoiceArbiter()
	mustBeginSegment(t, a, "seg-1", 30, "branch-night")
	mustAddOption(t, a, "seg-1", "opt-a", "Ask about the gate")
	mustAddOption(t, a, "seg-1", "opt-b", "Stay silent")
	mustStartCountdown(t, a, "seg-1")

	const workers = 16
	var wg sync.WaitGroup
	outcomes := make(chan impl.ChoiceOutcome, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outcome, err := a.SubmitChoice("seg-1", "opt-a", "req-race")
			outcomes <- outcome
			errs <- err
		}()
	}
	wg.Wait()
	close(outcomes)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent submission error = %v, want nil", err)
		}
	}
	for outcome := range outcomes {
		if outcome.Status != impl.ChoiceSelected || outcome.ChosenOptionID != "opt-a" {
			t.Fatalf("concurrent outcome = %+v, want the same opt-a selection", outcome)
		}
	}
	if stats := a.Stats(); stats.PlayerChoices != 1 {
		t.Fatalf("stats after concurrent submissions = %+v, want one player choice", stats)
	}
}

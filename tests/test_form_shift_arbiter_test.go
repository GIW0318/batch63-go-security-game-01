package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-03"
)

func newFormShifter(t *testing.T, cap, carry, cost, morph, regen int) *impl.FormShiftArbiter {
	t.Helper()
	a, err := impl.NewFormShiftArbiter(impl.ShiftConfig{
		PoolCap:       cap,
		CarryPercent:  carry,
		SwitchCost:    cost,
		MorphFrames:   morph,
		RegenPerFrame: regen,
	})
	if err != nil {
		t.Fatalf("NewFormShiftArbiter failed: %v", err)
	}
	return a
}

func mustGrant(t *testing.T, a *impl.FormShiftArbiter, form impl.FormID, amount int) int {
	t.Helper()
	got, err := a.Grant(form, amount)
	if err != nil {
		t.Fatalf("Grant(%s, %d) failed: %v", form, amount, err)
	}
	return got
}

func mustShift(t *testing.T, a *impl.FormShiftArbiter, requestID string, target impl.FormID) impl.ShiftOutcome {
	t.Helper()
	outcome, err := a.RequestShift(impl.ShiftRequest{RequestID: requestID, Target: target})
	if err != nil {
		t.Fatalf("RequestShift(%q, %s) failed: %v", requestID, target, err)
	}
	return outcome
}

func TestNewFormShiftArbiterValidatesConfig(t *testing.T) {
	bad := []impl.ShiftConfig{
		{PoolCap: 0, CarryPercent: 50, SwitchCost: 10, MorphFrames: 3, RegenPerFrame: 5},
		{PoolCap: 100, CarryPercent: -1, SwitchCost: 10, MorphFrames: 3, RegenPerFrame: 5},
		{PoolCap: 100, CarryPercent: 101, SwitchCost: 10, MorphFrames: 3, RegenPerFrame: 5},
		{PoolCap: 100, CarryPercent: 50, SwitchCost: -1, MorphFrames: 3, RegenPerFrame: 5},
		{PoolCap: 100, CarryPercent: 50, SwitchCost: 10, MorphFrames: 0, RegenPerFrame: 5},
		{PoolCap: 100, CarryPercent: 50, SwitchCost: 10, MorphFrames: 3, RegenPerFrame: -1},
	}
	for _, cfg := range bad {
		if _, err := impl.NewFormShiftArbiter(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	a, err := impl.NewFormShiftArbiter(impl.ShiftConfig{PoolCap: 100, CarryPercent: 50, SwitchCost: 10, MorphFrames: 3, RegenPerFrame: 5})
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if got := a.Config(); got.PoolCap != 100 || got.CarryPercent != 50 || got.SwitchCost != 10 || got.MorphFrames != 3 || got.RegenPerFrame != 5 {
		t.Fatalf("Config = %+v, want the constructor configuration", got)
	}
	state := a.CurrentForm()
	if state.Form != impl.FormAlpha || state.Pool != 0 || state.MorphLeft != 0 {
		t.Fatalf("initial form state = %+v, want alpha with an empty pool", state)
	}
	a.SetFrame(4)
	if got := a.Frame(); got != 4 {
		t.Fatalf("Frame = %d, want 4", got)
	}
}

func TestRegisterSkillValidatesFormAndDuplicates(t *testing.T) {
	a := newFormShifter(t, 100, 50, 10, 3, 5)
	bad := []impl.SkillRequest{
		{SkillID: "", Form: impl.FormAlpha, Cost: 10},
		{SkillID: "skill-a", Form: impl.FormID("gamma"), Cost: 10},
		{SkillID: "skill-a", Form: impl.FormAlpha, Cost: -1},
	}
	for _, req := range bad {
		if err := a.RegisterSkill(req); !errors.Is(err, impl.ErrInvalidRequest) && !errors.Is(err, impl.ErrInvalidForm) {
			t.Fatalf("RegisterSkill(%+v) error = %v, want a validation error", req, err)
		}
	}
	if err := a.RegisterSkill(impl.SkillRequest{SkillID: "skill-a", Form: impl.FormAlpha, Cost: 10}); err != nil {
		t.Fatalf("RegisterSkill failed: %v", err)
	}
	if err := a.RegisterSkill(impl.SkillRequest{SkillID: "skill-a", Form: impl.FormBeta, Cost: 5}); !errors.Is(err, impl.ErrSkillExists) {
		t.Fatalf("duplicate skill error = %v, want ErrSkillExists", err)
	}
	if err := a.RegisterSkill(impl.SkillRequest{SkillID: "skill-b", Form: impl.FormBeta, Cost: 5}); err != nil {
		t.Fatalf("second RegisterSkill failed: %v", err)
	}
	if stats := a.Stats(); stats.Skills != 2 {
		t.Fatalf("Stats.Skills = %d, want 2", stats.Skills)
	}
}

func TestUseSkillRequiresOwningFormAndResource(t *testing.T) {
	a := newFormShifter(t, 100, 50, 0, 3, 0)
	if err := a.RegisterSkill(impl.SkillRequest{SkillID: "skill-a", Form: impl.FormAlpha, Cost: 30}); err != nil {
		t.Fatalf("RegisterSkill failed: %v", err)
	}
	mustGrant(t, a, impl.FormAlpha, 20)
	mustGrant(t, a, impl.FormBeta, 50)
	if _, err := a.UseSkill("skill-a"); !errors.Is(err, impl.ErrResourceShort) {
		t.Fatalf("short resource error = %v, want ErrResourceShort", err)
	}
	if err := a.RegisterSkill(impl.SkillRequest{SkillID: "skill-b", Form: impl.FormBeta, Cost: 5}); err != nil {
		t.Fatalf("RegisterSkill(skill-b) failed: %v", err)
	}
	if _, err := a.UseSkill("skill-b"); !errors.Is(err, impl.ErrSkillLocked) {
		t.Fatalf("locked skill error = %v, want ErrSkillLocked", err)
	}
	if _, err := a.UseSkill("skill-missing"); !errors.Is(err, impl.ErrSkillNotFound) {
		t.Fatalf("unknown skill error = %v, want ErrSkillNotFound", err)
	}
	if got, _ := a.Pool(impl.FormAlpha); got != 20 {
		t.Fatalf("alpha pool = %d, want 20", got)
	}
	if got, _ := a.Pool(impl.FormBeta); got != 50 {
		t.Fatalf("beta pool = %d, want 50", got)
	}
}

func TestUseSkillDeductsOnlyOwningFormPool(t *testing.T) {
	a := newFormShifter(t, 100, 50, 0, 3, 0)
	if err := a.RegisterSkill(impl.SkillRequest{SkillID: "skill-a", Form: impl.FormAlpha, Cost: 10}); err != nil {
		t.Fatalf("RegisterSkill failed: %v", err)
	}
	mustGrant(t, a, impl.FormAlpha, 40)
	mustGrant(t, a, impl.FormBeta, 50)
	use, err := a.UseSkill("skill-a")
	if err != nil {
		t.Fatalf("UseSkill failed: %v", err)
	}
	if use.SkillID != "skill-a" || use.Form != impl.FormAlpha || use.Cost != 10 || use.PoolAfter != 30 {
		t.Fatalf("skill use = %+v, want skill-a alpha cost 10 with 30 left", use)
	}
	if got, _ := a.Pool(impl.FormAlpha); got != 30 {
		t.Fatalf("alpha pool = %d, want 30", got)
	}
	if got, _ := a.Pool(impl.FormBeta); got != 50 {
		t.Fatalf("beta pool = %d, want 50", got)
	}
	if use, err := a.UseSkill("skill-a"); err != nil || use.PoolAfter != 20 {
		t.Fatalf("second skill use = %+v/%v, want 20 left", use, err)
	}
}

func TestRequestShiftCarriesResourceAndPaysCost(t *testing.T) {
	a := newFormShifter(t, 100, 50, 10, 3, 0)
	mustGrant(t, a, impl.FormAlpha, 100)
	mustGrant(t, a, impl.FormBeta, 20)
	outcome := mustShift(t, a, "shift-1", impl.FormBeta)
	if !outcome.Switched || outcome.Rejected {
		t.Fatalf("outcome = %+v, want a successful switch", outcome)
	}
	if outcome.Form != impl.FormBeta || outcome.Pool != 0 || outcome.TargetPool != 65 || outcome.MorphLeft != 3 {
		t.Fatalf("outcome = %+v, want beta with 65 pool and three morph frames", outcome)
	}
	if got, _ := a.Pool(impl.FormAlpha); got != 0 {
		t.Fatalf("alpha pool = %d, want 0 after the switch", got)
	}
	if got, _ := a.Pool(impl.FormBeta); got != 65 {
		t.Fatalf("beta pool = %d, want 65", got)
	}
	state := a.CurrentForm()
	if state.Form != impl.FormBeta || state.Pool != 65 || state.MorphLeft != 3 {
		t.Fatalf("CurrentForm = %+v, want beta with 65 pool and three morph frames", state)
	}
	if stats := a.Stats(); stats.Shifts != 1 || stats.PoolAlpha != 0 || stats.PoolBeta != 65 {
		t.Fatalf("stats = %+v, want one shift and the converted pools", stats)
	}
}

func TestRequestShiftRejectsInsufficientResourceWithoutCost(t *testing.T) {
	a := newFormShifter(t, 100, 50, 10, 3, 0)
	mustGrant(t, a, impl.FormAlpha, 5)
	mustGrant(t, a, impl.FormBeta, 20)
	if _, err := a.RequestShift(impl.ShiftRequest{RequestID: "shift-1", Target: impl.FormBeta}); !errors.Is(err, impl.ErrResourceShort) {
		t.Fatalf("insufficient switch error = %v, want ErrResourceShort", err)
	}
	if got, _ := a.Pool(impl.FormAlpha); got != 5 {
		t.Fatalf("alpha pool = %d, want the cost not deducted", got)
	}
	if got, _ := a.Pool(impl.FormBeta); got != 20 {
		t.Fatalf("beta pool = %d, want the target pool unchanged", got)
	}
	state := a.CurrentForm()
	if state.Form != impl.FormAlpha || state.Pool != 5 || state.MorphLeft != 0 {
		t.Fatalf("CurrentForm after rejection = %+v, want alpha with 5", state)
	}
	if stats := a.Stats(); stats.Shifts != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after rejection = %+v, want one rejected request", stats)
	}
}

func TestRequestShiftIsIdempotentByRequestID(t *testing.T) {
	a := newFormShifter(t, 100, 50, 10, 3, 0)
	mustGrant(t, a, impl.FormAlpha, 100)
	first := mustShift(t, a, "shift-1", impl.FormBeta)
	replay := mustShift(t, a, "shift-1", impl.FormBeta)
	if replay.Form != first.Form || replay.TargetPool != first.TargetPool || replay.MorphLeft != first.MorphLeft {
		t.Fatalf("replay outcome = %+v, want %+v", replay, first)
	}
	if got, _ := a.Pool(impl.FormAlpha); got != 0 {
		t.Fatalf("alpha pool after replay = %d, want 0", got)
	}
	if got, _ := a.Pool(impl.FormBeta); got != 45 {
		t.Fatalf("beta pool after replay = %d, want 45", got)
	}
	if state := a.CurrentForm(); state.MorphLeft != 3 {
		t.Fatalf("morph left after replay = %d, want 3", state.MorphLeft)
	}
	if stats := a.Stats(); stats.Shifts != 1 {
		t.Fatalf("Shifts after replay = %d, want 1", stats.Shifts)
	}
}

func TestRequestShiftRejectedInsideMorphWindow(t *testing.T) {
	a := newFormShifter(t, 100, 50, 10, 3, 0)
	mustGrant(t, a, impl.FormAlpha, 100)
	mustShift(t, a, "shift-1", impl.FormBeta)
	if _, err := a.RequestShift(impl.ShiftRequest{RequestID: "shift-2", Target: impl.FormAlpha}); !errors.Is(err, impl.ErrMorphLocked) {
		t.Fatalf("switch inside morph error = %v, want ErrMorphLocked", err)
	}
	if got, _ := a.Pool(impl.FormBeta); got != 45 {
		t.Fatalf("beta pool after rejection = %d, want 45", got)
	}
	if stats := a.Stats(); stats.Shifts != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one shift and one rejection", stats)
	}
	if _, err := a.Advance(4); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if _, err := a.RequestShift(impl.ShiftRequest{RequestID: "shift-2", Target: impl.FormAlpha}); !errors.Is(err, impl.ErrMorphLocked) {
		t.Fatalf("replayed rejection error = %v, want the settled ErrMorphLocked", err)
	}
	if state := a.CurrentForm(); state.Form != impl.FormBeta || state.MorphLeft != 0 {
		t.Fatalf("CurrentForm after replay = %+v, want beta with the morph window closed", state)
	}
	if stats := a.Stats(); stats.Shifts != 1 {
		t.Fatalf("Shifts after replay = %d, want 1", stats.Shifts)
	}
}

func TestRequestShiftRejectsSameForm(t *testing.T) {
	a := newFormShifter(t, 100, 50, 10, 3, 0)
	if _, err := a.RequestShift(impl.ShiftRequest{RequestID: "shift-1", Target: impl.FormAlpha}); !errors.Is(err, impl.ErrSameForm) {
		t.Fatalf("same form error = %v, want ErrSameForm", err)
	}
	if state := a.CurrentForm(); state.Form != impl.FormAlpha || state.MorphLeft != 0 {
		t.Fatalf("CurrentForm = %+v, want alpha with no morph window", state)
	}
	if stats := a.Stats(); stats.Shifts != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want no shift and one rejection", stats)
	}
}

func TestAdvanceEndsMorphWindowAndRegeneratesPools(t *testing.T) {
	a := newFormShifter(t, 100, 50, 0, 3, 5)
	mustGrant(t, a, impl.FormAlpha, 100)
	mustGrant(t, a, impl.FormBeta, 60)
	mustShift(t, a, "shift-1", impl.FormBeta)
	state, err := a.Advance(2)
	if err != nil {
		t.Fatalf("Advance(2) failed: %v", err)
	}
	if state.Form != impl.FormBeta || state.Pool != 100 || state.MorphLeft != 1 {
		t.Fatalf("state after two frames = %+v, want beta 100 with one morph frame", state)
	}
	if got, _ := a.Pool(impl.FormAlpha); got != 10 {
		t.Fatalf("alpha pool = %d, want 10 regenerated frames", got)
	}
	state, err = a.Advance(1)
	if err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	if state.MorphLeft != 0 {
		t.Fatalf("morph left = %d, want 0", state.MorphLeft)
	}
	if got, _ := a.Pool(impl.FormAlpha); got != 15 {
		t.Fatalf("alpha pool = %d, want 15", got)
	}
	if got, _ := a.Pool(impl.FormBeta); got != 100 {
		t.Fatalf("beta pool = %d, want the cap of 100", got)
	}
	if _, err := a.Advance(-1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("Advance(-1) error = %v, want ErrInvalidFrame", err)
	}
	if got, _ := a.Pool(impl.FormAlpha); got != 15 {
		t.Fatalf("alpha pool after failed advance = %d, want 15", got)
	}
}

func TestRequestShiftDropsCarryOverflowAtPoolCap(t *testing.T) {
	a := newFormShifter(t, 100, 100, 0, 2, 0)
	mustGrant(t, a, impl.FormAlpha, 80)
	mustGrant(t, a, impl.FormBeta, 90)
	outcome := mustShift(t, a, "shift-1", impl.FormBeta)
	if outcome.TargetPool != 100 {
		t.Fatalf("target pool = %d, want the cap of 100", outcome.TargetPool)
	}
	if got, _ := a.Pool(impl.FormBeta); got != 100 {
		t.Fatalf("beta pool = %d, want 100", got)
	}
	if got, _ := a.Pool(impl.FormAlpha); got != 0 {
		t.Fatalf("alpha pool = %d, want 0", got)
	}
}

func TestDefeatOutsideMorphWindowIsRejected(t *testing.T) {
	a := newFormShifter(t, 100, 50, 0, 3, 0)
	mustGrant(t, a, impl.FormAlpha, 40)
	mustGrant(t, a, impl.FormBeta, 30)
	if _, err := a.Defeat(); !errors.Is(err, impl.ErrNotMorphing) {
		t.Fatalf("defeat outside morph error = %v, want ErrNotMorphing", err)
	}
	if got, _ := a.Pool(impl.FormAlpha); got != 40 {
		t.Fatalf("alpha pool = %d, want 40", got)
	}
	if got, _ := a.Pool(impl.FormBeta); got != 30 {
		t.Fatalf("beta pool = %d, want 30", got)
	}
	if state := a.CurrentForm(); state.Form != impl.FormAlpha || state.MorphLeft != 0 {
		t.Fatalf("CurrentForm after failed defeat = %+v, want alpha with no morph window", state)
	}
}

func TestRequestShiftRejectsInvalidRequests(t *testing.T) {
	a := newFormShifter(t, 100, 50, 0, 3, 0)
	if _, err := a.RequestShift(impl.ShiftRequest{RequestID: "", Target: impl.FormBeta}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.RequestShift(impl.ShiftRequest{RequestID: "shift-1", Target: impl.FormID("gamma")}); !errors.Is(err, impl.ErrInvalidForm) {
		t.Fatalf("unknown form error = %v, want ErrInvalidForm", err)
	}
	if state := a.CurrentForm(); state.Form != impl.FormAlpha || state.Pool != 0 {
		t.Fatalf("CurrentForm after invalid requests = %+v, want the initial state", state)
	}
	if stats := a.Stats(); stats.Shifts != 0 || stats.Rejected != 0 {
		t.Fatalf("stats after invalid requests = %+v, want no settlement", stats)
	}
}

func TestSnapshotRestorePreservesFormState(t *testing.T) {
	a := newFormShifter(t, 100, 50, 10, 3, 5)
	if err := a.RegisterSkill(impl.SkillRequest{SkillID: "skill-a", Form: impl.FormAlpha, Cost: 10}); err != nil {
		t.Fatalf("RegisterSkill failed: %v", err)
	}
	mustGrant(t, a, impl.FormAlpha, 100)
	mustShift(t, a, "shift-1", impl.FormBeta)
	if _, err := a.Advance(1); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newFormShifter(t, 100, 50, 10, 3, 5)
	restored.SetFrame(30)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state := restored.CurrentForm()
	if state.Form != impl.FormBeta || state.Pool != 50 || state.MorphLeft != 2 {
		t.Fatalf("restored state = %+v, want beta 50 with two morph frames", state)
	}
	if got, _ := restored.Pool(impl.FormAlpha); got != 5 {
		t.Fatalf("restored alpha pool = %d, want 5", got)
	}
	if got := restored.Frame(); got != 1 {
		t.Fatalf("restored frame = %d, want 1", got)
	}
	if _, err := restored.UseSkill("skill-a"); !errors.Is(err, impl.ErrSkillLocked) {
		t.Fatalf("restored skill error = %v, want ErrSkillLocked", err)
	}
	replay := mustShift(t, restored, "shift-1", impl.FormBeta)
	if !replay.Switched || replay.TargetPool != 45 {
		t.Fatalf("replayed outcome = %+v, want the original successful switch", replay)
	}
	if got, _ := restored.Pool(impl.FormBeta); got != 50 {
		t.Fatalf("beta pool after replay = %d, want 50", got)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got, _ := restored.Pool(impl.FormBeta); got != 50 {
		t.Fatalf("failed restore changed beta pool to %d", got)
	}
}

func TestConcurrentRequestShiftSettlesOnce(t *testing.T) {
	a := newFormShifter(t, 100, 50, 10, 3, 0)
	mustGrant(t, a, impl.FormAlpha, 100)
	const workers = 16
	var wg sync.WaitGroup
	outcomes := make(chan impl.ShiftOutcome, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outcome, err := a.RequestShift(impl.ShiftRequest{RequestID: "shift-1", Target: impl.FormBeta})
			outcomes <- outcome
			errs <- err
		}()
	}
	wg.Wait()
	close(outcomes)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent shift error = %v, want nil", err)
		}
	}
	count := 0
	for outcome := range outcomes {
		count++
		if !outcome.Switched || outcome.Form != impl.FormBeta || outcome.TargetPool != 45 || outcome.MorphLeft != 3 {
			t.Fatalf("concurrent outcome = %+v, want the single settled switch to beta with 45", outcome)
		}
	}
	if count != workers {
		t.Fatalf("outcomes = %d, want %d", count, workers)
	}
	if stats := a.Stats(); stats.Shifts != 1 || stats.PoolAlpha != 0 || stats.PoolBeta != 45 {
		t.Fatalf("stats after concurrent shift = %+v, want one settled shift", stats)
	}
}

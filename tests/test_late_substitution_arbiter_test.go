package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-10"
)

func newSubstitutionArbiter(cfg impl.SubstitutionConfig) *impl.LateSubstitutionArbiter {
	return impl.NewLateSubstitutionArbiter(cfg)
}

func mustStarter(t *testing.T, a *impl.LateSubstitutionArbiter, playerID, teamID string, streak int) {
	t.Helper()
	if err := a.RegisterStarter(playerID, teamID, streak); err != nil {
		t.Fatalf("RegisterStarter(%q) error = %v, want nil", playerID, err)
	}
}

func mustSubstitute(t *testing.T, a *impl.LateSubstitutionArbiter, playerID, teamID string, streak int) {
	t.Helper()
	if err := a.RegisterSubstitute(playerID, teamID, streak); err != nil {
		t.Fatalf("RegisterSubstitute(%q) error = %v, want nil", playerID, err)
	}
}

func mustSubmitSubstitution(t *testing.T, a *impl.LateSubstitutionArbiter, req impl.SubstitutionRequest) impl.SubstitutionResult {
	t.Helper()
	result, err := a.SubmitSubstitution(req)
	if err != nil {
		t.Fatalf("SubmitSubstitution(%q) error = %v, want nil", req.RequestID, err)
	}
	return result
}

func TestRegisterStarterValidatesAndRejectsDuplicates(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	if err := a.RegisterStarter(" ", "team-a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterStarter("s1", " ", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank team error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterStarter("s1", "team-a", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative streak error = %v, want ErrInvalidRequest", err)
	}
	mustStarter(t, a, "s1", "team-a", 2)
	if err := a.RegisterStarter("s1", "team-a", 2); !errors.Is(err, impl.ErrPlayerExists) {
		t.Fatalf("duplicate starter error = %v, want ErrPlayerExists", err)
	}
	player, ok := a.Player("s1")
	if !ok || !player.OnField || player.Bench || player.Role != "starter" || player.TeamID != "team-a" || player.Streak != 2 {
		t.Fatalf("starter state = %+v/%v, want an on-field team-a starter", player, ok)
	}
	if _, ok := a.Player("unknown"); ok {
		t.Fatal("unknown player reported as registered")
	}
}

func TestRegisterSubstituteEnforcesBenchBudget(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 2, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	mustStarter(t, a, "s1", "team-a", 1)
	mustSubstitute(t, a, "b1", "team-a", 3)
	mustSubstitute(t, a, "b2", "team-a", 4)
	if err := a.RegisterSubstitute("b3", "team-a", 5); !errors.Is(err, impl.ErrBenchFull) {
		t.Fatalf("over bench error = %v, want ErrBenchFull", err)
	}
	if err := a.RegisterSubstitute("s1", "team-a", 1); !errors.Is(err, impl.ErrPlayerExists) {
		t.Fatalf("duplicate player error = %v, want ErrPlayerExists", err)
	}
	player, ok := a.Player("b1")
	if !ok || !player.Bench || player.OnField || player.Role != "substitute" || player.Streak != 3 {
		t.Fatalf("substitute state = %+v/%v, want a bench substitute", player, ok)
	}
	if stats := a.Stats(); stats.Starters != 1 || stats.Substitutes != 2 || stats.OnField != 1 {
		t.Fatalf("stats = %+v, want one starter and two substitutes", stats)
	}
}

func TestSubstitutionRejectedDuringRound(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	mustStarter(t, a, "s1", "team-a", 1)
	mustStarter(t, a, "s2", "team-a", 2)
	mustSubstitute(t, a, "b1", "team-a", 0)
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if _, err := a.SubmitSubstitution(impl.SubstitutionRequest{
		RequestID: "req-1", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "b1", Frame: 100,
	}); !errors.Is(err, impl.ErrNotInWindow) {
		t.Fatalf("in-round substitution error = %v, want ErrNotInWindow", err)
	}
	player, _ := a.Player("s1")
	if !player.OnField || player.SubbedOut {
		t.Fatalf("starter after rejected substitution = %+v, want still on field", player)
	}
	if quota, err := a.Quota("team-a"); err != nil || quota != 3 {
		t.Fatalf("quota = %d/%v, want 3", quota, err)
	}
	if stats := a.Stats(); !stats.RoundActive || stats.Substitutions != 0 {
		t.Fatalf("stats = %+v, want an active round without substitutions", stats)
	}
}

func TestBoundarySubstitutionTransfersSeat(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	mustStarter(t, a, "s1", "team-a", 5)
	mustStarter(t, a, "s2", "team-a", 4)
	mustSubstitute(t, a, "b1", "team-a", 0)
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.FinishRound(1, 200); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}
	result := mustSubmitSubstitution(t, a, impl.SubstitutionRequest{
		RequestID: "req-1", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "b1", Frame: 200,
	})
	if result.RequestID != "req-1" || result.OutPlayerID != "s1" || result.InPlayerID != "b1" {
		t.Fatalf("result = %+v, want s1 replaced by b1", result)
	}
	if result.Round != 1 || result.Frame != 200 {
		t.Fatalf("result boundary = round %d frame %d, want 1/200", result.Round, result.Frame)
	}
	out, _ := a.Player("s1")
	if out.OnField || !out.SubbedOut {
		t.Fatalf("outgoing player = %+v, want off field and marked out", out)
	}
	in, _ := a.Player("b1")
	if !in.OnField || in.Bench || !in.SubbedIn {
		t.Fatalf("incoming player = %+v, want on field and marked in", in)
	}
	if quota, err := a.Quota("team-a"); err != nil || quota != 2 {
		t.Fatalf("quota = %d/%v, want 2", quota, err)
	}
	if stats := a.Stats(); stats.Substitutions != 1 || stats.OnField != 2 || !stats.WindowOpen {
		t.Fatalf("stats after substitution = %+v, want one substitution and two on field", stats)
	}
}

func TestSubstitutionRequiresFieldAndBenchPlayers(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	mustStarter(t, a, "s1", "team-a", 1)
	mustStarter(t, a, "s2", "team-a", 2)
	mustSubstitute(t, a, "b1", "team-a", 0)
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.FinishRound(1, 200); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}
	if _, err := a.SubmitSubstitution(impl.SubstitutionRequest{
		RequestID: "req-bench-out", TeamID: "team-a", OutPlayerID: "b1", InPlayerID: "s2", Frame: 200,
	}); !errors.Is(err, impl.ErrPlayerNotOnField) {
		t.Fatalf("bench outgoing error = %v, want ErrPlayerNotOnField", err)
	}
	if _, err := a.SubmitSubstitution(impl.SubstitutionRequest{
		RequestID: "req-field-in", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "s2", Frame: 200,
	}); !errors.Is(err, impl.ErrPlayerNotOnBench) {
		t.Fatalf("field incoming error = %v, want ErrPlayerNotOnBench", err)
	}
	if _, err := a.SubmitSubstitution(impl.SubstitutionRequest{
		RequestID: "req-ghost", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "ghost", Frame: 200,
	}); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("unknown incoming error = %v, want ErrPlayerNotFound", err)
	}
	if _, err := a.SubmitSubstitution(impl.SubstitutionRequest{
		RequestID: " ", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "b1", Frame: 200,
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if quota, err := a.Quota("team-a"); err != nil || quota != 3 {
		t.Fatalf("quota after rejected requests = %d/%v, want 3", quota, err)
	}
}

func TestSubstitutionTeamMismatchRejected(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	mustStarter(t, a, "a1", "team-a", 1)
	mustStarter(t, a, "a2", "team-a", 1)
	mustSubstitute(t, a, "ab1", "team-a", 0)
	mustStarter(t, a, "b1", "team-b", 1)
	mustStarter(t, a, "b2", "team-b", 1)
	mustSubstitute(t, a, "bb1", "team-b", 0)
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.FinishRound(1, 200); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}
	if _, err := a.SubmitSubstitution(impl.SubstitutionRequest{
		RequestID: "req-mixed", TeamID: "team-a", OutPlayerID: "a1", InPlayerID: "bb1", Frame: 200,
	}); !errors.Is(err, impl.ErrTeamMismatch) {
		t.Fatalf("mixed team error = %v, want ErrTeamMismatch", err)
	}
	out, _ := a.Player("a1")
	if !out.OnField {
		t.Fatalf("outgoing player after mismatch = %+v, want still on field", out)
	}
	if quota, err := a.Quota("team-a"); err != nil || quota != 3 {
		t.Fatalf("quota after mismatch = %d/%v, want 3", quota, err)
	}
}

func TestPerMatchQuotaExhausted(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 1, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	mustStarter(t, a, "s1", "team-a", 1)
	mustStarter(t, a, "s2", "team-a", 1)
	mustStarter(t, a, "s3", "team-a", 1)
	mustSubstitute(t, a, "b1", "team-a", 0)
	mustSubstitute(t, a, "b2", "team-a", 0)
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.FinishRound(1, 200); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}
	mustSubmitSubstitution(t, a, impl.SubstitutionRequest{
		RequestID: "req-1", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "b1", Frame: 200,
	})
	if quota, err := a.Quota("team-a"); err != nil || quota != 0 {
		t.Fatalf("quota after first substitution = %d/%v, want 0", quota, err)
	}
	if err := a.StartRound(2, 300); err != nil {
		t.Fatalf("StartRound(2) error = %v, want nil", err)
	}
	if err := a.FinishRound(2, 400); err != nil {
		t.Fatalf("FinishRound(2) error = %v, want nil", err)
	}
	if _, err := a.SubmitSubstitution(impl.SubstitutionRequest{
		RequestID: "req-2", TeamID: "team-a", OutPlayerID: "s2", InPlayerID: "b2", Frame: 400,
	}); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("exhausted quota error = %v, want ErrQuotaExhausted", err)
	}
	player, _ := a.Player("s2")
	if !player.OnField {
		t.Fatalf("outgoing player after quota rejection = %+v, want still on field", player)
	}
	bench, _ := a.Player("b2")
	if !bench.Bench {
		t.Fatalf("incoming player after quota rejection = %+v, want still on bench", bench)
	}
	if stats := a.Stats(); stats.Substitutions != 1 {
		t.Fatalf("stats after quota rejection = %+v, want one substitution", stats)
	}
}

func TestSubstituteCannotEnterTwice(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	mustStarter(t, a, "s1", "team-a", 1)
	mustStarter(t, a, "s2", "team-a", 1)
	mustSubstitute(t, a, "b1", "team-a", 0)
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.FinishRound(1, 200); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}
	mustSubmitSubstitution(t, a, impl.SubstitutionRequest{
		RequestID: "req-1", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "b1", Frame: 200,
	})
	if err := a.StartRound(2, 300); err != nil {
		t.Fatalf("StartRound(2) error = %v, want nil", err)
	}
	if err := a.FinishRound(2, 400); err != nil {
		t.Fatalf("FinishRound(2) error = %v, want nil", err)
	}
	if _, err := a.SubmitSubstitution(impl.SubstitutionRequest{
		RequestID: "req-2", TeamID: "team-a", OutPlayerID: "s2", InPlayerID: "b1", Frame: 400,
	}); !errors.Is(err, impl.ErrSubstituteUsed) {
		t.Fatalf("reused substitute error = %v, want ErrSubstituteUsed", err)
	}
	if stats := a.Stats(); stats.Substitutions != 1 {
		t.Fatalf("stats after reused substitute = %+v, want one substitution", stats)
	}
}

func TestRequestReplayReturnsFirstSettlement(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	mustStarter(t, a, "s1", "team-a", 1)
	mustStarter(t, a, "s2", "team-a", 1)
	mustSubstitute(t, a, "b1", "team-a", 0)
	mustSubstitute(t, a, "b2", "team-a", 0)
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.FinishRound(1, 200); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}
	first := mustSubmitSubstitution(t, a, impl.SubstitutionRequest{
		RequestID: "req-1", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "b1", Frame: 200,
	})
	second, err := a.SubmitSubstitution(impl.SubstitutionRequest{
		RequestID: "req-1", TeamID: "team-a", OutPlayerID: "s2", InPlayerID: "b2", Frame: 200,
	})
	if err != nil {
		t.Fatalf("replayed substitution error = %v, want nil", err)
	}
	if second.OutPlayerID != first.OutPlayerID || second.InPlayerID != first.InPlayerID {
		t.Fatalf("replayed result = %+v, want the first settlement", second)
	}
	if quota, err := a.Quota("team-a"); err != nil || quota != 2 {
		t.Fatalf("quota after replay = %d/%v, want 2", quota, err)
	}
	player, _ := a.Player("b2")
	if !player.Bench || player.OnField {
		t.Fatalf("second incoming after replay = %+v, want still on bench", player)
	}
	if stats := a.Stats(); stats.Substitutions != 1 {
		t.Fatalf("stats after replay = %+v, want one substitution", stats)
	}
}

func TestSubmitWindowOrdersByFrameThenRequestID(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 1, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	mustStarter(t, a, "s1", "team-a", 1)
	mustStarter(t, a, "s2", "team-a", 1)
	mustStarter(t, a, "s3", "team-a", 1)
	mustSubstitute(t, a, "b1", "team-a", 0)
	mustSubstitute(t, a, "b2", "team-a", 0)
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.FinishRound(1, 200); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}
	late := impl.SubstitutionRequest{
		RequestID: "req-a", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "b1", Frame: 210,
	}
	early := impl.SubstitutionRequest{
		RequestID: "req-z", TeamID: "team-a", OutPlayerID: "s2", InPlayerID: "b2", Frame: 200,
	}
	outcome, err := a.SubmitWindow([]impl.SubstitutionRequest{late, early})
	if err != nil {
		t.Fatalf("SubmitWindow error = %v, want nil", err)
	}
	if len(outcome.Results) != 1 || outcome.Results[0].RequestID != "req-z" {
		t.Fatalf("window results = %+v, want only the earlier frame req-z", outcome.Results)
	}
	if len(outcome.Rejected) != 1 || outcome.Rejected[0] != "req-a" {
		t.Fatalf("window rejections = %+v, want req-a rejected", outcome.Rejected)
	}
	if quota, err := a.Quota("team-a"); err != nil || quota != 0 {
		t.Fatalf("quota after window = %d/%v, want 0", quota, err)
	}
	in, _ := a.Player("b2")
	if !in.OnField {
		t.Fatalf("earlier-frame incoming = %+v, want on field", in)
	}
}

func TestRoundEntryBudgetPerTeamAndRound(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 1, MaxRounds: 5,
	})
	mustStarter(t, a, "s1", "team-a", 1)
	mustStarter(t, a, "s2", "team-a", 1)
	mustStarter(t, a, "s3", "team-a", 1)
	mustSubstitute(t, a, "b1", "team-a", 0)
	mustSubstitute(t, a, "b2", "team-a", 0)
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.FinishRound(1, 200); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}
	mustSubmitSubstitution(t, a, impl.SubstitutionRequest{
		RequestID: "req-1", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "b1", Frame: 200,
	})
	if _, err := a.SubmitSubstitution(impl.SubstitutionRequest{
		RequestID: "req-2", TeamID: "team-a", OutPlayerID: "s2", InPlayerID: "b2", Frame: 200,
	}); !errors.Is(err, impl.ErrRoundEntryBudget) {
		t.Fatalf("round entry budget error = %v, want ErrRoundEntryBudget", err)
	}
	player, _ := a.Player("b2")
	if !player.Bench {
		t.Fatalf("second incoming after budget rejection = %+v, want still on bench", player)
	}
	if stats := a.Stats(); stats.Substitutions != 1 {
		t.Fatalf("stats after round budget rejection = %+v, want one substitution", stats)
	}
}

func TestRoundTransitions(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	if err := a.FinishRound(1, 10); !errors.Is(err, impl.ErrInvalidRound) {
		t.Fatalf("finish without start error = %v, want ErrInvalidRound", err)
	}
	if err := a.StartRound(1, 10); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.StartRound(2, 20); !errors.Is(err, impl.ErrRoundActive) {
		t.Fatalf("double start error = %v, want ErrRoundActive", err)
	}
	if err := a.FinishRound(2, 20); !errors.Is(err, impl.ErrInvalidRound) {
		t.Fatalf("wrong round finish error = %v, want ErrInvalidRound", err)
	}
	if err := a.FinishRound(1, 30); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}
	if a.Round() != 1 {
		t.Fatalf("round = %d, want 1", a.Round())
	}
	if err := a.StartRound(2, 40); err != nil {
		t.Fatalf("StartRound(2) error = %v, want nil", err)
	}
	if a.Round() != 2 {
		t.Fatalf("round = %d, want 2", a.Round())
	}
	if err := a.StartRound(4, 50); !errors.Is(err, impl.ErrRoundActive) {
		t.Fatalf("open round restart error = %v, want ErrRoundActive", err)
	}
	if err := a.FinishRound(2, 60); err != nil {
		t.Fatalf("FinishRound(2) error = %v, want nil", err)
	}
	if err := a.StartRound(4, 70); !errors.Is(err, impl.ErrInvalidRound) {
		t.Fatalf("skipped round error = %v, want ErrInvalidRound", err)
	}
}

func TestSnapshotRestorePreservesSeatsAndQuota(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	mustStarter(t, a, "s1", "team-a", 1)
	mustStarter(t, a, "s2", "team-a", 1)
	mustStarter(t, a, "s3", "team-a", 1)
	mustSubstitute(t, a, "b1", "team-a", 0)
	mustSubstitute(t, a, "b2", "team-a", 0)
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.FinishRound(1, 200); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}
	mustSubmitSubstitution(t, a, impl.SubstitutionRequest{
		RequestID: "req-1", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "b1", Frame: 200,
	})
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error = %v, want nil", err)
	}
	restored := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error = %v, want nil", err)
	}
	out, _ := restored.Player("s1")
	if out.OnField || !out.SubbedOut {
		t.Fatalf("restored outgoing player = %+v, want off field", out)
	}
	in, _ := restored.Player("b1")
	if !in.OnField || !in.SubbedIn {
		t.Fatalf("restored incoming player = %+v, want on field", in)
	}
	if quota, err := restored.Quota("team-a"); err != nil || quota != 2 {
		t.Fatalf("restored quota = %d/%v, want 2", quota, err)
	}
	if restored.Round() != 1 {
		t.Fatalf("restored round = %d, want 1", restored.Round())
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	next := mustSubmitSubstitution(t, restored, impl.SubstitutionRequest{
		RequestID: "req-2", TeamID: "team-a", OutPlayerID: "s2", InPlayerID: "b2", Frame: 200,
	})
	if next.InPlayerID != "b2" {
		t.Fatalf("substitution after restore = %+v, want b2 to enter", next)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 3, MaxBenchSize: 3, MaxEntriesPerRound: 2, MaxRounds: 5,
	})
	mustStarter(t, a, "s1", "team-a", 1)
	mustStarter(t, a, "s2", "team-a", 1)
	mustSubstitute(t, a, "b1", "team-a", 0)
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.FinishRound(1, 200); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}
	mustSubmitSubstitution(t, a, impl.SubstitutionRequest{
		RequestID: "req-1", TeamID: "team-a", OutPlayerID: "s1", InPlayerID: "b1", Frame: 200,
	})
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	in, _ := a.Player("b1")
	if !in.OnField {
		t.Fatalf("incoming player after bad restore = %+v, want still on field", in)
	}
	if quota, err := a.Quota("team-a"); err != nil || quota != 2 {
		t.Fatalf("quota after bad restore = %d/%v, want 2", quota, err)
	}
}

func TestConcurrentDistinctSubstitutions(t *testing.T) {
	a := newSubstitutionArbiter(impl.SubstitutionConfig{
		MaxSubstitutionsPerMatch: 6, MaxBenchSize: 6, MaxEntriesPerRound: 6, MaxRounds: 5,
	})
	const players = 6
	for i := 0; i < players; i++ {
		mustStarter(t, a, "s"+string(rune('a'+i)), "team-a", 1)
		mustSubstitute(t, a, "b"+string(rune('a'+i)), "team-a", 0)
	}
	if err := a.StartRound(1, 100); err != nil {
		t.Fatalf("StartRound error = %v, want nil", err)
	}
	if err := a.FinishRound(1, 200); err != nil {
		t.Fatalf("FinishRound error = %v, want nil", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, players)
	for i := 0; i < players; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, err := a.SubmitSubstitution(impl.SubstitutionRequest{
				RequestID:   "req-" + string(rune('a'+n)),
				TeamID:      "team-a",
				OutPlayerID: "s" + string(rune('a'+n)),
				InPlayerID:  "b" + string(rune('a'+n)),
				Frame:       200,
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent substitution error = %v, want nil", err)
		}
	}
	if quota, err := a.Quota("team-a"); err != nil || quota != 0 {
		t.Fatalf("quota after concurrent substitutions = %d/%v, want 0", quota, err)
	}
	if stats := a.Stats(); stats.Substitutions != players || stats.OnField != players {
		t.Fatalf("stats after concurrent substitutions = %+v, want %d substitutions and on-field players", stats, players)
	}
}

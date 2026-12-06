package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-auth-08"
)

func newNegotiation(maxRounds int) *impl.SpnegoMechanismNegotiation {
	return impl.NewSpnegoMechanismNegotiation(impl.NegotiationConfig{MaxRounds: maxRounds})
}

func mustStart(t *testing.T, n *impl.SpnegoMechanismNegotiation, preferred string, candidates []string) impl.NegotiationToken {
	t.Helper()
	token, err := n.Start(preferred, candidates)
	if err != nil {
		t.Fatalf("Start(%q, %v) failed: %v", preferred, candidates, err)
	}
	return token
}

func peerContinue(round int, mechanisms []string, optimistic string) impl.NegotiationToken {
	return impl.NegotiationToken{
		Round:      round,
		Mechanisms: mechanisms,
		Optimistic: optimistic,
		Continue:   true,
	}
}

func TestStartValidatesInputs(t *testing.T) {
	n := newNegotiation(4)
	if _, err := n.Start(" ", []string{"a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank preferred error = %v, want ErrInvalidRequest", err)
	}
	if _, err := n.Start("a", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty candidates error = %v, want ErrInvalidRequest", err)
	}
	if _, err := n.Start("a", []string{"b", "c"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("preferred outside candidates error = %v, want ErrInvalidRequest", err)
	}
	if _, err := n.Start("a", []string{"a", "b", "a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate candidates error = %v, want ErrInvalidRequest", err)
	}
	if stats := n.Stats(); stats.Rounds != 0 || stats.Tokens != 0 {
		t.Fatalf("stats before start = %+v, want an idle negotiation", stats)
	}
	mustStart(t, n, "a", []string{"a", "b"})
	if _, err := n.Start("b", []string{"b", "a"}); !errors.Is(err, impl.ErrAlreadyStarted) {
		t.Fatalf("second start error = %v, want ErrAlreadyStarted", err)
	}
}

func TestStartNormalizesPreferredFirst(t *testing.T) {
	n := newNegotiation(4)
	token := mustStart(t, n, "b", []string{"a", "b", "c"})
	if token.Round != 1 || token.Complete || !token.Continue {
		t.Fatalf("initial token = %+v, want round 1 with a continue flag", token)
	}
	if !reflect.DeepEqual(token.Mechanisms, []string{"b", "a", "c"}) {
		t.Fatalf("initial mechanisms = %v, want [b a c]", token.Mechanisms)
	}
	if token.Optimistic != "b" {
		t.Fatalf("optimistic mechanism = %q, want b", token.Optimistic)
	}
	if !reflect.DeepEqual(n.Candidates(), []string{"b", "a", "c"}) {
		t.Fatalf("Candidates = %v, want [b a c]", n.Candidates())
	}
	if n.Round() != 1 || n.Done() {
		t.Fatalf("round/done = %d/%v, want 1/false", n.Round(), n.Done())
	}
	if _, ok := n.Selected(); ok {
		t.Fatal("Selected reported a mechanism before narrowing")
	}
	last, ok := n.LastToken()
	if !ok || !reflect.DeepEqual(last.Mechanisms, token.Mechanisms) {
		t.Fatalf("LastToken = %+v/%v, want the initial token", last, ok)
	}
}

func TestAcceptRequiresStarted(t *testing.T) {
	n := newNegotiation(4)
	if _, err := n.Accept(peerContinue(1, []string{"a"}, "")); !errors.Is(err, impl.ErrNotStarted) {
		t.Fatalf("accept before start error = %v, want ErrNotStarted", err)
	}
	mustStart(t, n, "a", []string{"a", "b"})
	if _, err := n.Accept(peerContinue(2, []string{"a"}, "")); !errors.Is(err, impl.ErrRoundOutOfOrder) {
		t.Fatalf("ahead round error = %v, want ErrRoundOutOfOrder", err)
	}
	if _, err := n.Accept(peerContinue(0, []string{"a"}, "")); !errors.Is(err, impl.ErrRoundOutOfOrder) {
		t.Fatalf("behind round error = %v, want ErrRoundOutOfOrder", err)
	}
}

func TestAcceptRejectsRoundOutOfOrder(t *testing.T) {
	n := newNegotiation(4)
	mustStart(t, n, "a", []string{"a", "b"})
	if _, err := n.Accept(peerContinue(1, []string{"b"}, "")); err != nil {
		t.Fatalf("first round failed: %v", err)
	}
	if round := n.Round(); round != 2 {
		t.Fatalf("round = %d, want 2", round)
	}
	if _, err := n.Accept(peerContinue(1, []string{"b"}, "")); !errors.Is(err, impl.ErrRoundOutOfOrder) {
		t.Fatalf("replayed round error = %v, want ErrRoundOutOfOrder", err)
	}
	if !reflect.DeepEqual(n.Candidates(), []string{"b"}) {
		t.Fatalf("candidates after replay = %v, want [b]", n.Candidates())
	}
}

func TestAcceptRejectsMechanismWidening(t *testing.T) {
	n := newNegotiation(4)
	mustStart(t, n, "a", []string{"a", "b"})
	if _, err := n.Accept(peerContinue(1, []string{"a", "b", "z"}, "")); !errors.Is(err, impl.ErrMechanismWidened) {
		t.Fatalf("widened token error = %v, want ErrMechanismWidened", err)
	}
	if !reflect.DeepEqual(n.Candidates(), []string{"a", "b"}) {
		t.Fatalf("candidates after widening = %v, want [a b]", n.Candidates())
	}
	if n.Round() != 1 {
		t.Fatalf("round after widening = %d, want 1", n.Round())
	}
}

func TestAcceptRejectsNoCommonMechanism(t *testing.T) {
	n := newNegotiation(4)
	mustStart(t, n, "a", []string{"a", "b"})
	if _, err := n.Accept(peerContinue(1, []string{"b"}, "")); err != nil {
		t.Fatalf("narrowing round failed: %v", err)
	}
	if _, err := n.Accept(peerContinue(2, []string{"a"}, "")); !errors.Is(err, impl.ErrNoCommonMechanism) {
		t.Fatalf("disjoint token error = %v, want ErrNoCommonMechanism", err)
	}
	if !reflect.DeepEqual(n.Candidates(), []string{"b"}) {
		t.Fatalf("candidates after disjoint token = %v, want [b]", n.Candidates())
	}
	if n.Round() != 2 {
		t.Fatalf("round after disjoint token = %d, want 2", n.Round())
	}
}

func TestAcceptNarrowsCandidates(t *testing.T) {
	n := newNegotiation(4)
	mustStart(t, n, "a", []string{"a", "b", "c"})
	token, err := n.Accept(peerContinue(1, []string{"c", "b"}, ""))
	if err != nil {
		t.Fatalf("first narrowing failed: %v", err)
	}
	if token.Round != 2 || !reflect.DeepEqual(token.Mechanisms, []string{"b", "c"}) {
		t.Fatalf("second token = %+v, want round 2 with [b c]", token)
	}
	if !reflect.DeepEqual(n.Candidates(), []string{"b", "c"}) {
		t.Fatalf("candidates = %v, want [b c]", n.Candidates())
	}
	token, err = n.Accept(peerContinue(2, []string{"c"}, ""))
	if err != nil {
		t.Fatalf("second narrowing failed: %v", err)
	}
	if token.Round != 3 || !reflect.DeepEqual(token.Mechanisms, []string{"c"}) {
		t.Fatalf("third token = %+v, want round 3 with [c]", token)
	}
	if stats := n.Stats(); stats.Narrowed != 2 || stats.Rounds != 2 {
		t.Fatalf("stats = %+v, want two narrowing rounds", stats)
	}
}

func TestAcceptOptimisticShortcutCompletes(t *testing.T) {
	n := newNegotiation(4)
	mustStart(t, n, "a", []string{"a", "b"})
	token, err := n.Accept(impl.NegotiationToken{
		Round:      1,
		Mechanisms: []string{"a", "b"},
		Optimistic: "a",
		Continue:   true,
	})
	if err != nil {
		t.Fatalf("optimistic round failed: %v", err)
	}
	if !n.Done() {
		t.Fatal("optimistic token did not complete the negotiation")
	}
	selected, ok := n.Selected()
	if !ok || selected != "a" {
		t.Fatalf("Selected = %q/%v, want a", selected, ok)
	}
	if !token.Complete || !reflect.DeepEqual(token.Mechanisms, []string{"a"}) {
		t.Fatalf("completion token = %+v, want a commit for [a]", token)
	}
	if stats := n.Stats(); !stats.Done || stats.Selected != "a" {
		t.Fatalf("stats = %+v, want a completed negotiation for a", stats)
	}
}

func TestAcceptRejectsOptimisticAfterPreferredEliminated(t *testing.T) {
	n := newNegotiation(4)
	mustStart(t, n, "a", []string{"a", "b"})
	if _, err := n.Accept(impl.NegotiationToken{
		Round:      1,
		Mechanisms: []string{"b"},
		Optimistic: "a",
		Continue:   true,
	}); !errors.Is(err, impl.ErrOptimisticExcluded) {
		t.Fatalf("excluded optimistic error = %v, want ErrOptimisticExcluded", err)
	}
	if n.Done() {
		t.Fatal("rejected optimistic token completed the negotiation")
	}
	if n.Round() != 1 || !reflect.DeepEqual(n.Candidates(), []string{"a", "b"}) {
		t.Fatalf("state after rejected optimistic = round %d candidates %v, want round 1 [a b]", n.Round(), n.Candidates())
	}
	if _, err := n.Accept(peerContinue(1, []string{"b"}, "")); err != nil {
		t.Fatalf("renegotiation without optimistic token failed: %v", err)
	}
	if !reflect.DeepEqual(n.Candidates(), []string{"b"}) {
		t.Fatalf("candidates after renegotiation = %v, want [b]", n.Candidates())
	}
}

func TestAcceptCommitChoosesSingleRemaining(t *testing.T) {
	n := newNegotiation(4)
	mustStart(t, n, "a", []string{"a", "b"})
	if _, err := n.Accept(peerContinue(1, []string{"b"}, "")); err != nil {
		t.Fatalf("narrowing round failed: %v", err)
	}
	token, err := n.Accept(impl.NegotiationToken{
		Round:      2,
		Mechanisms: []string{"b"},
		Complete:   true,
	})
	if err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	if !n.Done() || !token.Complete {
		t.Fatalf("commit token = %+v done=%v, want a completed negotiation", token, n.Done())
	}
	selected, ok := n.Selected()
	if !ok || selected != "b" {
		t.Fatalf("Selected = %q/%v, want b", selected, ok)
	}
}

func TestAcceptRejectsAmbiguousCommit(t *testing.T) {
	n := newNegotiation(4)
	mustStart(t, n, "a", []string{"a", "b"})
	if _, err := n.Accept(impl.NegotiationToken{
		Round:      1,
		Mechanisms: []string{"a", "b"},
		Complete:   true,
	}); !errors.Is(err, impl.ErrAmbiguousCommit) {
		t.Fatalf("ambiguous commit error = %v, want ErrAmbiguousCommit", err)
	}
	if n.Done() || n.Round() != 1 || !reflect.DeepEqual(n.Candidates(), []string{"a", "b"}) {
		t.Fatalf("state after ambiguous commit = round %d candidates %v done %v", n.Round(), n.Candidates(), n.Done())
	}
}

func TestAcceptEnforcesRoundBudget(t *testing.T) {
	n := newNegotiation(2)
	mustStart(t, n, "a", []string{"a", "b"})
	if _, err := n.Accept(peerContinue(1, []string{"a", "b"}, "")); err != nil {
		t.Fatalf("first round failed: %v", err)
	}
	if _, err := n.Accept(peerContinue(2, []string{"a", "b"}, "")); !errors.Is(err, impl.ErrRoundBudget) {
		t.Fatalf("over budget error = %v, want ErrRoundBudget", err)
	}
	if n.Round() != 2 || !reflect.DeepEqual(n.Candidates(), []string{"a", "b"}) {
		t.Fatalf("state at budget = round %d candidates %v, want round 2 [a b]", n.Round(), n.Candidates())
	}
}

func TestConcurrentAcceptSingleWinner(t *testing.T) {
	n := newNegotiation(4)
	mustStart(t, n, "a", []string{"a", "b"})

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := n.Accept(peerContinue(1, []string{"a", "b"}, ""))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	rejected := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrRoundOutOfOrder):
			rejected++
		default:
			t.Fatalf("concurrent accept error = %v, want nil or ErrRoundOutOfOrder", err)
		}
	}
	if accepted != 1 || rejected != workers-1 {
		t.Fatalf("accepted/rejected = %d/%d, want 1/%d", accepted, rejected, workers-1)
	}
	if n.Round() != 2 {
		t.Fatalf("round after concurrent accept = %d, want 2", n.Round())
	}
}

func TestSnapshotRestorePreservesNegotiation(t *testing.T) {
	n := newNegotiation(4)
	mustStart(t, n, "a", []string{"a", "b", "c"})
	if _, err := n.Accept(peerContinue(1, []string{"b", "c"}, "")); err != nil {
		t.Fatalf("narrowing round failed: %v", err)
	}
	data, err := n.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNegotiation(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Round() != 2 || !reflect.DeepEqual(restored.Candidates(), []string{"b", "c"}) {
		t.Fatalf("restored round/candidates = %d/%v, want 2/[b c]", restored.Round(), restored.Candidates())
	}
	if _, err := restored.Accept(peerContinue(1, []string{"b"}, "")); !errors.Is(err, impl.ErrRoundOutOfOrder) {
		t.Fatalf("stale round after restore error = %v, want ErrRoundOutOfOrder", err)
	}
	if _, err := restored.Accept(peerContinue(2, []string{"c"}, "")); err != nil {
		t.Fatalf("continue after restore failed: %v", err)
	}
	final, err := restored.Accept(impl.NegotiationToken{
		Round:      3,
		Mechanisms: []string{"c"},
		Complete:   true,
	})
	if err != nil || !final.Complete {
		t.Fatalf("final commit after restore = %+v/%v, want a completion", final, err)
	}
	selected, ok := restored.Selected()
	if !ok || selected != "c" {
		t.Fatalf("restored selection = %q/%v, want c", selected, ok)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	n := newNegotiation(4)
	mustStart(t, n, "a", []string{"a", "b"})
	if _, err := n.Accept(peerContinue(1, []string{"b"}, "")); err != nil {
		t.Fatalf("narrowing round failed: %v", err)
	}
	if err := n.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := n.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if n.Round() != 2 || !reflect.DeepEqual(n.Candidates(), []string{"b"}) {
		t.Fatalf("state after bad restore = round %d candidates %v, want round 2 [b]", n.Round(), n.Candidates())
	}
	final, err := n.Accept(impl.NegotiationToken{
		Round:      2,
		Mechanisms: []string{"b"},
		Complete:   true,
	})
	if err != nil || !final.Complete {
		t.Fatalf("commit after bad restore = %+v/%v, want a completion", final, err)
	}
	if stats := n.Stats(); !stats.Done || stats.Selected != "b" {
		t.Fatalf("stats after commit = %+v, want a completed negotiation for b", stats)
	}
}

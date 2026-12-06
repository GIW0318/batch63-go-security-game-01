package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-net-01"
)

const helloKey = "0123456789abcdef0123456789abcdef"

func newHelloGate() *impl.EncryptedHelloConfigGate {
	return impl.NewEncryptedHelloConfigGate()
}

func registerHelloConfig(t *testing.T, g *impl.EncryptedHelloConfigGate, gen int, public, inner string) {
	t.Helper()
	if err := g.RegisterConfig(impl.HelloConfig{
		PublicName: public,
		InnerName:  inner,
		Generation: gen,
		Key:        []byte(helloKey),
	}); err != nil {
		t.Fatalf("RegisterConfig(%d, %q) failed: %v", gen, public, err)
	}
}

func mustBuildHello(t *testing.T, g *impl.EncryptedHelloConfigGate, generations []int) impl.OuterHello {
	t.Helper()
	h, err := g.BuildOuterHello(generations)
	if err != nil {
		t.Fatalf("BuildOuterHello(%v) failed: %v", generations, err)
	}
	return h
}

func TestRegisterConfigValidatesAndOrdersGenerations(t *testing.T) {
	g := newHelloGate()
	shortKey := []byte("short")

	cases := []impl.HelloConfig{
		{InnerName: "inner", Generation: 1, Key: []byte(helloKey)},
		{PublicName: "cover", Generation: 1, Key: []byte(helloKey)},
		{PublicName: "cover", InnerName: "inner", Key: []byte(helloKey)},
		{PublicName: "cover", InnerName: "inner", Generation: 1, Key: shortKey},
	}
	for i, cfg := range cases {
		if err := g.RegisterConfig(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d error = %v, want ErrInvalidConfig", i, err)
		}
	}

	registerHelloConfig(t, g, 1, "cover-a", "inner-a")
	if err := g.RegisterConfig(impl.HelloConfig{PublicName: "cover-x", InnerName: "inner-x", Generation: 1, Key: []byte(helloKey)}); !errors.Is(err, impl.ErrConfigExists) {
		t.Fatalf("duplicate generation error = %v, want ErrConfigExists", err)
	}
	if err := g.RegisterConfig(impl.HelloConfig{PublicName: "cover-a", InnerName: "inner-b", Generation: 2, Key: []byte(helloKey)}); !errors.Is(err, impl.ErrPublicNameTaken) {
		t.Fatalf("duplicate public name error = %v, want ErrPublicNameTaken", err)
	}
	registerHelloConfig(t, g, 2, "cover-b", "inner-b")
	if err := g.RegisterConfig(impl.HelloConfig{PublicName: "cover-z", InnerName: "inner-z", Generation: 1, Key: []byte(helloKey)}); !errors.Is(err, impl.ErrConfigExists) {
		t.Fatalf("re-registered generation error = %v, want ErrConfigExists", err)
	}
	registerHelloConfig(t, g, 5, "cover-e", "inner-e")
	if err := g.RegisterConfig(impl.HelloConfig{PublicName: "cover-d", InnerName: "inner-d", Generation: 4, Key: []byte(helloKey)}); !errors.Is(err, impl.ErrStaleConfig) {
		t.Fatalf("stale generation error = %v, want ErrStaleConfig", err)
	}
	if got := g.ActiveGeneration(); got != 5 {
		t.Fatalf("ActiveGeneration = %d, want 5", got)
	}
	configs := g.Configs()
	if len(configs) != 3 || configs[0].Generation != 1 || configs[1].Generation != 2 || configs[2].Generation != 5 {
		t.Fatalf("Configs = %+v, want generations 1, 2 and 5", configs)
	}
}

func TestConfigLookupAndActiveGeneration(t *testing.T) {
	g := newHelloGate()
	registerHelloConfig(t, g, 1, "cover-a", "inner-a")
	registerHelloConfig(t, g, 2, "cover-b", "inner-b")

	cfg, ok := g.Config(1)
	if !ok || cfg.InnerName != "inner-a" || cfg.PublicName != "cover-a" || cfg.Generation != 1 {
		t.Fatalf("Config(1) = %+v/%v, want the generation 1 config", cfg, ok)
	}
	if _, ok := g.Config(3); ok {
		t.Fatal("Config(3) reported an unregistered generation")
	}
	if got := g.ActiveGeneration(); got != 2 {
		t.Fatalf("ActiveGeneration = %d, want 2", got)
	}
	configs := g.Configs()
	if len(configs) != 2 || configs[0].Generation != 1 || configs[1].Generation != 2 {
		t.Fatalf("Configs = %+v, want generations 1 and 2", configs)
	}
}

func TestBuildOuterHelloRejectsUnknownGenerations(t *testing.T) {
	g := newHelloGate()
	if _, err := g.BuildOuterHello([]int{1}); !errors.Is(err, impl.ErrConfigNotFound) {
		t.Fatalf("empty gate build error = %v, want ErrConfigNotFound", err)
	}
	registerHelloConfig(t, g, 1, "cover-a", "inner-a")
	if _, err := g.BuildOuterHello(nil); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("empty generation list error = %v, want ErrInvalidConfig", err)
	}
	if _, err := g.BuildOuterHello([]int{1, 7}); !errors.Is(err, impl.ErrConfigNotFound) {
		t.Fatalf("unknown generation error = %v, want ErrConfigNotFound", err)
	}
	h := mustBuildHello(t, g, []int{1})
	if h.PublicName != "cover-a" || len(h.Blocks) != 1 || h.Blocks[0].Generation != 1 {
		t.Fatalf("outer hello = %+v, want the generation 1 block and public name", h)
	}
}

func TestOuterHelloExposesOnlyPublicName(t *testing.T) {
	g := newHelloGate()
	registerHelloConfig(t, g, 1, "cover.example", "shop.internal")
	h := mustBuildHello(t, g, []int{1})
	if h.PublicName != "cover.example" {
		t.Fatalf("public name = %q, want cover.example", h.PublicName)
	}
	if bytes.Contains([]byte(h.PublicName), []byte("shop.internal")) {
		t.Fatalf("public name %q leaked the inner name", h.PublicName)
	}
	if len(h.Blocks) != 1 || h.Blocks[0].Generation != 1 {
		t.Fatalf("blocks = %+v, want one generation 1 block", h.Blocks)
	}
	payload := h.Blocks[0].Payload
	if len(payload) < len("shop.internal") {
		t.Fatalf("payload length = %d, want at least the inner name length", len(payload))
	}
	if bytes.Contains(payload, []byte("shop.internal")) {
		t.Fatal("encapsulated payload contained the inner name in clear")
	}
}

func TestAcceptOuterHelloAcceptsActiveConfig(t *testing.T) {
	g := newHelloGate()
	registerHelloConfig(t, g, 1, "cover-a", "shop.internal")
	h := mustBuildHello(t, g, []int{1})

	res, err := g.AcceptOuterHello(h)
	if err != nil {
		t.Fatalf("AcceptOuterHello failed: %v", err)
	}
	if res.State != "accepted" || res.Generation != 1 || res.InnerName != "shop.internal" {
		t.Fatalf("result = %+v, want an accepted generation 1 hello", res)
	}
	if len(res.Candidates) != 0 {
		t.Fatalf("candidates = %v, want none", res.Candidates)
	}
	if got := g.State(); got != "accepted" {
		t.Fatalf("State = %q, want accepted", got)
	}
	if err := g.ApplicationData(); err != nil {
		t.Fatalf("ApplicationData after acceptance = %v, want nil", err)
	}
	stats := g.Stats()
	if stats.Configs != 1 || stats.ActiveGen != 1 || stats.Accepted != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one config and one acceptance", stats)
	}
}

func TestAcceptOuterHelloRejectsUnknownPublicName(t *testing.T) {
	g := newHelloGate()
	registerHelloConfig(t, g, 1, "cover-a", "shop.internal")
	h := mustBuildHello(t, g, []int{1})
	h.PublicName = "ghost.example"

	res, err := g.AcceptOuterHello(h)
	if !errors.Is(err, impl.ErrUnknownPublicName) {
		t.Fatalf("unknown public name error = %v, want ErrUnknownPublicName", err)
	}
	if res.State != "rejected" || res.InnerName != "" {
		t.Fatalf("result = %+v, want a rejected result without an inner name", res)
	}
	if got := g.State(); got != "rejected" {
		t.Fatalf("State = %q, want rejected", got)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
	if err := g.ApplicationData(); !errors.Is(err, impl.ErrHandshakeClosed) {
		t.Fatalf("ApplicationData after rejection = %v, want ErrHandshakeClosed", err)
	}
}

func TestAcceptOuterHelloReturnsCandidatesForRetiredGeneration(t *testing.T) {
	g := newHelloGate()
	registerHelloConfig(t, g, 1, "cover-a", "inner-a")
	registerHelloConfig(t, g, 2, "cover-b", "inner-b")
	h := mustBuildHello(t, g, []int{1})

	res, err := g.AcceptOuterHello(h)
	if err != nil {
		t.Fatalf("retired generation hello error = %v, want a candidate outcome", err)
	}
	if res.State != "candidate_sent" || len(res.Candidates) != 1 || res.Candidates[0] != 2 {
		t.Fatalf("result = %+v, want candidate generation 2", res)
	}
	if res.InnerName != "" {
		t.Fatalf("inner name = %q, want it to stay hidden while candidates are pending", res.InnerName)
	}
	if got := g.State(); got != "candidate_sent" {
		t.Fatalf("State = %q, want candidate_sent", got)
	}
	if err := g.ApplicationData(); !errors.Is(err, impl.ErrHandshakeIncomplete) {
		t.Fatalf("ApplicationData during candidate phase = %v, want ErrHandshakeIncomplete", err)
	}
	if stats := g.Stats(); stats.Candidate != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one candidate outcome", stats)
	}
}

func TestAcceptCandidateHelloCompletesHandshake(t *testing.T) {
	g := newHelloGate()
	registerHelloConfig(t, g, 1, "cover-a", "inner-a")
	registerHelloConfig(t, g, 2, "cover-b", "inner-b")
	if _, err := g.AcceptOuterHello(mustBuildHello(t, g, []int{1})); err != nil {
		t.Fatalf("first outer hello failed: %v", err)
	}

	res, err := g.AcceptCandidateHello(mustBuildHello(t, g, []int{2}))
	if err != nil {
		t.Fatalf("candidate hello failed: %v", err)
	}
	if res.State != "accepted" || res.Generation != 2 || res.InnerName != "inner-b" {
		t.Fatalf("result = %+v, want an accepted generation 2 hello", res)
	}
	if got := g.State(); got != "accepted" {
		t.Fatalf("State = %q, want accepted", got)
	}
	stats := g.Stats()
	if stats.Candidate != 1 || stats.Accepted != 1 {
		t.Fatalf("stats = %+v, want one candidate and one acceptance", stats)
	}
	if err := g.ApplicationData(); err != nil {
		t.Fatalf("ApplicationData = %v, want nil", err)
	}
}

func TestAcceptCandidateHelloRequiresCandidatePhase(t *testing.T) {
	g := newHelloGate()
	registerHelloConfig(t, g, 1, "cover-a", "inner-a")
	h := mustBuildHello(t, g, []int{1})
	if _, err := g.AcceptCandidateHello(h); !errors.Is(err, impl.ErrUnexpectedHello) {
		t.Fatalf("candidate hello in idle phase error = %v, want ErrUnexpectedHello", err)
	}
	if _, err := g.AcceptOuterHello(h); err != nil {
		t.Fatalf("AcceptOuterHello failed: %v", err)
	}
	if _, err := g.AcceptCandidateHello(h); !errors.Is(err, impl.ErrHandshakeComplete) {
		t.Fatalf("candidate hello after acceptance error = %v, want ErrHandshakeComplete", err)
	}

	rejected := newHelloGate()
	registerHelloConfig(t, rejected, 1, "cover-a", "inner-a")
	bad := mustBuildHello(t, rejected, []int{1})
	bad.PublicName = "ghost.example"
	if _, err := rejected.AcceptOuterHello(bad); !errors.Is(err, impl.ErrUnknownPublicName) {
		t.Fatalf("setup rejection error = %v, want ErrUnknownPublicName", err)
	}
	if _, err := rejected.AcceptCandidateHello(bad); !errors.Is(err, impl.ErrHandshakeClosed) {
		t.Fatalf("candidate hello after rejection error = %v, want ErrHandshakeClosed", err)
	}
}

func TestAcceptOuterHelloRejectsUndecryptablePayload(t *testing.T) {
	g := newHelloGate()
	registerHelloConfig(t, g, 1, "cover-a", "inner-a")
	h := mustBuildHello(t, g, []int{1})
	payload := append([]byte(nil), h.Blocks[0].Payload...)
	payload[len(payload)-1] ^= 0xff
	h.Blocks[0].Payload = payload

	res, err := g.AcceptOuterHello(h)
	if !errors.Is(err, impl.ErrDecryptFailed) {
		t.Fatalf("tampered payload error = %v, want ErrDecryptFailed", err)
	}
	if res.State != "rejected" || res.InnerName != "" {
		t.Fatalf("result = %+v, want a rejected result without an inner name", res)
	}
	if got := g.State(); got != "rejected" {
		t.Fatalf("State = %q, want rejected", got)
	}

	empty := newHelloGate()
	registerHelloConfig(t, empty, 1, "cover-a", "inner-a")
	if _, err := empty.AcceptOuterHello(impl.OuterHello{PublicName: "cover-a"}); !errors.Is(err, impl.ErrDecryptFailed) {
		t.Fatalf("empty block list error = %v, want ErrDecryptFailed", err)
	}
}

func TestApplicationDataPhaseGating(t *testing.T) {
	fresh := newHelloGate()
	if err := fresh.ApplicationData(); !errors.Is(err, impl.ErrHandshakeIncomplete) {
		t.Fatalf("idle application data error = %v, want ErrHandshakeIncomplete", err)
	}

	candidate := newHelloGate()
	registerHelloConfig(t, candidate, 1, "cover-a", "inner-a")
	registerHelloConfig(t, candidate, 2, "cover-b", "inner-b")
	if _, err := candidate.AcceptOuterHello(mustBuildHello(t, candidate, []int{1})); err != nil {
		t.Fatalf("candidate setup failed: %v", err)
	}
	if err := candidate.ApplicationData(); !errors.Is(err, impl.ErrHandshakeIncomplete) {
		t.Fatalf("candidate phase application data error = %v, want ErrHandshakeIncomplete", err)
	}

	rejected := newHelloGate()
	registerHelloConfig(t, rejected, 1, "cover-a", "inner-a")
	bad := mustBuildHello(t, rejected, []int{1})
	bad.PublicName = "ghost.example"
	if _, err := rejected.AcceptOuterHello(bad); err == nil {
		t.Fatal("unknown public name hello was accepted")
	}
	if err := rejected.ApplicationData(); !errors.Is(err, impl.ErrHandshakeClosed) {
		t.Fatalf("rejected application data error = %v, want ErrHandshakeClosed", err)
	}

	accepted := newHelloGate()
	registerHelloConfig(t, accepted, 1, "cover-a", "inner-a")
	if _, err := accepted.AcceptOuterHello(mustBuildHello(t, accepted, []int{1})); err != nil {
		t.Fatalf("acceptance failed: %v", err)
	}
	if err := accepted.ApplicationData(); err != nil {
		t.Fatalf("accepted application data error = %v, want nil", err)
	}
}

func TestStatsCountsConfigsAndOutcomes(t *testing.T) {
	accepted := newHelloGate()
	registerHelloConfig(t, accepted, 1, "cover-a", "inner-a")
	registerHelloConfig(t, accepted, 2, "cover-b", "inner-b")
	if _, err := accepted.AcceptOuterHello(mustBuildHello(t, accepted, []int{2})); err != nil {
		t.Fatalf("acceptance failed: %v", err)
	}
	stats := accepted.Stats()
	if stats.Configs != 2 || stats.ActiveGen != 2 || stats.Accepted != 1 || stats.Candidate != 0 || stats.Rejected != 0 {
		t.Fatalf("accepted stats = %+v, want two configs and one acceptance", stats)
	}

	rejected := newHelloGate()
	registerHelloConfig(t, rejected, 1, "cover-a", "inner-a")
	bad := mustBuildHello(t, rejected, []int{1})
	bad.PublicName = "ghost.example"
	if _, err := rejected.AcceptOuterHello(bad); err == nil {
		t.Fatal("unknown public name hello was accepted")
	}
	stats = rejected.Stats()
	if stats.Configs != 1 || stats.ActiveGen != 1 || stats.Accepted != 0 || stats.Rejected != 1 {
		t.Fatalf("rejected stats = %+v, want one rejection", stats)
	}
}

func TestSnapshotRestorePreservesConfigsAndState(t *testing.T) {
	g := newHelloGate()
	registerHelloConfig(t, g, 1, "cover-a", "inner-a")
	registerHelloConfig(t, g, 2, "cover-b", "inner-b")
	if _, err := g.AcceptOuterHello(mustBuildHello(t, g, []int{2})); err != nil {
		t.Fatalf("acceptance failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newHelloGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.ActiveGeneration(); got != 2 {
		t.Fatalf("restored active generation = %d, want 2", got)
	}
	if got := restored.State(); got != "accepted" {
		t.Fatalf("restored state = %q, want accepted", got)
	}
	cfg, ok := restored.Config(1)
	if !ok || cfg.InnerName != "inner-a" || cfg.PublicName != "cover-a" {
		t.Fatalf("restored Config(1) = %+v/%v, want the original generation 1 config", cfg, ok)
	}
	if err := restored.ApplicationData(); err != nil {
		t.Fatalf("restored application data = %v, want nil", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	registerHelloConfig(t, restored, 3, "cover-c", "inner-c")
	if got := restored.ActiveGeneration(); got != 3 {
		t.Fatalf("active generation after new registration = %d, want 3", got)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newHelloGate()
	registerHelloConfig(t, g, 1, "cover-a", "inner-a")
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("text restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty object restore error = %v, want ErrBadSnapshot", err)
	}
	if cfg, ok := g.Config(1); !ok || cfg.InnerName != "inner-a" {
		t.Fatalf("config after failed restore = %+v/%v, want the original config", cfg, ok)
	}
	if got := g.State(); got != "idle" {
		t.Fatalf("state after failed restore = %q, want idle", got)
	}
	if stats := g.Stats(); stats.Configs != 1 {
		t.Fatalf("stats after failed restore = %+v, want one config", stats)
	}
}

func TestConcurrentAcceptHelloSingleTransition(t *testing.T) {
	g := newHelloGate()
	registerHelloConfig(t, g, 1, "cover-a", "inner-a")
	h := mustBuildHello(t, g, []int{1})

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	states := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := g.AcceptOuterHello(h)
			errs <- err
			states <- res.State
		}()
	}
	wg.Wait()
	close(errs)
	close(states)

	accepted := 0
	for err := range errs {
		if err == nil {
			accepted++
			continue
		}
		if !errors.Is(err, impl.ErrHandshakeComplete) {
			t.Fatalf("concurrent accept error = %v, want ErrHandshakeComplete", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("successful accepts = %d, want 1", accepted)
	}
	for state := range states {
		if state == "accepted" {
			continue
		}
		if state != "" {
			t.Fatalf("unexpected state from concurrent accept: %q", state)
		}
	}
	if got := g.State(); got != "accepted" {
		t.Fatalf("State = %q, want accepted", got)
	}
	if stats := g.Stats(); stats.Accepted != 1 {
		t.Fatalf("accepted count = %d, want 1", stats.Accepted)
	}
}

package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-net-13"
)

var pmtudNow = time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)

func defaultPmtudConfig() impl.PmtudConfig {
	return impl.PmtudConfig{
		MaxFlowsPerDestination:  4,
		MaxProbesPerDestination: 2,
		MinEstimate:             1200,
		BlackholeDropThreshold:  2,
		FreezeDuration:          10 * time.Minute,
	}
}

func newPmtudGuard(cfg impl.PmtudConfig) *impl.PmtudQuoteBindingGuard {
	g := impl.NewPmtudQuoteBindingGuard(cfg)
	g.SetNow(pmtudNow)
	return g
}

func pmtudFlow(n int) impl.FlowKey {
	return impl.FlowKey{
		Source:          "203.0.113.10",
		Destination:     "198.51.100.7",
		SourcePort:      40000 + n,
		DestinationPort: 443,
		Protocol:        "tcp",
	}
}

func pmtudPrefix(port int) []byte {
	return []byte{byte(port >> 8), byte(port), 0x01, 0xbb}
}

func registerPmtud(t *testing.T, g *impl.PmtudQuoteBindingGuard, destination string, initialSize int) {
	t.Helper()
	if err := g.RegisterDestination(destination, initialSize); err != nil {
		t.Fatalf("RegisterDestination(%q, %d) failed: %v", destination, initialSize, err)
	}
}

func observePmtud(t *testing.T, g *impl.PmtudQuoteBindingGuard, destination string, flow impl.FlowKey) {
	t.Helper()
	if err := g.ObserveFlow(destination, flow, pmtudPrefix(flow.SourcePort)); err != nil {
		t.Fatalf("ObserveFlow(%q) failed: %v", destination, err)
	}
}

func pmtudQuote(destination string, flow impl.FlowKey, size int) impl.QuoteNotice {
	return impl.QuoteNotice{
		Destination:     destination,
		QuotedSize:      size,
		Flow:            flow,
		TransportPrefix: pmtudPrefix(flow.SourcePort),
		QuotedLength:    8,
	}
}

func mustQuote(t *testing.T, g *impl.PmtudQuoteBindingGuard, notice impl.QuoteNotice) impl.QuoteResult {
	t.Helper()
	result, err := g.HandleQuote(notice)
	if err != nil {
		t.Fatalf("HandleQuote(%q, %d) failed: %v", notice.Destination, notice.QuotedSize, err)
	}
	return result
}

func lowerToSuspect(t *testing.T, g *impl.PmtudQuoteBindingGuard, destination string, flow impl.FlowKey) {
	t.Helper()
	mustQuote(t, g, pmtudQuote(destination, flow, 1400))
	mustQuote(t, g, pmtudQuote(destination, flow, 1300))
	info, ok := g.Estimate(destination)
	if !ok || info.State != impl.EstimateSuspect {
		t.Fatalf("estimate after two lowerings = %+v/%v, want suspicion", info, ok)
	}
}

func TestRegisterDestinationValidates(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	if err := g.RegisterDestination(" ", 1500); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank destination error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterDestination("dst-1", 1100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("initial size below floor error = %v, want ErrInvalidRequest", err)
	}
	registerPmtud(t, g, "dst-1", 1500)
	if err := g.RegisterDestination("dst-1", 1500); !errors.Is(err, impl.ErrDestinationExists) {
		t.Fatalf("duplicate destination error = %v, want ErrDestinationExists", err)
	}
	if err := g.ForgetDestination("dst-ghost"); !errors.Is(err, impl.ErrDestinationNotFound) {
		t.Fatalf("unknown forget error = %v, want ErrDestinationNotFound", err)
	}
	broken := impl.NewPmtudQuoteBindingGuard(impl.PmtudConfig{})
	if err := broken.RegisterDestination("dst-1", 1500); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config error = %v, want ErrInvalidConfig", err)
	}
}

func TestObserveFlowCachesAndEvicts(t *testing.T) {
	cfg := defaultPmtudConfig()
	cfg.MaxFlowsPerDestination = 2
	g := newPmtudGuard(cfg)
	registerPmtud(t, g, "dst-1", 1500)
	first := pmtudFlow(1)
	second := pmtudFlow(2)
	third := pmtudFlow(3)
	observePmtud(t, g, "dst-1", first)
	observePmtud(t, g, "dst-1", second)
	observePmtud(t, g, "dst-1", third)
	if _, err := g.HandleQuote(pmtudQuote("dst-1", first, 1400)); !errors.Is(err, impl.ErrFlowUnknown) {
		t.Fatalf("evicted flow error = %v, want ErrFlowUnknown", err)
	}
	result := mustQuote(t, g, pmtudQuote("dst-1", second, 1400))
	if !result.Changed || result.Size != 1400 {
		t.Fatalf("cached flow quote = %+v, want a lowering to 1400", result)
	}
}

func TestHandleQuoteLowersAndNeverRaises(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	registerPmtud(t, g, "dst-1", 1500)
	flow := pmtudFlow(1)
	observePmtud(t, g, "dst-1", flow)
	first := mustQuote(t, g, pmtudQuote("dst-1", flow, 1400))
	if !first.Changed || first.PreviousSize != 1500 || first.Size != 1400 || first.State != impl.EstimateLowered {
		t.Fatalf("first lowering = %+v, want 1500 to 1400", first)
	}
	higher := mustQuote(t, g, pmtudQuote("dst-1", flow, 1600))
	if higher.Changed || higher.Size != 1400 || higher.State != impl.EstimateLowered {
		t.Fatalf("higher quote = %+v, want no change at 1400", higher)
	}
	info, ok := g.Estimate("dst-1")
	if !ok || info.Size != 1400 || info.Downgrades != 0 {
		t.Fatalf("estimate after higher quote = %+v/%v, want size 1400 with a cleared streak", info, ok)
	}
	second := mustQuote(t, g, pmtudQuote("dst-1", flow, 1300))
	if !second.Changed || second.Size != 1300 {
		t.Fatalf("second lowering = %+v, want 1300", second)
	}
	if stats := g.Stats(); stats.Lowerings != 2 {
		t.Fatalf("lowerings = %d, want 2", stats.Lowerings)
	}
}

func TestHandleQuoteRejectsUnknownFlow(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	registerPmtud(t, g, "dst-1", 1500)
	observePmtud(t, g, "dst-1", pmtudFlow(1))
	if _, err := g.HandleQuote(pmtudQuote("dst-1", pmtudFlow(9), 1400)); !errors.Is(err, impl.ErrFlowUnknown) {
		t.Fatalf("unknown flow error = %v, want ErrFlowUnknown", err)
	}
	info, _ := g.Estimate("dst-1")
	if info.Size != 1500 || info.State != impl.EstimateInitial {
		t.Fatalf("estimate after unknown flow = %+v, want unchanged initial size", info)
	}
	if stats := g.Stats(); stats.QuotesRejected != 1 {
		t.Fatalf("rejected quotes = %d, want 1", stats.QuotesRejected)
	}
}

func TestHandleQuoteRejectsShortQuoteParts(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	registerPmtud(t, g, "dst-1", 1500)
	flow := pmtudFlow(1)
	observePmtud(t, g, "dst-1", flow)
	shortPrefix := pmtudQuote("dst-1", flow, 1400)
	shortPrefix.TransportPrefix = []byte{0x01, 0x02}
	if _, err := g.HandleQuote(shortPrefix); !errors.Is(err, impl.ErrInsufficientPrefix) {
		t.Fatalf("short prefix error = %v, want ErrInsufficientPrefix", err)
	}
	shortLength := pmtudQuote("dst-1", flow, 1400)
	shortLength.QuotedLength = 2
	if _, err := g.HandleQuote(shortLength); !errors.Is(err, impl.ErrInsufficientPrefix) {
		t.Fatalf("short quoted length error = %v, want ErrInsufficientPrefix", err)
	}
	info, _ := g.Estimate("dst-1")
	if info.Size != 1500 {
		t.Fatalf("estimate after short quotes = %d, want 1500", info.Size)
	}
}

func TestForgetDestinationDropsOnlyItsState(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	registerPmtud(t, g, "dst-1", 1500)
	registerPmtud(t, g, "dst-2", 1500)
	flow := pmtudFlow(1)
	observePmtud(t, g, "dst-1", flow)
	mustQuote(t, g, pmtudQuote("dst-1", flow, 1400))
	if err := g.ForgetDestination("dst-1"); err != nil {
		t.Fatalf("ForgetDestination failed: %v", err)
	}
	if _, ok := g.Estimate("dst-1"); ok {
		t.Fatal("forgotten destination is still tracked")
	}
	if _, err := g.HandleQuote(pmtudQuote("dst-1", flow, 1300)); !errors.Is(err, impl.ErrDestinationNotFound) {
		t.Fatalf("quote after forget error = %v, want ErrDestinationNotFound", err)
	}
	other, ok := g.Estimate("dst-2")
	if !ok || other.Size != 1500 || other.State != impl.EstimateInitial {
		t.Fatalf("second destination = %+v/%v, want unchanged", other, ok)
	}
	if stats := g.Stats(); stats.Destinations != 1 {
		t.Fatalf("destinations = %d, want 1", stats.Destinations)
	}
}

func TestConsecutiveLoweringsEnterSuspicion(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	registerPmtud(t, g, "dst-1", 1500)
	flow := pmtudFlow(1)
	observePmtud(t, g, "dst-1", flow)
	lowerToSuspect(t, g, "dst-1", flow)
	info, _ := g.Estimate("dst-1")
	if info.Size != 1300 || info.Downgrades != 2 || info.State != impl.EstimateSuspect {
		t.Fatalf("suspicious estimate = %+v, want size 1300 with two downgrades", info)
	}
}

func TestStartProbeRequiresSuspicionAndHonorsLimit(t *testing.T) {
	cfg := defaultPmtudConfig()
	cfg.MaxProbesPerDestination = 1
	g := newPmtudGuard(cfg)
	registerPmtud(t, g, "dst-1", 1500)
	flow := pmtudFlow(1)
	observePmtud(t, g, "dst-1", flow)
	if _, err := g.StartProbe("dst-1"); !errors.Is(err, impl.ErrNotSuspect) {
		t.Fatalf("probe without suspicion error = %v, want ErrNotSuspect", err)
	}
	lowerToSuspect(t, g, "dst-1", flow)
	probe, err := g.StartProbe("dst-1")
	if err != nil {
		t.Fatalf("StartProbe failed: %v", err)
	}
	if probe.Generation != 1 || probe.Size != 1300 || probe.Status != impl.ProbeSent {
		t.Fatalf("probe = %+v, want generation 1 at size 1300", probe)
	}
	if _, err := g.StartProbe("dst-1"); !errors.Is(err, impl.ErrProbeLimit) {
		t.Fatalf("second probe error = %v, want ErrProbeLimit", err)
	}
}

func TestProbeFailureFallsBackToFloorAndFreezes(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	registerPmtud(t, g, "dst-1", 1500)
	flow := pmtudFlow(1)
	observePmtud(t, g, "dst-1", flow)
	lowerToSuspect(t, g, "dst-1", flow)
	if _, err := g.StartProbe("dst-1"); err != nil {
		t.Fatalf("StartProbe failed: %v", err)
	}
	info, err := g.ConfirmProbe("dst-1", 1, false)
	if err != nil {
		t.Fatalf("ConfirmProbe failed: %v", err)
	}
	if info.Size != 1200 || info.State != impl.EstimateFrozen {
		t.Fatalf("failed probe estimate = %+v, want frozen at the protocol floor", info)
	}
	if !info.FreezeUntil.Equal(pmtudNow.Add(10 * time.Minute)) {
		t.Fatalf("freeze deadline = %v, want %v", info.FreezeUntil, pmtudNow.Add(10*time.Minute))
	}
	if _, err := g.HandleQuote(pmtudQuote("dst-1", flow, 1400)); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("quote during freeze error = %v, want ErrFrozen", err)
	}
	g.SetNow(pmtudNow.Add(11 * time.Minute))
	result := mustQuote(t, g, pmtudQuote("dst-1", flow, 1400))
	if result.Changed || result.Size != 1200 {
		t.Fatalf("quote after freeze = %+v, want an unchanged floor", result)
	}
	after, _ := g.Estimate("dst-1")
	if after.State == impl.EstimateFrozen || !after.FreezeUntil.IsZero() {
		t.Fatalf("estimate after freeze expiry = %+v, want an unfrozen state", after)
	}
}

func TestProbeSuccessConfirmsEstimate(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	registerPmtud(t, g, "dst-1", 1500)
	flow := pmtudFlow(1)
	observePmtud(t, g, "dst-1", flow)
	lowerToSuspect(t, g, "dst-1", flow)
	if _, err := g.StartProbe("dst-1"); err != nil {
		t.Fatalf("StartProbe failed: %v", err)
	}
	info, err := g.ConfirmProbe("dst-1", 1, true)
	if err != nil {
		t.Fatalf("ConfirmProbe failed: %v", err)
	}
	if info.State != impl.EstimateConfirmed || info.Size != 1300 || info.Downgrades != 0 {
		t.Fatalf("confirmed estimate = %+v, want confirmed at 1300", info)
	}
	if _, err := g.StartProbe("dst-1"); !errors.Is(err, impl.ErrNotSuspect) {
		t.Fatalf("probe after confirmation error = %v, want ErrNotSuspect", err)
	}
}

func TestConfirmProbeRejectsMismatchedGeneration(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	registerPmtud(t, g, "dst-1", 1500)
	flow := pmtudFlow(1)
	observePmtud(t, g, "dst-1", flow)
	lowerToSuspect(t, g, "dst-1", flow)
	if _, err := g.StartProbe("dst-1"); err != nil {
		t.Fatalf("StartProbe failed: %v", err)
	}
	if _, err := g.ConfirmProbe("dst-1", 99, true); !errors.Is(err, impl.ErrProbeGeneration) {
		t.Fatalf("mismatched generation error = %v, want ErrProbeGeneration", err)
	}
	if _, err := g.ConfirmProbe("dst-1", 1, true); err != nil {
		t.Fatalf("valid confirmation failed: %v", err)
	}
	if _, err := g.ConfirmProbe("dst-1", 1, false); !errors.Is(err, impl.ErrProbeNotFound) {
		t.Fatalf("repeat confirmation error = %v, want ErrProbeNotFound", err)
	}
}

func TestDestinationsAreIsolated(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	registerPmtud(t, g, "dst-1", 1500)
	registerPmtud(t, g, "dst-2", 1500)
	first := pmtudFlow(1)
	second := pmtudFlow(2)
	observePmtud(t, g, "dst-1", first)
	observePmtud(t, g, "dst-2", second)
	mustQuote(t, g, pmtudQuote("dst-1", first, 1400))
	lowered, _ := g.Estimate("dst-1")
	if lowered.Size != 1400 || lowered.State != impl.EstimateLowered {
		t.Fatalf("first destination = %+v, want lowered to 1400", lowered)
	}
	untouched, _ := g.Estimate("dst-2")
	if untouched.Size != 1500 || untouched.State != impl.EstimateInitial || untouched.Downgrades != 0 {
		t.Fatalf("second destination = %+v, want an untouched initial estimate", untouched)
	}
	if stats := g.Stats(); stats.Destinations != 2 {
		t.Fatalf("destinations = %d, want 2", stats.Destinations)
	}
}

func TestConcurrentQuotesLowerOnce(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	registerPmtud(t, g, "dst-1", 1500)
	flow := pmtudFlow(1)
	observePmtud(t, g, "dst-1", flow)
	notice := pmtudQuote("dst-1", flow, 1400)
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.QuoteResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.HandleQuote(notice)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent quote error = %v, want nil", err)
		}
	}
	changed := 0
	for result := range results {
		if result.Changed {
			changed++
		}
		if result.Size != 1400 {
			t.Fatalf("concurrent result = %+v, want size 1400", result)
		}
	}
	if changed != 1 {
		t.Fatalf("changed results = %d, want 1", changed)
	}
	info, _ := g.Estimate("dst-1")
	if info.Size != 1400 {
		t.Fatalf("estimate after concurrent quotes = %d, want 1400", info.Size)
	}
	if stats := g.Stats(); stats.Lowerings != 1 {
		t.Fatalf("lowerings = %d, want 1", stats.Lowerings)
	}
}

func TestSnapshotRestorePreservesEstimatesAndFlows(t *testing.T) {
	cfg := defaultPmtudConfig()
	g := newPmtudGuard(cfg)
	registerPmtud(t, g, "dst-1", 1500)
	flow := pmtudFlow(1)
	observePmtud(t, g, "dst-1", flow)
	lowerToSuspect(t, g, "dst-1", flow)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPmtudGuard(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	before, ok := g.Estimate("dst-1")
	if !ok {
		t.Fatal("source estimate missing before restore comparison")
	}
	after, ok := restored.Estimate("dst-1")
	if !ok || after != before {
		t.Fatalf("restored estimate = %+v/%v, want %+v", after, ok, before)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	probe, err := restored.StartProbe("dst-1")
	if err != nil {
		t.Fatalf("probe after restore failed: %v", err)
	}
	if probe.Generation != 1 {
		t.Fatalf("probe generation after restore = %d, want 1", probe.Generation)
	}
	result := mustQuote(t, restored, pmtudQuote("dst-1", flow, 1200))
	if !result.Changed || result.Size != 1200 {
		t.Fatalf("quote using restored flow cache = %+v, want a lowering to 1200", result)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newPmtudGuard(defaultPmtudConfig())
	registerPmtud(t, g, "dst-1", 1500)
	flow := pmtudFlow(1)
	observePmtud(t, g, "dst-1", flow)
	mustQuote(t, g, pmtudQuote("dst-1", flow, 1400))
	before := g.Stats()
	for _, data := range [][]byte{nil, []byte("not-a-pmtud-snapshot")} {
		if err := g.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	info, ok := g.Estimate("dst-1")
	if !ok || info.Size != 1400 {
		t.Fatalf("estimate after malformed restore = %+v/%v, want 1400", info, ok)
	}
	if g.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", g.Stats(), before)
	}
}

package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-net-12"
)

func defaultUrpfConfig() impl.UrpfConfig {
	return impl.UrpfConfig{StrictDeviationWindow: 2, RecoveryWindow: 2}
}

func newUrpfGuard() *impl.UrpfNextHopGuard {
	return impl.NewUrpfNextHopGuard(defaultUrpfConfig())
}

func newUrpfGuardWith(cfg impl.UrpfConfig) *impl.UrpfNextHopGuard {
	return impl.NewUrpfNextHopGuard(cfg)
}

func loadPrefix(t *testing.T, g *impl.UrpfNextHopGuard, generation int, prefix, iface string) {
	t.Helper()
	entries := []impl.PrefixEntry{{
		Prefix:   prefix,
		NextHops: []impl.NextHop{{Interface: iface, Address: "192.0.2.1", Preferred: true}},
	}}
	if err := g.LoadGeneration(generation, entries); err != nil {
		t.Fatalf("LoadGeneration(%d, %q) failed: %v", generation, prefix, err)
	}
}

func mustCheck(t *testing.T, g *impl.UrpfNextHopGuard, sourcePrefix, inInterface string) impl.CheckResult {
	t.Helper()
	result, err := g.Check(sourcePrefix, inInterface)
	if err != nil {
		t.Fatalf("Check(%q, %q) failed: %v", sourcePrefix, inInterface, err)
	}
	return result
}

func TestLoadGenerationValidatesAndIsMonotonic(t *testing.T) {
	g := newUrpfGuard()
	entries := []impl.PrefixEntry{{
		Prefix:   "10.0.0.0/8",
		NextHops: []impl.NextHop{{Interface: "eth0", Address: "192.0.2.1"}},
	}}
	if err := g.LoadGeneration(0, entries); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("zero generation error = %v, want ErrGenerationStale", err)
	}
	if err := g.LoadGeneration(-3, entries); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("negative generation error = %v, want ErrGenerationStale", err)
	}
	if err := g.LoadGeneration(2, entries); err != nil {
		t.Fatalf("first generation failed: %v", err)
	}
	if err := g.LoadGeneration(2, entries); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("same generation error = %v, want ErrGenerationStale", err)
	}
	if err := g.LoadGeneration(1, entries); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("older generation error = %v, want ErrGenerationStale", err)
	}
	blank := []impl.PrefixEntry{{Prefix: " ", NextHops: entries[0].NextHops}}
	if err := g.LoadGeneration(3, blank); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank prefix error = %v, want ErrInvalidRequest", err)
	}
	duplicate := []impl.PrefixEntry{entries[0], entries[0]}
	if err := g.LoadGeneration(3, duplicate); !errors.Is(err, impl.ErrDuplicatePrefix) {
		t.Fatalf("duplicate prefix error = %v, want ErrDuplicatePrefix", err)
	}
	if g.Generation() != 2 {
		t.Fatalf("generation after failed loads = %d, want 2", g.Generation())
	}
}

func TestLoadGenerationEnforcesLimitsAndConfig(t *testing.T) {
	cfg := impl.UrpfConfig{
		StrictDeviationWindow:    2,
		RecoveryWindow:           2,
		MaxPrefixesPerGeneration: 1,
		MaxNextHopsPerPrefix:     1,
	}
	g := newUrpfGuardWith(cfg)
	twoPrefixes := []impl.PrefixEntry{
		{Prefix: "10.0.0.0/8", NextHops: []impl.NextHop{{Interface: "eth0", Address: "192.0.2.1"}}},
		{Prefix: "10.1.0.0/16", NextHops: []impl.NextHop{{Interface: "eth1", Address: "192.0.2.2"}}},
	}
	if err := g.LoadGeneration(1, twoPrefixes); !errors.Is(err, impl.ErrPrefixLimit) {
		t.Fatalf("prefix limit error = %v, want ErrPrefixLimit", err)
	}
	twoHops := []impl.PrefixEntry{{
		Prefix: "10.0.0.0/8",
		NextHops: []impl.NextHop{
			{Interface: "eth0", Address: "192.0.2.1"},
			{Interface: "eth1", Address: "192.0.2.2"},
		},
	}}
	if err := g.LoadGeneration(1, twoHops); !errors.Is(err, impl.ErrNextHopLimit) {
		t.Fatalf("next hop limit error = %v, want ErrNextHopLimit", err)
	}
	blankHop := []impl.PrefixEntry{{
		Prefix:   "10.0.0.0/8",
		NextHops: []impl.NextHop{{Interface: " ", Address: "192.0.2.1"}},
	}}
	if err := g.LoadGeneration(1, blankHop); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank next hop error = %v, want ErrInvalidRequest", err)
	}
	broken := newUrpfGuardWith(impl.UrpfConfig{MaxPrefixesPerGeneration: 4})
	valid := []impl.PrefixEntry{{
		Prefix:   "10.0.0.0/8",
		NextHops: []impl.NextHop{{Interface: "eth0", Address: "192.0.2.1"}},
	}}
	if err := broken.LoadGeneration(1, valid); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid window error = %v, want ErrInvalidConfig", err)
	}
	if g.Generation() != 0 {
		t.Fatalf("generation after rejected loads = %d, want 0", g.Generation())
	}
}

func TestLongestPrefixAndSnapshotInfo(t *testing.T) {
	g := newUrpfGuard()
	entries := []impl.PrefixEntry{
		{Prefix: "10.0.0.0/8", NextHops: []impl.NextHop{{Interface: "eth0", Address: "192.0.2.1", Preferred: true}}},
		{Prefix: "10.1.0.0/16", NextHops: []impl.NextHop{{Interface: "eth1", Address: "192.0.2.2"}}},
	}
	if err := g.LoadGeneration(5, entries); err != nil {
		t.Fatalf("LoadGeneration failed: %v", err)
	}
	info := g.SnapshotInfo()
	if info.Generation != 5 || info.Prefixes != 2 {
		t.Fatalf("snapshot info = %+v, want generation 5 with 2 prefixes", info)
	}
	if g.Generation() != 5 {
		t.Fatalf("Generation = %d, want 5", g.Generation())
	}
	hops, ok := g.NextHops("10.1.0.0/16")
	if !ok || len(hops) != 1 || hops[0].Interface != "eth1" {
		t.Fatalf("NextHops(10.1.0.0/16) = %+v/%v, want eth1", hops, ok)
	}
	if _, ok := g.NextHops("10.2.0.0/16"); ok {
		t.Fatal("NextHops reported an absent prefix")
	}
	result := mustCheck(t, g, "10.1.7.0", "eth1")
	if !result.Accepted || result.MatchedInterface != "eth1" || result.SnapshotGeneration != 5 {
		t.Fatalf("check result = %+v, want acceptance on eth1", result)
	}
}

func TestStrictModeAcceptsMatchingInterface(t *testing.T) {
	g := newUrpfGuard()
	loadPrefix(t, g, 1, "10.1.0.0/16", "eth0")
	result := mustCheck(t, g, "10.1.2.0", "eth0")
	if !result.Accepted || result.Mode != impl.ModeStrict || result.SnapshotGeneration != 1 {
		t.Fatalf("strict result = %+v, want acceptance in strict mode", result)
	}
	info, ok := g.SourceMode("10.1.2.0")
	if !ok || info.Mode != impl.ModeStrict || info.Deviations != 0 || info.Alignment != 0 {
		t.Fatalf("source mode = %+v/%v, want a clean strict state", info, ok)
	}
	stats := g.Stats()
	if stats.StrictAccepts != 1 || stats.Drops != 0 {
		t.Fatalf("stats = %+v, want one strict acceptance", stats)
	}
}

func TestStrictDropsAndTransitionsToLoose(t *testing.T) {
	g := newUrpfGuard()
	loadPrefix(t, g, 1, "10.1.0.0/16", "eth0")
	first := mustCheck(t, g, "10.1.5.0", "eth9")
	if first.Accepted || first.Mode != impl.ModeStrict {
		t.Fatalf("first strict drop = %+v, want a strict drop", first)
	}
	info, _ := g.SourceMode("10.1.5.0")
	if info.Mode != impl.ModeStrict || info.Deviations != 1 {
		t.Fatalf("mode after first drop = %+v, want strict with one deviation", info)
	}
	second := mustCheck(t, g, "10.1.5.0", "eth9")
	if second.Accepted || second.Mode != impl.ModeStrict {
		t.Fatalf("second strict drop = %+v, want a strict drop", second)
	}
	info, _ = g.SourceMode("10.1.5.0")
	if info.Mode != impl.ModeLoose || info.Deviations != 0 {
		t.Fatalf("mode after threshold = %+v, want loose with cleared deviations", info)
	}
	third := mustCheck(t, g, "10.1.5.0", "eth9")
	if !third.Accepted || third.Mode != impl.ModeLoose {
		t.Fatalf("loose result = %+v, want acceptance in loose mode", third)
	}
	stats := g.Stats()
	if stats.Drops != 2 || stats.StrictAccepts != 0 || stats.LooseAccepts != 1 || stats.ModeTransitions != 1 {
		t.Fatalf("stats = %+v, want two drops, one loose acceptance and one transition", stats)
	}
}

func TestForgetSourceResetsObservation(t *testing.T) {
	cfg := defaultUrpfConfig()
	cfg.StrictDeviationWindow = 1
	g := newUrpfGuardWith(cfg)
	loadPrefix(t, g, 1, "10.1.0.0/16", "eth0")
	mustCheck(t, g, "10.1.5.0", "eth9")
	info, ok := g.SourceMode("10.1.5.0")
	if !ok || info.Mode != impl.ModeLoose {
		t.Fatalf("mode before forget = %+v/%v, want loose", info, ok)
	}
	if err := g.ForgetSource("10.1.5.0"); err != nil {
		t.Fatalf("ForgetSource failed: %v", err)
	}
	if _, ok := g.SourceMode("10.1.5.0"); ok {
		t.Fatal("forgotten source prefix is still tracked")
	}
	if err := g.ForgetSource("10.9.9.9"); !errors.Is(err, impl.ErrSourceNotFound) {
		t.Fatalf("unknown forget error = %v, want ErrSourceNotFound", err)
	}
	result := mustCheck(t, g, "10.1.5.0", "eth0")
	if !result.Accepted || result.Mode != impl.ModeStrict {
		t.Fatalf("check after forget = %+v, want a fresh strict acceptance", result)
	}
}

func TestRecoveryAfterConsecutiveMatches(t *testing.T) {
	g := newUrpfGuard()
	loadPrefix(t, g, 1, "10.1.0.0/16", "eth0")
	mustCheck(t, g, "10.1.5.0", "eth9")
	mustCheck(t, g, "10.1.5.0", "eth9")
	first := mustCheck(t, g, "10.1.5.0", "eth0")
	if !first.Accepted || first.Mode != impl.ModeLoose {
		t.Fatalf("first recovery step = %+v, want loose acceptance", first)
	}
	info, _ := g.SourceMode("10.1.5.0")
	if info.Mode != impl.ModeLoose || info.Alignment != 1 {
		t.Fatalf("mode after first alignment = %+v, want loose with alignment 1", info)
	}
	second := mustCheck(t, g, "10.1.5.0", "eth0")
	if !second.Accepted || second.Mode != impl.ModeLoose {
		t.Fatalf("second recovery step = %+v, want loose acceptance", second)
	}
	info, _ = g.SourceMode("10.1.5.0")
	if info.Mode != impl.ModeStrict || info.Alignment != 0 {
		t.Fatalf("mode after recovery = %+v, want strict", info)
	}
	final := mustCheck(t, g, "10.1.5.0", "eth0")
	if final.Mode != impl.ModeStrict {
		t.Fatalf("mode after recovery = %v, want strict", final.Mode)
	}
	if stats := g.Stats(); stats.Recoveries != 1 || stats.ModeTransitions != 1 {
		t.Fatalf("stats = %+v, want one transition and one recovery", stats)
	}
}

func TestRecoveryAlignmentResetsOnMismatch(t *testing.T) {
	g := newUrpfGuard()
	loadPrefix(t, g, 1, "10.1.0.0/16", "eth0")
	mustCheck(t, g, "10.1.5.0", "eth9")
	mustCheck(t, g, "10.1.5.0", "eth9")
	mustCheck(t, g, "10.1.5.0", "eth0")
	info, _ := g.SourceMode("10.1.5.0")
	if info.Alignment != 1 {
		t.Fatalf("alignment = %d, want 1", info.Alignment)
	}
	drop := mustCheck(t, g, "10.1.5.0", "eth9")
	if !drop.Accepted || drop.Mode != impl.ModeLoose {
		t.Fatalf("loose check with mismatched interface = %+v, want acceptance", drop)
	}
	info, _ = g.SourceMode("10.1.5.0")
	if info.Alignment != 0 || info.Mode != impl.ModeLoose {
		t.Fatalf("alignment after mismatch = %+v, want zero", info)
	}
	mustCheck(t, g, "10.1.5.0", "eth0")
	info, _ = g.SourceMode("10.1.5.0")
	if info.Alignment != 1 || info.Mode != impl.ModeLoose {
		t.Fatalf("alignment after one match = %+v, want loose with alignment 1", info)
	}
	last := mustCheck(t, g, "10.1.5.0", "eth0")
	if last.Mode != impl.ModeLoose {
		t.Fatalf("recovery step mode = %v, want loose", last.Mode)
	}
	info, _ = g.SourceMode("10.1.5.0")
	if info.Mode != impl.ModeStrict {
		t.Fatalf("final mode = %v, want strict", info.Mode)
	}
}

func TestSourceModesAreIndependent(t *testing.T) {
	g := newUrpfGuard()
	loadPrefix(t, g, 1, "10.1.0.0/16", "eth0")
	mustCheck(t, g, "10.1.5.0", "eth9")
	mustCheck(t, g, "10.1.5.0", "eth9")
	other := mustCheck(t, g, "10.1.6.0", "eth0")
	if !other.Accepted || other.Mode != impl.ModeStrict {
		t.Fatalf("second source check = %+v, want strict acceptance", other)
	}
	loose, ok := g.SourceMode("10.1.5.0")
	if !ok || loose.Mode != impl.ModeLoose {
		t.Fatalf("first source mode = %+v/%v, want loose", loose, ok)
	}
	strict, ok := g.SourceMode("10.1.6.0")
	if !ok || strict.Mode != impl.ModeStrict {
		t.Fatalf("second source mode = %+v/%v, want strict", strict, ok)
	}
	drop := mustCheck(t, g, "10.1.6.0", "eth9")
	if drop.Accepted || drop.Mode != impl.ModeStrict {
		t.Fatalf("second source drop = %+v, want strict drop", drop)
	}
	if stats := g.Stats(); stats.ModeTransitions != 1 || stats.StrictAccepts != 1 || stats.LooseAccepts != 0 {
		t.Fatalf("stats = %+v, want one transition and one strict acceptance", stats)
	}
}

func TestGenerationSwapBindsSingleSnapshot(t *testing.T) {
	cfg := defaultUrpfConfig()
	cfg.StrictDeviationWindow = 1000
	cfg.RecoveryWindow = 1000
	g := newUrpfGuardWith(cfg)
	loadPrefix(t, g, 1, "10.1.0.0/16", "eth0")
	pre := mustCheck(t, g, "10.1.7.0", "eth0")
	if !pre.Accepted || pre.SnapshotGeneration != 1 {
		t.Fatalf("pre-swap check = %+v, want generation 1 acceptance", pre)
	}
	entries := []impl.PrefixEntry{{
		Prefix:   "10.1.0.0/16",
		NextHops: []impl.NextHop{{Interface: "eth1", Address: "192.0.2.2"}},
	}}
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.CheckResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.Check("10.1.7.0", "eth0")
			results <- result
			errs <- err
		}()
	}
	if err := g.LoadGeneration(2, entries); err != nil {
		t.Fatalf("generation swap failed: %v", err)
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent check error = %v, want nil", err)
		}
	}
	seen := map[int]bool{}
	for result := range results {
		seen[result.SnapshotGeneration] = true
		want := result.SnapshotGeneration == 1
		if result.Accepted != want {
			t.Fatalf("result = %+v, want acceptance %v for its snapshot", result, want)
		}
		if result.Mode != impl.ModeStrict {
			t.Fatalf("result mode = %v, want strict", result.Mode)
		}
	}
	if !seen[1] && !seen[2] {
		t.Fatal("no snapshot generation was reported")
	}
	if g.Generation() != 2 {
		t.Fatalf("generation after swap = %d, want 2", g.Generation())
	}
	after := mustCheck(t, g, "10.1.7.0", "eth1")
	if !after.Accepted || after.SnapshotGeneration != 2 {
		t.Fatalf("post-swap check = %+v, want generation 2 acceptance", after)
	}
}

func TestGenerationSwapKeepsSourceModes(t *testing.T) {
	cfg := defaultUrpfConfig()
	cfg.StrictDeviationWindow = 1
	g := newUrpfGuardWith(cfg)
	loadPrefix(t, g, 1, "10.1.0.0/16", "eth0")
	mustCheck(t, g, "10.1.5.0", "eth9")
	if info, _ := g.SourceMode("10.1.5.0"); info.Mode != impl.ModeLoose {
		t.Fatalf("mode before swap = %+v, want loose", info)
	}
	loadPrefix(t, g, 2, "10.1.0.0/16", "eth1")
	info, ok := g.SourceMode("10.1.5.0")
	if !ok || info.Mode != impl.ModeLoose {
		t.Fatalf("mode after swap = %+v/%v, want loose", info, ok)
	}
	result := mustCheck(t, g, "10.1.5.0", "eth9")
	if !result.Accepted || result.Mode != impl.ModeLoose || result.SnapshotGeneration != 2 {
		t.Fatalf("check after swap = %+v, want generation 2 loose acceptance", result)
	}
}

func TestStatsReportsCheckCounters(t *testing.T) {
	g := newUrpfGuard()
	loadPrefix(t, g, 1, "10.1.0.0/16", "eth0")
	mustCheck(t, g, "10.1.5.0", "eth0")
	mustCheck(t, g, "10.1.6.0", "eth9")
	mustCheck(t, g, "10.1.6.0", "eth9")
	mustCheck(t, g, "10.1.6.0", "eth0")
	mustCheck(t, g, "10.1.6.0", "eth9")
	stats := g.Stats()
	if stats.Generations != 1 || stats.Prefixes != 1 {
		t.Fatalf("stats table counters = %+v, want one generation and one prefix", stats)
	}
	if stats.StrictAccepts != 1 || stats.LooseAccepts != 2 || stats.Drops != 2 {
		t.Fatalf("stats verdicts = %+v, want 1 strict, 2 loose and 2 drops", stats)
	}
	if stats.ModeTransitions != 1 || stats.Recoveries != 0 {
		t.Fatalf("stats transitions = %+v, want one transition", stats)
	}
}

func TestSnapshotRestorePreservesModesAndTable(t *testing.T) {
	cfg := defaultUrpfConfig()
	cfg.StrictDeviationWindow = 1
	g := newUrpfGuardWith(cfg)
	loadPrefix(t, g, 3, "10.1.0.0/16", "eth0")
	mustCheck(t, g, "10.1.5.0", "eth9")
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newUrpfGuardWith(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Generation() != 3 {
		t.Fatalf("restored generation = %d, want 3", restored.Generation())
	}
	if restored.SnapshotInfo() != g.SnapshotInfo() {
		t.Fatalf("restored snapshot info = %+v, want %+v", restored.SnapshotInfo(), g.SnapshotInfo())
	}
	hops, ok := restored.NextHops("10.1.0.0/16")
	if !ok || len(hops) != 1 || hops[0].Interface != "eth0" {
		t.Fatalf("restored next hops = %+v/%v, want eth0", hops, ok)
	}
	info, ok := restored.SourceMode("10.1.5.0")
	if !ok || info.Mode != impl.ModeLoose {
		t.Fatalf("restored source mode = %+v/%v, want loose", info, ok)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	result := mustCheck(t, restored, "10.1.5.0", "eth9")
	if !result.Accepted || result.Mode != impl.ModeLoose || result.SnapshotGeneration != 3 {
		t.Fatalf("check after restore = %+v, want generation 3 loose acceptance", result)
	}
}

func TestRestoreRejectsMalformedAndKeepsTable(t *testing.T) {
	g := newUrpfGuard()
	loadPrefix(t, g, 2, "10.1.0.0/16", "eth0")
	before := g.Stats()
	for _, data := range [][]byte{nil, []byte("not-a-forwarding-snapshot")} {
		if err := g.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	if g.Generation() != 2 {
		t.Fatalf("generation after malformed restore = %d, want 2", g.Generation())
	}
	if _, ok := g.NextHops("10.1.0.0/16"); !ok {
		t.Fatal("forwarding table lost after malformed restore")
	}
	if g.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", g.Stats(), before)
	}
}

func TestConcurrentChecksTransitionOnce(t *testing.T) {
	cfg := defaultUrpfConfig()
	cfg.StrictDeviationWindow = 4
	g := newUrpfGuardWith(cfg)
	loadPrefix(t, g, 1, "10.1.0.0/16", "eth0")
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.CheckResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.Check("10.1.5.0", "eth9")
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent check error = %v, want nil", err)
		}
	}
	accepted := 0
	for result := range results {
		if result.Accepted {
			accepted++
			if result.Mode != impl.ModeLoose {
				t.Fatalf("accepted result mode = %v, want loose", result.Mode)
			}
		} else if result.Mode != impl.ModeStrict {
			t.Fatalf("dropped result mode = %v, want strict", result.Mode)
		}
	}
	if accepted != workers-4 {
		t.Fatalf("accepted checks = %d, want %d", accepted, workers-4)
	}
	stats := g.Stats()
	if stats.Drops != 4 || stats.LooseAccepts != workers-4 || stats.ModeTransitions != 1 {
		t.Fatalf("stats = %+v, want 4 drops, %d loose accepts and one transition", stats, workers-4)
	}
	info, _ := g.SourceMode("10.1.5.0")
	if info.Mode != impl.ModeLoose {
		t.Fatalf("final source mode = %+v, want loose", info)
	}
}

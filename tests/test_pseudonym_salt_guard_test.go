package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-other-01"
)

func newPseudonymGuard(cfg impl.PseudonymConfig) *impl.PseudonymSaltGuard {
	return impl.NewPseudonymSaltGuard(cfg)
}

func mustDataset(t *testing.T, g *impl.PseudonymSaltGuard, dataset string) {
	t.Helper()
	if err := g.CreateDataset(dataset); err != nil {
		t.Fatalf("CreateDataset(%q) failed: %v", dataset, err)
	}
}

func mustPseudonym(t *testing.T, g *impl.PseudonymSaltGuard, dataset, subject string) impl.PseudonymMapping {
	t.Helper()
	mapping, err := g.Resolve(dataset, subject)
	if err != nil {
		t.Fatalf("Resolve(%q, %q) failed: %v", dataset, subject, err)
	}
	return mapping
}

func hasGeneration(generations []int, want int) bool {
	for _, g := range generations {
		if g == want {
			return true
		}
	}
	return false
}

func TestCreateDatasetValidates(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	if err := g.CreateDataset(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank dataset error = %v, want ErrInvalidRequest", err)
	}
	mustDataset(t, g, "ds-a")
	if err := g.CreateDataset("ds-a"); !errors.Is(err, impl.ErrDatasetExists) {
		t.Fatalf("duplicate dataset error = %v, want ErrDatasetExists", err)
	}
	if _, err := g.RotateSalt("ds-missing"); !errors.Is(err, impl.ErrDatasetNotFound) {
		t.Fatalf("rotate unknown dataset error = %v, want ErrDatasetNotFound", err)
	}
	stats := g.Stats()
	if stats.Datasets != 1 || stats.Generations != 1 {
		t.Fatalf("stats = %+v, want one dataset with one generation", stats)
	}
}

func TestResolveDeterministicAndGeneration(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	first := mustPseudonym(t, g, "ds-a", "subject-1")
	if first.Pseudonym == "" || first.Generation != 1 || first.Retired {
		t.Fatalf("first mapping = %+v, want an active generation 1 pseudonym", first)
	}
	if first.Dataset != "ds-a" {
		t.Fatalf("mapping dataset = %q, want ds-a", first.Dataset)
	}
	second := mustPseudonym(t, g, "ds-a", "subject-1")
	if second.Pseudonym != first.Pseudonym || second.Generation != first.Generation {
		t.Fatalf("second mapping = %+v, want the same pseudonym and generation", second)
	}
	third := mustPseudonym(t, g, "ds-a", "subject-2")
	if third.Pseudonym == first.Pseudonym {
		t.Fatalf("two subjects share pseudonym %q", first.Pseudonym)
	}
	stats := g.Stats()
	if stats.Mappings != 2 || stats.Generations != 1 || stats.Retired != 0 {
		t.Fatalf("stats = %+v, want two mappings in one generation", stats)
	}
}

func TestPseudonymUnlinkableAcrossDatasets(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	mustDataset(t, g, "ds-b")
	first := mustPseudonym(t, g, "ds-a", "subject-1")
	second := mustPseudonym(t, g, "ds-b", "subject-1")
	if first.Pseudonym == second.Pseudonym {
		t.Fatalf("the same subject produced %q in both datasets", first.Pseudonym)
	}
	if first.Pseudonym == "" || second.Pseudonym == "" {
		t.Fatal("a dataset produced an empty pseudonym")
	}
	if got, ok := g.Lookup("ds-a", first.Pseudonym); !ok || got.Dataset != "ds-a" {
		t.Fatalf("Lookup(ds-a) = %+v/%v, want the first mapping", got, ok)
	}
	if got, ok := g.Lookup("ds-b", second.Pseudonym); !ok || got.Dataset != "ds-b" {
		t.Fatalf("Lookup(ds-b) = %+v/%v, want the second mapping", got, ok)
	}
}

func TestPseudonymDoesNotLeakSubject(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	mapping := mustPseudonym(t, g, "ds-a", "subject-hidden-42")
	if mapping.Pseudonym == "subject-hidden-42" || strings.Contains(mapping.Pseudonym, "subject-hidden-42") {
		t.Fatalf("pseudonym %q leaks the raw subject", mapping.Pseudonym)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if strings.Contains(string(data), "subject-hidden-42") {
		t.Fatalf("snapshot leaks the raw subject: %s", data)
	}
}

func TestMappingLimitPerDataset(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 1, MaxSaltGenerations: 4, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	first := mustPseudonym(t, g, "ds-a", "subject-1")
	again := mustPseudonym(t, g, "ds-a", "subject-1")
	if again.Pseudonym != first.Pseudonym {
		t.Fatalf("repeat mapping = %q, want %q", again.Pseudonym, first.Pseudonym)
	}
	if _, err := g.Resolve("ds-a", "subject-2"); !errors.Is(err, impl.ErrMappingLimit) {
		t.Fatalf("second subject error = %v, want ErrMappingLimit", err)
	}
	if stats := g.Stats(); stats.Mappings != 1 {
		t.Fatalf("mappings = %d, want 1", stats.Mappings)
	}
}

func TestRotateSaltEntersDualGeneration(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	first := mustPseudonym(t, g, "ds-a", "subject-1")
	generation, err := g.RotateSalt("ds-a")
	if err != nil || generation != 2 {
		t.Fatalf("RotateSalt = %d/%v, want generation 2", generation, err)
	}
	state, err := g.GenerationState("ds-a")
	if err != nil {
		t.Fatalf("GenerationState failed: %v", err)
	}
	if state.State != "dual" || state.Current != 2 {
		t.Fatalf("state = %+v, want dual with current generation 2", state)
	}
	if !hasGeneration(state.Readable, 1) || !hasGeneration(state.Readable, 2) || len(state.Readable) != 2 {
		t.Fatalf("readable = %+v, want generations 1 and 2", state.Readable)
	}
	fresh := mustPseudonym(t, g, "ds-a", "subject-2")
	if fresh.Generation != 2 || fresh.Pseudonym == "" {
		t.Fatalf("fresh mapping = %+v, want a generation 2 pseudonym", fresh)
	}
	old, ok := g.Lookup("ds-a", first.Pseudonym)
	if !ok || old.Generation != 1 || old.Retired {
		t.Fatalf("old mapping = %+v/%v, want a readable generation 1 mapping", old, ok)
	}
	if stats := g.Stats(); stats.Generations != 2 {
		t.Fatalf("generations = %d, want 2", stats.Generations)
	}
}

func TestResolveBothReturnsPair(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	first := mustPseudonym(t, g, "ds-a", "subject-1")
	if _, err := g.RotateSalt("ds-a"); err != nil {
		t.Fatalf("RotateSalt failed: %v", err)
	}
	oldMapping, newMapping, err := g.ResolveBoth("ds-a", "subject-1")
	if err != nil {
		t.Fatalf("ResolveBoth failed: %v", err)
	}
	if oldMapping.Generation != 1 || oldMapping.Pseudonym != first.Pseudonym || oldMapping.Retired {
		t.Fatalf("old mapping = %+v, want the readable generation 1 pseudonym", oldMapping)
	}
	if newMapping.Generation != 2 || newMapping.Pseudonym == "" || newMapping.Pseudonym == first.Pseudonym {
		t.Fatalf("new mapping = %+v, want a fresh generation 2 pseudonym", newMapping)
	}
	oldAgain, newAgain, err := g.ResolveBoth("ds-a", "subject-1")
	if err != nil {
		t.Fatalf("second ResolveBoth failed: %v", err)
	}
	if oldAgain.Pseudonym != oldMapping.Pseudonym || newAgain.Pseudonym != newMapping.Pseudonym {
		t.Fatalf("pair changed between calls: %+v/%+v", oldAgain, newAgain)
	}
}

func TestRetireGenerationRetiresOldMappings(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	first := mustPseudonym(t, g, "ds-a", "subject-1")
	if _, err := g.RotateSalt("ds-a"); err != nil {
		t.Fatalf("RotateSalt failed: %v", err)
	}
	second := mustPseudonym(t, g, "ds-a", "subject-2")
	if err := g.RetireGeneration("ds-a", 1); err != nil {
		t.Fatalf("RetireGeneration failed: %v", err)
	}
	state, err := g.GenerationState("ds-a")
	if err != nil {
		t.Fatalf("GenerationState failed: %v", err)
	}
	if state.State != "current" || state.Current != 2 || len(state.Readable) != 1 || state.Readable[0] != 2 {
		t.Fatalf("state = %+v, want only generation 2 readable", state)
	}
	old, ok := g.Lookup("ds-a", first.Pseudonym)
	if !ok || !old.Retired {
		t.Fatalf("old mapping = %+v/%v, want a retired generation 1 mapping", old, ok)
	}
	current, ok := g.Lookup("ds-a", second.Pseudonym)
	if !ok || current.Retired || current.Generation != 2 {
		t.Fatalf("current mapping = %+v/%v, want an active generation 2 mapping", current, ok)
	}
	if err := g.RetireGeneration("ds-a", 2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("retire current error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RetireGeneration("ds-a", 9); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("retire unknown generation error = %v, want ErrInvalidRequest", err)
	}
	if stats := g.Stats(); stats.Retired != 1 {
		t.Fatalf("retired = %d, want 1", stats.Retired)
	}
}

func TestResolveRejectsUnknownDatasetAndBlankSubject(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	if _, err := g.Resolve("ds-missing", "subject-1"); !errors.Is(err, impl.ErrDatasetNotFound) {
		t.Fatalf("unknown dataset error = %v, want ErrDatasetNotFound", err)
	}
	mustDataset(t, g, "ds-a")
	if _, err := g.Resolve("ds-a", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if _, _, err := g.ResolveBoth("ds-a", "subject-1"); !errors.Is(err, impl.ErrNoPreviousGeneration) {
		t.Fatalf("single generation ResolveBoth error = %v, want ErrNoPreviousGeneration", err)
	}
	if err := g.RetireGeneration("ds-missing", 1); !errors.Is(err, impl.ErrDatasetNotFound) {
		t.Fatalf("retire unknown dataset error = %v, want ErrDatasetNotFound", err)
	}
	if _, err := g.GenerationState("ds-missing"); !errors.Is(err, impl.ErrDatasetNotFound) {
		t.Fatalf("state unknown dataset error = %v, want ErrDatasetNotFound", err)
	}
	if _, err := g.ResolveBatch(impl.PseudonymBatch{Dataset: "ds-missing", Subjects: []string{"subject-1"}}); !errors.Is(err, impl.ErrDatasetNotFound) {
		t.Fatalf("batch unknown dataset error = %v, want ErrDatasetNotFound", err)
	}
}

func TestGenerationLimit(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 2, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	if generation, err := g.RotateSalt("ds-a"); err != nil || generation != 2 {
		t.Fatalf("RotateSalt = %d/%v, want generation 2", generation, err)
	}
	if err := g.RetireGeneration("ds-a", 1); err != nil {
		t.Fatalf("RetireGeneration failed: %v", err)
	}
	if _, err := g.RotateSalt("ds-a"); !errors.Is(err, impl.ErrGenerationLimit) {
		t.Fatalf("second rotation error = %v, want ErrGenerationLimit", err)
	}
	state, err := g.GenerationState("ds-a")
	if err != nil {
		t.Fatalf("GenerationState failed: %v", err)
	}
	if state.Current != 2 || state.State != "current" {
		t.Fatalf("state = %+v, want current generation 2", state)
	}
	if stats := g.Stats(); stats.Generations != 2 {
		t.Fatalf("generations = %d, want 2", stats.Generations)
	}
}

func TestResolveBatchDeduplicatesAndCounts(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	result, err := g.ResolveBatch(impl.PseudonymBatch{Dataset: "ds-a", Subjects: []string{"subject-1", "subject-2", "subject-1", ""}})
	if err != nil {
		t.Fatalf("ResolveBatch failed: %v", err)
	}
	if len(result.Mappings) != 2 || result.Duplicates != 1 || result.Rejected != 1 {
		t.Fatalf("result = %+v, want two mappings, one duplicate and one rejected entry", result)
	}
	if result.Mappings[0].Pseudonym == "" || result.Mappings[1].Pseudonym == "" {
		t.Fatalf("mappings = %+v, want non-empty pseudonyms", result.Mappings)
	}
	if result.Mappings[0].Pseudonym == result.Mappings[1].Pseudonym {
		t.Fatalf("two subjects share pseudonym %q", result.Mappings[0].Pseudonym)
	}
	if stats := g.Stats(); stats.Mappings != 2 {
		t.Fatalf("mappings = %d, want 2", stats.Mappings)
	}
}

func TestResolveBatchRejectsOversize(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 2})
	mustDataset(t, g, "ds-a")
	_, err := g.ResolveBatch(impl.PseudonymBatch{Dataset: "ds-a", Subjects: []string{"subject-1", "subject-2", "subject-3"}})
	if !errors.Is(err, impl.ErrBatchTooLarge) {
		t.Fatalf("oversize batch error = %v, want ErrBatchTooLarge", err)
	}
	if stats := g.Stats(); stats.Mappings != 0 {
		t.Fatalf("mappings = %d, want none written by a rejected batch", stats.Mappings)
	}
}

func TestConcurrentResolveCreatesOneMapping(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.PseudonymMapping, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mapping, err := g.Resolve("ds-a", "subject-1")
			results <- mapping
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Resolve failed: %v", err)
		}
	}
	var pseudonym string
	for mapping := range results {
		if mapping.Pseudonym == "" {
			t.Fatal("concurrent Resolve returned an empty pseudonym")
		}
		if pseudonym == "" {
			pseudonym = mapping.Pseudonym
		}
		if mapping.Pseudonym != pseudonym {
			t.Fatalf("pseudonyms diverged: %q vs %q", mapping.Pseudonym, pseudonym)
		}
	}
	if stats := g.Stats(); stats.Mappings != 1 {
		t.Fatalf("mappings = %d, want exactly one", stats.Mappings)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	mustDataset(t, g, "ds-b")
	first := mustPseudonym(t, g, "ds-a", "subject-1")
	other := mustPseudonym(t, g, "ds-b", "subject-1")
	if _, err := g.RotateSalt("ds-a"); err != nil {
		t.Fatalf("RotateSalt failed: %v", err)
	}
	oldMapping, newMapping, err := g.ResolveBoth("ds-a", "subject-1")
	if err != nil {
		t.Fatalf("ResolveBoth failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPseudonymSaltGuard(impl.PseudonymConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if got, ok := restored.Lookup("ds-a", oldMapping.Pseudonym); !ok || got.Generation != 1 || got.Retired {
		t.Fatalf("restored old mapping = %+v/%v, want the generation 1 mapping", got, ok)
	}
	if got, ok := restored.Lookup("ds-a", newMapping.Pseudonym); !ok || got.Generation != 2 || got.Retired {
		t.Fatalf("restored new mapping = %+v/%v, want the generation 2 mapping", got, ok)
	}
	if got, ok := restored.Lookup("ds-b", other.Pseudonym); !ok || got.Pseudonym != other.Pseudonym {
		t.Fatalf("restored second dataset mapping = %+v/%v, want %q", got, ok, other.Pseudonym)
	}
	if got, ok := restored.Lookup("ds-a", first.Pseudonym); !ok || got.Generation != 1 {
		t.Fatalf("restored first mapping = %+v/%v, want generation 1", got, ok)
	}
	fresh := mustPseudonym(t, restored, "ds-a", "subject-9")
	if fresh.Generation != 2 {
		t.Fatalf("fresh mapping after restore = %+v, want generation 2", fresh)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newPseudonymGuard(impl.PseudonymConfig{MaxMappingsPerDataset: 10, MaxSaltGenerations: 4, MaxBatchSize: 10})
	mustDataset(t, g, "ds-a")
	first := mustPseudonym(t, g, "ds-a", "subject-1")
	before := g.Stats()
	for _, payload := range [][]byte{nil, []byte(""), []byte("{"), []byte("[]")} {
		if err := g.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if g.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", g.Stats(), before)
	}
	again := mustPseudonym(t, g, "ds-a", "subject-1")
	if again.Pseudonym != first.Pseudonym {
		t.Fatalf("pseudonym after bad restore = %q, want %q", again.Pseudonym, first.Pseudonym)
	}
}

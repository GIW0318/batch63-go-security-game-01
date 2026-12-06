package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-vuln-07"
)

func defaultArbiterConfig() impl.ArbiterConfig {
	return impl.ArbiterConfig{
		MaxReplacements: 8,
		MaxNodes:        8,
		MaxPathDepth:    6,
		AllowedPrefixes: []string{"example.org/", "example.net/"},
	}
}

func newArbiter(t *testing.T) *impl.GomodReplaceArbiter {
	t.Helper()
	return impl.NewGomodReplaceArbiter(defaultArbiterConfig())
}

func mustRequirement(t *testing.T, a *impl.GomodReplaceArbiter, module, version string) {
	t.Helper()
	if err := a.AddRequirement(module, version); err != nil {
		t.Fatalf("AddRequirement(%q, %q) failed: %v", module, version, err)
	}
}

func TestAddRequirementValidation(t *testing.T) {
	a := newArbiter(t)
	if err := a.AddRequirement("", "v1.0.0"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank module error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddRequirement("example.com/a", "1.0.0"); !errors.Is(err, impl.ErrVersionMalformed) {
		t.Fatalf("unprefixed version error = %v, want ErrVersionMalformed", err)
	}
	if err := a.AddRequirement("example.com/a", "v1.0"); !errors.Is(err, impl.ErrVersionMalformed) {
		t.Fatalf("short version error = %v, want ErrVersionMalformed", err)
	}
	mustRequirement(t, a, "example.com/a", "v1.0.0")
	if err := a.AddRequirement("example.com/a", "v1.0.0"); err != nil {
		t.Fatalf("duplicate requirement failed: %v", err)
	}
	if stats := a.Stats(); stats.Requirements != 1 {
		t.Fatalf("requirements = %d, want 1", stats.Requirements)
	}
}

func TestAddReplacementValidation(t *testing.T) {
	a := newArbiter(t)
	if err := a.AddReplacement("", "./local/a", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank module error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddReplacement("example.com/a", "", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank target error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddReplacement("example.com/a", "example.org/b", "1.2.3"); !errors.Is(err, impl.ErrVersionMalformed) {
		t.Fatalf("malformed replacement version error = %v, want ErrVersionMalformed", err)
	}
	if err := a.AddReplacement("example.com/a", "../../escape", ""); !errors.Is(err, impl.ErrPathEscape) {
		t.Fatalf("escaping path error = %v, want ErrPathEscape", err)
	}
	if err := a.AddReplacement("example.com/a", "./a/b/c/d/e/f/g", ""); !errors.Is(err, impl.ErrPathDepth) {
		t.Fatalf("deep path error = %v, want ErrPathDepth", err)
	}
	if err := a.AddReplacement("example.com/a", "./local/a", ""); err != nil {
		t.Fatalf("valid replacement failed: %v", err)
	}
	if stats := a.Stats(); stats.Replacements != 1 {
		t.Fatalf("replacements = %d, want 1", stats.Replacements)
	}
}

func TestBuildRejectsStdlibTarget(t *testing.T) {
	a := newArbiter(t)
	mustRequirement(t, a, "example.com/a", "v1.4.0")
	if err := a.AddReplacement("example.com/a", "fmt", ""); err != nil {
		t.Fatalf("AddReplacement failed: %v", err)
	}
	if _, err := a.Build(); !errors.Is(err, impl.ErrStdlibTarget) {
		t.Fatalf("stdlib target error = %v, want ErrStdlibTarget", err)
	}
	if _, ok := a.Lookup("example.com/a"); ok {
		t.Fatal("graph was finalized despite a rejected replacement")
	}
	if err := a.AddReplacement("example.com/a", "internal/abi", ""); err != nil {
		t.Fatalf("second AddReplacement failed: %v", err)
	}
	if _, err := a.Build(); !errors.Is(err, impl.ErrStdlibTarget) {
		t.Fatalf("second stdlib target error = %v, want ErrStdlibTarget", err)
	}
}

func TestBuildRejectsTargetOutsideAllowedPrefixes(t *testing.T) {
	a := newArbiter(t)
	mustRequirement(t, a, "example.com/a", "v1.4.0")
	if err := a.AddReplacement("example.com/a", "other.org/b", "v1.4.0"); err != nil {
		t.Fatalf("AddReplacement failed: %v", err)
	}
	if _, err := a.Build(); !errors.Is(err, impl.ErrTargetNotAllowed) {
		t.Fatalf("target prefix error = %v, want ErrTargetNotAllowed", err)
	}
	if _, ok := a.Lookup("example.com/a"); ok {
		t.Fatal("graph was finalized with a disallowed target")
	}
	allowed := newArbiter(t)
	mustRequirement(t, allowed, "example.com/c", "v2.0.0")
	if err := allowed.AddReplacement("example.com/c", "example.org/b", "v2.0.0"); err != nil {
		t.Fatalf("allowed AddReplacement failed: %v", err)
	}
	result, err := allowed.Build()
	if err != nil {
		t.Fatalf("Build with an allowed module target failed: %v", err)
	}
	node, ok := result.Nodes["example.com/c"]
	if !ok || node.Replacement != "example.org/b" || node.Version != "v2.0.0" {
		t.Fatalf("node = %+v/%v, want the module replacement", node, ok)
	}
}

func TestExclusionAndFloorValidation(t *testing.T) {
	a := newArbiter(t)
	if err := a.AddExclusion("", "v1.0.0"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank exclusion module error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddExclusion("example.com/a", "v1"); !errors.Is(err, impl.ErrVersionMalformed) {
		t.Fatalf("malformed exclusion version error = %v, want ErrVersionMalformed", err)
	}
	if err := a.SetSecurityFloor("", "v1.0.0"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank floor module error = %v, want ErrInvalidRequest", err)
	}
	if err := a.SetSecurityFloor("example.com/a", "v1.0"); !errors.Is(err, impl.ErrVersionMalformed) {
		t.Fatalf("malformed floor version error = %v, want ErrVersionMalformed", err)
	}
	if err := a.AddExclusion("example.com/a", "v1.0.0"); err != nil {
		t.Fatalf("AddExclusion failed: %v", err)
	}
	if err := a.AddExclusion("example.com/a", "v1.0.0"); err != nil {
		t.Fatalf("duplicate exclusion failed: %v", err)
	}
	if stats := a.Stats(); stats.Exclusions != 1 {
		t.Fatalf("exclusions = %d, want 1", stats.Exclusions)
	}
}

func TestLookupBeforeBuild(t *testing.T) {
	a := newArbiter(t)
	mustRequirement(t, a, "example.com/a", "v1.0.0")
	if _, ok := a.Lookup("example.com/a"); ok {
		t.Fatal("Lookup answered before the first successful build")
	}
	if history := a.ReplacementHistory("example.com/a"); len(history) != 0 {
		t.Fatalf("history before any replacement = %+v", history)
	}
	if _, err := a.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if _, ok := a.Lookup("example.com/a"); !ok {
		t.Fatal("Lookup missed the finalized node")
	}
}

func TestReplacementBelowSecurityFloor(t *testing.T) {
	a := newArbiter(t)
	mustRequirement(t, a, "example.com/a", "v1.4.0")
	if err := a.SetSecurityFloor("example.com/a", "v1.2.0"); err != nil {
		t.Fatalf("SetSecurityFloor failed: %v", err)
	}
	if err := a.AddReplacement("example.com/a", "example.org/b", "v1.1.0"); err != nil {
		t.Fatalf("AddReplacement failed: %v", err)
	}
	if _, err := a.Build(); !errors.Is(err, impl.ErrBelowSecurityFloor) {
		t.Fatalf("floor error = %v, want ErrBelowSecurityFloor", err)
	}
	if _, ok := a.Lookup("example.com/a"); ok {
		t.Fatal("graph was finalized below the security floor")
	}
	if stats := a.Stats(); stats.Floors != 1 || stats.Builds != 0 {
		t.Fatalf("stats = %+v, want one floor and zero builds", stats)
	}
}

func TestReplacementOverridesInDeclarationOrder(t *testing.T) {
	a := newArbiter(t)
	mustRequirement(t, a, "example.com/a", "v1.0.0")
	if err := a.AddReplacement("example.com/a", "./local/first", ""); err != nil {
		t.Fatalf("first replacement failed: %v", err)
	}
	if err := a.AddReplacement("example.com/a", "./local/second", ""); err != nil {
		t.Fatalf("second replacement failed: %v", err)
	}
	result, err := a.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	node := result.Nodes["example.com/a"]
	if node.Replacement != "./local/second" {
		t.Fatalf("node replacement = %q, want ./local/second", node.Replacement)
	}
	history := a.ReplacementHistory("example.com/a")
	if len(history) != 2 {
		t.Fatalf("history = %d records, want 2", len(history))
	}
	if history[0].Active || !history[1].Active {
		t.Fatalf("history = %+v, want only the last record active", history)
	}
	if history[0].Sequence >= history[1].Sequence {
		t.Fatalf("sequences = %d/%d, want declaration order", history[0].Sequence, history[1].Sequence)
	}
}

func TestReplacementBudget(t *testing.T) {
	a := impl.NewGomodReplaceArbiter(impl.ArbiterConfig{MaxReplacements: 2, MaxNodes: 8, MaxPathDepth: 6})
	if err := a.AddReplacement("example.com/a", "./local/a", ""); err != nil {
		t.Fatalf("first replacement failed: %v", err)
	}
	if err := a.AddReplacement("example.com/b", "./local/b", ""); err != nil {
		t.Fatalf("second replacement failed: %v", err)
	}
	if err := a.AddReplacement("example.com/c", "./local/c", ""); !errors.Is(err, impl.ErrReplaceBudget) {
		t.Fatalf("third replacement error = %v, want ErrReplaceBudget", err)
	}
	if stats := a.Stats(); stats.Replacements != 2 {
		t.Fatalf("replacements = %d, want 2", stats.Replacements)
	}
}

func TestExclusionReselectsHighestRemainingVersion(t *testing.T) {
	a := newArbiter(t)
	mustRequirement(t, a, "example.com/a", "v1.0.0")
	mustRequirement(t, a, "example.com/a", "v1.2.0")
	if err := a.AddExclusion("example.com/a", "v1.2.0"); err != nil {
		t.Fatalf("AddExclusion failed: %v", err)
	}
	result, err := a.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	node := result.Nodes["example.com/a"]
	if node.Version != "v1.0.0" {
		t.Fatalf("selected version = %q, want v1.0.0", node.Version)
	}
	if result.Excluded != 1 {
		t.Fatalf("excluded = %d, want 1", result.Excluded)
	}
	if err := a.AddExclusion("example.com/a", "v1.0.0"); err != nil {
		t.Fatalf("second AddExclusion failed: %v", err)
	}
	if _, err := a.Build(); !errors.Is(err, impl.ErrExcludedVersion) {
		t.Fatalf("all excluded error = %v, want ErrExcludedVersion", err)
	}
}

func TestBuildEnforcesNodeBudget(t *testing.T) {
	a := impl.NewGomodReplaceArbiter(impl.ArbiterConfig{MaxReplacements: 8, MaxNodes: 2, MaxPathDepth: 6})
	mustRequirement(t, a, "example.com/a", "v1.0.0")
	mustRequirement(t, a, "example.com/b", "v1.0.0")
	mustRequirement(t, a, "example.com/c", "v1.0.0")
	if _, err := a.Build(); !errors.Is(err, impl.ErrNodeBudget) {
		t.Fatalf("node budget error = %v, want ErrNodeBudget", err)
	}
	if _, ok := a.Lookup("example.com/a"); ok {
		t.Fatal("over-budget graph was finalized")
	}
}

func TestFailedBuildKeepsPreviousGraph(t *testing.T) {
	a := newArbiter(t)
	mustRequirement(t, a, "example.com/a", "v1.0.0")
	first, err := a.Build()
	if err != nil {
		t.Fatalf("first Build failed: %v", err)
	}
	if first.Nodes["example.com/a"].Version != "v1.0.0" {
		t.Fatalf("first build = %+v", first.Nodes["example.com/a"])
	}
	if err := a.AddReplacement("example.com/a", "fmt", ""); err != nil {
		t.Fatalf("AddReplacement failed: %v", err)
	}
	if _, err := a.Build(); !errors.Is(err, impl.ErrStdlibTarget) {
		t.Fatalf("second Build error = %v, want ErrStdlibTarget", err)
	}
	node, ok := a.Lookup("example.com/a")
	if !ok || node.Version != "v1.0.0" || node.Replacement != "" {
		t.Fatalf("node after failed build = %+v/%v, want the previous graph", node, ok)
	}
	if stats := a.Stats(); stats.Builds != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one build and one rejection", stats)
	}
}

func TestCompareVersions(t *testing.T) {
	a := newArbiter(t)
	order, err := a.CompareVersions("v1.2.3", "v1.2.4")
	if err != nil || order != -1 {
		t.Fatalf("CompareVersions(v1.2.3, v1.2.4) = %d/%v, want -1", order, err)
	}
	order, err = a.CompareVersions("v2.0.0", "v1.9.9")
	if err != nil || order != 1 {
		t.Fatalf("CompareVersions(v2.0.0, v1.9.9) = %d/%v, want 1", order, err)
	}
	order, err = a.CompareVersions("v1.2.3", "v1.2.3")
	if err != nil || order != 0 {
		t.Fatalf("equal versions = %d/%v, want 0", order, err)
	}
	if _, err := a.CompareVersions("1.2.3", "v1.2.3"); !errors.Is(err, impl.ErrVersionMalformed) {
		t.Fatalf("malformed compare error = %v, want ErrVersionMalformed", err)
	}
}

func TestConcurrentBuildIsConsistent(t *testing.T) {
	a := newArbiter(t)
	mustRequirement(t, a, "example.com/a", "v1.0.0")
	mustRequirement(t, a, "example.com/a", "v1.2.0")
	mustRequirement(t, a, "example.com/b", "v0.9.0")
	if err := a.AddReplacement("example.com/b", "./local/b", ""); err != nil {
		t.Fatalf("AddReplacement failed: %v", err)
	}
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.GraphResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := a.Build()
			errs <- err
			results <- result
		}()
	}
	wg.Wait()
	close(errs)
	close(results)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Build error = %v, want nil", err)
		}
	}
	for result := range results {
		if len(result.Modules) != 2 || result.Modules[0] != "example.com/a" || result.Modules[1] != "example.com/b" {
			t.Fatalf("modules = %v, want sorted a then b", result.Modules)
		}
		if result.Nodes["example.com/a"].Version != "v1.2.0" {
			t.Fatalf("a selected %q, want v1.2.0", result.Nodes["example.com/a"].Version)
		}
		if result.Nodes["example.com/b"].Replacement != "./local/b" {
			t.Fatalf("b replacement = %q, want ./local/b", result.Nodes["example.com/b"].Replacement)
		}
	}
	if stats := a.Stats(); stats.Builds != workers {
		t.Fatalf("builds = %d, want %d", stats.Builds, workers)
	}
}

func TestSnapshotRestoreAndBadSnapshot(t *testing.T) {
	a := newArbiter(t)
	mustRequirement(t, a, "example.com/a", "v1.0.0")
	mustRequirement(t, a, "example.com/a", "v1.2.0")
	mustRequirement(t, a, "example.com/b", "v0.9.0")
	if err := a.SetSecurityFloor("example.com/b", "v0.8.0"); err != nil {
		t.Fatalf("SetSecurityFloor failed: %v", err)
	}
	if err := a.AddExclusion("example.com/a", "v1.0.0"); err != nil {
		t.Fatalf("AddExclusion failed: %v", err)
	}
	if err := a.AddReplacement("example.com/b", "./local/first", ""); err != nil {
		t.Fatalf("first replacement failed: %v", err)
	}
	if err := a.AddReplacement("example.com/b", "./local/second", ""); err != nil {
		t.Fatalf("second replacement failed: %v", err)
	}
	if _, err := a.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want a payload", len(data), err)
	}
	restored := impl.NewGomodReplaceArbiter(defaultArbiterConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	node, ok := restored.Lookup("example.com/b")
	if !ok || node.Replacement != "./local/second" {
		t.Fatalf("restored node = %+v/%v, want the last replacement", node, ok)
	}
	history := restored.ReplacementHistory("example.com/b")
	if len(history) != 2 || history[0].Active || !history[1].Active {
		t.Fatalf("restored history = %+v", history)
	}
	result, err := restored.Build()
	if err != nil {
		t.Fatalf("Build after restore failed: %v", err)
	}
	if result.Nodes["example.com/a"].Version != "v1.2.0" {
		t.Fatalf("restored selection = %q, want v1.2.0", result.Nodes["example.com/a"].Version)
	}
	if err := restored.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if node, ok := restored.Lookup("example.com/b"); !ok || node.Replacement != "./local/second" {
		t.Fatalf("state after bad restore = %+v/%v", node, ok)
	}
}

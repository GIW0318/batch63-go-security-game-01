package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-vuln-04"
)

func jailWithTree(t *testing.T, cfg impl.IncludeJailConfig) *impl.TemplateIncludeJail {
	t.Helper()
	return jailWithBodies(t, cfg, "{{include \"a/one.tmpl\"}}\n{{include \"b/two.tmpl\"}}\n", "one\n")
}

func jailWithBodies(t *testing.T, cfg impl.IncludeJailConfig, mainBody, oneBody string) *impl.TemplateIncludeJail {
	t.Helper()
	j := impl.NewTemplateIncludeJail(cfg)
	if err := j.AddDir("/root", 1, 1); err != nil {
		t.Fatalf("AddDir(/root) failed: %v", err)
	}
	if err := j.AddDir("/root/a", 1, 2); err != nil {
		t.Fatalf("AddDir(/root/a) failed: %v", err)
	}
	if err := j.AddDir("/root/b", 1, 3); err != nil {
		t.Fatalf("AddDir(/root/b) failed: %v", err)
	}
	if err := j.AddDir("/outside", 1, 20); err != nil {
		t.Fatalf("AddDir(/outside) failed: %v", err)
	}
	if err := j.AddFile("/outside/secret.txt", 1, 21, "secret"); err != nil {
		t.Fatalf("AddFile(/outside/secret.txt) failed: %v", err)
	}
	if err := j.AddFile("/root/main.tmpl", 1, 10, mainBody); err != nil {
		t.Fatalf("AddFile(/root/main.tmpl) failed: %v", err)
	}
	if err := j.AddFile("/root/a/one.tmpl", 1, 11, oneBody); err != nil {
		t.Fatalf("AddFile(/root/a/one.tmpl) failed: %v", err)
	}
	if err := j.AddFile("/root/b/two.tmpl", 1, 12, "two\n"); err != nil {
		t.Fatalf("AddFile(/root/b/two.tmpl) failed: %v", err)
	}
	if err := j.AddRoot("/root"); err != nil {
		t.Fatalf("AddRoot(/root) failed: %v", err)
	}
	return j
}

func TestAddRootRequiresDirectoryAndUniquePath(t *testing.T) {
	j := impl.NewTemplateIncludeJail(impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4})
	if err := j.AddRoot("/root"); !errors.Is(err, impl.ErrRootNotFound) {
		t.Fatalf("AddRoot on missing path error = %v, want ErrRootNotFound", err)
	}
	if err := j.AddDir("/root", 1, 1); err != nil {
		t.Fatalf("AddDir(/root) failed: %v", err)
	}
	if err := j.AddDir("/other", 1, 2); err != nil {
		t.Fatalf("AddDir(/other) failed: %v", err)
	}
	if err := j.AddFile("/root/main.tmpl", 1, 3, "body"); err != nil {
		t.Fatalf("AddFile failed: %v", err)
	}
	if err := j.AddRoot("/root/"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("AddRoot on dirty path error = %v, want ErrInvalidRequest", err)
	}
	if err := j.AddRoot("/root/main.tmpl"); !errors.Is(err, impl.ErrNotRegular) {
		t.Fatalf("AddRoot on a file error = %v, want ErrNotRegular", err)
	}
	if err := j.AddRoot("/root"); err != nil {
		t.Fatalf("AddRoot(/root) failed: %v", err)
	}
	if err := j.AddRoot("/root"); !errors.Is(err, impl.ErrRootExists) {
		t.Fatalf("duplicate AddRoot error = %v, want ErrRootExists", err)
	}
	if err := j.AddRoot("/other"); err != nil {
		t.Fatalf("AddRoot(/other) failed: %v", err)
	}
	if err := j.AddRoot("/root"); !errors.Is(err, impl.ErrRootExists) {
		t.Fatalf("repeated root error = %v, want ErrRootExists", err)
	}
	if stats := j.Stats(); stats.Roots != 2 {
		t.Fatalf("roots = %d, want 2", stats.Roots)
	}
}

func TestAddNodeRejectsDuplicatesAndDirtyPaths(t *testing.T) {
	j := impl.NewTemplateIncludeJail(impl.IncludeJailConfig{MaxRoots: 1})
	if err := j.AddDir("root", 1, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("AddDir with relative path error = %v, want ErrInvalidRequest", err)
	}
	if err := j.AddDir("/root", 1, 1); err != nil {
		t.Fatalf("AddDir(/root) failed: %v", err)
	}
	if err := j.AddDir("/root", 1, 2); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate AddDir error = %v, want ErrNodeExists", err)
	}
	if err := j.AddFile("/root/x.tmpl", 1, 3, "x"); err != nil {
		t.Fatalf("AddFile(/root/x.tmpl) failed: %v", err)
	}
	if err := j.AddFile("/root/x.tmpl", 1, 4, "y"); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate AddFile error = %v, want ErrNodeExists", err)
	}
	if err := j.AddFile("/nope/x.tmpl", 1, 5, "x"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("AddFile with missing parent error = %v, want ErrNodeNotFound", err)
	}
	if err := j.AddSymlink("/root/link", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("AddSymlink with empty target error = %v, want ErrInvalidRequest", err)
	}
}

func TestResolveRejectsAbsoluteIncludePath(t *testing.T) {
	j := jailWithTree(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4})
	if _, err := j.Resolve("/root/a/one.tmpl", "/root/main.tmpl"); !errors.Is(err, impl.ErrPathNotRelative) {
		t.Fatalf("absolute include error = %v, want ErrPathNotRelative", err)
	}
	if _, err := j.Resolve("", "/root/main.tmpl"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty include error = %v, want ErrInvalidRequest", err)
	}
	if stats := j.Stats(); stats.Rejected != 2 {
		t.Fatalf("rejected = %d, want 2", stats.Rejected)
	}
	if _, err := j.Resolve("a/one.tmpl", "/root/ghost.tmpl"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown template error = %v, want ErrNodeNotFound", err)
	}
}

func TestResolveRejectsEscapingRelativePath(t *testing.T) {
	j := jailWithTree(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4})
	if _, err := j.Resolve("../../outside/secret.txt", "/root/a/one.tmpl"); !errors.Is(err, impl.ErrOutsideRoot) {
		t.Fatalf("escaping include error = %v, want ErrOutsideRoot", err)
	}
	if stats := j.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected = %d, want 1", stats.Rejected)
	}
	inside, err := j.Resolve("../../root/main.tmpl", "/root/a/one.tmpl")
	if err != nil {
		t.Fatalf("internal parent include failed: %v", err)
	}
	if inside.Path != "/root/main.tmpl" || inside.Root != "/root" {
		t.Fatalf("resolved = %+v, want /root/main.tmpl under /root", inside)
	}
	if inside.Identity != (impl.FileIdentity{Device: 1, Inode: 10}) {
		t.Fatalf("identity = %v, want 1:10", inside.Identity)
	}
}

func TestResolveRejectsMissingAndNonRegularTargets(t *testing.T) {
	j := jailWithTree(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4})
	if _, err := j.Resolve("b/ghost.tmpl", "/root/main.tmpl"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("missing target error = %v, want ErrNodeNotFound", err)
	}
	if _, err := j.Resolve("b", "/root/main.tmpl"); !errors.Is(err, impl.ErrNotRegular) {
		t.Fatalf("directory target error = %v, want ErrNotRegular", err)
	}
	if _, err := j.Resolve("a", "/root/main.tmpl"); !errors.Is(err, impl.ErrNotRegular) {
		t.Fatalf("directory sibling error = %v, want ErrNotRegular", err)
	}
}

func TestResolveFollowsSymlinkInsideRoot(t *testing.T) {
	j := jailWithTree(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4})
	if err := j.AddSymlink("/root/a/alias.tmpl", "../b/two.tmpl"); err != nil {
		t.Fatalf("AddSymlink failed: %v", err)
	}
	resolved, err := j.Resolve("a/alias.tmpl", "/root/main.tmpl")
	if err != nil {
		t.Fatalf("Resolve via symlink failed: %v", err)
	}
	if resolved.Path != "/root/b/two.tmpl" {
		t.Fatalf("resolved path = %q, want /root/b/two.tmpl", resolved.Path)
	}
	if resolved.Identity != (impl.FileIdentity{Device: 1, Inode: 12}) {
		t.Fatalf("identity = %v, want 1:12", resolved.Identity)
	}
	if resolved.Root != "/root" {
		t.Fatalf("root = %q, want /root", resolved.Root)
	}
	if resolved.Template != "/root/main.tmpl" || resolved.Include != "a/alias.tmpl" {
		t.Fatalf("directive record = %+v", resolved)
	}
}

func TestResolveDetectsSymlinkLoop(t *testing.T) {
	j := jailWithTree(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4, MaxSymlinkHops: 4})
	if err := j.AddSymlink("/root/a/ping.tmpl", "pong.tmpl"); err != nil {
		t.Fatalf("AddSymlink ping failed: %v", err)
	}
	if err := j.AddSymlink("/root/a/pong.tmpl", "ping.tmpl"); err != nil {
		t.Fatalf("AddSymlink pong failed: %v", err)
	}
	if _, err := j.Resolve("a/ping.tmpl", "/root/main.tmpl"); !errors.Is(err, impl.ErrSymlinkLoop) {
		t.Fatalf("symlink loop error = %v, want ErrSymlinkLoop", err)
	}
	if err := j.AddSymlink("/root/a/deep.tmpl", "deep.tmpl"); err != nil {
		t.Fatalf("AddSymlink deep failed: %v", err)
	}
	if _, err := j.Resolve("a/deep.tmpl", "/root/main.tmpl"); !errors.Is(err, impl.ErrSymlinkLoop) {
		t.Fatalf("self symlink error = %v, want ErrSymlinkLoop", err)
	}
}

func TestExpandBuildsGraphForEveryTemplate(t *testing.T) {
	j := jailWithTree(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4})
	graph, err := j.Expand("/root/main.tmpl")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if graph.Expanded != 3 || graph.Deduped != 0 {
		t.Fatalf("expanded/deduped = %d/%d, want 3/0", graph.Expanded, graph.Deduped)
	}
	root, ok := j.Node(impl.FileIdentity{Device: 1, Inode: 10})
	if !ok {
		t.Fatalf("Node lookup missed the root template")
	}
	if root.Depth != 0 || root.Path != "/root/main.tmpl" || len(root.Includes) != 2 {
		t.Fatalf("root node = %+v, want depth 0 with two includes", root)
	}
}

func TestExpandDedupesSameIdentity(t *testing.T) {
	j := jailWithBodies(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4},
		"{{include \"a/one.tmpl\"}}\n{{include \"a/alias.tmpl\"}}\n", "one\n")
	if err := j.AddSymlink("/root/a/alias.tmpl", "one.tmpl"); err != nil {
		t.Fatalf("AddSymlink failed: %v", err)
	}
	graph, err := j.Expand("/root/main.tmpl")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if graph.Expanded != 2 || graph.Deduped != 1 {
		t.Fatalf("expanded/deduped = %d/%d, want 2/1", graph.Expanded, graph.Deduped)
	}
	node, ok := j.Node(impl.FileIdentity{Device: 1, Inode: 11})
	if !ok || node.Path != "/root/a/one.tmpl" {
		t.Fatalf("Node lookup = %+v/%v, want /root/a/one.tmpl", node, ok)
	}
}

func TestExpandDetectsIdentityCycle(t *testing.T) {
	j := jailWithBodies(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4},
		"{{include \"a/one.tmpl\"}}\n", "{{include \"../main.tmpl\"}}\n")
	graph, err := j.Expand("/root/main.tmpl")
	if !errors.Is(err, impl.ErrIncludeCycle) {
		t.Fatalf("cycle error = %v, want ErrIncludeCycle", err)
	}
	if graph.Expanded != 0 || len(graph.Nodes) != 0 {
		t.Fatalf("cycle produced a partial graph: %+v", graph)
	}
	if _, ok := j.Node(impl.FileIdentity{Device: 1, Inode: 10}); ok {
		t.Fatal("failed expansion published a node")
	}
}

func TestExpandEnforcesDepthCap(t *testing.T) {
	j := impl.NewTemplateIncludeJail(impl.IncludeJailConfig{MaxRoots: 1, MaxDepth: 2, MaxIncludesPerTemplate: 4})
	if err := j.AddDir("/root", 1, 1); err != nil {
		t.Fatalf("AddDir failed: %v", err)
	}
	if err := j.AddRoot("/root"); err != nil {
		t.Fatalf("AddRoot failed: %v", err)
	}
	for i := 0; i < 4; i++ {
		body := ""
		if i < 3 {
			body = "{{include \"t" + string(rune('1'+i)) + ".tmpl\"}}\n"
		}
		if err := j.AddFile("/root/t"+string(rune('0'+i))+".tmpl", 1, 10+i, body); err != nil {
			t.Fatalf("AddFile t%d failed: %v", i, err)
		}
	}
	if _, err := j.Expand("/root/t0.tmpl"); !errors.Is(err, impl.ErrIncludeDepth) {
		t.Fatalf("depth cap error = %v, want ErrIncludeDepth", err)
	}
}

func TestExpandEnforcesPerTemplateBudget(t *testing.T) {
	j := jailWithTree(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 1})
	if _, err := j.Expand("/root/main.tmpl"); !errors.Is(err, impl.ErrIncludeBudget) {
		t.Fatalf("include budget error = %v, want ErrIncludeBudget", err)
	}
	if _, ok := j.Node(impl.FileIdentity{Device: 1, Inode: 10}); ok {
		t.Fatal("rejected expansion published a node")
	}
}

func TestNodeAndStatsTrackExpansions(t *testing.T) {
	j := jailWithTree(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4})
	if _, err := j.Expand("/root/main.tmpl"); err != nil {
		t.Fatalf("first Expand failed: %v", err)
	}
	if _, err := j.Expand("/root/main.tmpl"); err != nil {
		t.Fatalf("second Expand failed: %v", err)
	}
	stats := j.Stats()
	if stats.Roots != 1 {
		t.Fatalf("roots = %d, want 1", stats.Roots)
	}
	if stats.Expanded != 6 || stats.Deduped != 0 || stats.Rejected != 0 {
		t.Fatalf("expansion stats = %+v, want 6 expansions and no rejections", stats)
	}
	node, ok := j.Node(impl.FileIdentity{Device: 1, Inode: 12})
	if !ok || node.Path != "/root/b/two.tmpl" || node.Depth != 1 {
		t.Fatalf("Node lookup = %+v/%v, want /root/b/two.tmpl at depth 1", node, ok)
	}
}

func TestConcurrentExpandIsConsistent(t *testing.T) {
	j := jailWithTree(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4})
	const workers = 16
	var wg sync.WaitGroup
	graphs := make(chan impl.IncludeGraph, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			graph, err := j.Expand("/root/main.tmpl")
			errs <- err
			graphs <- graph
		}()
	}
	wg.Wait()
	close(errs)
	close(graphs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Expand error = %v, want nil", err)
		}
	}
	for graph := range graphs {
		if graph.Expanded != 3 || graph.Deduped != 0 || len(graph.Nodes) != 3 {
			t.Fatalf("concurrent graph = %d/%d/%d, want 3/0/3", graph.Expanded, graph.Deduped, len(graph.Nodes))
		}
	}
	stats := j.Stats()
	if stats.Expanded != workers*3 || stats.Templates != 3 {
		t.Fatalf("stats = %+v, want %d expansions over 3 templates", stats, workers*3)
	}
}

func TestSnapshotRestoreKeepsRootsNodesAndCounters(t *testing.T) {
	j := jailWithTree(t, impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4})
	if _, err := j.Expand("/root/main.tmpl"); err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	data, err := j.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want a payload", len(data), err)
	}
	restored := impl.NewTemplateIncludeJail(impl.IncludeJailConfig{MaxRoots: 2, MaxDepth: 4, MaxIncludesPerTemplate: 4})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := restored.AddRoot("/root"); !errors.Is(err, impl.ErrRootExists) {
		t.Fatalf("restored root error = %v, want ErrRootExists", err)
	}
	node, ok := restored.Node(impl.FileIdentity{Device: 1, Inode: 11})
	if !ok || node.Path != "/root/a/one.tmpl" {
		t.Fatalf("restored Node lookup = %+v/%v", node, ok)
	}
	if restored.Stats() != j.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), j.Stats())
	}
	graph, err := restored.Expand("/root/main.tmpl")
	if err != nil || graph.Expanded != 3 {
		t.Fatalf("Expand after restore = %+v/%v, want three templates", graph, err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if node, ok := restored.Node(impl.FileIdentity{Device: 1, Inode: 11}); !ok || node.Path != "/root/a/one.tmpl" {
		t.Fatalf("state after bad restore = %+v/%v", node, ok)
	}
}

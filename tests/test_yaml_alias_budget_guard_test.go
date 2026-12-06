package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch63-go-safety-vuln-02"
)

func newYamlGuard(maxNodes, maxDepth, maxRefs int) *impl.YamlAliasBudgetGuard {
	return impl.NewYamlAliasBudgetGuard(impl.YamlConfig{
		MaxExpandedNodes: maxNodes,
		MaxDepth:         maxDepth,
		MaxAliasRefs:     maxRefs,
	})
}

func scalarNode(value string) impl.Node {
	return impl.Node{Kind: impl.KindScalar, Value: value}
}

func anchoredNode(node impl.Node, anchor string) impl.Node {
	node.Anchor = anchor
	return node
}

func aliasNode(anchor string) impl.Node {
	return impl.Node{Kind: impl.KindAlias, Alias: anchor}
}

func mappingNode(pairs ...impl.Pair) impl.Node {
	return impl.Node{Kind: impl.KindMapping, Pairs: pairs}
}

func sequenceNode(items ...impl.Node) impl.Node {
	return impl.Node{Kind: impl.KindSequence, Items: items}
}

func mapPair(key string, value impl.Node) impl.Pair {
	return impl.Pair{Key: key, Value: value}
}

func mergePair(value impl.Node) impl.Pair {
	return impl.Pair{Key: "<<", Merge: true, Value: value}
}

func loadYamlDoc(t *testing.T, g *impl.YamlAliasBudgetGuard, docID string, root impl.Node) {
	t.Helper()
	if err := g.Load(docID, root); err != nil {
		t.Fatalf("Load(%q) failed: %v", docID, err)
	}
}

func TestConfigAndLoadValidation(t *testing.T) {
	g := newYamlGuard(8, 4, 2)
	if cfg := g.Config(); cfg.MaxExpandedNodes != 8 || cfg.MaxDepth != 4 || cfg.MaxAliasRefs != 2 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	if err := g.Load("", scalarNode("x")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank document id error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Load("doc", aliasNode("early")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("alias root error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Load("doc", mappingNode(mapPair("", scalarNode("v")))); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank mapping key error = %v, want ErrInvalidRequest", err)
	}
	loadYamlDoc(t, g, "doc", mappingNode(mapPair("a", scalarNode("1"))))
	if err := g.Load("doc", mappingNode(mapPair("b", scalarNode("2")))); !errors.Is(err, impl.ErrDocumentExists) {
		t.Fatalf("duplicate document error = %v, want ErrDocumentExists", err)
	}
	if err := g.Drop("missing"); !errors.Is(err, impl.ErrDocumentUnknown) {
		t.Fatalf("drop unknown document error = %v, want ErrDocumentUnknown", err)
	}
	if docs := g.Documents(); !reflect.DeepEqual(docs, []string{"doc"}) {
		t.Fatalf("Documents = %v, want [doc]", docs)
	}
}

func TestDocumentsAndDrop(t *testing.T) {
	g := newYamlGuard(8, 4, 2)
	loadYamlDoc(t, g, "doc-b", scalarNode("b"))
	loadYamlDoc(t, g, "doc-a", scalarNode("a"))
	if docs := g.Documents(); !reflect.DeepEqual(docs, []string{"doc-a", "doc-b"}) {
		t.Fatalf("Documents = %v, want sorted identifiers", docs)
	}
	if err := g.Drop("doc-a"); err != nil {
		t.Fatalf("Drop failed: %v", err)
	}
	if docs := g.Documents(); !reflect.DeepEqual(docs, []string{"doc-b"}) {
		t.Fatalf("Documents after drop = %v, want [doc-b]", docs)
	}
	if err := g.Drop("doc-a"); !errors.Is(err, impl.ErrDocumentUnknown) {
		t.Fatalf("second drop error = %v, want ErrDocumentUnknown", err)
	}
}

func TestAliasMustReferenceEarlierAnchor(t *testing.T) {
	g := newYamlGuard(16, 8, 8)
	root := sequenceNode(aliasNode("base"), anchoredNode(scalarNode("v"), "base"))
	loadYamlDoc(t, g, "doc", root)
	if err := g.Validate("doc"); !errors.Is(err, impl.ErrAliasUndefined) {
		t.Fatalf("Validate error = %v, want ErrAliasUndefined", err)
	}
	if _, err := g.Expand("doc"); !errors.Is(err, impl.ErrAliasUndefined) {
		t.Fatalf("Expand error = %v, want ErrAliasUndefined", err)
	}
	missing := sequenceNode(anchoredNode(scalarNode("v"), "base"), aliasNode("never"))
	loadYamlDoc(t, g, "doc2", missing)
	if _, err := g.Expand("doc2"); !errors.Is(err, impl.ErrAliasUndefined) {
		t.Fatalf("unknown anchor error = %v, want ErrAliasUndefined", err)
	}
}

func TestExpandReplacesAlias(t *testing.T) {
	g := newYamlGuard(16, 8, 8)
	loadYamlDoc(t, g, "doc", sequenceNode(anchoredNode(scalarNode("one"), "base"), aliasNode("base")))
	expanded, err := g.Expand("doc")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	want := sequenceNode(scalarNode("one"), scalarNode("one"))
	if !reflect.DeepEqual(expanded.Root, want) {
		t.Fatalf("expanded root = %+v, want %+v", expanded.Root, want)
	}
	if expanded.NodeCount != 3 {
		t.Fatalf("node count = %d, want 3", expanded.NodeCount)
	}
	if expanded.MaxDepth != 1 {
		t.Fatalf("max depth = %d, want 1", expanded.MaxDepth)
	}
	anchor, ok := g.LookupAnchor("doc", "base")
	if !ok || anchor.Generation != 1 || anchor.Refs != 1 {
		t.Fatalf("anchor = %+v/%v, want generation 1 with one reference", anchor, ok)
	}
	if _, ok := g.LookupAnchor("doc", "other"); ok {
		t.Fatal("LookupAnchor reported an undefined anchor")
	}
}

func TestAnchorRedefinitionUsesNewGeneration(t *testing.T) {
	g := newYamlGuard(16, 8, 8)
	root := sequenceNode(
		anchoredNode(scalarNode("old"), "base"),
		aliasNode("base"),
		anchoredNode(scalarNode("new"), "base"),
		aliasNode("base"),
	)
	loadYamlDoc(t, g, "doc", root)
	expanded, err := g.Expand("doc")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	want := sequenceNode(scalarNode("old"), scalarNode("old"), scalarNode("new"), scalarNode("new"))
	if !reflect.DeepEqual(expanded.Root, want) {
		t.Fatalf("expanded root = %+v, want %+v", expanded.Root, want)
	}
	anchor, ok := g.LookupAnchor("doc", "base")
	if !ok || anchor.Generation != 2 {
		t.Fatalf("anchor = %+v/%v, want generation 2", anchor, ok)
	}
	if anchor.Refs != 1 {
		t.Fatalf("anchor references = %d, want 1 for the current generation", anchor.Refs)
	}
}

func TestAliasRefBudget(t *testing.T) {
	g := newYamlGuard(16, 8, 1)
	loadYamlDoc(t, g, "doc", sequenceNode(anchoredNode(scalarNode("v"), "base"), aliasNode("base"), aliasNode("base")))
	if _, err := g.Expand("doc"); !errors.Is(err, impl.ErrAliasBudget) {
		t.Fatalf("Expand error = %v, want ErrAliasBudget", err)
	}
	stats := g.Stats()
	if stats.Rejected != 1 || stats.Expanded != 0 {
		t.Fatalf("stats = %+v, want one rejection and no expansion", stats)
	}
}

func TestExpandedNodeBudget(t *testing.T) {
	g := newYamlGuard(3, 8, 8)
	loadYamlDoc(t, g, "doc", sequenceNode(anchoredNode(scalarNode("v"), "base"), aliasNode("base"), aliasNode("base")))
	if _, err := g.Expand("doc"); !errors.Is(err, impl.ErrExpansionBudget) {
		t.Fatalf("Expand error = %v, want ErrExpansionBudget", err)
	}
	if stats := g.Stats(); stats.Expanded != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want no successful expansion and one rejection", stats)
	}
}

func TestDepthBudget(t *testing.T) {
	g := newYamlGuard(16, 1, 8)
	loadYamlDoc(t, g, "doc", sequenceNode(anchoredNode(sequenceNode(scalarNode("deep")), "inner")))
	if _, err := g.Expand("doc"); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("Expand error = %v, want ErrDepthBudget", err)
	}
}

func TestMergeKeyAppliesDefaults(t *testing.T) {
	g := newYamlGuard(32, 8, 8)
	base := anchoredNode(mappingNode(mapPair("x", scalarNode("1")), mapPair("y", scalarNode("2"))), "b")
	root := mappingNode(
		mapPair("base", base),
		mergePair(aliasNode("b")),
		mapPair("y", scalarNode("9")),
	)
	loadYamlDoc(t, g, "doc", root)
	expanded, err := g.Expand("doc")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	want := mappingNode(
		mapPair("base", mappingNode(mapPair("x", scalarNode("1")), mapPair("y", scalarNode("2")))),
		mapPair("y", scalarNode("9")),
		mapPair("x", scalarNode("1")),
	)
	if !reflect.DeepEqual(expanded.Root, want) {
		t.Fatalf("expanded root = %+v, want %+v", expanded.Root, want)
	}
	if expanded.Merges != 1 {
		t.Fatalf("merge count = %d, want 1", expanded.Merges)
	}
}

func TestMergeKeyRequiresMapping(t *testing.T) {
	g := newYamlGuard(32, 8, 8)
	root := mappingNode(
		mapPair("k", scalarNode("v")),
		mergePair(anchoredNode(scalarNode("plain"), "b")),
	)
	loadYamlDoc(t, g, "doc", root)
	if err := g.Validate("doc"); !errors.Is(err, impl.ErrMergeNotMapping) {
		t.Fatalf("Validate error = %v, want ErrMergeNotMapping", err)
	}
	if _, err := g.Expand("doc"); !errors.Is(err, impl.ErrMergeNotMapping) {
		t.Fatalf("Expand error = %v, want ErrMergeNotMapping", err)
	}
}

func TestDuplicateExplicitKeyRejected(t *testing.T) {
	g := newYamlGuard(32, 8, 8)
	loadYamlDoc(t, g, "doc", mappingNode(mapPair("a", scalarNode("1")), mapPair("a", scalarNode("2"))))
	if err := g.Validate("doc"); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("Validate error = %v, want ErrDuplicateKey", err)
	}
	if _, err := g.Expand("doc"); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("Expand error = %v, want ErrDuplicateKey", err)
	}
}

func TestExpandIsIdempotentAndReset(t *testing.T) {
	g := newYamlGuard(4, 8, 8)
	loadYamlDoc(t, g, "doc", sequenceNode(anchoredNode(scalarNode("v"), "base"), aliasNode("base")))
	first, err := g.Expand("doc")
	if err != nil {
		t.Fatalf("first Expand failed: %v", err)
	}
	second, err := g.Expand("doc")
	if err != nil {
		t.Fatalf("second Expand failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("second expansion = %+v, want %+v", second, first)
	}
	if stats := g.Stats(); stats.Expanded != 1 {
		t.Fatalf("expansions = %d, want 1", stats.Expanded)
	}
	if err := g.Reset("doc"); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if err := g.Reset("missing"); !errors.Is(err, impl.ErrDocumentUnknown) {
		t.Fatalf("reset unknown document error = %v, want ErrDocumentUnknown", err)
	}
	third, err := g.Expand("doc")
	if err != nil {
		t.Fatalf("Expand after reset failed: %v", err)
	}
	if !reflect.DeepEqual(third, first) {
		t.Fatalf("expansion after reset = %+v, want %+v", third, first)
	}
	if stats := g.Stats(); stats.Expanded != 2 {
		t.Fatalf("expansions after reset = %d, want 2", stats.Expanded)
	}
}

func TestValidateSkipsBudgetAndCounts(t *testing.T) {
	g := newYamlGuard(2, 8, 8)
	loadYamlDoc(t, g, "doc", sequenceNode(anchoredNode(scalarNode("v"), "base"), aliasNode("base")))
	if err := g.Validate("doc"); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if _, err := g.Expand("doc"); !errors.Is(err, impl.ErrExpansionBudget) {
		t.Fatalf("Expand error = %v, want ErrExpansionBudget", err)
	}
	if stats := g.Stats(); stats.Expanded != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want no expansion and one rejection", stats)
	}
}

func TestSnapshotRestorePreservesGuard(t *testing.T) {
	g := newYamlGuard(16, 8, 8)
	loadYamlDoc(t, g, "doc", sequenceNode(anchoredNode(scalarNode("v"), "base"), aliasNode("base")))
	first, err := g.Expand("doc")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newYamlGuard(1, 1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), g.Config())
	}
	if docs := restored.Documents(); !reflect.DeepEqual(docs, []string{"doc"}) {
		t.Fatalf("restored Documents = %v, want [doc]", docs)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	again, err := restored.Expand("doc")
	if err != nil {
		t.Fatalf("Expand after restore failed: %v", err)
	}
	if !reflect.DeepEqual(again, first) {
		t.Fatalf("expansion after restore = %+v, want %+v", again, first)
	}
	anchor, ok := restored.LookupAnchor("doc", "base")
	if !ok || anchor.Generation != 1 || anchor.Refs != 1 {
		t.Fatalf("restored anchor = %+v/%v, want generation 1 with one reference", anchor, ok)
	}
	loadYamlDoc(t, restored, "doc2", mappingNode(mapPair("k", scalarNode("v"))))
	if _, err := restored.Expand("doc2"); err != nil {
		t.Fatalf("Expand of restored document failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newYamlGuard(16, 8, 8)
	loadYamlDoc(t, g, "doc", sequenceNode(anchoredNode(scalarNode("v"), "base"), aliasNode("base")))
	if _, err := g.Expand("doc"); err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	before := g.Stats()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := g.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", after, before)
	}
	if docs := g.Documents(); !reflect.DeepEqual(docs, []string{"doc"}) {
		t.Fatalf("documents after malformed restore = %v, want [doc]", docs)
	}
}

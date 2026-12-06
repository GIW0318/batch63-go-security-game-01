package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-vuln-09"
)

func newSvgGuard(cfg impl.SvgGuardConfig) *impl.SvgActiveContentGuard {
	return impl.NewSvgActiveContentGuard(cfg)
}

func svgDoc(children ...*impl.SvgNode) []*impl.SvgNode {
	return []*impl.SvgNode{{
		Namespace: impl.NamespaceSVG,
		LocalName: "svg",
		Children:  children,
	}}
}

func TestSanitizeRemovesScriptSubtree(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 100, MaxAttributes: 100, MaxDepth: 10, MaxStyleLength: 200})
	doc := svgDoc(
		&impl.SvgNode{Namespace: impl.NamespaceSVG, LocalName: "script", Text: "alert(1)"},
		&impl.SvgNode{Namespace: impl.NamespaceSVG, LocalName: "rect", Attributes: []impl.SvgAttribute{{LocalName: "fill", Value: "red"}}},
	)
	out, report, err := g.Sanitize(doc)
	if err != nil {
		t.Fatalf("Sanitize failed: %v", err)
	}
	if report.RemovedElements != 1 || report.RejectedElements != 1 {
		t.Fatalf("report = %+v, want one removed and one rejected element", report)
	}
	if len(out) != 1 || out[0].LocalName != "svg" {
		t.Fatalf("top level = %+v, want the svg root", out)
	}
	if len(out[0].Children) != 1 || out[0].Children[0].LocalName != "rect" {
		t.Fatalf("children = %+v, want only the rect", out[0].Children)
	}
}

func TestSanitizeRemovesEventAttributes(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 10, MaxAttributes: 10, MaxDepth: 5, MaxStyleLength: 50})
	doc := svgDoc(&impl.SvgNode{
		Namespace: impl.NamespaceSVG,
		LocalName: "rect",
		Attributes: []impl.SvgAttribute{
			{LocalName: "onclick", Value: "alert(1)"},
			{Namespace: impl.NamespaceSVG, LocalName: "onload", Value: "alert(2)"},
			{LocalName: "fill", Value: "blue"},
		},
	})
	out, report, err := g.Sanitize(doc)
	if err != nil {
		t.Fatalf("Sanitize failed: %v", err)
	}
	if report.RemovedAttributes != 2 {
		t.Fatalf("removed attributes = %d, want 2", report.RemovedAttributes)
	}
	attrs := out[0].Children[0].Attributes
	if len(attrs) != 1 || attrs[0].LocalName != "fill" || attrs[0].Value != "blue" {
		t.Fatalf("attributes = %+v, want only fill=blue", attrs)
	}
}

func TestSanitizeKeepsPresentationAttributes(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 10, MaxAttributes: 10, MaxDepth: 5, MaxStyleLength: 50})
	doc := svgDoc(&impl.SvgNode{
		Namespace: impl.NamespaceSVG,
		LocalName: "svg",
		Attributes: []impl.SvgAttribute{
			{LocalName: "viewBox", Value: "0 0 10 10"},
		},
		Children: []*impl.SvgNode{{
			Namespace: impl.NamespaceSVG,
			LocalName: "circle",
			Attributes: []impl.SvgAttribute{
				{LocalName: "cx", Value: "5"},
				{LocalName: "cy", Value: "5"},
				{LocalName: "r", Value: "4"},
				{LocalName: "fill", Value: "none"},
				{LocalName: "stroke", Value: "black"},
			},
		}},
	})
	out, report, err := g.Sanitize(doc)
	if err != nil {
		t.Fatalf("Sanitize failed: %v", err)
	}
	if report != (impl.SvgSanitizeReport{}) {
		t.Fatalf("report = %+v, want an empty report", report)
	}
	if len(out[0].Attributes) != 1 || out[0].Attributes[0].LocalName != "viewBox" {
		t.Fatalf("svg attributes = %+v, want viewBox", out[0].Attributes)
	}
	if len(out[0].Children[0].Attributes) != 5 {
		t.Fatalf("circle attributes = %+v, want all five presentation attributes", out[0].Children[0].Attributes)
	}
}

func TestSanitizeFiltersLinks(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 10, MaxAttributes: 10, MaxDepth: 5, MaxStyleLength: 50})
	doc := svgDoc(&impl.SvgNode{
		Namespace: impl.NamespaceSVG,
		LocalName: "rect",
		Attributes: []impl.SvgAttribute{
			{Namespace: impl.NamespaceXLink, LocalName: "href", Value: "#grad"},
			{Namespace: impl.NamespaceXLink, LocalName: "href", Value: "https://evil.example/x.svg#y"},
			{LocalName: "href", Value: "javascript:alert(1)"},
		},
	})
	out, report, err := g.Sanitize(doc)
	if err != nil {
		t.Fatalf("Sanitize failed: %v", err)
	}
	if report.RemovedAttributes != 2 {
		t.Fatalf("removed attributes = %d, want 2", report.RemovedAttributes)
	}
	attrs := out[0].Children[0].Attributes
	if len(attrs) != 1 || attrs[0].Value != "#grad" {
		t.Fatalf("attributes = %+v, want the local fragment link only", attrs)
	}
}

func TestSanitizeRejectsUnknownNamespaceElement(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 10, MaxAttributes: 10, MaxDepth: 5, MaxStyleLength: 50})
	doc := svgDoc(
		&impl.SvgNode{Namespace: "urn:attacker", LocalName: "rect"},
		&impl.SvgNode{Namespace: impl.NamespaceSVG, LocalName: "circle"},
	)
	out, report, err := g.Sanitize(doc)
	if err != nil {
		t.Fatalf("Sanitize failed: %v", err)
	}
	if report.RemovedElements != 1 || report.RejectedElements != 1 {
		t.Fatalf("report = %+v, want one removed and one rejected element", report)
	}
	if len(out[0].Children) != 1 || out[0].Children[0].LocalName != "circle" {
		t.Fatalf("children = %+v, want the circle only", out[0].Children)
	}
}

func TestSanitizeStripsStyleExternalReferences(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 10, MaxAttributes: 10, MaxDepth: 5, MaxStyleLength: 200})
	doc := svgDoc(
		&impl.SvgNode{
			Namespace: impl.NamespaceSVG,
			LocalName: "rect",
			Attributes: []impl.SvgAttribute{{
				LocalName: "style",
				Value:     "fill:red; background:url(http://evil.example/p.png); stroke:blue",
			}},
		},
		&impl.SvgNode{
			Namespace: impl.NamespaceSVG,
			LocalName: "style",
			Text:      "@import url(\"http://evil.example/x.css\"); fill:green",
		},
	)
	out, report, err := g.Sanitize(doc)
	if err != nil {
		t.Fatalf("Sanitize failed: %v", err)
	}
	if report.StrippedStyles != 2 {
		t.Fatalf("stripped styles = %d, want 2", report.StrippedStyles)
	}
	attrs := out[0].Children[0].Attributes
	if len(attrs) != 1 || attrs[0].LocalName != "style" {
		t.Fatalf("rect attributes = %+v, want the style attribute kept", attrs)
	}
	if !svgContains(attrs[0].Value, "fill:red") || svgContains(attrs[0].Value, "http") {
		t.Fatalf("style value = %q, want fill:red without the external reference", attrs[0].Value)
	}
	style := out[0].Children[1]
	if style.LocalName != "style" || svgContains(style.Text, "http") || !svgContains(style.Text, "fill:green") {
		t.Fatalf("style element = %+v, want sanitised stylesheet text", style)
	}
}

func TestSanitizeEnforcesElementLimit(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 2, MaxAttributes: 100, MaxDepth: 10, MaxStyleLength: 100})
	doc := svgDoc(&impl.SvgNode{
		Namespace: impl.NamespaceSVG,
		LocalName: "g",
		Children:  []*impl.SvgNode{{Namespace: impl.NamespaceSVG, LocalName: "rect"}},
	})
	out, report, err := g.Sanitize(doc)
	if !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("error = %v, want ErrLimitExceeded", err)
	}
	if !report.Rejected {
		t.Fatalf("report = %+v, want a rejected document", report)
	}
	if len(out) != 0 {
		t.Fatalf("output = %+v, want no partial result", out)
	}
}

func TestSanitizeEnforcesDepthLimit(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 100, MaxAttributes: 100, MaxDepth: 2, MaxStyleLength: 100})
	doc := svgDoc(&impl.SvgNode{
		Namespace: impl.NamespaceSVG,
		LocalName: "g",
		Children:  []*impl.SvgNode{{Namespace: impl.NamespaceSVG, LocalName: "rect"}},
	})
	_, report, err := g.Sanitize(doc)
	if !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("error = %v, want ErrLimitExceeded", err)
	}
	if !report.Rejected {
		t.Fatalf("report = %+v, want a rejected document", report)
	}
}

func TestSanitizeEnforcesAttributeLimit(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 100, MaxAttributes: 2, MaxDepth: 10, MaxStyleLength: 100})
	doc := svgDoc(&impl.SvgNode{
		Namespace: impl.NamespaceSVG,
		LocalName: "rect",
		Attributes: []impl.SvgAttribute{
			{LocalName: "x", Value: "1"},
			{LocalName: "y", Value: "2"},
			{LocalName: "width", Value: "3"},
		},
	})
	_, report, err := g.Sanitize(doc)
	if !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("error = %v, want ErrLimitExceeded", err)
	}
	if !report.Rejected {
		t.Fatalf("report = %+v, want a rejected document", report)
	}
}

func TestSanitizeRemovesOversizeStyle(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 10, MaxAttributes: 10, MaxDepth: 5, MaxStyleLength: 8})
	doc := svgDoc(&impl.SvgNode{
		Namespace: impl.NamespaceSVG,
		LocalName: "rect",
		Attributes: []impl.SvgAttribute{{
			LocalName: "style",
			Value:     "fill:red;stroke:blue",
		}},
	})
	out, report, err := g.Sanitize(doc)
	if err != nil {
		t.Fatalf("Sanitize failed: %v", err)
	}
	if report.RemovedAttributes != 1 {
		t.Fatalf("removed attributes = %d, want 1", report.RemovedAttributes)
	}
	if len(out[0].Children[0].Attributes) != 0 {
		t.Fatalf("attributes = %+v, want the oversize style removed", out[0].Children[0].Attributes)
	}
}

func TestSanitizeDocumentRoundTripStaysClean(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 20, MaxAttributes: 20, MaxDepth: 6, MaxStyleLength: 100})
	doc := svgDoc(
		&impl.SvgNode{Namespace: impl.NamespaceSVG, LocalName: "script", Text: "alert(1)"},
		&impl.SvgNode{
			Namespace: impl.NamespaceSVG,
			LocalName: "rect",
			Attributes: []impl.SvgAttribute{
				{LocalName: "onclick", Value: "alert(2)"},
				{LocalName: "fill", Value: "red"},
			},
		},
	)
	data, err := g.Serialize(doc)
	if err != nil {
		t.Fatalf("Serialize failed: %v", err)
	}
	clean, report, err := g.SanitizeDocument(data)
	if err != nil {
		t.Fatalf("SanitizeDocument failed: %v", err)
	}
	if report.RecheckDirty {
		t.Fatalf("report = %+v, want a clean recheck", report)
	}
	if report.RemovedElements != 1 || report.RemovedAttributes != 1 {
		t.Fatalf("report = %+v, want one element and one attribute removed", report)
	}
	nodes, err := g.Parse(clean)
	if err != nil {
		t.Fatalf("Parse(clean) failed: %v", err)
	}
	if len(nodes) != 1 || len(nodes[0].Children) != 1 || nodes[0].Children[0].LocalName != "rect" {
		t.Fatalf("clean document = %+v, want the svg root with one rect", nodes)
	}
	if len(nodes[0].Children[0].Attributes) != 1 || nodes[0].Children[0].Attributes[0].LocalName != "fill" {
		t.Fatalf("clean attributes = %+v, want fill only", nodes[0].Children[0].Attributes)
	}
}

func TestParseRejectsMalformedDocuments(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{})
	for _, payload := range [][]byte{nil, []byte(""), []byte("{"), []byte("null")} {
		if _, err := g.Parse(payload); !errors.Is(err, impl.ErrBadDocument) {
			t.Fatalf("Parse(%q) error = %v, want ErrBadDocument", payload, err)
		}
	}
}

func TestNamespaceResolutionAndWhitelistQueries(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{})
	if ns, ok := g.ResolveNamespace("svg", ""); !ok || ns != impl.NamespaceSVG {
		t.Fatalf("ResolveNamespace(svg) = %q/%v, want %q", ns, ok, impl.NamespaceSVG)
	}
	if ns, ok := g.ResolveNamespace("xlink", ""); !ok || ns != impl.NamespaceXLink {
		t.Fatalf("ResolveNamespace(xlink) = %q/%v, want %q", ns, ok, impl.NamespaceXLink)
	}
	if ns, ok := g.ResolveNamespace("", impl.NamespaceSVG); !ok || ns != impl.NamespaceSVG {
		t.Fatalf("ResolveNamespace(default) = %q/%v, want %q", ns, ok, impl.NamespaceSVG)
	}
	if _, ok := g.ResolveNamespace("html", ""); ok {
		t.Fatal("ResolveNamespace(html) resolved an unknown prefix")
	}
	if !g.ElementAllowed(impl.NamespaceSVG, "g") {
		t.Fatal("g is not allowed in the SVG namespace")
	}
	if g.ElementAllowed(impl.NamespaceSVG, "script") {
		t.Fatal("script is allowed in the SVG namespace")
	}
	if !g.AttributeAllowed(impl.NamespaceXLink, "href") {
		t.Fatal("href is not allowed in the xlink namespace")
	}
	if g.AttributeAllowed(impl.NamespaceSVG, "onclick") {
		t.Fatal("onclick is allowed in the SVG namespace")
	}
}

func TestConcurrentSanitizeCountsOncePerCall(t *testing.T) {
	g := newSvgGuard(impl.SvgGuardConfig{MaxElements: 20, MaxAttributes: 20, MaxDepth: 6, MaxStyleLength: 100})
	doc := svgDoc(
		&impl.SvgNode{Namespace: impl.NamespaceSVG, LocalName: "script"},
		&impl.SvgNode{
			Namespace:  impl.NamespaceSVG,
			LocalName:  "rect",
			Attributes: []impl.SvgAttribute{{LocalName: "onload", Value: "boot()"}},
		},
	)
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := g.Sanitize(doc)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Sanitize failed: %v", err)
		}
	}
	stats := g.Stats()
	if stats.Documents != workers || stats.RemovedElements != workers || stats.RemovedAttributes != workers {
		t.Fatalf("stats = %+v, want %d documents with one element and one attribute each", stats, workers)
	}
}

func TestSnapshotRestorePreservesConfigAndStats(t *testing.T) {
	cfg := impl.SvgGuardConfig{MaxElements: 20, MaxAttributes: 20, MaxDepth: 6, MaxStyleLength: 100}
	g := newSvgGuard(cfg)
	doc := svgDoc(&impl.SvgNode{Namespace: impl.NamespaceSVG, LocalName: "script"})
	if _, _, err := g.Sanitize(doc); err != nil {
		t.Fatalf("Sanitize failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSvgActiveContentGuard(impl.SvgGuardConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != cfg {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), cfg)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	before := restored.Stats()
	if err := restored.Restore([]byte("broken-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad Restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", restored.Stats(), before)
	}
}

func svgContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-vuln-10"
)

func newBidiGuard(cfg impl.BidiGuardConfig) *impl.BidiControlGuard {
	return impl.NewBidiControlGuard(cfg)
}

func bidiHasEvidence(v impl.BidiLineVerdict, kind string) bool {
	for _, e := range v.Evidence {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

func bidiIdentifiers(tokens []impl.BidiToken) []string {
	var out []string
	for _, tok := range tokens {
		if tok.Kind == impl.BidiTokenIdentifier {
			out = append(out, tok.Text)
		}
	}
	return out
}

func TestClassifyRuneKinds(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{})
	cases := map[rune]impl.BidiClass{
		impl.RuneLRE: impl.BidiClassEmbedding,
		impl.RuneRLE: impl.BidiClassEmbedding,
		impl.RuneLRO: impl.BidiClassOverride,
		impl.RuneRLO: impl.BidiClassOverride,
		impl.RuneLRI: impl.BidiClassIsolate,
		impl.RuneRLI: impl.BidiClassIsolate,
		impl.RuneFSI: impl.BidiClassIsolate,
		impl.RunePDF: impl.BidiClassTerminator,
		impl.RunePDI: impl.BidiClassTerminator,
		'a':          impl.BidiClassNone,
	}
	for r, want := range cases {
		if got := g.ClassifyRune(r); got != want {
			t.Fatalf("ClassifyRune(%U) = %v, want %v", r, got, want)
		}
	}
}

func TestScanLineCleanCode(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{MaxDepth: 8, MaxLineRunes: 200, MaxEvidence: 10})
	v := g.ScanLine("if (count > 0) { return count; }", 1)
	if v.Verdict != "clean" || v.Reordered || v.OpenDepth != 0 || len(v.Evidence) != 0 {
		t.Fatalf("verdict = %+v, want a clean line with no evidence", v)
	}
	if len(v.Tokens) == 0 {
		t.Fatal("clean line produced no tokens")
	}
}

func TestScanLineBalancedControls(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{MaxDepth: 8, MaxLineRunes: 200, MaxEvidence: 10})
	code := g.ScanLine("abc \u202Edef\u202C ghi", 2)
	if code.Verdict != "clean" || code.Reordered || code.OpenDepth != 0 {
		t.Fatalf("code verdict = %+v, want a clean balanced line", code)
	}
	comment := g.ScanLine("run(); // note \u202A ok \u202C here", 3)
	if comment.Verdict != "clean" || comment.Reordered || comment.OpenDepth != 0 {
		t.Fatalf("comment verdict = %+v, want a clean balanced comment", comment)
	}
}

func TestScanLineUnclosedControlIsSuspicious(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{MaxDepth: 8, MaxLineRunes: 200, MaxEvidence: 10})
	v := g.ScanLine("abc \u202Edef", 7)
	if v.Verdict != "suspicious" {
		t.Fatalf("verdict = %+v, want a suspicious line", v)
	}
	if v.OpenDepth != 1 {
		t.Fatalf("open depth = %d, want 1", v.OpenDepth)
	}
	if !bidiHasEvidence(v, "unclosed") {
		t.Fatalf("evidence = %+v, want an unclosed record", v.Evidence)
	}
	found := false
	for _, e := range v.Evidence {
		if e.Kind == "unclosed" {
			if e.Line != 7 || e.Column != 5 {
				t.Fatalf("unclosed evidence = %+v, want line 7 column 5", e)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("unclosed evidence not found")
	}
}

func TestScanLineTerminatorUnderflowRejected(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{MaxDepth: 8, MaxLineRunes: 200, MaxEvidence: 10})
	v := g.ScanLine("abc\u202Cdef", 4)
	if v.Verdict != "rejected" {
		t.Fatalf("verdict = %+v, want a rejected line", v)
	}
	if !bidiHasEvidence(v, "underflow") {
		t.Fatalf("evidence = %+v, want an underflow record", v.Evidence)
	}
}

func TestScanLineIsolateBalanced(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{MaxDepth: 8, MaxLineRunes: 200, MaxEvidence: 10})
	v := g.ScanLine("x \u2066y\u2069 z", 5)
	if v.Verdict != "clean" || v.Reordered || v.OpenDepth != 0 || len(v.Evidence) != 0 {
		t.Fatalf("verdict = %+v, want a clean isolate pair", v)
	}
}

func TestScanLineOverrideInsideIdentifier(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{MaxDepth: 8, MaxLineRunes: 200, MaxEvidence: 10})
	v := g.ScanLine("ad\u202Emin\u202C", 9)
	if v.Verdict != "suspicious" || !v.Reordered {
		t.Fatalf("verdict = %+v, want a suspicious reordered line", v)
	}
	if v.OpenDepth != 0 {
		t.Fatalf("open depth = %d, want every control closed", v.OpenDepth)
	}
	if !bidiHasEvidence(v, "override-in-identifier") {
		t.Fatalf("evidence = %+v, want an override-in-identifier record", v.Evidence)
	}
	if !bidiHasEvidence(v, "reorder") {
		t.Fatalf("evidence = %+v, want a reorder record", v.Evidence)
	}
}

func TestScanLineDepthAndRuneLimits(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{MaxDepth: 2, MaxLineRunes: 8, MaxEvidence: 10})
	deep := g.ScanLine("\u202A\u202B\u202Dx\u202C\u202C\u202C", 10)
	if deep.Verdict != "rejected" || !bidiHasEvidence(deep, "depth") {
		t.Fatalf("deep verdict = %+v, want rejection for depth", deep)
	}
	long := g.ScanLine("abcdefghi", 11)
	if long.Verdict != "rejected" || !bidiHasEvidence(long, "line-limit") {
		t.Fatalf("long verdict = %+v, want rejection for line length", long)
	}
}

func TestScanAggregatesLines(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{MaxDepth: 8, MaxLineRunes: 200, MaxEvidence: 10})
	report, err := g.Scan("ok := 1\nx \u202E y\n\u202C z")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(report.Lines) != 3 {
		t.Fatalf("lines = %d, want 3", len(report.Lines))
	}
	want := []string{"clean", "suspicious", "rejected"}
	for i, line := range report.Lines {
		if line.Verdict != want[i] {
			t.Fatalf("line %d verdict = %q, want %q", i+1, line.Verdict, want[i])
		}
	}
	if report.Suspicious != 1 || report.Rejected != 1 {
		t.Fatalf("report = %+v, want one suspicious and one rejected line", report)
	}
	stats := g.Stats()
	if stats.Lines != 3 || stats.Suspicious != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want three lines with one suspicious and one rejected", stats)
	}
}

func TestStripRemovesOnlyControls(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{})
	if got := g.Strip("ab\u202Ecd\u2069ef"); got != "abcdef" {
		t.Fatalf("Strip = %q, want %q", got, "abcdef")
	}
	if got := g.Strip("plain text"); got != "plain text" {
		t.Fatalf("Strip(plain) = %q, want %q", got, "plain text")
	}
}

func TestTokenizeSplitsAndLogicalJoins(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{})
	line := "ad\u202Emin = \"x\u202Ay\""
	display := bidiIdentifiers(g.Tokenize(line))
	if len(display) != 2 || display[0] != "ad" || display[1] != "min" {
		t.Fatalf("display identifiers = %+v, want ad and min", display)
	}
	logicalTokens := g.LogicalTokens(line)
	logical := bidiIdentifiers(logicalTokens)
	if len(logical) != 1 || logical[0] != "admin" {
		t.Fatalf("logical identifiers = %+v, want admin", logical)
	}
	strings := 0
	for _, tok := range logicalTokens {
		if tok.Kind == impl.BidiTokenString {
			strings++
		}
	}
	if strings != 1 {
		t.Fatalf("logical string tokens = %d, want 1", strings)
	}
}

func TestEvidenceCap(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{MaxDepth: 8, MaxLineRunes: 200, MaxEvidence: 1})
	report, err := g.Scan("a \u202E\nb \u202E\nc \u202E")
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if report.Suspicious != 3 {
		t.Fatalf("suspicious = %d, want 3", report.Suspicious)
	}
	if len(report.Evidence) != 1 {
		t.Fatalf("report evidence = %d, want the cap of 1", len(report.Evidence))
	}
	if stats := g.Stats(); stats.Evidence != 1 {
		t.Fatalf("stats evidence = %d, want the cap of 1", stats.Evidence)
	}
	if len(g.Evidence()) != 1 {
		t.Fatalf("kept evidence = %d, want the cap of 1", len(g.Evidence()))
	}
}

func TestStatsAndReset(t *testing.T) {
	cfg := impl.BidiGuardConfig{MaxDepth: 8, MaxLineRunes: 200, MaxEvidence: 10}
	g := newBidiGuard(cfg)
	if _, err := g.Scan("ok := 1"); err != nil {
		t.Fatalf("clean Scan failed: %v", err)
	}
	if _, err := g.Scan("x \u202E y"); err != nil {
		t.Fatalf("suspicious Scan failed: %v", err)
	}
	stats := g.Stats()
	if stats.Lines != 2 || stats.Suspicious != 1 || stats.Rejected != 0 || stats.Controls != 1 {
		t.Fatalf("stats = %+v, want two lines with one control and one suspicious line", stats)
	}
	g.Reset()
	if got := g.Stats(); got != (impl.BidiGuardStats{}) {
		t.Fatalf("stats after reset = %+v, want zero", got)
	}
	if len(g.Evidence()) != 0 {
		t.Fatalf("evidence after reset = %d, want zero", len(g.Evidence()))
	}
	if g.Config() != cfg {
		t.Fatalf("config after reset = %+v, want %+v", g.Config(), cfg)
	}
}

func TestSnapshotRestore(t *testing.T) {
	cfg := impl.BidiGuardConfig{MaxDepth: 8, MaxLineRunes: 200, MaxEvidence: 10}
	g := newBidiGuard(cfg)
	if _, err := g.Scan("ok := 1\nx \u202E y"); err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewBidiControlGuard(impl.BidiGuardConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != cfg {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), cfg)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if len(restored.Evidence()) != len(g.Evidence()) {
		t.Fatalf("restored evidence = %d, want %d", len(restored.Evidence()), len(g.Evidence()))
	}
	before := restored.Stats()
	if err := restored.Restore([]byte("broken-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad Restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", restored.Stats(), before)
	}
}

func TestConcurrentScanKeepsStats(t *testing.T) {
	g := newBidiGuard(impl.BidiGuardConfig{MaxDepth: 8, MaxLineRunes: 200, MaxEvidence: 100})
	source := "ok := 1\nx \u202E y\n\u202C z"
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Scan(source)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Scan failed: %v", err)
		}
	}
	stats := g.Stats()
	if stats.Lines != workers*3 || stats.Suspicious != workers || stats.Rejected != workers {
		t.Fatalf("stats = %+v, want %d lines with %d suspicious and %d rejected", stats, workers*3, workers, workers)
	}
}

package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch63-go-safety-vuln-01"
)

func newBerGuard(maxDepth, maxElements, maxLength int) *impl.BerNestedLengthGuard {
	return impl.NewBerNestedLengthGuard(impl.BerConfig{
		MaxDepth:         maxDepth,
		MaxElements:      maxElements,
		MaxElementLength: maxLength,
	})
}

func parsedError(t *testing.T, err error) *impl.BerParseError {
	t.Helper()
	var perr *impl.BerParseError
	if !errors.As(err, &perr) {
		t.Fatalf("error %v is not a BerParseError", err)
	}
	return perr
}

func TestConfigAndEmptyInput(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	if cfg := g.Config(); cfg.MaxDepth != 4 || cfg.MaxElements != 8 || cfg.MaxElementLength != 16 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	for _, payload := range [][]byte{nil, {}} {
		_, err := g.Parse(payload)
		if !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Parse(%v) error = %v, want ErrInvalidRequest", payload, err)
		}
		if perr := parsedError(t, err); perr.Offset != 0 || perr.Depth != 0 {
			t.Fatalf("parse error = %+v, want depth 0 at offset 0", perr)
		}
	}
	stats := g.Stats()
	if stats.Parsed != 2 || stats.Accepted != 0 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want two rejected attempts", stats)
	}
}

func TestEncodeLengthShortestForm(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	cases := []struct {
		length int
		want   []byte
	}{
		{0, []byte{0x00}},
		{1, []byte{0x01}},
		{127, []byte{0x7f}},
		{128, []byte{0x81, 0x80}},
		{255, []byte{0x81, 0xff}},
		{256, []byte{0x82, 0x01, 0x00}},
		{65535, []byte{0x82, 0xff, 0xff}},
	}
	for _, c := range cases {
		if got := g.EncodeLength(c.length); !reflect.DeepEqual(got, c.want) {
			t.Fatalf("EncodeLength(%d) = %v, want %v", c.length, got, c.want)
		}
	}
	if got := g.EncodeLength(-1); len(got) != 0 {
		t.Fatalf("EncodeLength(-1) = %v, want an empty slice", got)
	}
}

func TestTagTextRendering(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	base := impl.BerTag{Class: impl.ClassUniversal, Constructed: true, Number: 16}
	text := g.TagText(base)
	if text == "" {
		t.Fatal("TagText returned an empty rendering")
	}
	if again := g.TagText(base); again != text {
		t.Fatalf("TagText is not stable: %q vs %q", again, text)
	}
	renderings := map[string]bool{text: true}
	for _, tag := range []impl.BerTag{
		{Class: impl.ClassUniversal, Constructed: false, Number: 16},
		{Class: impl.ClassUniversal, Constructed: true, Number: 17},
		{Class: impl.ClassContextSpecific, Constructed: true, Number: 16},
	} {
		other := g.TagText(tag)
		if other == "" {
			t.Fatalf("TagText(%+v) returned an empty rendering", tag)
		}
		if renderings[other] {
			t.Fatalf("TagText(%+v) reused the rendering %q", tag, other)
		}
		renderings[other] = true
	}
}

func TestParseCanonicalSequence(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	input := []byte{0x30, 0x06, 0x02, 0x01, 0x05, 0x04, 0x02, 0x61, 0x62}
	document, err := g.Parse(input)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(document.Elements) != 3 {
		t.Fatalf("elements = %d, want 3", len(document.Elements))
	}
	want := []impl.BerElement{
		{Tag: impl.BerTag{Class: impl.ClassUniversal, Constructed: true, Number: 16}, Depth: 0, Offset: 0, Length: 6, Indefinite: false},
		{Tag: impl.BerTag{Class: impl.ClassUniversal, Constructed: false, Number: 2}, Depth: 1, Offset: 2, Length: 1, Indefinite: false},
		{Tag: impl.BerTag{Class: impl.ClassUniversal, Constructed: false, Number: 4}, Depth: 1, Offset: 5, Length: 2, Indefinite: false},
	}
	if !reflect.DeepEqual(document.Elements, want) {
		t.Fatalf("elements = %+v, want %+v", document.Elements, want)
	}
	if document.MaxDepth != 1 {
		t.Fatalf("document depth = %d, want 1", document.MaxDepth)
	}
	sum := sha256.Sum256(input)
	if document.CanonicalDigest != hex.EncodeToString(sum[:]) {
		t.Fatalf("digest = %q, want the sha256 of the canonical encoding", document.CanonicalDigest)
	}
	if ok, err := g.IsCanonical(input); err != nil || !ok {
		t.Fatalf("IsCanonical = %v/%v, want true", ok, err)
	}
	canonical, err := g.Canonical(input)
	if err != nil {
		t.Fatalf("Canonical failed: %v", err)
	}
	if !reflect.DeepEqual(canonical, input) {
		t.Fatalf("Canonical = %v, want the input bytes", canonical)
	}
}

func TestParseRejectsPrimitiveIndefinite(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	_, err := g.Parse([]byte{0x04, 0x80, 0x00, 0x00})
	if !errors.Is(err, impl.ErrIndefinitePrimitive) {
		t.Fatalf("error = %v, want ErrIndefinitePrimitive", err)
	}
	if perr := parsedError(t, err); perr.Depth != 0 || perr.Offset != 0 {
		t.Fatalf("parse error = %+v, want depth 0 at offset 0", perr)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestParseRejectsMissingEOC(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	_, err := g.Parse([]byte{0x30, 0x80, 0x02, 0x01, 0x05})
	if !errors.Is(err, impl.ErrUnbalancedEOC) {
		t.Fatalf("error = %v, want ErrUnbalancedEOC", err)
	}
	perr := parsedError(t, err)
	if perr.Depth != 1 {
		t.Fatalf("reported depth = %d, want 1", perr.Depth)
	}
	if perr.Offset != 5 {
		t.Fatalf("reported offset = %d, want 5", perr.Offset)
	}
}

func TestParseRejectsUnexpectedEOC(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	_, err := g.Parse([]byte{0x00, 0x00})
	if !errors.Is(err, impl.ErrUnexpectedEOC) {
		t.Fatalf("error = %v, want ErrUnexpectedEOC", err)
	}
	if perr := parsedError(t, err); perr.Depth != 0 {
		t.Fatalf("reported depth = %d, want 0", perr.Depth)
	}
}

func TestIndefiniteConstructedIsStructurallyValidButNonCanonical(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	input := []byte{0x30, 0x80, 0x02, 0x01, 0x05, 0x00, 0x00}
	elements, err := g.Inspect(input)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if len(elements) != 2 {
		t.Fatalf("inspected elements = %d, want 2", len(elements))
	}
	if !elements[0].Indefinite || elements[0].Length != -1 || elements[0].Depth != 0 {
		t.Fatalf("outer element = %+v, want an indefinite element at depth 0", elements[0])
	}
	if elements[1].Depth != 1 || elements[1].Tag.Number != 2 {
		t.Fatalf("inner element = %+v, want an integer at depth 1", elements[1])
	}
	if _, err := g.Parse(input); !errors.Is(err, impl.ErrNonCanonical) {
		t.Fatalf("Parse error = %v, want ErrNonCanonical", err)
	}
	canonical, err := g.Canonical(input)
	if err != nil {
		t.Fatalf("Canonical failed: %v", err)
	}
	want := []byte{0x30, 0x03, 0x02, 0x01, 0x05}
	if !reflect.DeepEqual(canonical, want) {
		t.Fatalf("canonical = %v, want %v", canonical, want)
	}
	if ok, err := g.IsCanonical(input); err != nil || ok {
		t.Fatalf("IsCanonical = %v/%v, want false without error", ok, err)
	}
}

func TestParseRejectsLeadingZeroLongForm(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	_, err := g.Parse([]byte{0x04, 0x82, 0x00, 0x02, 0x61, 0x62})
	if !errors.Is(err, impl.ErrNonCanonical) {
		t.Fatalf("error = %v, want ErrNonCanonical", err)
	}
	if stats := g.Stats(); stats.NonCanonical != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one non canonical rejection", stats)
	}
}

func TestParseRejectsNonMinimalScalars(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	for _, payload := range [][]byte{
		{0x02, 0x02, 0x00, 0x05},
		{0x02, 0x02, 0xff, 0xff},
		{0x01, 0x01, 0x01},
		{0x01, 0x02, 0x00, 0xff},
	} {
		if _, err := g.Parse(payload); !errors.Is(err, impl.ErrNonCanonical) {
			t.Fatalf("Parse(%v) error = %v, want ErrNonCanonical", payload, err)
		}
	}
}

func TestParseRejectsTruncatedContent(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	if _, err := g.Parse([]byte{0x04, 0x05, 0x61, 0x62}); !errors.Is(err, impl.ErrTruncated) {
		t.Fatalf("short content error = %v, want ErrTruncated", err)
	}
	if _, err := g.Parse([]byte{0x30, 0x02, 0x04, 0x05, 0x61, 0x62}); !errors.Is(err, impl.ErrTruncated) {
		t.Fatalf("child beyond parent error = %v, want ErrTruncated", err)
	}
}

func TestParseEnforcesElementBudget(t *testing.T) {
	g := newBerGuard(4, 2, 16)
	_, err := g.Parse([]byte{0x02, 0x01, 0x01, 0x02, 0x01, 0x02, 0x02, 0x01, 0x03})
	if !errors.Is(err, impl.ErrElementBudget) {
		t.Fatalf("error = %v, want ErrElementBudget", err)
	}
	if perr := parsedError(t, err); perr.Depth != 0 || perr.Offset != 4 {
		t.Fatalf("parse error = %+v, want depth 0 at offset 4", perr)
	}
}

func TestParseEnforcesDepthBudget(t *testing.T) {
	g := newBerGuard(1, 8, 16)
	input := []byte{0x30, 0x80, 0x30, 0x80, 0x02, 0x01, 0x05, 0x00, 0x00, 0x00, 0x00}
	_, err := g.Parse(input)
	if !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("error = %v, want ErrDepthBudget", err)
	}
	if perr := parsedError(t, err); perr.Depth != 2 {
		t.Fatalf("reported depth = %d, want 2", perr.Depth)
	}
}

func TestParseEnforcesElementLength(t *testing.T) {
	g := newBerGuard(4, 8, 2)
	_, err := g.Parse([]byte{0x04, 0x03, 0x61, 0x62, 0x63})
	if !errors.Is(err, impl.ErrElementLength) {
		t.Fatalf("error = %v, want ErrElementLength", err)
	}
	if perr := parsedError(t, err); perr.Offset != 0 {
		t.Fatalf("reported offset = %d, want 0", perr.Offset)
	}
}

func TestStatsAndSnapshotRestore(t *testing.T) {
	g := newBerGuard(4, 8, 16)
	good := []byte{0x30, 0x06, 0x02, 0x01, 0x05, 0x04, 0x02, 0x61, 0x62}
	if _, err := g.Parse(good); err != nil {
		t.Fatalf("first parse failed: %v", err)
	}
	if _, err := g.Parse(good); err != nil {
		t.Fatalf("second parse failed: %v", err)
	}
	if _, err := g.Parse([]byte{0x04, 0x80, 0x00, 0x00}); !errors.Is(err, impl.ErrIndefinitePrimitive) {
		t.Fatalf("third parse error = %v, want ErrIndefinitePrimitive", err)
	}
	stats := g.Stats()
	if stats.Parsed != 3 || stats.Accepted != 2 || stats.Rejected != 1 || stats.MaxDepth != 1 {
		t.Fatalf("stats = %+v, want two accepted, one rejected and depth 1", stats)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBerGuard(1, 1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != stats {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), stats)
	}
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := restored.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if after := restored.Stats(); after != stats {
		t.Fatalf("stats after malformed restore = %+v, want %+v", after, stats)
	}
	restored.ResetStats()
	if zero := (impl.BerStats{}); restored.Stats() != zero {
		t.Fatalf("stats after reset = %+v, want zero", restored.Stats())
	}
}

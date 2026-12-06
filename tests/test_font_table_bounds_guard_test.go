package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-vuln-08"
)

func defaultFontConfig() impl.FontGuardConfig {
	return impl.FontGuardConfig{MaxTables: 8, MaxDecompressRatio: 300, MaxGlyphDepth: 4, MaxGlyphVertices: 100}
}

func TestParseDirectoryValidatesRequest(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	if _, err := g.ParseDirectory(0, []impl.TableRecord{{Tag: "cmap", Length: 10}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero file size error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.ParseDirectory(100, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty directory error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.ParseDirectory(100, []impl.TableRecord{{Tag: "ab", Length: 10}}); !errors.Is(err, impl.ErrInvalidTag) {
		t.Fatalf("short tag error = %v, want ErrInvalidTag", err)
	}
	dir, err := g.ParseDirectory(100, []impl.TableRecord{{Tag: "cmap", Offset: 0, Length: 10}})
	if err != nil {
		t.Fatalf("valid directory failed: %v", err)
	}
	if dir.FileSize != 100 || len(dir.Tables) != 1 {
		t.Fatalf("directory = %+v, want the checked directory", dir)
	}
	if stats := g.Stats(); stats.Directories != 1 {
		t.Fatalf("directories = %d, want 1", stats.Directories)
	}
}

func TestParseDirectoryRejectsBounds(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	if _, err := g.ParseDirectory(100, []impl.TableRecord{{Tag: "cmap", Offset: 90, Length: 20}}); !errors.Is(err, impl.ErrTableBounds) {
		t.Fatalf("interval past end error = %v, want ErrTableBounds", err)
	}
	if _, err := g.ParseDirectory(100, []impl.TableRecord{{Tag: "cmap", Offset: -1, Length: 10}}); !errors.Is(err, impl.ErrTableBounds) {
		t.Fatalf("negative offset error = %v, want ErrTableBounds", err)
	}
	if _, err := g.ParseDirectory(100, []impl.TableRecord{{Tag: "cmap", Offset: 0, Length: -5}}); !errors.Is(err, impl.ErrTableBounds) {
		t.Fatalf("negative length error = %v, want ErrTableBounds", err)
	}
	if _, err := g.ParseDirectory(100, []impl.TableRecord{{Tag: "cmap", Offset: 90, Length: 10}}); err != nil {
		t.Fatalf("interval ending exactly at the file end failed: %v", err)
	}
}

func TestParseDirectoryRejectsOverlap(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	tables := []impl.TableRecord{
		{Tag: "cmap", Offset: 0, Length: 50},
		{Tag: "glyf", Offset: 40, Length: 60},
	}
	if _, err := g.ParseDirectory(100, tables); !errors.Is(err, impl.ErrTableOverlap) {
		t.Fatalf("overlap error = %v, want ErrTableOverlap", err)
	}
	if stats := g.Stats(); stats.Directories != 0 {
		t.Fatalf("directories = %d, want 0 after a rejected directory", stats.Directories)
	}
}

func TestLoadIsAtomicWhenAGlyphIsRejected(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	dir := impl.TableDirectory{
		FileSize: 100,
		Tables:   []impl.TableRecord{{Tag: "cmap", Offset: 0, Length: 40}},
	}
	glyphs := []impl.GlyphOutline{
		{ID: 1, Points: 10, Depth: 1},
		{ID: 2, Points: 500, Depth: 1},
	}
	if _, err := g.Load(dir, nil, glyphs); !errors.Is(err, impl.ErrGlyphVertices) {
		t.Fatalf("bad glyph error = %v, want ErrGlyphVertices", err)
	}
	if _, ok := g.Table("cmap"); ok {
		t.Fatal("failed load published a table index")
	}
	if stats := g.Stats(); stats.Tables != 0 || stats.Glyphs != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want no tables, no glyphs and one rejection", stats)
	}
}

func TestParseDirectoryEnforcesTableBudget(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(impl.FontGuardConfig{MaxTables: 2, MaxDecompressRatio: 300, MaxGlyphDepth: 4, MaxGlyphVertices: 100})
	tables := []impl.TableRecord{
		{Tag: "cmap", Offset: 0, Length: 10},
		{Tag: "glyf", Offset: 10, Length: 10},
		{Tag: "head", Offset: 20, Length: 10},
	}
	if _, err := g.ParseDirectory(100, tables); !errors.Is(err, impl.ErrTableBudget) {
		t.Fatalf("table budget error = %v, want ErrTableBudget", err)
	}
}

func TestParseDirectoryRejectsDuplicateTags(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	tables := []impl.TableRecord{
		{Tag: "cmap", Offset: 0, Length: 10},
		{Tag: "cmap", Offset: 10, Length: 10},
	}
	if _, err := g.ParseDirectory(100, tables); !errors.Is(err, impl.ErrDuplicateTable) {
		t.Fatalf("duplicate tag error = %v, want ErrDuplicateTable", err)
	}
}

func TestPlanDecompressEnforcesRatio(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	if _, err := g.PlanDecompress(impl.TableRecord{Tag: "glyf", Length: 10, Compressed: true, DeclaredLength: 1000}); !errors.Is(err, impl.ErrDecompressRatio) {
		t.Fatalf("ratio error = %v, want ErrDecompressRatio", err)
	}
	if _, err := g.PlanDecompress(impl.TableRecord{Tag: "glyf", Length: 10, Compressed: true, DeclaredLength: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero declared length error = %v, want ErrInvalidRequest", err)
	}
	budget, err := g.PlanDecompress(impl.TableRecord{Tag: "glyf", Length: 10, Compressed: true, DeclaredLength: 30})
	if err != nil {
		t.Fatalf("at-cap ratio failed: %v", err)
	}
	if budget.Tag != "glyf" || budget.Declared != 30 || budget.Consumed != 0 || budget.Ratio != 300 {
		t.Fatalf("budget = %+v, want declared 30 at ratio 300", budget)
	}
}

func TestPlanDecompressUncompressed(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	budget, err := g.PlanDecompress(impl.TableRecord{Tag: "cmap", Length: 100})
	if err != nil {
		t.Fatalf("uncompressed plan failed: %v", err)
	}
	if budget.Declared != 100 || budget.Ratio != 100 {
		t.Fatalf("budget = %+v, want the stored length at ratio 100", budget)
	}
	updated, err := g.ConsumeDecompress(budget, 100)
	if err != nil {
		t.Fatalf("consume failed: %v", err)
	}
	if updated.Consumed != 100 {
		t.Fatalf("consumed = %d, want 100", updated.Consumed)
	}
}

func TestConsumeDecompressOverrun(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	budget := impl.DecompressBudget{Tag: "glyf", Declared: 100, Consumed: 30, Ratio: 300}
	if _, err := g.ConsumeDecompress(budget, 80); !errors.Is(err, impl.ErrDecompressOverrun) {
		t.Fatalf("overrun error = %v, want ErrDecompressOverrun", err)
	}
	if _, err := g.ConsumeDecompress(budget, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative output error = %v, want ErrInvalidRequest", err)
	}
	updated, err := g.ConsumeDecompress(budget, 70)
	if err != nil {
		t.Fatalf("consume to the declared length failed: %v", err)
	}
	if updated.Consumed != 100 {
		t.Fatalf("consumed = %d, want 100", updated.Consumed)
	}
}

func TestLoadRejectsOverrunAndKeepsIndex(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	dir := impl.TableDirectory{
		FileSize: 100,
		Tables: []impl.TableRecord{
			{Tag: "glyf", Offset: 0, Length: 10, Compressed: true, DeclaredLength: 30},
		},
	}
	if _, err := g.Load(dir, map[string]int{"glyf": 50}, nil); !errors.Is(err, impl.ErrDecompressOverrun) {
		t.Fatalf("overrun error = %v, want ErrDecompressOverrun", err)
	}
	if _, ok := g.Table("glyf"); ok {
		t.Fatal("rejected load published a table index")
	}
	if stats := g.Stats(); stats.Tables != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want no tables and one rejection", stats)
	}
	if _, err := g.Load(dir, map[string]int{"glyf": 30}, nil); err != nil {
		t.Fatalf("exact declared output failed: %v", err)
	}
	if _, ok := g.Table("glyf"); !ok {
		t.Fatal("accepted load did not publish the table")
	}
}

func TestLoadIndexesTablesAndGlyphs(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	dir := impl.TableDirectory{
		FileSize: 100,
		Tables: []impl.TableRecord{
			{Tag: "cmap", Offset: 0, Length: 40},
			{Tag: "glyf", Offset: 40, Length: 10, Compressed: true, DeclaredLength: 30},
		},
	}
	glyphs := []impl.GlyphOutline{
		{ID: 1, Points: 10, Depth: 1},
		{ID: 2, Points: 5, Depth: 2, Composites: []int{1}},
	}
	result, err := g.Load(dir, map[string]int{"glyf": 30}, glyphs)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if result.Glyphs != 2 || result.Budget != 70 {
		t.Fatalf("result = %+v, want two glyphs and a 70 byte budget", result)
	}
	if len(result.Tables) != 2 {
		t.Fatalf("tables = %d, want 2", len(result.Tables))
	}
	view, ok := g.Table("glyf")
	if !ok || view.Offset != 40 || view.Length != 10 || view.End != 50 {
		t.Fatalf("Table(glyf) = %+v/%v, want offset 40 end 50", view, ok)
	}
	stats := g.Stats()
	if stats.Directories != 1 || stats.Tables != 2 || stats.Glyphs != 2 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one directory with two tables and two glyphs", stats)
	}
}

func TestParseGlyphEnforcesPointBudget(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(impl.FontGuardConfig{MaxTables: 8, MaxDecompressRatio: 300, MaxGlyphDepth: 4, MaxGlyphVertices: 50})
	if _, err := g.ParseGlyph(impl.GlyphOutline{ID: 1, Points: 51, Depth: 1}); !errors.Is(err, impl.ErrGlyphVertices) {
		t.Fatalf("point budget error = %v, want ErrGlyphVertices", err)
	}
	if _, err := g.ParseGlyph(impl.GlyphOutline{ID: 2, Points: -1, Depth: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative points error = %v, want ErrInvalidRequest", err)
	}
	glyph, err := g.ParseGlyph(impl.GlyphOutline{ID: 3, Points: 50, Depth: 2})
	if err != nil {
		t.Fatalf("at-cap glyph rejected: %v", err)
	}
	if glyph.ID != 3 || glyph.Points != 50 {
		t.Fatalf("glyph = %+v, want the accepted outline", glyph)
	}
}

func TestParseGlyphEnforcesCompositeRules(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	if _, err := g.ParseGlyph(impl.GlyphOutline{ID: 1, Points: 10, Depth: 1}); err != nil {
		t.Fatalf("base glyph failed: %v", err)
	}
	if _, err := g.ParseGlyph(impl.GlyphOutline{ID: 2, Points: 10, Depth: 2, Composites: []int{1}}); err != nil {
		t.Fatalf("composite glyph failed: %v", err)
	}
	if _, err := g.ParseGlyph(impl.GlyphOutline{ID: 3, Points: 10, Depth: 1, Composites: []int{99}}); !errors.Is(err, impl.ErrGlyphReference) {
		t.Fatalf("unknown reference error = %v, want ErrGlyphReference", err)
	}
	if _, err := g.ParseGlyph(impl.GlyphOutline{ID: 1, Points: 10, Depth: 1}); !errors.Is(err, impl.ErrDuplicateGlyph) {
		t.Fatalf("duplicate glyph error = %v, want ErrDuplicateGlyph", err)
	}
	if _, err := g.ParseGlyph(impl.GlyphOutline{ID: 4, Points: 10, Depth: 5}); !errors.Is(err, impl.ErrGlyphDepth) {
		t.Fatalf("depth budget error = %v, want ErrGlyphDepth", err)
	}
	if stats := g.Stats(); stats.Glyphs != 2 {
		t.Fatalf("glyphs = %d, want 2", stats.Glyphs)
	}
}

func TestConcurrentLoadIsConsistent(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	dir := impl.TableDirectory{
		FileSize: 100,
		Tables: []impl.TableRecord{
			{Tag: "cmap", Offset: 0, Length: 40},
			{Tag: "glyf", Offset: 40, Length: 10, Compressed: true, DeclaredLength: 30},
		},
	}
	glyphs := []impl.GlyphOutline{
		{ID: 1, Points: 10, Depth: 1},
		{ID: 2, Points: 5, Depth: 2, Composites: []int{1}},
	}
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan impl.LoadResult, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.Load(dir, map[string]int{"glyf": 30}, glyphs)
			errs <- err
			results <- result
		}()
	}
	wg.Wait()
	close(errs)
	close(results)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Load error = %v, want nil", err)
		}
	}
	for result := range results {
		if result.Glyphs != 2 || len(result.Tables) != 2 {
			t.Fatalf("result = %+v, want two tables and two glyphs", result)
		}
	}
	stats := g.Stats()
	if stats.Directories != workers || stats.Tables != workers*2 || stats.Glyphs != workers*2 {
		t.Fatalf("stats = %+v, want %d loads", stats, workers)
	}
}

func TestSnapshotRestoreAndBadSnapshot(t *testing.T) {
	g := impl.NewFontTableBoundsGuard(defaultFontConfig())
	dir := impl.TableDirectory{
		FileSize: 100,
		Tables: []impl.TableRecord{
			{Tag: "cmap", Offset: 0, Length: 40},
			{Tag: "glyf", Offset: 40, Length: 10, Compressed: true, DeclaredLength: 30},
		},
	}
	glyphs := []impl.GlyphOutline{{ID: 1, Points: 10, Depth: 1}}
	if _, err := g.Load(dir, map[string]int{"glyf": 30}, glyphs); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want a payload", len(data), err)
	}
	restored := impl.NewFontTableBoundsGuard(defaultFontConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	view, ok := restored.Table("cmap")
	if !ok || view.Offset != 0 || view.End != 40 {
		t.Fatalf("restored Table(cmap) = %+v/%v", view, ok)
	}
	if err := restored.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Table("glyf"); !ok {
		t.Fatal("state after bad restore lost the table index")
	}
}

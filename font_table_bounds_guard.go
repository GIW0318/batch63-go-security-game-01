package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/bits"
	"sort"
	"sync"
)

// Errors reported while checking the table directory, metering decompression
// and walking the glyph outlines.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrTableBudget        = errors.New("table count budget exhausted")
	ErrDuplicateTable     = errors.New("duplicate table tag")
	ErrInvalidTag         = errors.New("table tag must be four printable characters")
	ErrTableBounds        = errors.New("table interval exceeds the file bounds")
	ErrTableOverlap       = errors.New("table intervals overlap")
	ErrDecompressRatio    = errors.New("declared output exceeds the ratio budget")
	ErrDecompressOverrun  = errors.New("actual output exceeds the declared length")
	ErrDecompressUnderrun = errors.New("declared length exceeds the actual output")
	ErrGlyphVertices      = errors.New("glyph point budget exhausted")
	ErrGlyphDepth         = errors.New("composite glyph depth budget exhausted")
	ErrGlyphReference     = errors.New("composite references an unaccepted glyph")
	ErrDuplicateGlyph     = errors.New("glyph identifier already accepted")
	ErrBadSnapshot        = errors.New("malformed font guard snapshot")
)

// FontGuardConfig bounds the table count, the decompression ratio, the glyph
// outline depth and the glyph point count.
type FontGuardConfig struct {
	MaxTables          int
	MaxDecompressRatio int
	MaxGlyphDepth      int
	MaxGlyphVertices   int
}

// TableRecord is one entry of the table directory as declared by the file.
type TableRecord struct {
	Tag            string
	Offset         int
	Length         int
	Compressed     bool
	DeclaredLength int
}

// TableDirectory is one checked directory. FileSize is the whole file size.
type TableDirectory struct {
	FileSize int
	Tables   []TableRecord
}

// TableView is one checked table interval.
type TableView struct {
	Tag    string
	Offset int
	Length int
	End    int
}

// DecompressBudget is the per-table decompression allowance. Ratio is the
// declared output as a percentage of the stored length.
type DecompressBudget struct {
	Tag      string
	Declared int
	Consumed int
	Ratio    int
}

// GlyphOutline is one glyph as declared by the file.
type GlyphOutline struct {
	ID         int
	Points     int
	Depth      int
	Composites []int
}

// LoadResult is the outcome of one whole font load.
type LoadResult struct {
	Tables []TableView
	Glyphs int
	Budget int
}

// FontStats reports what the guard checked and rejected.
type FontStats struct {
	Directories int
	Rejected    int
	Tables      int
	Glyphs      int
}

// FontTableBoundsGuard owns the checked table index and the accepted glyph
// set of the most recent successful load.
type FontTableBoundsGuard struct {
	cfg    FontGuardConfig
	mu     sync.Mutex
	tables map[string]TableView
	glyphs map[int]GlyphOutline
	stats  FontStats
}

// NewFontTableBoundsGuard builds an empty guard with the given bounds.
func NewFontTableBoundsGuard(cfg FontGuardConfig) *FontTableBoundsGuard {
	return &FontTableBoundsGuard{
		cfg:    cfg,
		tables: make(map[string]TableView),
		glyphs: make(map[int]GlyphOutline),
	}
}

// Config returns the bounds the guard was built with.
func (g *FontTableBoundsGuard) Config() FontGuardConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// ParseDirectory validates the table directory against the file size.
func (g *FontTableBoundsGuard) ParseDirectory(fileSize int, tables []TableRecord) (TableDirectory, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	dir, index, err := validateDirectory(fileSize, tables, g.cfg.MaxTables)
	if err != nil {
		return TableDirectory{}, err
	}

	g.tables = index
	g.stats.Directories++
	g.stats.Tables += len(dir.Tables)
	return dir, nil
}

// PlanDecompress reserves the decompression budget of one table.
func (g *FontTableBoundsGuard) PlanDecompress(table TableRecord) (DecompressBudget, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return planDecompress(table, g.cfg.MaxDecompressRatio)
}

// ConsumeDecompress charges actual output against a planned budget.
func (g *FontTableBoundsGuard) ConsumeDecompress(budget DecompressBudget, outLen int) (DecompressBudget, error) {
	return consumeDecompress(budget, outLen)
}

// ParseGlyph validates one glyph outline and its composite references.
func (g *FontTableBoundsGuard) ParseGlyph(glyph GlyphOutline) (GlyphOutline, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	accepted, err := validateGlyph(glyph, g.glyphs, g.cfg)
	if err != nil {
		return GlyphOutline{}, err
	}

	g.glyphs[accepted.ID] = accepted
	g.stats.Glyphs++
	return cloneGlyph(accepted), nil
}

// Load checks the directory, meters every compressed table and parses every
// glyph as one all-or-nothing step.
func (g *FontTableBoundsGuard) Load(dir TableDirectory, outputs map[string]int, glyphs []GlyphOutline) (LoadResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	checked, index, glyphSet, result, err := g.buildLoad(dir, outputs, glyphs)
	if err != nil {
		g.stats.Rejected++
		return LoadResult{}, err
	}

	g.tables = index
	g.glyphs = glyphSet
	g.stats.Directories++
	g.stats.Tables += len(checked.Tables)
	g.stats.Glyphs += len(glyphs)
	return result, nil
}

// Table returns one table view of the most recent successful load.
func (g *FontTableBoundsGuard) Table(tag string) (TableView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	view, ok := g.tables[tag]
	return view, ok
}

// Stats reports checked directories, rejected loads, tables and glyphs.
func (g *FontTableBoundsGuard) Stats() FontStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Snapshot exports the checked table index, accepted glyphs and counters.
func (g *FontTableBoundsGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	tableViews := make([]TableView, 0, len(g.tables))
	for _, view := range g.tables {
		tableViews = append(tableViews, view)
	}
	sort.Slice(tableViews, func(i, j int) bool { return tableViews[i].Tag < tableViews[j].Tag })

	glyphViews := make([]GlyphOutline, 0, len(g.glyphs))
	for _, glyph := range g.glyphs {
		glyphViews = append(glyphViews, cloneGlyph(glyph))
	}
	sort.Slice(glyphViews, func(i, j int) bool { return glyphViews[i].ID < glyphViews[j].ID })

	return json.Marshal(fontGuardSnapshot{
		Format:  fontGuardSnapshotFormat,
		Version: fontGuardSnapshotVersion,
		Config:  g.cfg,
		Tables:  tableViews,
		Glyphs:  glyphViews,
		Stats:   g.stats,
	})
}

// Restore replaces the whole guard state from a snapshot.
func (g *FontTableBoundsGuard) Restore(data []byte) error {
	snap, err := decodeFontGuardSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	tables, glyphs, err := validateFontGuardSnapshot(snap)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.tables = tables
	g.glyphs = glyphs
	g.stats = snap.Stats
	return nil
}

func validateDirectory(fileSize int, tables []TableRecord, maxTables int) (TableDirectory, map[string]TableView, error) {
	if fileSize <= 0 || len(tables) == 0 {
		return TableDirectory{}, nil, ErrInvalidRequest
	}
	if len(tables) > maxTables {
		return TableDirectory{}, nil, ErrTableBudget
	}

	records := make([]TableRecord, len(tables))
	index := make(map[string]TableView, len(tables))
	occupied := make([]TableView, 0, len(tables))
	for i, table := range tables {
		if !validTableTag(table.Tag) {
			return TableDirectory{}, nil, ErrInvalidTag
		}
		if _, exists := index[table.Tag]; exists {
			return TableDirectory{}, nil, ErrDuplicateTable
		}

		end, ok := tableIntervalEnd(fileSize, table.Offset, table.Length)
		if !ok {
			return TableDirectory{}, nil, ErrTableBounds
		}
		view := TableView{
			Tag:    table.Tag,
			Offset: table.Offset,
			Length: table.Length,
			End:    end,
		}

		if table.Length > 0 {
			for _, previous := range occupied {
				if intervalsOverlap(previous, view) {
					return TableDirectory{}, nil, ErrTableOverlap
				}
			}
			occupied = append(occupied, view)
		}

		records[i] = table
		index[table.Tag] = view
	}
	return TableDirectory{FileSize: fileSize, Tables: records}, index, nil
}

func tableIntervalEnd(fileSize, offset, length int) (int, bool) {
	if offset < 0 || length < 0 || length > fileSize || offset > fileSize-length {
		return 0, false
	}
	return offset + length, true
}

func intervalsOverlap(a, b TableView) bool {
	if a.Length == 0 || b.Length == 0 {
		return false
	}
	return a.Offset < b.End && b.Offset < a.End
}

func validTableTag(tag string) bool {
	if len(tag) != 4 {
		return false
	}
	for i := 0; i < len(tag); i++ {
		if tag[i] < 0x20 || tag[i] > 0x7e {
			return false
		}
	}
	return true
}

func planDecompress(table TableRecord, maxRatio int) (DecompressBudget, error) {
	if table.Length < 0 {
		return DecompressBudget{}, ErrInvalidRequest
	}
	if !table.Compressed {
		return DecompressBudget{
			Tag:      table.Tag,
			Declared: table.Length,
			Consumed: 0,
			Ratio:    100,
		}, nil
	}

	if table.DeclaredLength <= 0 {
		return DecompressBudget{}, ErrInvalidRequest
	}
	if table.Length == 0 || maxRatio < 0 || exceedsDecompressRatio(table.DeclaredLength, table.Length, maxRatio) {
		return DecompressBudget{}, ErrDecompressRatio
	}

	return DecompressBudget{
		Tag:      table.Tag,
		Declared: table.DeclaredLength,
		Consumed: 0,
		Ratio:    decompressRatio(table.DeclaredLength, table.Length),
	}, nil
}

func exceedsDecompressRatio(declared, stored, maxRatio int) bool {
	if maxRatio < 0 {
		return true
	}
	hiDeclared, loDeclared := bits.Mul64(uint64(declared), 100)
	hiMax, loMax := bits.Mul64(uint64(maxRatio), uint64(stored))
	if hiDeclared != hiMax {
		return hiDeclared > hiMax
	}
	return loDeclared > loMax
}

func decompressRatio(declared, stored int) int {
	hi, lo := bits.Mul64(uint64(declared), 100)
	quotient, _ := bits.Div64(hi, lo, uint64(stored))
	return int(quotient)
}

func consumeDecompress(budget DecompressBudget, outLen int) (DecompressBudget, error) {
	if outLen < 0 || budget.Declared < 0 || budget.Consumed < 0 {
		return DecompressBudget{}, ErrInvalidRequest
	}
	if budget.Consumed > budget.Declared || outLen > budget.Declared-budget.Consumed {
		return DecompressBudget{}, ErrDecompressOverrun
	}

	budget.Consumed += outLen
	return budget, nil
}

func (g *FontTableBoundsGuard) buildLoad(dir TableDirectory, outputs map[string]int, outlines []GlyphOutline) (TableDirectory, map[string]TableView, map[int]GlyphOutline, LoadResult, error) {
	checked, index, err := validateDirectory(dir.FileSize, dir.Tables, g.cfg.MaxTables)
	if err != nil {
		return TableDirectory{}, nil, nil, LoadResult{}, err
	}

	budgetTotal := 0
	for _, table := range checked.Tables {
		budget, err := planDecompress(table, g.cfg.MaxDecompressRatio)
		if err != nil {
			return TableDirectory{}, nil, nil, LoadResult{}, err
		}

		outLen := table.Length
		if table.Compressed {
			outLen = outputs[table.Tag]
		}
		budget, err = consumeDecompress(budget, outLen)
		if err != nil {
			return TableDirectory{}, nil, nil, LoadResult{}, err
		}
		if budget.Consumed != budget.Declared {
			return TableDirectory{}, nil, nil, LoadResult{}, ErrDecompressUnderrun
		}
		budgetTotal += budget.Consumed
	}

	glyphSet := make(map[int]GlyphOutline, len(outlines))
	for _, outline := range outlines {
		accepted, err := validateGlyph(outline, glyphSet, g.cfg)
		if err != nil {
			return TableDirectory{}, nil, nil, LoadResult{}, err
		}
		glyphSet[accepted.ID] = accepted
	}

	views := make([]TableView, 0, len(index))
	for _, table := range checked.Tables {
		views = append(views, index[table.Tag])
	}
	return checked, index, glyphSet, LoadResult{
		Tables: views,
		Glyphs: len(outlines),
		Budget: budgetTotal,
	}, nil
}

func validateGlyph(glyph GlyphOutline, accepted map[int]GlyphOutline, cfg FontGuardConfig) (GlyphOutline, error) {
	if glyph.Points < 0 {
		return GlyphOutline{}, ErrInvalidRequest
	}
	if glyph.Points > cfg.MaxGlyphVertices {
		return GlyphOutline{}, ErrGlyphVertices
	}
	if glyph.Depth < 0 {
		return GlyphOutline{}, ErrInvalidRequest
	}
	if glyph.Depth > cfg.MaxGlyphDepth {
		return GlyphOutline{}, ErrGlyphDepth
	}
	if _, exists := accepted[glyph.ID]; exists {
		return GlyphOutline{}, ErrDuplicateGlyph
	}
	for _, reference := range glyph.Composites {
		if _, ok := accepted[reference]; !ok {
			return GlyphOutline{}, ErrGlyphReference
		}
	}
	return cloneGlyph(glyph), nil
}

func cloneGlyph(glyph GlyphOutline) GlyphOutline {
	cloned := glyph
	if glyph.Composites != nil {
		cloned.Composites = append([]int(nil), glyph.Composites...)
	}
	return cloned
}

const (
	fontGuardSnapshotFormat  = "gsb.font-table-bounds-guard"
	fontGuardSnapshotVersion = 1
)

type fontGuardSnapshot struct {
	Format  string          `json:"format"`
	Version int             `json:"version"`
	Config  FontGuardConfig `json:"config"`
	Tables  []TableView     `json:"tables"`
	Glyphs  []GlyphOutline  `json:"glyphs"`
	Stats   FontStats       `json:"stats"`
}

func decodeFontGuardSnapshot(data []byte) (*fontGuardSnapshot, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var snap fontGuardSnapshot
	if err := dec.Decode(&snap); err != nil {
		return nil, ErrBadSnapshot
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, ErrBadSnapshot
	}
	if snap.Format != fontGuardSnapshotFormat || snap.Version != fontGuardSnapshotVersion {
		return nil, ErrBadSnapshot
	}
	return &snap, nil
}

func validateFontGuardSnapshot(snap *fontGuardSnapshot) (map[string]TableView, map[int]GlyphOutline, error) {
	if snap.Stats.Directories < 0 || snap.Stats.Rejected < 0 || snap.Stats.Tables < 0 || snap.Stats.Glyphs < 0 {
		return nil, nil, ErrBadSnapshot
	}
	if len(snap.Tables) > snap.Stats.Tables || len(snap.Glyphs) > snap.Stats.Glyphs {
		return nil, nil, ErrBadSnapshot
	}
	if snap.Config.MaxTables >= 0 && len(snap.Tables) > snap.Config.MaxTables {
		return nil, nil, ErrBadSnapshot
	}

	tables := make(map[string]TableView, len(snap.Tables))
	occupied := make([]TableView, 0, len(snap.Tables))
	for _, view := range snap.Tables {
		if !validTableTag(view.Tag) || view.Offset < 0 || view.Length < 0 {
			return nil, nil, ErrBadSnapshot
		}
		if _, exists := tables[view.Tag]; exists {
			return nil, nil, ErrBadSnapshot
		}
		end, ok := tableIntervalEnd(view.End, view.Offset, view.Length)
		if !ok || end != view.End {
			return nil, nil, ErrBadSnapshot
		}
		if view.Length > 0 {
			for _, previous := range occupied {
				if intervalsOverlap(previous, view) {
					return nil, nil, ErrBadSnapshot
				}
			}
			occupied = append(occupied, view)
		}
		tables[view.Tag] = view
	}

	glyphs := make(map[int]GlyphOutline, len(snap.Glyphs))
	for _, glyph := range snap.Glyphs {
		if _, exists := glyphs[glyph.ID]; exists {
			return nil, nil, ErrBadSnapshot
		}
		if glyph.Points < 0 || glyph.Depth < 0 {
			return nil, nil, ErrBadSnapshot
		}
		if snap.Config.MaxGlyphVertices >= 0 && glyph.Points > snap.Config.MaxGlyphVertices {
			return nil, nil, ErrBadSnapshot
		}
		if snap.Config.MaxGlyphDepth >= 0 && glyph.Depth > snap.Config.MaxGlyphDepth {
			return nil, nil, ErrBadSnapshot
		}
		glyphs[glyph.ID] = cloneGlyph(glyph)
	}
	for _, glyph := range glyphs {
		for _, reference := range glyph.Composites {
			if _, ok := glyphs[reference]; !ok {
				return nil, nil, ErrBadSnapshot
			}
		}
	}

	return tables, glyphs, nil
}

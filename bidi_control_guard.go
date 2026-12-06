package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Errors reported while scanning and restoring bidi state.
var (
	ErrBadSource   = errors.New("malformed bidi source")
	ErrBadSnapshot = errors.New("malformed bidi guard snapshot")
)

// The bidirectional control runes handled by the guard.
const (
	RuneLRE = '\u202A'
	RuneRLE = '\u202B'
	RunePDF = '\u202C'
	RuneLRO = '\u202D'
	RuneRLO = '\u202E'
	RuneLRI = '\u2066'
	RuneRLI = '\u2067'
	RuneFSI = '\u2068'
	RunePDI = '\u2069'
)

// BidiClass is the control class of one rune.
type BidiClass int

const (
	BidiClassNone BidiClass = iota
	BidiClassEmbedding
	BidiClassOverride
	BidiClassIsolate
	BidiClassTerminator
)

// BidiGuardConfig carries the bounds applied to one scan. A non-positive
// bound means that the corresponding dimension is unlimited.
type BidiGuardConfig struct {
	MaxDepth     int
	MaxLineRunes int
	MaxEvidence  int
}

// BidiTokenKind classifies one lexical token.
type BidiTokenKind int

const (
	BidiTokenIdentifier BidiTokenKind = iota
	BidiTokenString
	BidiTokenComment
	BidiTokenPunctuation
	BidiTokenOther
)

// BidiToken is one lexical token. String literal text keeps its surrounding
// quotes. Column is the 1-based rune column where the token starts.
type BidiToken struct {
	Kind   BidiTokenKind
	Text   string
	Column int
}

// BidiEvidence records one suspicious or rejected condition. Line and Column
// are the 1-based rune position of the control or token that triggered the
// record. Kind is one of "unclosed", "underflow", "depth", "line-limit",
// "override-in-identifier" or "reorder".
type BidiEvidence struct {
	Line   int
	Column int
	Kind   string
	Detail string
}

// BidiLineVerdict is the outcome for one line. Verdict is "clean",
// "suspicious" or "rejected".
type BidiLineVerdict struct {
	Line      int
	Verdict   string
	OpenDepth int
	Reordered bool
	Tokens    []BidiToken
	Evidence  []BidiEvidence
}

// BidiScanReport aggregates the per-line verdicts of one scan.
type BidiScanReport struct {
	Lines      []BidiLineVerdict
	Suspicious int
	Rejected   int
	Evidence   []BidiEvidence
}

// BidiGuardStats is the cumulative accounting kept by the guard.
type BidiGuardStats struct {
	Lines      int
	Suspicious int
	Rejected   int
	Controls   int
	Evidence   int
}

// BidiControlGuard scans source text for bidirectional control characters. A
// stack is kept per line: LRE and RLE open an embedding, LRO and RLO open an
// override, LRI, RLI and FSI open an isolate, PDF closes the nearest open
// embedding or override and PDI closes the nearest open isolate. A terminator
// that does not match the nearest open control is an underflow and rejects the
// line; a control left open at the end of a line makes the line suspicious.
// Controls are honoured inside identifiers, string literals and comments. A
// line is reordered when the identifier and string token sequence obtained by
// treating controls as separators differs from the sequence obtained after the
// controls are removed; reordered lines are suspicious.
type BidiControlGuard struct {
	mu       sync.Mutex
	cfg      BidiGuardConfig
	stats    BidiGuardStats
	evidence []BidiEvidence
}

// NewBidiControlGuard builds an empty guard with the given bounds.
func NewBidiControlGuard(cfg BidiGuardConfig) *BidiControlGuard {
	return &BidiControlGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *BidiControlGuard) Config() BidiGuardConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// ClassifyRune returns the control class of one rune.
func (g *BidiControlGuard) ClassifyRune(r rune) BidiClass {
	return classifyRune(r)
}

func classifyRune(r rune) BidiClass {
	switch r {
	case RuneLRE, RuneRLE:
		return BidiClassEmbedding
	case RuneLRO, RuneRLO:
		return BidiClassOverride
	case RuneLRI, RuneRLI, RuneFSI:
		return BidiClassIsolate
	case RunePDF, RunePDI:
		return BidiClassTerminator
	default:
		return BidiClassNone
	}
}

func isBidiControl(r rune) bool {
	return classifyRune(r) != BidiClassNone
}

type bidiStackEntry struct {
	class  BidiClass
	rune   rune
	column int
}

func terminalMatches(open BidiClass, term rune) bool {
	switch term {
	case RunePDF:
		return open == BidiClassEmbedding || open == BidiClassOverride
	case RunePDI:
		return open == BidiClassIsolate
	default:
		return false
	}
}

// ScanLine scans one line and returns its verdict. Line numbers are caller
// supplied and reported back in evidence. ScanLine does not change the
// cumulative accounting; Scan does.
func (g *BidiControlGuard) ScanLine(line string, number int) BidiLineVerdict {
	g.mu.Lock()
	cfg := g.cfg
	g.mu.Unlock()
	return scanBidiLine(cfg, line, number).verdict
}

// Scan splits the source on newlines and scans every line independently.
func (g *BidiControlGuard) Scan(source string) (BidiScanReport, error) {
	if !utf8.ValidString(source) {
		return BidiScanReport{}, ErrBadSource
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	cfg := g.cfg
	lines := splitSourceLines(source)
	report := BidiScanReport{Lines: make([]BidiLineVerdict, 0, len(lines))}
	reportCap := evidenceLimit(cfg.MaxEvidence)
	totalControls := 0

	for i, line := range lines {
		audit := scanBidiLine(cfg, line, i+1)
		verdict := audit.verdict
		report.Lines = append(report.Lines, verdict)
		totalControls += audit.controls

		switch verdict.Verdict {
		case "suspicious":
			report.Suspicious++
		case "rejected":
			report.Rejected++
		}

		for _, ev := range verdict.Evidence {
			if reportCap > 0 && len(report.Evidence) >= reportCap {
				break
			}
			report.Evidence = append(report.Evidence, ev)
		}
		for _, ev := range verdict.Evidence {
			if cfg.MaxEvidence > 0 && len(g.evidence) >= cfg.MaxEvidence {
				break
			}
			g.evidence = append(g.evidence, ev)
		}
	}

	g.stats.Lines += len(lines)
	g.stats.Suspicious += report.Suspicious
	g.stats.Rejected += report.Rejected
	g.stats.Controls += totalControls
	g.stats.Evidence = len(g.evidence)

	return report, nil
}

func evidenceLimit(max int) int {
	if max <= 0 {
		return 0
	}
	return max
}

func splitSourceLines(source string) []string {
	if source == "" {
		return nil
	}
	lines := strings.Split(source, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

type bidiLineAudit struct {
	verdict  BidiLineVerdict
	controls int
}

func scanBidiLine(cfg BidiGuardConfig, line string, number int) bidiLineAudit {
	runes := []rune(line)
	evidence := newEvidenceSet(cfg.MaxEvidence)
	rejected := false
	suspicious := false

	if cfg.MaxLineRunes > 0 && len(runes) > cfg.MaxLineRunes {
		rejected = true
		evidence.add(BidiEvidence{
			Line:   number,
			Column: cfg.MaxLineRunes + 1,
			Kind:   "line-limit",
			Detail: fmt.Sprintf("line has %d runes; limit is %d", len(runes), cfg.MaxLineRunes),
		})
	}

	stack := make([]bidiStackEntry, 0)
	overflowOpen := 0
	overflowFirstColumn := 0
	depthRecorded := false
	controls := 0

	for i, r := range runes {
		class := classifyRune(r)
		if class == BidiClassNone {
			continue
		}
		controls++
		column := i + 1

		switch class {
		case BidiClassEmbedding, BidiClassOverride, BidiClassIsolate:
			if cfg.MaxDepth > 0 && len(stack)+overflowOpen >= cfg.MaxDepth {
				overflowOpen++
				rejected = true
				if !depthRecorded {
					depthRecorded = true
					overflowFirstColumn = column
					evidence.add(BidiEvidence{
						Line:   number,
						Column: column,
						Kind:   "depth",
						Detail: fmt.Sprintf("nesting depth exceeds %d", cfg.MaxDepth),
					})
				}
				continue
			}
			stack = append(stack, bidiStackEntry{class: class, rune: r, column: column})

		case BidiClassTerminator:
			if overflowOpen > 0 {
				overflowOpen--
				continue
			}
			if len(stack) == 0 {
				rejected = true
				evidence.add(BidiEvidence{
					Line:   number,
					Column: column,
					Kind:   "underflow",
					Detail: fmt.Sprintf("%U has no matching opening control", r),
				})
				continue
			}

			top := stack[len(stack)-1]
			if terminalMatches(top.class, r) {
				stack = stack[:len(stack)-1]
				continue
			}
			rejected = true
			evidence.add(BidiEvidence{
				Line:   number,
				Column: column,
				Kind:   "underflow",
				Detail: fmt.Sprintf("%U does not match nearest opener %U", r, top.rune),
			})
		}
	}

	openDepth := len(stack) + overflowOpen
	if openDepth > 0 {
		suspicious = true
		for _, frame := range stack {
			evidence.add(BidiEvidence{
				Line:   number,
				Column: frame.column,
				Kind:   "unclosed",
				Detail: fmt.Sprintf("%U is still open at end of line", frame.rune),
			})
		}
		if overflowOpen > 0 {
			evidence.add(BidiEvidence{
				Line:   number,
				Column: overflowFirstColumn,
				Kind:   "unclosed",
				Detail: fmt.Sprintf("%d additional control(s) remain open", overflowOpen),
			})
		}
	}

	reordered := false
	displayTokens := lexRunes(runes, true)
	logicalTokens := lexRunes(stripRunes(runes), false)
	if !sameTokenSequence(displayTokens, logicalTokens) {
		reordered = true
		suspicious = true
		firstControl := firstBidiColumn(runes)
		evidence.add(BidiEvidence{
			Line:   number,
			Column: firstControl,
			Kind:   "reorder",
			Detail: "control-separated identifier/string tokens differ from logical tokens",
		})
	}

	overrideToken := 0
	logicalOffset := 0
	for i, r := range runes {
		if classifyRune(r) == BidiClassOverride && logicalOffset > 0 {
			for overrideToken < len(logicalTokens) && logicalTokens[overrideToken].end <= logicalOffset-1 {
				overrideToken++
			}
			if overrideToken < len(logicalTokens) &&
				logicalTokens[overrideToken].kind == BidiTokenIdentifier &&
				logicalTokens[overrideToken].start <= logicalOffset-1 &&
				logicalOffset < logicalTokens[overrideToken].end {
				evidence.add(BidiEvidence{
					Line:   number,
					Column: i + 1,
					Kind:   "override-in-identifier",
					Detail: fmt.Sprintf("%U occurs inside an identifier", r),
				})
			}
		}
		if !isBidiControl(r) {
			logicalOffset++
		}
	}

	if cfg.MaxEvidence > 0 && len(evidence.items) > cfg.MaxEvidence {
		evidence.items = evidence.items[:cfg.MaxEvidence]
	}

	verdict := "clean"
	if rejected {
		verdict = "rejected"
	} else if suspicious {
		verdict = "suspicious"
	}

	return bidiLineAudit{
		verdict: BidiLineVerdict{
			Line:      number,
			Verdict:   verdict,
			OpenDepth: openDepth,
			Reordered: reordered,
			Tokens:    publicTokens(displayTokens),
			Evidence:  evidence.sorted(),
		},
		controls: controls,
	}
}

type bidiEvidenceSet struct {
	limit int
	items []BidiEvidence
}

func newEvidenceSet(limit int) *bidiEvidenceSet {
	return &bidiEvidenceSet{limit: limit, items: make([]BidiEvidence, 0)}
}

func (s *bidiEvidenceSet) add(ev BidiEvidence) {
	if s.limit <= 0 {
		s.items = append(s.items, ev)
		return
	}
	at := sort.Search(len(s.items), func(i int) bool {
		if s.items[i].Line != ev.Line {
			return s.items[i].Line > ev.Line
		}
		return s.items[i].Column > ev.Column
	})
	s.items = append(s.items, BidiEvidence{})
	copy(s.items[at+1:], s.items[at:])
	s.items[at] = ev
	if len(s.items) > s.limit {
		s.items = s.items[:s.limit]
	}
}

func (s *bidiEvidenceSet) sorted() []BidiEvidence {
	sort.SliceStable(s.items, func(i, j int) bool {
		if s.items[i].Line != s.items[j].Line {
			return s.items[i].Line < s.items[j].Line
		}
		return s.items[i].Column < s.items[j].Column
	})
	return s.items
}

func stripRunes(runes []rune) []rune {
	out := make([]rune, 0, len(runes))
	for _, r := range runes {
		if !isBidiControl(r) {
			out = append(out, r)
		}
	}
	return out
}

func firstBidiColumn(runes []rune) int {
	for i, r := range runes {
		if isBidiControl(r) {
			return i + 1
		}
	}
	return 1
}

func sameTokenSequence(a, b []lexToken) bool {
	var ai, bi int
	for {
		for ai < len(a) && !reorderTokenKind(a[ai].kind) {
			ai++
		}
		for bi < len(b) && !reorderTokenKind(b[bi].kind) {
			bi++
		}
		if ai == len(a) || bi == len(b) {
			return ai == len(a) && bi == len(b)
		}
		if a[ai].kind != b[bi].kind || a[ai].text != b[bi].text {
			return false
		}
		ai++
		bi++
	}
}

func reorderTokenKind(kind BidiTokenKind) bool {
	return kind == BidiTokenIdentifier || kind == BidiTokenString
}

// Tokenize splits one line into tokens. A control character terminates the
// current token and starts a new one.
func (g *BidiControlGuard) Tokenize(line string) []BidiToken {
	return publicTokens(lexRunes([]rune(line), true))
}

// LogicalTokens returns the tokens of one line after removing every control
// character.
func (g *BidiControlGuard) LogicalTokens(line string) []BidiToken {
	return publicTokens(lexRunes(stripRunes([]rune(line)), false))
}

func publicTokens(tokens []lexToken) []BidiToken {
	if len(tokens) == 0 {
		return nil
	}
	out := make([]BidiToken, len(tokens))
	for i, tok := range tokens {
		out[i] = BidiToken{Kind: tok.kind, Text: tok.text, Column: tok.start + 1}
	}
	return out
}

// Strip removes every bidirectional control character and keeps all other
// runes in their original order.
func (g *BidiControlGuard) Strip(source string) string {
	var out strings.Builder
	out.Grow(len(source))
	for i := 0; i < len(source); {
		r, size := utf8.DecodeRuneInString(source[i:])
		if size == 0 {
			break
		}
		if !isBidiControl(r) {
			out.WriteString(source[i : i+size])
		}
		i += size
	}
	return out.String()
}

// Evidence returns the evidence records kept so far, oldest first.
func (g *BidiControlGuard) Evidence() []BidiEvidence {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.evidence) == 0 {
		return nil
	}
	return append([]BidiEvidence(nil), g.evidence...)
}

// Stats returns the cumulative accounting.
func (g *BidiControlGuard) Stats() BidiGuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Reset clears the cumulative accounting and the kept evidence without
// touching the bounds.
func (g *BidiControlGuard) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stats = BidiGuardStats{}
	g.evidence = nil
}

const bidiSnapshotVersion = 1

type bidiSnapshot struct {
	Version  int             `json:"version"`
	Config   BidiGuardConfig `json:"config"`
	Stats    BidiGuardStats  `json:"stats"`
	Evidence []BidiEvidence  `json:"evidence"`
}

// Snapshot exports the bounds, the cumulative accounting and the kept
// evidence.
func (g *BidiControlGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return json.Marshal(bidiSnapshot{
		Version:  bidiSnapshotVersion,
		Config:   g.cfg,
		Stats:    g.stats,
		Evidence: g.evidence,
	})
}

// Restore replaces the bounds, the cumulative accounting and the kept
// evidence from a snapshot.
func (g *BidiControlGuard) Restore(data []byte) error {
	var snap bidiSnapshot
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&snap); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("%w: trailing data", ErrBadSnapshot)
		}
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(snap); err != nil {
		return err
	}

	evidence := append([]BidiEvidence(nil), snap.Evidence...)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.stats = snap.Stats
	g.evidence = evidence
	return nil
}

func validateSnapshot(snap bidiSnapshot) error {
	if snap.Version != bidiSnapshotVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrBadSnapshot, snap.Version)
	}
	if snap.Stats.Lines < 0 || snap.Stats.Suspicious < 0 || snap.Stats.Rejected < 0 ||
		snap.Stats.Controls < 0 || snap.Stats.Evidence < 0 {
		return fmt.Errorf("%w: negative statistic", ErrBadSnapshot)
	}
	if snap.Stats.Suspicious > snap.Stats.Lines || snap.Stats.Rejected > snap.Stats.Lines ||
		snap.Stats.Lines-snap.Stats.Suspicious < snap.Stats.Rejected {
		return fmt.Errorf("%w: inconsistent line counts", ErrBadSnapshot)
	}
	if snap.Stats.Evidence != len(snap.Evidence) {
		return fmt.Errorf("%w: inconsistent evidence count", ErrBadSnapshot)
	}
	if snap.Config.MaxEvidence > 0 && len(snap.Evidence) > snap.Config.MaxEvidence {
		return fmt.Errorf("%w: evidence exceeds its cap", ErrBadSnapshot)
	}
	for _, ev := range snap.Evidence {
		if ev.Kind == "" || ev.Column < 1 {
			return fmt.Errorf("%w: invalid evidence record", ErrBadSnapshot)
		}
	}
	return nil
}

type lexState int

const (
	lexNormal lexState = iota
	lexString
	lexLineComment
	lexBlockComment
)

type lexToken struct {
	kind  BidiTokenKind
	text  string
	start int
	end   int
}

func lexRunes(runes []rune, splitControls bool) []lexToken {
	var tokens []lexToken
	var buf []rune
	start := -1
	kind := BidiTokenOther
	state := lexNormal
	var quote rune
	escaped := false

	reset := func() {
		buf = buf[:0]
		start = -1
	}
	ensure := func(k BidiTokenKind, at int) {
		if start < 0 {
			start = at
			kind = k
		}
	}
	flush := func(at int) {
		if start < 0 || len(buf) == 0 {
			reset()
			return
		}
		tokens = append(tokens, lexToken{kind: kind, text: string(buf), start: start, end: at})
		reset()
	}
	consumeIdent := func(i *int) {
		ensure(BidiTokenIdentifier, *i)
		for *i < len(runes) && isIdentifierContinue(runes[*i]) {
			if splitControls && isBidiControl(runes[*i]) {
				break
			}
			buf = append(buf, runes[*i])
			*i++
		}
		flush(*i)
	}
	consumeNumber := func(i *int) {
		ensure(BidiTokenOther, *i)
		for *i < len(runes) && isNumberContinue(runes[*i]) {
			if splitControls && isBidiControl(runes[*i]) {
				break
			}
			buf = append(buf, runes[*i])
			*i++
		}
		flush(*i)
	}

	for i := 0; i < len(runes); {
		r := runes[i]
		if splitControls && isBidiControl(r) {
			flush(i)
			i++
			continue
		}

		switch state {
		case lexString:
			ensure(BidiTokenString, i)
			if escaped {
				buf = append(buf, r)
				escaped = false
				i++
				continue
			}
			if r == '\\' && quote != '`' {
				buf = append(buf, r)
				escaped = true
				i++
				continue
			}
			buf = append(buf, r)
			i++
			if r == quote {
				flush(i)
				state = lexNormal
			}

		case lexLineComment:
			ensure(BidiTokenComment, i)
			buf = append(buf, r)
			i++

		case lexBlockComment:
			ensure(BidiTokenComment, i)
			if r == '*' && i+1 < len(runes) && runes[i+1] == '/' {
				buf = append(buf, r, runes[i+1])
				i += 2
				flush(i)
				state = lexNormal
				continue
			}
			buf = append(buf, r)
			i++

		case lexNormal:
			if unicode.IsSpace(r) {
				reset()
				i++
				continue
			}
			if r == '/' && i+1 < len(runes) && runes[i+1] == '/' {
				reset()
				ensure(BidiTokenComment, i)
				buf = append(buf, '/', '/')
				i += 2
				state = lexLineComment
				continue
			}
			if r == '/' && i+1 < len(runes) && runes[i+1] == '*' {
				reset()
				ensure(BidiTokenComment, i)
				buf = append(buf, '/', '*')
				i += 2
				state = lexBlockComment
				continue
			}
			if r == '"' || r == '\'' || r == '`' {
				reset()
				ensure(BidiTokenString, i)
				buf = append(buf, r)
				quote = r
				escaped = false
				i++
				state = lexString
				continue
			}
			if isIdentifierStart(r) {
				reset()
				consumeIdent(&i)
				continue
			}
			if unicode.IsDigit(r) {
				reset()
				consumeNumber(&i)
				continue
			}

			reset()
			ensure(BidiTokenPunctuation, i)
			buf = append(buf, r)
			i++
			flush(i)
		}
	}

	flush(len(runes))
	return tokens
}

func isIdentifierStart(r rune) bool {
	return r == '_' || unicode.IsLetter(r)
}

func isIdentifierContinue(r rune) bool {
	return isIdentifierStart(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

func isNumberContinue(r rune) bool {
	return unicode.IsDigit(r) || unicode.IsLetter(r) || r == '_' || r == '.' ||
		r == '+' || r == '-'
}

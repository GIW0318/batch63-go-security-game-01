package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Errors reported while appending session establishment segments.
var (
	ErrInvalidSegment    = errors.New("invalid transcript segment")
	ErrUnexpectedSegment = errors.New("segment does not match the expected position")
	ErrDigestMismatch    = errors.New("transcript digest mismatch")
	ErrDialectMismatch   = errors.New("transcript dialect mismatch")
	ErrNoSharedDialect   = errors.New("no shared dialect")
	ErrChainIncomplete   = errors.New("transcript chain is incomplete")
	ErrChainComplete     = errors.New("transcript chain is complete")
	ErrChainBroken       = errors.New("transcript chain is broken")
	ErrTranscriptBudget  = errors.New("transcript byte budget exhausted")
	ErrBadSnapshot       = errors.New("malformed transcript snapshot")
)

// The four segments of the session establishment transcript, in the only
// order the chain accepts.
const (
	KindNegotiateRequest  = "negotiate_request"
	KindNegotiateResponse = "negotiate_response"
	KindSessionSetup1     = "session_setup_1"
	KindSessionSetup2     = "session_setup_2"
)

const (
	phaseIdle              = "idle"
	phaseNegotiateStarted  = "negotiate_started"
	phaseNegotiateReplied  = "negotiate_replied"
	phaseFirstSetup        = "first_setup"
	phaseComplete          = "complete"
	phaseBroken            = "broken"
	transcriptSnapshotV1   = "smb-session-transcript/v1"
	transcriptDomainPrefix = "gsb/smb-session-transcript/v1"
)

// TranscriptConfig carries the registered dialects and the byte budget.
type TranscriptConfig struct {
	SupportedDialects  []string
	MaxTranscriptBytes int
}

// Field is one ordered name/value pair of a transcript segment.
type Field struct {
	Name  string
	Value string
}

// Segment is one message of the transcript together with the rolling digest
// that covers every segment up to and including this one.
type Segment struct {
	Kind    string
	Dialect string
	Fields  []Field
	Digest  []byte

	offeredDialects []string
}

// TranscriptStatus describes the current state of the chain.
type TranscriptStatus struct {
	Phase         string
	Dialect       string
	Segments      int
	Digest        []byte
	Authenticated bool
}

// TranscriptStats reports the accepted and rejected segment counts.
type TranscriptStats struct {
	Appended int
	Rejected int
	Bytes    int
}

// SmbSessionTranscript owns one rolling transcript chain.
type SmbSessionTranscript struct {
	cfg       TranscriptConfig
	mu        sync.Mutex
	supported map[string]struct{}
	offered   []string
	selected  string
	segments  []Segment
	digest    []byte
	bytes     int
	appended  int
	rejected  int
	broken    bool
}

// NewSmbSessionTranscript builds an idle transcript with the given dialects
// and byte budget.
func NewSmbSessionTranscript(cfg TranscriptConfig) *SmbSessionTranscript {
	cfg.SupportedDialects = cloneStrings(cfg.SupportedDialects)
	supported := make(map[string]struct{}, len(cfg.SupportedDialects))
	for _, dialect := range cfg.SupportedDialects {
		supported[dialect] = struct{}{}
	}
	return &SmbSessionTranscript{
		cfg:       cfg,
		supported: supported,
		digest:    fixedStartDigest(),
	}
}

// Config returns the dialects and byte budget the transcript was built with.
func (t *SmbSessionTranscript) Config() TranscriptConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	cfg := t.cfg
	cfg.SupportedDialects = cloneStrings(t.cfg.SupportedDialects)
	return cfg
}

// Negotiate starts the chain with the negotiate request segment and records
// the dialects proposed by the initiator.
func (t *SmbSessionTranscript) Negotiate(dialects []string, fields []Field) (Segment, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if err := t.checkExpectedLocked(KindNegotiateRequest); err != nil {
		return Segment{}, err
	}
	offered, err := canonicalDialects(dialects)
	if err != nil {
		return Segment{}, t.rejectLocked(err, false)
	}
	if !t.hasSharedDialectLocked(offered) {
		return Segment{}, t.rejectLocked(ErrNoSharedDialect, false)
	}
	canonicalFields, err := canonicalFields(fields)
	if err != nil {
		return Segment{}, t.rejectLocked(err, false)
	}
	return t.commitNewLocked(Segment{
		Kind:            KindNegotiateRequest,
		Fields:          canonicalFields,
		offeredDialects: cloneStrings(offered),
	})
}

// NegotiateReply selects one offered dialect and appends the negotiate
// response segment.
func (t *SmbSessionTranscript) NegotiateReply(dialect string, fields []Field) (Segment, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if err := t.checkExpectedLocked(KindNegotiateResponse); err != nil {
		return Segment{}, err
	}
	if strings.TrimSpace(dialect) == "" || !t.isOfferedLocked(dialect) || !t.isSupportedLocked(dialect) {
		return Segment{}, t.rejectLocked(ErrDialectMismatch, false)
	}
	canonicalFields, err := canonicalFields(fields)
	if err != nil {
		return Segment{}, t.rejectLocked(err, false)
	}
	return t.commitNewLocked(Segment{
		Kind:    KindNegotiateResponse,
		Dialect: dialect,
		Fields:  canonicalFields,
	})
}

// FirstSetup appends the first session setup segment.
func (t *SmbSessionTranscript) FirstSetup(fields []Field) (Segment, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if err := t.checkExpectedLocked(KindSessionSetup1); err != nil {
		return Segment{}, err
	}
	canonicalFields, err := canonicalFields(fields)
	if err != nil {
		return Segment{}, t.rejectLocked(err, false)
	}
	return t.commitNewLocked(Segment{
		Kind:    KindSessionSetup1,
		Dialect: t.selected,
		Fields:  canonicalFields,
	})
}

// SecondSetup appends the second session setup segment and completes the
// chain.
func (t *SmbSessionTranscript) SecondSetup(fields []Field) (Segment, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if err := t.checkExpectedLocked(KindSessionSetup2); err != nil {
		return Segment{}, err
	}
	canonicalFields, err := canonicalFields(fields)
	if err != nil {
		return Segment{}, t.rejectLocked(err, false)
	}
	return t.commitNewLocked(Segment{
		Kind:    KindSessionSetup2,
		Dialect: t.selected,
		Fields:  canonicalFields,
	})
}

// Append verifies and appends an externally built segment.
func (t *SmbSessionTranscript) Append(seg Segment) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	expected := expectedKind(len(t.segments))
	if t.broken {
		t.rejected++
		return ErrChainBroken
	}
	if len(t.segments) == 4 {
		t.rejected++
		return ErrChainComplete
	}
	if seg.Kind != expected {
		t.rejected++
		t.broken = true
		return ErrUnexpectedSegment
	}

	normalized, err := t.normalizeAppendedLocked(seg, expected)
	if err != nil {
		t.rejected++
		return err
	}
	payload, size := canonicalSegmentBytes(normalized)
	if err := t.checkBudgetLocked(size); err != nil {
		t.rejected++
		return err
	}
	expectedDigest := digestAfter(t.digest, payload)
	if !bytes.Equal(seg.Digest, expectedDigest) {
		t.rejected++
		t.broken = true
		return ErrDigestMismatch
	}
	t.acceptLocked(normalized, size, expectedDigest)
	return nil
}

// ExpectedDigest returns the digest the next segment must chain from.
func (t *SmbSessionTranscript) ExpectedDigest() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return cloneBytes(t.digest)
}

// Status reports the current phase, dialect, segment count and digest.
func (t *SmbSessionTranscript) Status() TranscriptStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	return TranscriptStatus{
		Phase:         t.phaseLocked(),
		Dialect:       t.selected,
		Segments:      len(t.segments),
		Digest:        cloneBytes(t.digest),
		Authenticated: !t.broken && len(t.segments) == 4,
	}
}

// Verify recomputes the whole chain.
func (t *SmbSessionTranscript) Verify() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.broken {
		return ErrChainBroken
	}
	if len(t.segments) != 4 {
		return ErrChainIncomplete
	}
	digest := fixedStartDigest()
	for i := range t.segments {
		payload, _ := canonicalSegmentBytes(t.segments[i])
		digest = digestAfter(digest, payload)
		if !bytes.Equal(t.segments[i].Digest, digest) {
			t.broken = true
			return ErrDigestMismatch
		}
	}
	return nil
}

// Stats reports the appended and rejected counts and the accumulated bytes.
func (t *SmbSessionTranscript) Stats() TranscriptStats {
	t.mu.Lock()
	defer t.mu.Unlock()
	return TranscriptStats{
		Appended: t.appended,
		Rejected: t.rejected,
		Bytes:    t.bytes,
	}
}

// Snapshot exports the chain state.
func (t *SmbSessionTranscript) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	state := snapshotState{
		SupportedDialects:  cloneStrings(t.cfg.SupportedDialects),
		MaxTranscriptBytes: t.cfg.MaxTranscriptBytes,
		OfferedDialects:    cloneStrings(t.offered),
		SelectedDialect:    t.selected,
		Digest:             cloneBytes(t.digest),
		Bytes:              t.bytes,
		Appended:           t.appended,
		Rejected:           t.rejected,
		Broken:             t.broken,
		Segments:           make([]snapshotSegment, 0, len(t.segments)),
	}
	for _, seg := range t.segments {
		state.Segments = append(state.Segments, snapshotSegment{
			Kind:            seg.Kind,
			Dialect:         seg.Dialect,
			Fields:          cloneFields(seg.Fields),
			Digest:          cloneBytes(seg.Digest),
			OfferedDialects: cloneStrings(seg.offeredDialects),
		})
	}
	return json.Marshal(snapshotEnvelope{Version: transcriptSnapshotV1, State: state})
}

// Restore replaces the chain state from a snapshot.
func (t *SmbSessionTranscript) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var envelope snapshotEnvelope
	if err := decoder.Decode(&envelope); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if envelope.Version != transcriptSnapshotV1 {
		return ErrBadSnapshot
	}

	state, err := validateSnapshot(envelope.State)
	if err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.cfg = TranscriptConfig{
		SupportedDialects:  cloneStrings(state.cfg.SupportedDialects),
		MaxTranscriptBytes: state.cfg.MaxTranscriptBytes,
	}
	t.supported = state.supported
	t.offered = cloneStrings(state.offered)
	t.selected = state.selected
	t.segments = cloneSegments(state.segments)
	t.digest = cloneBytes(state.digest)
	t.bytes = state.bytes
	t.appended = state.appended
	t.rejected = state.rejected
	t.broken = state.broken
	return nil
}

func (t *SmbSessionTranscript) checkExpectedLocked(kind string) error {
	if t.broken {
		t.rejected++
		return ErrChainBroken
	}
	if len(t.segments) == 4 {
		t.rejected++
		return ErrChainComplete
	}
	if kind != expectedKind(len(t.segments)) {
		t.rejected++
		t.broken = true
		return ErrUnexpectedSegment
	}
	return nil
}

func (t *SmbSessionTranscript) rejectLocked(err error, broken bool) error {
	t.rejected++
	if broken {
		t.broken = true
	}
	return err
}

func (t *SmbSessionTranscript) commitNewLocked(seg Segment) (Segment, error) {
	payload, size := canonicalSegmentBytes(seg)
	if err := t.checkBudgetLocked(size); err != nil {
		t.rejected++
		return Segment{}, err
	}
	digest := digestAfter(t.digest, payload)
	seg.Digest = digest
	t.acceptLocked(seg, size, digest)
	return cloneSegment(seg), nil
}

func (t *SmbSessionTranscript) acceptLocked(seg Segment, size int, digest []byte) {
	seg.Fields = cloneFields(seg.Fields)
	seg.Digest = cloneBytes(digest)
	seg.offeredDialects = cloneStrings(seg.offeredDialects)
	switch seg.Kind {
	case KindNegotiateRequest:
		t.offered = cloneStrings(seg.offeredDialects)
	case KindNegotiateResponse:
		t.selected = seg.Dialect
	}
	t.segments = append(t.segments, seg)
	t.digest = cloneBytes(digest)
	t.bytes += size
	t.appended++
}

func (t *SmbSessionTranscript) normalizeAppendedLocked(seg Segment, expected string) (Segment, error) {
	canonicalFields, err := canonicalFields(seg.Fields)
	if err != nil {
		return Segment{}, err
	}
	normalized := Segment{
		Kind:    seg.Kind,
		Dialect: seg.Dialect,
		Fields:  canonicalFields,
		Digest:  cloneBytes(seg.Digest),
	}
	switch expected {
	case KindNegotiateRequest:
		if seg.Dialect != "" {
			return Segment{}, ErrInvalidSegment
		}
		offered, err := canonicalDialects(seg.offeredDialects)
		if err != nil {
			return Segment{}, err
		}
		if !t.hasSharedDialectLocked(offered) {
			return Segment{}, ErrNoSharedDialect
		}
		normalized.Dialect = ""
		normalized.offeredDialects = cloneStrings(offered)
	case KindNegotiateResponse:
		if seg.Dialect == "" || !t.isOfferedLocked(seg.Dialect) || !t.isSupportedLocked(seg.Dialect) {
			return Segment{}, ErrDialectMismatch
		}
	case KindSessionSetup1, KindSessionSetup2:
		if seg.Dialect != t.selected {
			return Segment{}, ErrDialectMismatch
		}
	}
	return normalized, nil
}

func (t *SmbSessionTranscript) checkBudgetLocked(size int) error {
	if t.cfg.MaxTranscriptBytes > 0 && t.bytes+size > t.cfg.MaxTranscriptBytes {
		return ErrTranscriptBudget
	}
	return nil
}

func (t *SmbSessionTranscript) hasSharedDialectLocked(dialects []string) bool {
	for _, dialect := range dialects {
		if _, ok := t.supported[dialect]; ok {
			return true
		}
	}
	return false
}

func (t *SmbSessionTranscript) isOfferedLocked(dialect string) bool {
	for _, offered := range t.offered {
		if offered == dialect {
			return true
		}
	}
	return false
}

func (t *SmbSessionTranscript) isSupportedLocked(dialect string) bool {
	_, ok := t.supported[dialect]
	return ok
}

func (t *SmbSessionTranscript) phaseLocked() string {
	if t.broken {
		return phaseBroken
	}
	switch len(t.segments) {
	case 0:
		return phaseIdle
	case 1:
		return phaseNegotiateStarted
	case 2:
		return phaseNegotiateReplied
	case 3:
		return phaseFirstSetup
	case 4:
		return phaseComplete
	default:
		return phaseBroken
	}
}

func expectedKind(index int) string {
	switch index {
	case 0:
		return KindNegotiateRequest
	case 1:
		return KindNegotiateResponse
	case 2:
		return KindSessionSetup1
	case 3:
		return KindSessionSetup2
	default:
		return ""
	}
}

func canonicalDialects(dialects []string) ([]string, error) {
	if len(dialects) == 0 {
		return nil, ErrInvalidSegment
	}
	seen := make(map[string]struct{}, len(dialects))
	out := make([]string, 0, len(dialects))
	for _, dialect := range dialects {
		if strings.TrimSpace(dialect) == "" {
			return nil, ErrInvalidSegment
		}
		if _, ok := seen[dialect]; ok {
			continue
		}
		seen[dialect] = struct{}{}
		out = append(out, dialect)
	}
	if len(out) == 0 {
		return nil, ErrInvalidSegment
	}
	sort.Strings(out)
	return out, nil
}

func canonicalFields(fields []Field) ([]Field, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(fields))
	out := make([]Field, 0, len(fields))
	for _, field := range fields {
		if strings.TrimSpace(field.Name) == "" {
			return nil, ErrInvalidSegment
		}
		if _, ok := seen[field.Name]; ok {
			return nil, ErrInvalidSegment
		}
		seen[field.Name] = struct{}{}
		out = append(out, field)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Value < out[j].Value
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func fixedStartDigest() []byte {
	sum := sha256.Sum256([]byte(transcriptDomainPrefix))
	return sum[:]
}

func digestAfter(previous []byte, payload []byte) []byte {
	h := sha256.New()
	h.Write(previous)
	h.Write(payload)
	return h.Sum(nil)
}

func canonicalSegmentBytes(seg Segment) ([]byte, int) {
	var buf bytes.Buffer
	writeString(&buf, seg.Kind)
	writeString(&buf, seg.Dialect)
	offered := []string(nil)
	if seg.Kind == KindNegotiateRequest {
		offered = seg.offeredDialects
	}
	writeUint64(&buf, uint64(len(offered)))
	for _, dialect := range offered {
		writeString(&buf, dialect)
	}
	writeUint64(&buf, uint64(len(seg.Fields)))
	for _, field := range seg.Fields {
		writeString(&buf, field.Name)
		writeString(&buf, field.Value)
	}
	return buf.Bytes(), buf.Len()
}

func writeUint64(buf *bytes.Buffer, value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	buf.Write(encoded[:])
}

func writeString(buf *bytes.Buffer, value string) {
	writeUint64(buf, uint64(len(value)))
	buf.WriteString(value)
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneBytes(value []byte) []byte {
	if value == nil {
		return nil
	}
	return append([]byte(nil), value...)
}

func cloneFields(fields []Field) []Field {
	if fields == nil {
		return nil
	}
	return append([]Field(nil), fields...)
}

func cloneSegment(seg Segment) Segment {
	seg.Fields = cloneFields(seg.Fields)
	seg.Digest = cloneBytes(seg.Digest)
	seg.offeredDialects = cloneStrings(seg.offeredDialects)
	return seg
}

func cloneSegments(segments []Segment) []Segment {
	if segments == nil {
		return nil
	}
	out := make([]Segment, len(segments))
	for i := range segments {
		out[i] = cloneSegment(segments[i])
	}
	return out
}

type snapshotEnvelope struct {
	Version string        `json:"version"`
	State   snapshotState `json:"state"`
}

type snapshotState struct {
	SupportedDialects  []string          `json:"supported_dialects"`
	MaxTranscriptBytes int               `json:"max_transcript_bytes"`
	OfferedDialects    []string          `json:"offered_dialects,omitempty"`
	SelectedDialect    string            `json:"selected_dialect,omitempty"`
	Segments           []snapshotSegment `json:"segments"`
	Digest             []byte            `json:"digest"`
	Bytes              int               `json:"bytes"`
	Appended           int               `json:"appended"`
	Rejected           int               `json:"rejected"`
	Broken             bool              `json:"broken,omitempty"`
}

type snapshotSegment struct {
	Kind            string   `json:"kind"`
	Dialect         string   `json:"dialect,omitempty"`
	Fields          []Field  `json:"fields,omitempty"`
	Digest          []byte   `json:"digest"`
	OfferedDialects []string `json:"offered_dialects,omitempty"`
}

type validatedSnapshot struct {
	cfg       TranscriptConfig
	supported map[string]struct{}
	offered   []string
	selected  string
	segments  []Segment
	digest    []byte
	bytes     int
	appended  int
	rejected  int
	broken    bool
}

func validateSnapshot(state snapshotState) (validatedSnapshot, error) {
	cfg := TranscriptConfig{
		SupportedDialects:  cloneStrings(state.SupportedDialects),
		MaxTranscriptBytes: state.MaxTranscriptBytes,
	}
	supported := make(map[string]struct{}, len(cfg.SupportedDialects))
	for _, dialect := range cfg.SupportedDialects {
		supported[dialect] = struct{}{}
	}

	if state.Bytes < 0 || state.Appended < 0 || state.Rejected < 0 {
		return validatedSnapshot{}, ErrBadSnapshot
	}
	if len(state.Segments) > 4 || state.Appended != len(state.Segments) {
		return validatedSnapshot{}, ErrBadSnapshot
	}

	result := validatedSnapshot{
		cfg:       cfg,
		supported: supported,
		selected:  state.SelectedDialect,
		rejected:  state.Rejected,
		broken:    state.Broken,
		appended:  state.Appended,
	}
	digest := fixedStartDigest()
	if len(state.Segments) == 0 {
		if state.SelectedDialect != "" || len(state.OfferedDialects) != 0 || state.Bytes != 0 {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		if !bytes.Equal(state.Digest, digest) {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		result.digest = cloneBytes(digest)
		return result, nil
	}

	offered, err := canonicalDialects(state.OfferedDialects)
	if err != nil || !hasSharedDialect(offered, supported) {
		return validatedSnapshot{}, ErrBadSnapshot
	}
	result.offered = cloneStrings(offered)
	if len(state.Segments) >= 2 {
		if state.SelectedDialect == "" {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		if !contains(offered, state.SelectedDialect) || !containsSupported(supported, state.SelectedDialect) {
			return validatedSnapshot{}, ErrBadSnapshot
		}
	} else if state.SelectedDialect != "" {
		return validatedSnapshot{}, ErrBadSnapshot
	}

	result.segments = make([]Segment, 0, len(state.Segments))
	accumulated := 0
	rolling := digest
	for i, snapshotSeg := range state.Segments {
		if snapshotSeg.Kind != expectedKind(i) {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		fields, err := canonicalFields(snapshotSeg.Fields)
		if err != nil {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		seg := Segment{
			Kind:    snapshotSeg.Kind,
			Dialect: snapshotSeg.Dialect,
			Fields:  fields,
			Digest:  cloneBytes(snapshotSeg.Digest),
		}
		switch i {
		case 0:
			if snapshotSeg.Dialect != "" {
				return validatedSnapshot{}, ErrBadSnapshot
			}
			segmentOffered, err := canonicalDialects(snapshotSeg.OfferedDialects)
			if err != nil || !sameStrings(segmentOffered, offered) {
				return validatedSnapshot{}, ErrBadSnapshot
			}
			seg.offeredDialects = cloneStrings(segmentOffered)
		case 1:
			if snapshotSeg.Dialect == "" || !contains(offered, snapshotSeg.Dialect) || !containsSupported(supported, snapshotSeg.Dialect) {
				return validatedSnapshot{}, ErrBadSnapshot
			}
			if snapshotSeg.Dialect != state.SelectedDialect {
				return validatedSnapshot{}, ErrBadSnapshot
			}
		default:
			if snapshotSeg.Dialect != state.SelectedDialect {
				return validatedSnapshot{}, ErrBadSnapshot
			}
		}
		payload, size := canonicalSegmentBytes(seg)
		accumulated += size
		if cfg.MaxTranscriptBytes > 0 && accumulated > cfg.MaxTranscriptBytes {
			return validatedSnapshot{}, ErrBadSnapshot
		}
		rolling = digestAfter(rolling, payload)
		if !bytes.Equal(seg.Digest, rolling) {
			return validatedSnapshot{}, ErrDigestMismatch
		}
		result.segments = append(result.segments, cloneSegment(seg))
	}
	if accumulated != state.Bytes {
		return validatedSnapshot{}, ErrBadSnapshot
	}
	if !bytes.Equal(state.Digest, rolling) {
		return validatedSnapshot{}, ErrDigestMismatch
	}
	result.bytes = accumulated
	result.digest = cloneBytes(rolling)
	return result, nil
}

func hasSharedDialect(dialects []string, supported map[string]struct{}) bool {
	for _, dialect := range dialects {
		if _, ok := supported[dialect]; ok {
			return true
		}
	}
	return false
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func containsSupported(supported map[string]struct{}, target string) bool {
	_, ok := supported[target]
	return ok
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

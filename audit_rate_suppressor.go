package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors reported while registering categories, submitting events and
// recovering from suppression.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrCategoryExists  = errors.New("audit category already registered")
	ErrCategoryLimit   = errors.New("audit category limit reached")
	ErrUnknownCategory = errors.New("audit category not registered")
	ErrSummaryBacklog  = errors.New("summary retention is full")
	ErrBadSnapshot     = errors.New("malformed audit rate snapshot")
)

// Audit record kinds written by Submit.
const (
	AuditKindEvent   = "event"
	AuditKindSummary = "summary"
)

// snapshotVersion tags the on-disk snapshot layout so unknown payloads can be
// rejected instead of silently replacing live state.
const snapshotVersion = 1

// AuditConfig carries the bucket, suppression and retention bounds.
type AuditConfig struct {
	BucketCapacity int
	RefillPerTick  int
	MaxSuppressed  int
	MaxSummaries   int
	MaxCategories  int
}

// AuditResult reports the outcome of one submission.
type AuditResult struct {
	Written    bool
	InputSeq   uint64
	OutputSeq  uint64
	Suppressed int
}

// SuppressionSummary covers one suppressed input range.
type SuppressionSummary struct {
	Category  string
	FromInput uint64
	ToInput   uint64
	Count     int
}

// AuditRecord is one written event or recovery summary.
type AuditRecord struct {
	OutputSeq  uint64
	Category   string
	Kind       string
	Payload    string
	Suppressed int
}

// AuditStats reports the current suppressor occupancy.
type AuditStats struct {
	Categories int
	Written    int
	Suppressed int
	Summaries  int
	Records    int
}

// categoryState is the per-category bucket, suppression bookkeeping and
// severity flag.
type categoryState struct {
	HighSeverity bool
	Capacity     int
	Tokens       int
	Suppressed   int
	SuppressFrom uint64
	SuppressTo   uint64
}

// snapshotState is the JSON representation that round-trips through
// Snapshot and Restore.
type snapshotState struct {
	Version    int                       `json:"version"`
	Config     AuditConfig               `json:"config"`
	Categories map[string]*categoryState `json:"categories"`
	Order      []string                  `json:"order"`
	InputSeq   uint64                    `json:"input_seq"`
	OutputSeq  uint64                    `json:"output_seq"`
	Records    []AuditRecord             `json:"records"`
	Summaries  []SuppressionSummary      `json:"summaries"`
	Written    int                       `json:"written"`
	WrittenSum int                       `json:"written_summaries"`
}

// AuditRateSuppressor owns per-category token buckets, suppression counts and
// recovery summaries.
type AuditRateSuppressor struct {
	cfg        AuditConfig
	mu         sync.Mutex
	categories map[string]*categoryState
	order      []string
	inputSeq   uint64
	outputSeq  uint64
	records    []AuditRecord
	summaries  []SuppressionSummary
	written    int
	writtenSum int
}

// NewAuditRateSuppressor builds an empty suppressor with the given bounds.
func NewAuditRateSuppressor(cfg AuditConfig) *AuditRateSuppressor {
	return &AuditRateSuppressor{
		cfg:        cfg,
		categories: make(map[string]*categoryState),
	}
}

// Config returns the bounds the suppressor was built with.
func (s *AuditRateSuppressor) Config() AuditConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// RegisterCategory registers one audit category and its severity class.
func (s *AuditRateSuppressor) RegisterCategory(category string, highSeverity bool) error {
	if strings.TrimSpace(category) == "" {
		return ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.categories[category]; exists {
		return ErrCategoryExists
	}
	if s.cfg.MaxCategories > 0 && len(s.categories) >= s.cfg.MaxCategories {
		return ErrCategoryLimit
	}

	s.categories[category] = &categoryState{
		HighSeverity: highSeverity,
		Capacity:     s.cfg.BucketCapacity,
		Tokens:       s.cfg.BucketCapacity,
	}
	s.order = append(s.order, category)
	return nil
}

// Submit offers one event to the category bucket.
func (s *AuditRateSuppressor) Submit(category, payload string) (AuditResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state, ok := s.categories[category]
	if !ok {
		return AuditResult{}, ErrUnknownCategory
	}

	s.inputSeq++
	input := s.inputSeq

	if state.HighSeverity {
		s.outputSeq++
		s.records = append(s.records, AuditRecord{
			OutputSeq: s.outputSeq,
			Category:  category,
			Kind:      AuditKindEvent,
			Payload:   payload,
		})
		s.written++
		return AuditResult{Written: true, InputSeq: input, OutputSeq: s.outputSeq}, nil
	}

	// Recovering from a drained bucket: the summary write and the count/
	// interval reset happen atomically inside this critical section.
	recoveredSuppressed := 0
	if state.Suppressed > 0 && state.Tokens > 0 {
		recoveredSuppressed = state.Suppressed
		if len(s.summaries) >= s.cfg.MaxSummaries {
			return AuditResult{}, ErrSummaryBacklog
		}
		summary := SuppressionSummary{
			Category:  category,
			FromInput: state.SuppressFrom,
			ToInput:   state.SuppressTo,
			Count:     state.Suppressed,
		}
		s.summaries = append(s.summaries, summary)
		s.writtenSum++
		s.outputSeq++
		s.records = append(s.records, AuditRecord{
			OutputSeq:  s.outputSeq,
			Category:   category,
			Kind:       AuditKindSummary,
			Suppressed: state.Suppressed,
		})
		state.Suppressed = 0
		state.SuppressFrom = 0
		state.SuppressTo = 0
	}

	if state.Tokens > 0 {
		state.Tokens--
		s.outputSeq++
		s.records = append(s.records, AuditRecord{
			OutputSeq: s.outputSeq,
			Category:  category,
			Kind:      AuditKindEvent,
			Payload:   payload,
		})
		s.written++
		return AuditResult{Written: true, InputSeq: input, OutputSeq: s.outputSeq, Suppressed: recoveredSuppressed}, nil
	}

	// Bucket exhausted: suppress without writing an event record.
	if state.Suppressed == 0 {
		state.SuppressFrom = input
	}
	state.SuppressTo = input
	if state.Suppressed < s.cfg.MaxSuppressed {
		state.Suppressed++
	}
	return AuditResult{Written: false, InputSeq: input, Suppressed: state.Suppressed}, nil
}

// Advance moves the deterministic clock forward by whole ticks.
func (s *AuditRateSuppressor) Advance(ticks int) error {
	if ticks < 0 {
		return ErrInvalidRequest
	}
	if ticks == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, name := range s.order {
		state := s.categories[name]
		if state.HighSeverity {
			continue
		}
		state.Tokens += ticks * s.cfg.RefillPerTick
		if state.Tokens > state.Capacity {
			state.Tokens = state.Capacity
		}
	}
	return nil
}

// Records returns the written records in write order.
func (s *AuditRateSuppressor) Records() []AuditRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	records := make([]AuditRecord, len(s.records))
	copy(records, s.records)
	return records
}

// Summaries returns the retained recovery summaries.
func (s *AuditRateSuppressor) Summaries() []SuppressionSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	summaries := make([]SuppressionSummary, len(s.summaries))
	copy(summaries, s.summaries)
	return summaries
}

// DrainSummaries returns the retained summaries and clears the retention view.
func (s *AuditRateSuppressor) DrainSummaries() []SuppressionSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	drained := make([]SuppressionSummary, len(s.summaries))
	copy(drained, s.summaries)
	s.summaries = nil
	return drained
}

// SuppressedCount returns one category's current suppression count.
func (s *AuditRateSuppressor) SuppressedCount(category string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.categories[category]
	if !ok {
		return 0, false
	}
	return state.Suppressed, true
}

// Tokens returns one category's current token balance.
func (s *AuditRateSuppressor) Tokens(category string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.categories[category]
	if !ok {
		return 0, false
	}
	return state.Tokens, true
}

// Stats reports categories, written events, suppression and summaries.
func (s *AuditRateSuppressor) Stats() AuditStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	suppressed := 0
	for _, state := range s.categories {
		suppressed += state.Suppressed
	}
	return AuditStats{
		Categories: len(s.categories),
		Written:    s.written,
		Suppressed: suppressed,
		Summaries:  s.writtenSum,
		Records:    len(s.records),
	}
}

// Snapshot exports buckets, suppression counts, sequences and records.
func (s *AuditRateSuppressor) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	categories := make(map[string]*categoryState, len(s.categories))
	for name, state := range s.categories {
		clone := *state
		categories[name] = &clone
	}
	order := make([]string, len(s.order))
	copy(order, s.order)
	records := make([]AuditRecord, len(s.records))
	copy(records, s.records)
	summaries := make([]SuppressionSummary, len(s.summaries))
	copy(summaries, s.summaries)

	snap := snapshotState{
		Version:    snapshotVersion,
		Config:     s.cfg,
		Categories: categories,
		Order:      order,
		InputSeq:   s.inputSeq,
		OutputSeq:  s.outputSeq,
		Records:    records,
		Summaries:  summaries,
		Written:    s.written,
		WrittenSum: s.writtenSum,
	}
	return json.Marshal(snap)
}

// Restore replaces the whole suppressor state from a snapshot.
func (s *AuditRateSuppressor) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var snap snapshotState
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion || snap.Categories == nil {
		return ErrBadSnapshot
	}

	categories := make(map[string]*categoryState, len(snap.Categories))
	for name, state := range snap.Categories {
		if state == nil {
			return ErrBadSnapshot
		}
		clone := *state
		categories[name] = &clone
	}
	order := make([]string, len(snap.Order))
	copy(order, snap.Order)
	records := make([]AuditRecord, len(snap.Records))
	copy(records, snap.Records)
	summaries := make([]SuppressionSummary, len(snap.Summaries))
	copy(summaries, snap.Summaries)

	s.cfg = snap.Config
	s.categories = categories
	s.order = order
	s.inputSeq = snap.InputSeq
	s.outputSeq = snap.OutputSeq
	s.records = records
	s.summaries = summaries
	s.written = snap.Written
	s.writtenSum = snap.WrittenSum
	return nil
}

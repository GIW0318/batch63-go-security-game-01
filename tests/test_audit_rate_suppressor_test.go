package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-sys-04"
)

func newAuditSuppressor(bucket, refill, maxSuppressed, maxSummaries, maxCategories int) *impl.AuditRateSuppressor {
	return impl.NewAuditRateSuppressor(impl.AuditConfig{
		BucketCapacity: bucket,
		RefillPerTick:  refill,
		MaxSuppressed:  maxSuppressed,
		MaxSummaries:   maxSummaries,
		MaxCategories:  maxCategories,
	})
}

func mustRegisterCategory(t *testing.T, s *impl.AuditRateSuppressor, category string, highSeverity bool) {
	t.Helper()
	if err := s.RegisterCategory(category, highSeverity); err != nil {
		t.Fatalf("RegisterCategory(%q) failed: %v", category, err)
	}
}

func mustSubmit(t *testing.T, s *impl.AuditRateSuppressor, category, payload string) impl.AuditResult {
	t.Helper()
	result, err := s.Submit(category, payload)
	if err != nil {
		t.Fatalf("Submit(%q, %q) failed: %v", category, payload, err)
	}
	return result
}

func TestRegisterCategoryValidatesAndDetectsDuplicates(t *testing.T) {
	s := newAuditSuppressor(2, 1, 10, 4, 4)
	if err := s.RegisterCategory(" ", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank category error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterCategory(t, s, "auth", false)
	if err := s.RegisterCategory("auth", true); !errors.Is(err, impl.ErrCategoryExists) {
		t.Fatalf("duplicate category error = %v, want ErrCategoryExists", err)
	}
	if tokens, ok := s.Tokens("auth"); !ok || tokens != 2 {
		t.Fatalf("Tokens(auth) = %d/%v, want full bucket of 2", tokens, ok)
	}
	if stats := s.Stats(); stats.Categories != 1 {
		t.Fatalf("categories = %d, want 1", stats.Categories)
	}
}

func TestRegisterCategoryRespectsCategoryLimit(t *testing.T) {
	s := newAuditSuppressor(2, 1, 10, 4, 2)
	mustRegisterCategory(t, s, "auth", false)
	mustRegisterCategory(t, s, "net", false)
	if err := s.RegisterCategory("disk", false); !errors.Is(err, impl.ErrCategoryLimit) {
		t.Fatalf("over category limit error = %v, want ErrCategoryLimit", err)
	}
	if stats := s.Stats(); stats.Categories != 2 {
		t.Fatalf("categories = %d, want 2", stats.Categories)
	}
}

func TestSubmitWritesWhileTokensRemain(t *testing.T) {
	s := newAuditSuppressor(3, 1, 10, 4, 4)
	mustRegisterCategory(t, s, "auth", false)
	for i := 1; i <= 3; i++ {
		result := mustSubmit(t, s, "auth", "event")
		if !result.Written || result.InputSeq != uint64(i) || result.OutputSeq != uint64(i) {
			t.Fatalf("result %d = %+v, want written input/output %d", i, result, i)
		}
	}
	if tokens, _ := s.Tokens("auth"); tokens != 0 {
		t.Fatalf("tokens = %d, want 0", tokens)
	}
	records := s.Records()
	if len(records) != 3 {
		t.Fatalf("records = %d, want 3", len(records))
	}
	for _, record := range records {
		if record.Kind != impl.AuditKindEvent || record.Category != "auth" {
			t.Fatalf("record = %+v, want an auth event", record)
		}
	}
	if stats := s.Stats(); stats.Written != 3 || stats.Suppressed != 0 || stats.Records != 3 {
		t.Fatalf("stats = %+v, want three written events", stats)
	}
}

func TestSubmitSuppressesWhenTokensExhausted(t *testing.T) {
	s := newAuditSuppressor(1, 1, 10, 4, 4)
	mustRegisterCategory(t, s, "auth", false)
	mustSubmit(t, s, "auth", "first")
	second := mustSubmit(t, s, "auth", "second")
	third := mustSubmit(t, s, "auth", "third")
	if second.Written || third.Written {
		t.Fatalf("suppressed results = %+v / %+v, want both unwritten", second, third)
	}
	if second.InputSeq != 2 || third.InputSeq != 3 {
		t.Fatalf("input sequence = %d/%d, want 2/3", second.InputSeq, third.InputSeq)
	}
	if second.OutputSeq != 0 || third.OutputSeq != 0 {
		t.Fatalf("output sequence = %d/%d, want zero", second.OutputSeq, third.OutputSeq)
	}
	if count, ok := s.SuppressedCount("auth"); !ok || count != 2 {
		t.Fatalf("suppressed count = %d/%v, want 2", count, ok)
	}
	if stats := s.Stats(); stats.Written != 1 || stats.Suppressed != 2 || stats.Records != 1 {
		t.Fatalf("stats = %+v, want one written and two suppressed", stats)
	}
}

func TestSuppressionCountSaturates(t *testing.T) {
	s := newAuditSuppressor(1, 1, 2, 4, 4)
	mustRegisterCategory(t, s, "auth", false)
	mustSubmit(t, s, "auth", "first")
	mustSubmit(t, s, "auth", "lost-1")
	mustSubmit(t, s, "auth", "lost-2")
	mustSubmit(t, s, "auth", "lost-3")
	if count, _ := s.SuppressedCount("auth"); count != 2 {
		t.Fatalf("suppressed count = %d, want saturation at 2", count)
	}
	if stats := s.Stats(); stats.Suppressed != 2 {
		t.Fatalf("stats suppressed = %d, want 2", stats.Suppressed)
	}
	if tokens, _ := s.Tokens("auth"); tokens != 0 {
		t.Fatalf("tokens = %d, want 0", tokens)
	}
}

func TestHighSeverityCategoryIsNeverSuppressed(t *testing.T) {
	s := newAuditSuppressor(1, 1, 4, 4, 4)
	mustRegisterCategory(t, s, "kernel", true)
	for i := 1; i <= 5; i++ {
		result := mustSubmit(t, s, "kernel", "critical")
		if !result.Written || result.OutputSeq != uint64(i) {
			t.Fatalf("high severity result %d = %+v, want written output %d", i, result, i)
		}
	}
	if tokens, _ := s.Tokens("kernel"); tokens != 1 {
		t.Fatalf("tokens = %d, want the bucket untouched at 1", tokens)
	}
	if count, _ := s.SuppressedCount("kernel"); count != 0 {
		t.Fatalf("suppressed count = %d, want 0", count)
	}
	if stats := s.Stats(); stats.Written != 5 || stats.Suppressed != 0 {
		t.Fatalf("stats = %+v, want five written and no suppression", stats)
	}
}

func TestAdvanceRefillsTokensUpToCapacity(t *testing.T) {
	s := newAuditSuppressor(3, 2, 10, 4, 4)
	mustRegisterCategory(t, s, "auth", false)
	for i := 0; i < 3; i++ {
		mustSubmit(t, s, "auth", "event")
	}
	if err := s.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	if tokens, _ := s.Tokens("auth"); tokens != 2 {
		t.Fatalf("tokens after one tick = %d, want 2", tokens)
	}
	if err := s.Advance(5); err != nil {
		t.Fatalf("Advance(5) failed: %v", err)
	}
	if tokens, _ := s.Tokens("auth"); tokens != 3 {
		t.Fatalf("tokens after refill = %d, want capacity 3", tokens)
	}
	if err := s.Advance(0); err != nil {
		t.Fatalf("Advance(0) failed: %v", err)
	}
	if tokens, _ := s.Tokens("auth"); tokens != 3 {
		t.Fatalf("tokens after zero ticks = %d, want 3", tokens)
	}
}

func TestAdvanceRejectsNegativeTicks(t *testing.T) {
	s := newAuditSuppressor(2, 1, 10, 4, 4)
	mustRegisterCategory(t, s, "auth", false)
	mustSubmit(t, s, "auth", "first")
	mustSubmit(t, s, "auth", "second")
	if err := s.Advance(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative advance error = %v, want ErrInvalidRequest", err)
	}
	if tokens, _ := s.Tokens("auth"); tokens != 0 {
		t.Fatalf("tokens after rejected advance = %d, want 0", tokens)
	}
	if err := s.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	if result := mustSubmit(t, s, "auth", "third"); !result.Written {
		t.Fatalf("result after refill = %+v, want written", result)
	}
}

func TestRecoveryWritesSummaryThenEvent(t *testing.T) {
	s := newAuditSuppressor(1, 1, 10, 4, 4)
	mustRegisterCategory(t, s, "auth", false)
	mustSubmit(t, s, "auth", "first")
	mustSubmit(t, s, "auth", "lost-1")
	mustSubmit(t, s, "auth", "lost-2")
	if err := s.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	recovered := mustSubmit(t, s, "auth", "after")
	if !recovered.Written || recovered.Suppressed != 2 || recovered.OutputSeq != 3 {
		t.Fatalf("recovered result = %+v, want written with two suppressed and output 3", recovered)
	}
	records := s.Records()
	if len(records) != 3 {
		t.Fatalf("records = %d, want 3", len(records))
	}
	if records[0].Kind != impl.AuditKindEvent || records[1].Kind != impl.AuditKindSummary || records[2].Kind != impl.AuditKindEvent {
		t.Fatalf("record kinds = %q/%q/%q, want event/summary/event", records[0].Kind, records[1].Kind, records[2].Kind)
	}
	if records[1].Suppressed != 2 || records[2].Payload != "after" {
		t.Fatalf("summary/event records = %+v / %+v, want two suppressed and payload after", records[1], records[2])
	}
	if tokens, _ := s.Tokens("auth"); tokens != 0 {
		t.Fatalf("tokens after recovery event = %d, want 0", tokens)
	}
}

func TestSummaryCarriesIntervalAndCount(t *testing.T) {
	s := newAuditSuppressor(1, 1, 10, 4, 4)
	mustRegisterCategory(t, s, "auth", false)
	mustSubmit(t, s, "auth", "first")
	mustSubmit(t, s, "auth", "lost-1")
	mustSubmit(t, s, "auth", "lost-2")
	if err := s.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	mustSubmit(t, s, "auth", "after")
	summaries := s.Summaries()
	if len(summaries) != 1 {
		t.Fatalf("summaries = %d, want 1", len(summaries))
	}
	summary := summaries[0]
	if summary.Category != "auth" || summary.FromInput != 2 || summary.ToInput != 3 || summary.Count != 2 {
		t.Fatalf("summary = %+v, want auth from 2 to 3 with count 2", summary)
	}
	if stats := s.Stats(); stats.Summaries != 1 || stats.Suppressed != 0 {
		t.Fatalf("stats after summary = %+v, want one summary and no current suppression", stats)
	}
}

func TestUnknownCategoryChangesNothing(t *testing.T) {
	s := newAuditSuppressor(2, 1, 10, 4, 4)
	mustRegisterCategory(t, s, "auth", false)
	if _, err := s.Submit("ghost", "payload"); !errors.Is(err, impl.ErrUnknownCategory) {
		t.Fatalf("unknown category error = %v, want ErrUnknownCategory", err)
	}
	if stats := s.Stats(); stats.Written != 0 || stats.Suppressed != 0 || stats.Records != 0 {
		t.Fatalf("stats after unknown category = %+v, want untouched", stats)
	}
	if _, ok := s.Tokens("ghost"); ok {
		t.Fatal("unknown category reported tokens")
	}
	if records := s.Records(); len(records) != 0 {
		t.Fatalf("records = %d, want none", len(records))
	}
}

func TestDrainSummariesClearsRetention(t *testing.T) {
	s := newAuditSuppressor(1, 1, 10, 4, 4)
	mustRegisterCategory(t, s, "auth", false)
	mustSubmit(t, s, "auth", "first")
	mustSubmit(t, s, "auth", "lost-1")
	mustSubmit(t, s, "auth", "lost-2")
	if err := s.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	mustSubmit(t, s, "auth", "after")
	if summaries := s.Summaries(); len(summaries) != 1 {
		t.Fatalf("summaries = %d, want 1", len(summaries))
	}
	drained := s.DrainSummaries()
	if len(drained) != 1 || drained[0].Count != 2 {
		t.Fatalf("drained = %+v, want one summary with count 2", drained)
	}
	if summaries := s.Summaries(); len(summaries) != 0 {
		t.Fatalf("summaries after drain = %d, want 0", len(summaries))
	}
	if stats := s.Stats(); stats.Summaries != 1 {
		t.Fatalf("written summaries = %d, want 1", stats.Summaries)
	}
	mustSubmit(t, s, "auth", "lost-3")
	if err := s.Advance(1); err != nil {
		t.Fatalf("second Advance(1) failed: %v", err)
	}
	mustSubmit(t, s, "auth", "after-2")
	if summaries := s.Summaries(); len(summaries) != 1 || summaries[0].Count != 1 {
		t.Fatalf("second summary retention = %+v, want one summary with count 1", summaries)
	}
}

func TestConcurrentSubmitsConserveTotals(t *testing.T) {
	s := newAuditSuppressor(10, 1, 100, 10, 4)
	mustRegisterCategory(t, s, "auth", false)
	const workers = 32
	var wg sync.WaitGroup
	var mu sync.Mutex
	written := 0
	suppressed := 0
	inputs := make(map[uint64]bool)
	errs := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := s.Submit("auth", "event")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs++
				return
			}
			inputs[result.InputSeq] = true
			if result.Written {
				written++
			} else {
				suppressed++
			}
		}()
	}
	wg.Wait()
	if errs != 0 {
		t.Fatalf("concurrent submit errors = %d, want 0", errs)
	}
	if written != 10 || suppressed != workers-10 {
		t.Fatalf("written=%d suppressed=%d, want 10 and %d", written, suppressed, workers-10)
	}
	if len(inputs) != workers {
		t.Fatalf("unique input sequences = %d, want %d", len(inputs), workers)
	}
	stats := s.Stats()
	if stats.Written != 10 || stats.Suppressed != workers-10 || stats.Records != 10 {
		t.Fatalf("stats = %+v, want ten written and %d suppressed", stats, workers-10)
	}
	if tokens, _ := s.Tokens("auth"); tokens != 0 {
		t.Fatalf("tokens = %d, want 0", tokens)
	}
}

func TestSnapshotRestorePreservesSuppressionCounts(t *testing.T) {
	s := newAuditSuppressor(2, 1, 10, 4, 4)
	mustRegisterCategory(t, s, "auth", false)
	mustSubmit(t, s, "auth", "first")
	mustSubmit(t, s, "auth", "second")
	mustSubmit(t, s, "auth", "lost-1")
	mustSubmit(t, s, "auth", "lost-2")
	if count, _ := s.SuppressedCount("auth"); count != 2 {
		t.Fatalf("pre-snapshot suppressed count = %d, want 2", count)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAuditSuppressor(2, 1, 10, 4, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if count, ok := restored.SuppressedCount("auth"); !ok || count != 2 {
		t.Fatalf("restored suppressed count = %d/%v, want 2", count, ok)
	}
	if tokens, _ := restored.Tokens("auth"); tokens != 0 {
		t.Fatalf("restored tokens = %d, want 0", tokens)
	}
	if records := restored.Records(); len(records) != 2 {
		t.Fatalf("restored records = %d, want 2", len(records))
	}
	if err := restored.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	recovered, err := restored.Submit("auth", "after")
	if err != nil {
		t.Fatalf("Submit after restore failed: %v", err)
	}
	if !recovered.Written || recovered.Suppressed != 2 || recovered.InputSeq != 5 || recovered.OutputSeq != 4 {
		t.Fatalf("recovered result = %+v, want written input 5 output 4 with two suppressed", recovered)
	}
	summaries := restored.Summaries()
	if len(summaries) != 1 || summaries[0].FromInput != 3 || summaries[0].ToInput != 4 || summaries[0].Count != 2 {
		t.Fatalf("restored summary = %+v, want range 3..4 with count 2", summaries)
	}
	if tokens, _ := restored.Tokens("auth"); tokens != 0 {
		t.Fatalf("tokens after restored recovery = %d, want 0", tokens)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	s := newAuditSuppressor(2, 1, 10, 4, 4)
	mustRegisterCategory(t, s, "auth", false)
	mustSubmit(t, s, "auth", "first")
	mustSubmit(t, s, "auth", "second")
	mustSubmit(t, s, "auth", "lost-1")
	mustSubmit(t, s, "auth", "lost-2")
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if count, _ := s.SuppressedCount("auth"); count != 2 {
		t.Fatalf("suppressed count after bad restore = %d, want 2", count)
	}
	if tokens, _ := s.Tokens("auth"); tokens != 0 {
		t.Fatalf("tokens after bad restore = %d, want 0", tokens)
	}
	if err := s.Advance(1); err != nil {
		t.Fatalf("Advance(1) failed: %v", err)
	}
	recovered, err := s.Submit("auth", "after")
	if err != nil {
		t.Fatalf("Submit after bad restore failed: %v", err)
	}
	if !recovered.Written || recovered.Suppressed != 2 {
		t.Fatalf("recovered result = %+v, want two suppressed", recovered)
	}
	if summaries := s.Summaries(); len(summaries) != 1 || summaries[0].Count != 2 {
		t.Fatalf("summaries after bad restore = %+v, want one summary with count 2", summaries)
	}
}

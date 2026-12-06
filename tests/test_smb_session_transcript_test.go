package task

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-net-02"
)

func newTranscript() *impl.SmbSessionTranscript {
	return impl.NewSmbSessionTranscript(impl.TranscriptConfig{
		SupportedDialects:  []string{"smb311", "smb302"},
		MaxTranscriptBytes: 4096,
	})
}

func transcriptFields(label string) []impl.Field {
	return []impl.Field{
		{Name: "message", Value: label},
		{Name: "flags", Value: "0"},
	}
}

func mustNegotiate(t *testing.T, tr *impl.SmbSessionTranscript, dialects []string, fields []impl.Field) impl.Segment {
	t.Helper()
	seg, err := tr.Negotiate(dialects, fields)
	if err != nil {
		t.Fatalf("Negotiate(%v) failed: %v", dialects, err)
	}
	return seg
}

func mustReply(t *testing.T, tr *impl.SmbSessionTranscript, dialect string, fields []impl.Field) impl.Segment {
	t.Helper()
	seg, err := tr.NegotiateReply(dialect, fields)
	if err != nil {
		t.Fatalf("NegotiateReply(%q) failed: %v", dialect, err)
	}
	return seg
}

func mustFirstSetup(t *testing.T, tr *impl.SmbSessionTranscript, fields []impl.Field) impl.Segment {
	t.Helper()
	seg, err := tr.FirstSetup(fields)
	if err != nil {
		t.Fatalf("FirstSetup failed: %v", err)
	}
	return seg
}

func mustSecondSetup(t *testing.T, tr *impl.SmbSessionTranscript, fields []impl.Field) impl.Segment {
	t.Helper()
	seg, err := tr.SecondSetup(fields)
	if err != nil {
		t.Fatalf("SecondSetup failed: %v", err)
	}
	return seg
}

func buildFourSegments(t *testing.T, tr *impl.SmbSessionTranscript) []impl.Segment {
	t.Helper()
	negotiate := mustNegotiate(t, tr, []string{"smb311", "smb302"}, transcriptFields("negotiate"))
	reply := mustReply(t, tr, "smb311", transcriptFields("reply"))
	first := mustFirstSetup(t, tr, transcriptFields("first"))
	second := mustSecondSetup(t, tr, transcriptFields("second"))
	return []impl.Segment{negotiate, reply, first, second}
}

func TestNegotiateValidatesDialectsAndFields(t *testing.T) {
	tr := newTranscript()
	if _, err := tr.Negotiate(nil, nil); !errors.Is(err, impl.ErrInvalidSegment) {
		t.Fatalf("empty dialect list error = %v, want ErrInvalidSegment", err)
	}
	if _, err := tr.Negotiate([]string{"smb200"}, nil); !errors.Is(err, impl.ErrNoSharedDialect) {
		t.Fatalf("unsupported dialect error = %v, want ErrNoSharedDialect", err)
	}
	duplicate := []impl.Field{{Name: "a", Value: "1"}, {Name: "a", Value: "2"}}
	if _, err := tr.Negotiate([]string{"smb311"}, duplicate); !errors.Is(err, impl.ErrInvalidSegment) {
		t.Fatalf("duplicate field error = %v, want ErrInvalidSegment", err)
	}
	if _, err := tr.Negotiate([]string{"smb311"}, []impl.Field{{Name: "", Value: "x"}}); !errors.Is(err, impl.ErrInvalidSegment) {
		t.Fatalf("blank field name error = %v, want ErrInvalidSegment", err)
	}
	if _, err := tr.Negotiate([]string{"smb311", "smb302"}, transcriptFields("negotiate")); err != nil {
		t.Fatalf("valid negotiate failed: %v", err)
	}
}

func TestNegotiateBuildsFirstSegment(t *testing.T) {
	tr := newTranscript()
	seg := mustNegotiate(t, tr, []string{"smb311"}, transcriptFields("request"))
	if seg.Kind != impl.KindNegotiateRequest {
		t.Fatalf("segment kind = %q, want %q", seg.Kind, impl.KindNegotiateRequest)
	}
	if seg.Dialect != "" {
		t.Fatalf("negotiate request dialect = %q, want it unset", seg.Dialect)
	}
	if len(seg.Digest) != 32 {
		t.Fatalf("digest length = %d, want 32", len(seg.Digest))
	}
	status := tr.Status()
	if status.Phase != "negotiate_started" || status.Segments != 1 || status.Authenticated {
		t.Fatalf("status = %+v, want one unfinished segment", status)
	}
	if !bytes.Equal(status.Digest, seg.Digest) {
		t.Fatal("status digest differs from the returned segment digest")
	}
	if !bytes.Equal(tr.ExpectedDigest(), seg.Digest) {
		t.Fatal("ExpectedDigest differs from the first segment digest")
	}
}

func TestNegotiateReplyChoosesOfferedDialect(t *testing.T) {
	idle := newTranscript()
	if _, err := idle.NegotiateReply("smb311", nil); !errors.Is(err, impl.ErrUnexpectedSegment) {
		t.Fatalf("reply before negotiate error = %v, want ErrUnexpectedSegment", err)
	}

	tr := newTranscript()
	mustNegotiate(t, tr, []string{"smb311", "smb302"}, transcriptFields("negotiate"))
	seg, err := tr.NegotiateReply("smb302", transcriptFields("reply"))
	if err != nil {
		t.Fatalf("NegotiateReply failed: %v", err)
	}
	if seg.Kind != impl.KindNegotiateResponse || seg.Dialect != "smb302" || len(seg.Digest) != 32 {
		t.Fatalf("reply segment = %+v, want a smb302 response with a digest", seg)
	}
	status := tr.Status()
	if status.Phase != "negotiate_replied" || status.Dialect != "smb302" || status.Segments != 2 {
		t.Fatalf("status = %+v, want two segments with smb302 selected", status)
	}
}

func TestNegotiateReplyRejectsDialectNotOffered(t *testing.T) {
	tr := newTranscript()
	mustNegotiate(t, tr, []string{"smb311"}, transcriptFields("negotiate"))
	if _, err := tr.NegotiateReply("smb302", transcriptFields("reply")); !errors.Is(err, impl.ErrDialectMismatch) {
		t.Fatalf("unoffered dialect error = %v, want ErrDialectMismatch", err)
	}
	if status := tr.Status(); status.Segments != 1 || status.Dialect != "" {
		t.Fatalf("status after rejected reply = %+v, want the chain unchanged", status)
	}
	if _, err := tr.NegotiateReply("smb311", transcriptFields("reply")); err != nil {
		t.Fatalf("offered dialect reply failed: %v", err)
	}
}

func TestFullChainAuthenticatesOnlyAtEnd(t *testing.T) {
	tr := newTranscript()
	mustNegotiate(t, tr, []string{"smb311"}, transcriptFields("negotiate"))
	mustReply(t, tr, "smb311", transcriptFields("reply"))
	mustFirstSetup(t, tr, transcriptFields("first"))
	status := tr.Status()
	if status.Authenticated {
		t.Fatal("three-segment chain reported authenticated")
	}
	if status.Segments != 3 {
		t.Fatalf("segments = %d, want 3", status.Segments)
	}
	if err := tr.Verify(); !errors.Is(err, impl.ErrChainIncomplete) {
		t.Fatalf("Verify on an incomplete chain = %v, want ErrChainIncomplete", err)
	}
	mustSecondSetup(t, tr, transcriptFields("second"))
	status = tr.Status()
	if !status.Authenticated || status.Segments != 4 || status.Phase != "complete" {
		t.Fatalf("status = %+v, want a complete authenticated chain", status)
	}
	if err := tr.Verify(); err != nil {
		t.Fatalf("Verify on a complete chain failed: %v", err)
	}
}

func TestDigestChainIsCumulativeAndDeterministic(t *testing.T) {
	first := newTranscript()
	firstSegments := buildFourSegments(t, first)
	second := newTranscript()
	secondSegments := buildFourSegments(t, second)
	for i := range firstSegments {
		if !bytes.Equal(firstSegments[i].Digest, secondSegments[i].Digest) {
			t.Fatalf("segment %d digest differs between two identical runs", i+1)
		}
	}
	for i := 1; i < len(firstSegments); i++ {
		if bytes.Equal(firstSegments[i-1].Digest, firstSegments[i].Digest) {
			t.Fatalf("segment %d digest equals the previous digest", i+1)
		}
	}
	if !bytes.Equal(first.ExpectedDigest(), firstSegments[3].Digest) {
		t.Fatal("ExpectedDigest differs from the final segment digest")
	}
}

func TestAppendVerifiesFullChain(t *testing.T) {
	builder := newTranscript()
	segments := buildFourSegments(t, builder)
	verifier := newTranscript()
	for i, seg := range segments {
		if err := verifier.Append(seg); err != nil {
			t.Fatalf("Append segment %d failed: %v", i+1, err)
		}
	}
	if got, want := verifier.Status(), builder.Status(); got.Phase != want.Phase || got.Dialect != want.Dialect || got.Segments != want.Segments || got.Authenticated != want.Authenticated || !bytes.Equal(got.Digest, want.Digest) {
		t.Fatalf("verifier status = %+v, want %+v", got, want)
	}
	if err := verifier.Verify(); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	if stats := verifier.Stats(); stats.Appended != 4 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want four appended segments", stats)
	}
}

func TestAppendRejectsOutOfOrderSegment(t *testing.T) {
	builder := newTranscript()
	segments := buildFourSegments(t, builder)
	verifier := newTranscript()
	if err := verifier.Append(segments[1]); !errors.Is(err, impl.ErrUnexpectedSegment) {
		t.Fatalf("out of order append error = %v, want ErrUnexpectedSegment", err)
	}
	if stats := verifier.Stats(); stats.Appended != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after out of order append = %+v, want zero appended and one rejection", stats)
	}
	if status := verifier.Status(); status.Segments != 0 {
		t.Fatalf("segments = %d, want 0", status.Segments)
	}
	if err := verifier.Append(segments[0]); !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("append after broken chain error = %v, want ErrChainBroken", err)
	}
}

func TestAppendRejectsTamperedDigest(t *testing.T) {
	builder := newTranscript()
	segments := buildFourSegments(t, builder)
	verifier := newTranscript()
	if err := verifier.Append(segments[0]); err != nil {
		t.Fatalf("first append failed: %v", err)
	}
	tampered := segments[1]
	tampered.Digest = append([]byte(nil), segments[1].Digest...)
	tampered.Digest[0] ^= 0xff
	if err := verifier.Append(tampered); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("tampered digest error = %v, want ErrDigestMismatch", err)
	}
	stats := verifier.Stats()
	if stats.Appended != 1 || stats.Rejected != 1 {
		t.Fatalf("stats after tampered digest = %+v, want one appended and one rejection", stats)
	}
	if status := verifier.Status(); status.Segments != 1 {
		t.Fatalf("segments = %d, want the chain to stay at 1", status.Segments)
	}
}

func TestAppendRejectsDialectMismatch(t *testing.T) {
	builder := newTranscript()
	segments := buildFourSegments(t, builder)
	verifier := newTranscript()
	if err := verifier.Append(segments[0]); err != nil {
		t.Fatalf("first append failed: %v", err)
	}
	if err := verifier.Append(segments[1]); err != nil {
		t.Fatalf("second append failed: %v", err)
	}
	wrongDialect := segments[2]
	wrongDialect.Dialect = "smb302"
	if err := verifier.Append(wrongDialect); !errors.Is(err, impl.ErrDialectMismatch) {
		t.Fatalf("dialect mismatch error = %v, want ErrDialectMismatch", err)
	}
	if stats := verifier.Stats(); stats.Appended != 2 {
		t.Fatalf("appended = %d, want 2", stats.Appended)
	}
}

func TestTranscriptBudgetTerminates(t *testing.T) {
	tr := impl.NewSmbSessionTranscript(impl.TranscriptConfig{
		SupportedDialects:  []string{"smb311"},
		MaxTranscriptBytes: 32,
	})
	fields := []impl.Field{{Name: "padding", Value: strings.Repeat("x", 128)}}
	if _, err := tr.Negotiate([]string{"smb311"}, fields); !errors.Is(err, impl.ErrTranscriptBudget) {
		t.Fatalf("oversized negotiate error = %v, want ErrTranscriptBudget", err)
	}
	if stats := tr.Stats(); stats.Appended != 0 || stats.Bytes != 0 {
		t.Fatalf("stats after budget rejection = %+v, want nothing appended", stats)
	}
	if status := tr.Status(); status.Segments != 0 {
		t.Fatalf("segments = %d, want 0", status.Segments)
	}
}

func TestSnapshotRestoreMidChain(t *testing.T) {
	builder := newTranscript()
	mustNegotiate(t, builder, []string{"smb311"}, transcriptFields("negotiate"))
	mustReply(t, builder, "smb311", transcriptFields("reply"))
	data, err := builder.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTranscript()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	status := restored.Status()
	if status.Phase != "negotiate_replied" || status.Segments != 2 || status.Dialect != "smb311" {
		t.Fatalf("restored status = %+v, want two segments with smb311", status)
	}
	if !bytes.Equal(restored.ExpectedDigest(), builder.ExpectedDigest()) {
		t.Fatal("restored digest differs from the builder digest")
	}
	mustFirstSetup(t, restored, transcriptFields("first"))
	mustSecondSetup(t, restored, transcriptFields("second"))
	if !restored.Status().Authenticated {
		t.Fatal("restored chain did not complete")
	}
	if err := restored.Verify(); err != nil {
		t.Fatalf("Verify after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsChain(t *testing.T) {
	tr := newTranscript()
	seg := mustNegotiate(t, tr, []string{"smb311"}, transcriptFields("negotiate"))
	if err := tr.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := tr.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("text restore error = %v, want ErrBadSnapshot", err)
	}
	if err := tr.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty object restore error = %v, want ErrBadSnapshot", err)
	}
	if status := tr.Status(); status.Segments != 1 {
		t.Fatalf("segments after failed restore = %d, want 1", status.Segments)
	}
	if !bytes.Equal(tr.ExpectedDigest(), seg.Digest) {
		t.Fatal("digest after failed restore changed")
	}
}

func TestStatsCountsAppendedAndRejected(t *testing.T) {
	builder := newTranscript()
	segments := buildFourSegments(t, builder)
	if stats := builder.Stats(); stats.Appended != 4 || stats.Rejected != 0 || stats.Bytes <= 0 {
		t.Fatalf("builder stats = %+v, want four appended bytes and no rejection", stats)
	}
	verifier := newTranscript()
	for _, seg := range segments[:3] {
		if err := verifier.Append(seg); err != nil {
			t.Fatalf("append failed: %v", err)
		}
	}
	tampered := segments[3]
	tampered.Digest = append([]byte(nil), segments[3].Digest...)
	tampered.Digest[0] ^= 0xff
	if err := verifier.Append(tampered); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("tampered digest error = %v, want ErrDigestMismatch", err)
	}
	stats := verifier.Stats()
	if stats.Appended != 3 || stats.Rejected != 1 || stats.Bytes <= 0 {
		t.Fatalf("verifier stats = %+v, want three appended and one rejection", stats)
	}
}

func TestConcurrentAppendAppliesOnce(t *testing.T) {
	builder := newTranscript()
	segments := buildFourSegments(t, builder)
	verifier := newTranscript()

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- verifier.Append(segments[0])
		}()
	}
	wg.Wait()
	close(errs)

	applied := 0
	for err := range errs {
		if err == nil {
			applied++
		}
	}
	if applied != 1 {
		t.Fatalf("successful appends = %d, want 1", applied)
	}
	if stats := verifier.Stats(); stats.Appended != 1 || stats.Rejected != workers-1 {
		t.Fatalf("stats = %+v, want one appended and %d rejected", stats, workers-1)
	}
	if status := verifier.Status(); status.Segments != 1 {
		t.Fatalf("segments = %d, want 1", status.Segments)
	}
}

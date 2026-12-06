package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-auth-17"
)

var mdlNow = time.Date(2026, 7, 3, 10, 15, 0, 0, time.UTC)

func newMdl(maxSessions int) *impl.MdlReaderAuthSession {
	m := impl.NewMdlReaderAuthSession(impl.ReaderAuthConfig{MaxSessions: maxSessions})
	m.SetNow(mdlNow)
	return m
}

func mustAnchor(t *testing.T, m *impl.MdlReaderAuthSession, anchor string) {
	t.Helper()
	if err := m.RegisterTrustAnchor(anchor); err != nil {
		t.Fatalf("RegisterTrustAnchor(%q) failed: %v", anchor, err)
	}
}

func mustReader(t *testing.T, m *impl.MdlReaderAuthSession, subject string) {
	t.Helper()
	if err := m.RegisterReader(subject); err != nil {
		t.Fatalf("RegisterReader(%q) failed: %v", subject, err)
	}
}

func baseCert() impl.ReaderCertificate {
	return impl.ReaderCertificate{
		Subject: "reader-1",
		Issuer:  "reader-ca",
		Anchor:  "anchor-root",
		Purpose: []string{"document-read"},
		Raw:     []byte("reader-cert-bytes"),
	}
}

func beginRequest(t *testing.T, m *impl.MdlReaderAuthSession, sessionID, requestID, raw string) {
	t.Helper()
	if err := m.BeginSession(sessionID, impl.DeviceRequest{RequestID: requestID, Raw: []byte(raw)}); err != nil {
		t.Fatalf("BeginSession(%q) failed: %v", sessionID, err)
	}
}

func bindCert(t *testing.T, m *impl.MdlReaderAuthSession, sessionID string, cert impl.ReaderCertificate) {
	t.Helper()
	if err := m.BindReader(sessionID, cert); err != nil {
		t.Fatalf("BindReader(%q) failed: %v", sessionID, err)
	}
}

func verifySession(t *testing.T, m *impl.MdlReaderAuthSession, sessionID string) {
	t.Helper()
	if err := m.Verify(sessionID); err != nil {
		t.Fatalf("Verify(%q) failed: %v", sessionID, err)
	}
}

func TestRegisterTrustAnchorAndReader(t *testing.T) {
	m := newMdl(4)
	if err := m.RegisterTrustAnchor(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank anchor error = %v, want ErrInvalidRequest", err)
	}
	if err := m.RegisterReader(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank reader error = %v, want ErrInvalidRequest", err)
	}
	mustAnchor(t, m, "anchor-root")
	if err := m.RegisterTrustAnchor("anchor-root"); err != nil {
		t.Fatalf("repeated anchor registration failed: %v", err)
	}
	mustReader(t, m, "reader-1")
	if err := m.RegisterReader("reader-1"); err != nil {
		t.Fatalf("repeated reader registration failed: %v", err)
	}
	stats := m.Stats()
	if stats.TrustAnchors != 1 || stats.Readers != 1 || stats.Sessions != 0 {
		t.Fatalf("stats after registration = %+v, want one anchor and one reader", stats)
	}
}

func TestBeginSessionValidatesAndRejectsDuplicate(t *testing.T) {
	m := newMdl(4)
	valid := impl.DeviceRequest{RequestID: "req-1", Raw: []byte("device-request")}
	if err := m.BeginSession("", valid); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session id error = %v, want ErrInvalidRequest", err)
	}
	if err := m.BeginSession("s1", impl.DeviceRequest{Raw: []byte("device-request")}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing request id error = %v, want ErrInvalidRequest", err)
	}
	if err := m.BeginSession("s1", impl.DeviceRequest{RequestID: "req-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty request bytes error = %v, want ErrInvalidRequest", err)
	}
	if err := m.BeginSession("s1", valid); err != nil {
		t.Fatalf("BeginSession failed: %v", err)
	}
	if err := m.BeginSession("s1", valid); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	info, ok := m.Lookup("s1")
	if !ok || info.SessionID != "s1" || info.RequestID != "req-1" || info.Stage != impl.StageRequestReceived || info.ReceiptIssued {
		t.Fatalf("session after begin = %+v/%v", info, ok)
	}
}

func TestBindReaderAcceptsOneCertificate(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	cert := baseCert()
	if err := m.BindReader("s-missing", cert); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("bind on unknown session error = %v, want ErrSessionNotFound", err)
	}
	if err := m.BindReader("s1", impl.ReaderCertificate{Subject: "reader-1", Anchor: "anchor-root", Purpose: []string{"document-read"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("certificate without raw bytes error = %v, want ErrInvalidRequest", err)
	}
	if err := m.BindReader("s1", impl.ReaderCertificate{Subject: "reader-1", Anchor: "anchor-root", Raw: []byte("raw")}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("certificate without purpose error = %v, want ErrInvalidRequest", err)
	}
	bindCert(t, m, "s1", cert)
	if err := m.BindReader("s1", cert); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("second bind error = %v, want ErrInvalidRequest", err)
	}
	info, ok := m.Lookup("s1")
	if !ok || info.ReaderSubject != "reader-1" || info.Stage != impl.StageRequestReceived {
		t.Fatalf("session after bind = %+v/%v", info, ok)
	}
}

func TestVerifyRejectsUnknownTrustAnchor(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	cert := baseCert()
	cert.Anchor = "anchor-other"
	bindCert(t, m, "s1", cert)
	if err := m.Verify("s1"); !errors.Is(err, impl.ErrUnknownTrustAnchor) {
		t.Fatalf("unknown anchor error = %v, want ErrUnknownTrustAnchor", err)
	}
	info, ok := m.Lookup("s1")
	if !ok || info.Stage != impl.StageRequestReceived {
		t.Fatalf("session after failed verification = %+v/%v", info, ok)
	}
	mustAnchor(t, m, "anchor-other")
	verifySession(t, m, "s1")
	info, ok = m.Lookup("s1")
	if !ok || info.Stage != impl.StageReaderVerified {
		t.Fatalf("session after verification = %+v/%v, want the reader-verified stage", info, ok)
	}
}

func TestVerifyRejectsMissingDocumentReadPurpose(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	cert := baseCert()
	cert.Purpose = []string{"document-sign"}
	bindCert(t, m, "s1", cert)
	if err := m.Verify("s1"); !errors.Is(err, impl.ErrCertificateRejected) {
		t.Fatalf("missing purpose error = %v, want ErrCertificateRejected", err)
	}
	stats := m.Stats()
	if stats.Rejected != 1 || stats.Receipts != 0 {
		t.Fatalf("stats after rejected verification = %+v, want one rejection", stats)
	}
	if _, err := m.IssueReceipt("s1"); !errors.Is(err, impl.ErrReaderNotVerified) {
		t.Fatalf("receipt before verification error = %v, want ErrReaderNotVerified", err)
	}
}

func TestVerifyComputesTranscriptDigest(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	bindCert(t, m, "s1", baseCert())
	verifySession(t, m, "s1")
	digest, ok := m.TranscriptDigest("s1")
	if !ok || digest == "" {
		t.Fatalf("TranscriptDigest = %q/%v, want a digest", digest, ok)
	}
	again, _ := m.TranscriptDigest("s1")
	if again != digest {
		t.Fatalf("repeated digest = %q, want %q", again, digest)
	}
	if err := m.Verify("s1"); err != nil {
		t.Fatalf("repeated Verify failed: %v", err)
	}
	if stats := m.Stats(); stats.Sessions != 1 || stats.Receipts != 0 {
		t.Fatalf("stats before receipt = %+v, want one session without receipt", stats)
	}
}

func TestTranscriptDigestDependsOnBothRawBlobs(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-a", "device-request-a")
	bindCert(t, m, "s1", baseCert())
	verifySession(t, m, "s1")
	beginRequest(t, m, "s2", "req-b", "device-request-b")
	bindCert(t, m, "s2", baseCert())
	verifySession(t, m, "s2")
	beginRequest(t, m, "s3", "req-a", "device-request-a")
	bindCert(t, m, "s3", baseCert())
	verifySession(t, m, "s3")
	beginRequest(t, m, "s4", "req-a", "device-request-a")
	otherCert := baseCert()
	otherCert.Raw = []byte("reader-cert-bytes-2")
	bindCert(t, m, "s4", otherCert)
	verifySession(t, m, "s4")
	first, _ := m.TranscriptDigest("s1")
	second, _ := m.TranscriptDigest("s2")
	third, _ := m.TranscriptDigest("s3")
	fourth, _ := m.TranscriptDigest("s4")
	if first == "" {
		t.Fatal("empty transcript digest")
	}
	if first == second {
		t.Fatal("different device request bytes produced the same transcript digest")
	}
	if first != third {
		t.Fatalf("identical raw inputs produced digests %q and %q", first, third)
	}
	if first == fourth {
		t.Fatal("different certificate bytes produced the same transcript digest")
	}
}

func TestIssueReceiptRequiresVerification(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	bindCert(t, m, "s1", baseCert())
	if _, err := m.IssueReceipt("s1"); !errors.Is(err, impl.ErrReaderNotVerified) {
		t.Fatalf("receipt before verification error = %v, want ErrReaderNotVerified", err)
	}
	if _, err := m.IssueReceipt("s-missing"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("receipt on unknown session error = %v, want ErrSessionNotFound", err)
	}
	verifySession(t, m, "s1")
	digest, _ := m.TranscriptDigest("s1")
	receipt, err := m.IssueReceipt("s1")
	if err != nil {
		t.Fatalf("IssueReceipt failed: %v", err)
	}
	if receipt.SessionID != "s1" || receipt.RequestID != "req-1" || receipt.ReaderSubject != "reader-1" {
		t.Fatalf("receipt identity = %+v", receipt)
	}
	if receipt.TranscriptDigest != digest {
		t.Fatalf("receipt digest = %q, want %q", receipt.TranscriptDigest, digest)
	}
	if !receipt.IssuedAt.Equal(mdlNow) {
		t.Fatalf("receipt issued at = %v, want %v", receipt.IssuedAt, mdlNow)
	}
}

func TestReceiptIssuedOnlyOnce(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	bindCert(t, m, "s1", baseCert())
	verifySession(t, m, "s1")
	first, err := m.IssueReceipt("s1")
	if err != nil {
		t.Fatalf("first IssueReceipt failed: %v", err)
	}
	if _, err := m.IssueReceipt("s1"); !errors.Is(err, impl.ErrReceiptExists) {
		t.Fatalf("second IssueReceipt error = %v, want ErrReceiptExists", err)
	}
	if first.TranscriptDigest == "" {
		t.Fatal("first receipt has no transcript digest")
	}
	if stats := m.Stats(); stats.Receipts != 1 {
		t.Fatalf("stats after duplicate issue = %+v, want one receipt", stats)
	}
}

func TestSessionClosedAfterReceipt(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	cert := baseCert()
	bindCert(t, m, "s1", cert)
	verifySession(t, m, "s1")
	if _, err := m.IssueReceipt("s1"); err != nil {
		t.Fatalf("IssueReceipt failed: %v", err)
	}
	info, ok := m.Lookup("s1")
	if !ok || info.Stage != impl.StageReceiptIssued || !info.ReceiptIssued {
		t.Fatalf("session after receipt = %+v/%v", info, ok)
	}
	if err := m.BindReader("s1", cert); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("bind after receipt error = %v, want ErrSessionClosed", err)
	}
	if err := m.Verify("s1"); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("verify after receipt error = %v, want ErrSessionClosed", err)
	}
	if _, err := m.IssueReceipt("s1"); !errors.Is(err, impl.ErrReceiptExists) {
		t.Fatalf("second receipt error = %v, want ErrReceiptExists", err)
	}
	if err := m.BeginSession("s1", impl.DeviceRequest{RequestID: "req-9", Raw: []byte("again")}); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("reopened session error = %v, want ErrSessionExists", err)
	}
}

func TestStatsCountRejectedVerifications(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	bindCert(t, m, "s1", baseCert())
	verifySession(t, m, "s1")
	if _, err := m.IssueReceipt("s1"); err != nil {
		t.Fatalf("IssueReceipt failed: %v", err)
	}
	beginRequest(t, m, "s2", "req-2", "device-request-2")
	brokenCert := baseCert()
	brokenCert.Anchor = "anchor-missing"
	bindCert(t, m, "s2", brokenCert)
	if err := m.Verify("s2"); !errors.Is(err, impl.ErrUnknownTrustAnchor) {
		t.Fatalf("unknown anchor error = %v, want ErrUnknownTrustAnchor", err)
	}
	stats := m.Stats()
	want := impl.ReaderAuthStats{TrustAnchors: 1, Readers: 1, Sessions: 2, Receipts: 1, Rejected: 1}
	if stats != want {
		t.Fatalf("stats = %+v, want %+v", stats, want)
	}
}

func TestSnapshotRestorePreservesSessions(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	bindCert(t, m, "s1", baseCert())
	verifySession(t, m, "s1")
	if _, err := m.IssueReceipt("s1"); err != nil {
		t.Fatalf("IssueReceipt failed: %v", err)
	}
	beginRequest(t, m, "s2", "req-2", "device-request-2")
	bindCert(t, m, "s2", baseCert())
	verifySession(t, m, "s2")
	firstDigest, _ := m.TranscriptDigest("s1")
	secondDigest, _ := m.TranscriptDigest("s2")
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMdl(4)
	restored.SetNow(mdlNow.Add(2 * time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != m.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), m.Config())
	}
	if restored.Stats() != m.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), m.Stats())
	}
	info, ok := restored.Lookup("s1")
	if !ok || info.Stage != impl.StageReceiptIssued || !info.ReceiptIssued {
		t.Fatalf("restored issued session = %+v/%v", info, ok)
	}
	digest, ok := restored.TranscriptDigest("s1")
	if !ok || digest != firstDigest {
		t.Fatalf("restored digest = %q/%v, want %q", digest, ok, firstDigest)
	}
	if _, err := restored.IssueReceipt("s1"); !errors.Is(err, impl.ErrReceiptExists) {
		t.Fatalf("duplicate receipt after restore error = %v, want ErrReceiptExists", err)
	}
	if err := restored.BeginSession("s1", impl.DeviceRequest{RequestID: "req-9", Raw: []byte("again")}); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("reopened session after restore error = %v, want ErrSessionExists", err)
	}
	receipt, err := restored.IssueReceipt("s2")
	if err != nil {
		t.Fatalf("IssueReceipt for the verified session failed: %v", err)
	}
	if receipt.TranscriptDigest != secondDigest || !receipt.IssuedAt.Equal(mdlNow.Add(2*time.Hour)) {
		t.Fatalf("receipt after restore = %+v", receipt)
	}
}

func TestRestoreRejectsMalformedKeepsState(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	bindCert(t, m, "s1", baseCert())
	verifySession(t, m, "s1")
	if _, err := m.IssueReceipt("s1"); err != nil {
		t.Fatalf("IssueReceipt failed: %v", err)
	}
	if err := m.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := m.Lookup("s1")
	if !ok || info.Stage != impl.StageReceiptIssued {
		t.Fatalf("session after rejected restore = %+v/%v", info, ok)
	}
	if _, err := m.IssueReceipt("s1"); !errors.Is(err, impl.ErrReceiptExists) {
		t.Fatalf("receipt after rejected restore error = %v, want ErrReceiptExists", err)
	}
}

func TestConcurrentIssueReceiptSingleWinner(t *testing.T) {
	m := newMdl(4)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	bindCert(t, m, "s1", baseCert())
	verifySession(t, m, "s1")

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.IssueReceipt("s1")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	issued := 0
	duplicated := 0
	for err := range errs {
		switch {
		case err == nil:
			issued++
		case errors.Is(err, impl.ErrReceiptExists):
			duplicated++
		default:
			t.Fatalf("unexpected concurrent issue error = %v", err)
		}
	}
	if issued != 1 || duplicated != workers-1 {
		t.Fatalf("concurrent issue results: %d issued, %d duplicated", issued, duplicated)
	}
	if stats := m.Stats(); stats.Receipts != 1 {
		t.Fatalf("stats after concurrent issue = %+v, want one receipt", stats)
	}
}

func TestClockAndConfig(t *testing.T) {
	m := impl.NewMdlReaderAuthSession(impl.ReaderAuthConfig{MaxSessions: 3})
	if m.Config().MaxSessions != 3 {
		t.Fatalf("Config = %+v, want bound 3", m.Config())
	}
	m.SetNow(mdlNow)
	mustAnchor(t, m, "anchor-root")
	mustReader(t, m, "reader-1")
	beginRequest(t, m, "s1", "req-1", "device-request")
	bindCert(t, m, "s1", baseCert())
	verifySession(t, m, "s1")
	first, err := m.IssueReceipt("s1")
	if err != nil || !first.IssuedAt.Equal(mdlNow) {
		t.Fatalf("first receipt = %+v/%v, want issued at %v", first, err, mdlNow)
	}
	late := mdlNow.Add(45 * time.Minute)
	m.SetNow(late)
	beginRequest(t, m, "s2", "req-2", "device-request-2")
	bindCert(t, m, "s2", baseCert())
	verifySession(t, m, "s2")
	second, err := m.IssueReceipt("s2")
	if err != nil || !second.IssuedAt.Equal(late) {
		t.Fatalf("second receipt = %+v/%v, want issued at %v", second, err, late)
	}
	if stats := m.Stats(); stats.Sessions != 2 || stats.Receipts != 2 {
		t.Fatalf("stats = %+v, want two sessions and two receipts", stats)
	}
}

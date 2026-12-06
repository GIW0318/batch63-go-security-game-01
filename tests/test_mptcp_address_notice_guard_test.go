package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-net-11"
)

var noticeNow = time.Date(2026, 10, 12, 8, 30, 0, 0, time.UTC)

const noticeSecret = "notice-secret"

type noticeTestSigner struct{ secret string }

func (s noticeTestSigner) Sign(m impl.NoticeMaterial) string {
	return s.secret + "|" + m.AddressID + "|" + m.Address + "|" + m.Token + "|" + strconv.Itoa(m.Generation)
}

func (s noticeTestSigner) Verify(m impl.NoticeMaterial, code string) bool {
	return s.Sign(m) == code
}

func newNoticeGuard(cfg impl.GuardConfig) *impl.MptcpAddressNoticeGuard {
	if cfg.Signer == nil {
		cfg.Signer = noticeTestSigner{secret: noticeSecret}
	}
	g := impl.NewMptcpAddressNoticeGuard(cfg)
	g.SetNow(noticeNow)
	return g
}

func signNotice(req impl.NoticeRequest, token string) string {
	return noticeTestSigner{secret: noticeSecret}.Sign(impl.NoticeMaterial{
		AddressID:  req.AddressID,
		Address:    req.Address,
		Port:       req.Port,
		Token:      token,
		Generation: req.Generation,
	})
}

func openNoticeConn(t *testing.T, g *impl.MptcpAddressNoticeGuard, connID, token string) {
	t.Helper()
	if err := g.OpenConnection(connID, token); err != nil {
		t.Fatalf("OpenConnection(%q) failed: %v", connID, err)
	}
}

func announceOK(t *testing.T, g *impl.MptcpAddressNoticeGuard, connID, token string, req impl.NoticeRequest) {
	t.Helper()
	state, err := g.Announce(connID, req, signNotice(req, token))
	if err != nil {
		t.Fatalf("Announce(%q) failed: %v", req.AddressID, err)
	}
	if state != impl.NoticeValid {
		t.Fatalf("Announce(%q) state = %v, want NoticeValid", req.AddressID, state)
	}
}

func baseNotice() impl.NoticeRequest {
	return impl.NoticeRequest{AddressID: "addr-1", Address: "10.0.0.1", Port: 8443, Generation: 1}
}

func TestOpenConnectionValidatesAndRejectsDuplicates(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{})
	if err := g.OpenConnection(" ", "token-1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank connection error = %v, want ErrInvalidRequest", err)
	}
	if err := g.OpenConnection("conn-1", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank token error = %v, want ErrInvalidRequest", err)
	}
	openNoticeConn(t, g, "conn-1", "token-1")
	if err := g.OpenConnection("conn-1", "token-1"); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("duplicate connection error = %v, want ErrConnectionExists", err)
	}
	if err := g.CloseConnection("conn-ghost"); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("unknown connection close error = %v, want ErrConnectionNotFound", err)
	}
	if _, err := g.RotateToken("conn-ghost", "token-2"); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("unknown connection rotation error = %v, want ErrConnectionNotFound", err)
	}
}

func TestAnnounceRequiresValidSignature(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{})
	openNoticeConn(t, g, "conn-1", "token-1")
	req := baseNotice()
	if _, err := g.Announce("conn-1", req, "forged"); !errors.Is(err, impl.ErrAuthFailed) {
		t.Fatalf("forged notice error = %v, want ErrAuthFailed", err)
	}
	if _, ok := g.LookupNotice("conn-1", req.AddressID); ok {
		t.Fatal("forged notice was stored")
	}
	if got := len(g.Conflicts("conn-1")); got != 0 {
		t.Fatalf("conflicts after forged notice = %d, want 0", got)
	}
	if _, err := g.Announce("conn-ghost", req, signNotice(req, "token-1")); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("unknown connection announce error = %v, want ErrConnectionNotFound", err)
	}
}

func TestAnnounceStoresValidNotice(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{NoticeTTL: 10 * time.Minute})
	openNoticeConn(t, g, "conn-1", "token-1")
	req := baseNotice()
	announceOK(t, g, "conn-1", "token-1", req)
	notice, ok := g.LookupNotice("conn-1", req.AddressID)
	if !ok {
		t.Fatal("LookupNotice missed the accepted notice")
	}
	if notice.Address != req.Address || notice.Port != req.Port || notice.Generation != req.Generation || notice.State != impl.NoticeValid {
		t.Fatalf("stored notice = %+v, want the accepted address and generation", notice)
	}
	if !notice.ExpiresAt.Equal(noticeNow.Add(10 * time.Minute)) {
		t.Fatalf("expires at = %v, want %v", notice.ExpiresAt, noticeNow.Add(10*time.Minute))
	}
	g.SetNow(noticeNow.Add(time.Minute))
	announceOK(t, g, "conn-1", "token-1", req)
	again, _ := g.LookupNotice("conn-1", req.AddressID)
	if again.Generation != 1 || !again.ExpiresAt.Equal(notice.ExpiresAt) {
		t.Fatalf("idempotent notice = %+v, want the original generation and expiry", again)
	}
	next := req
	next.Generation = 2
	announceOK(t, g, "conn-1", "token-1", next)
	updated, _ := g.LookupNotice("conn-1", req.AddressID)
	if updated.Generation != 2 {
		t.Fatalf("updated generation = %d, want 2", updated.Generation)
	}
	stats := g.Stats()
	if stats.Connections != 1 || stats.ValidNotices != 1 || stats.Subflows != 0 {
		t.Fatalf("stats = %+v, want one connection and one notice", stats)
	}
}

func TestAnnounceValidatesFieldsAndGeneration(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{})
	openNoticeConn(t, g, "conn-1", "token-1")
	base := baseNotice()
	bad := base
	bad.AddressID = " "
	if _, err := g.Announce("conn-1", bad, signNotice(bad, "token-1")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank address identifier error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.Address = ""
	if _, err := g.Announce("conn-1", bad, signNotice(bad, "token-1")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank address error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.Port = 0
	if _, err := g.Announce("conn-1", bad, signNotice(bad, "token-1")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero port error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.Port = 70000
	if _, err := g.Announce("conn-1", bad, signNotice(bad, "token-1")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("oversized port error = %v, want ErrInvalidRequest", err)
	}
	bad = base
	bad.Generation = 0
	if _, err := g.Announce("conn-1", bad, signNotice(bad, "token-1")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero generation error = %v, want ErrInvalidRequest", err)
	}
	announceOK(t, g, "conn-1", "token-1", base)
	next := base
	next.Generation = 2
	announceOK(t, g, "conn-1", "token-1", next)
	stale := base
	if _, err := g.Announce("conn-1", stale, signNotice(stale, "token-1")); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation error = %v, want ErrStaleGeneration", err)
	}
	notice, _ := g.LookupNotice("conn-1", base.AddressID)
	if notice.Generation != 2 {
		t.Fatalf("generation after stale notice = %d, want 2", notice.Generation)
	}
}

func TestOpenSubflowRequiresNoticeAndIsExclusive(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{})
	openNoticeConn(t, g, "conn-1", "token-1")
	if _, err := g.OpenSubflow("conn-1", "sf-1", "addr-1"); !errors.Is(err, impl.ErrNoticeNotFound) {
		t.Fatalf("subflow without notice error = %v, want ErrNoticeNotFound", err)
	}
	req := baseNotice()
	announceOK(t, g, "conn-1", "token-1", req)
	sf, err := g.OpenSubflow("conn-1", "sf-1", req.AddressID)
	if err != nil {
		t.Fatalf("OpenSubflow failed: %v", err)
	}
	if sf.SubflowID != "sf-1" || sf.AddressID != req.AddressID || sf.Address != req.Address || sf.Port != req.Port {
		t.Fatalf("subflow = %+v, want the announced endpoint", sf)
	}
	again, err := g.OpenSubflow("conn-1", "sf-1", req.AddressID)
	if err != nil || again != sf {
		t.Fatalf("idempotent subflow = %+v/%v, want %+v", again, err, sf)
	}
	if _, err := g.OpenSubflow("conn-1", "sf-2", req.AddressID); !errors.Is(err, impl.ErrSubflowExists) {
		t.Fatalf("second subflow error = %v, want ErrSubflowExists", err)
	}
	if stats := g.Stats(); stats.Subflows != 1 {
		t.Fatalf("subflow count = %d, want 1", stats.Subflows)
	}
}

func TestExpiredNoticeBlocksSubflowAndCanBeReannounced(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{NoticeTTL: 10 * time.Minute})
	openNoticeConn(t, g, "conn-1", "token-1")
	req := baseNotice()
	announceOK(t, g, "conn-1", "token-1", req)
	g.SetNow(noticeNow.Add(11 * time.Minute))
	if _, ok := g.LookupNotice("conn-1", req.AddressID); ok {
		t.Fatal("expired notice still reported as active")
	}
	if _, err := g.OpenSubflow("conn-1", "sf-1", req.AddressID); !errors.Is(err, impl.ErrNoticeExpired) {
		t.Fatalf("subflow on expired notice error = %v, want ErrNoticeExpired", err)
	}
	announceOK(t, g, "conn-1", "token-1", req)
	notice, ok := g.LookupNotice("conn-1", req.AddressID)
	if !ok || notice.Generation != 1 || notice.State != impl.NoticeValid {
		t.Fatalf("re-announced notice = %+v/%v, want generation 1", notice, ok)
	}
}

func TestRemoveAddressRequiresCurrentTokenAndIdleSubflow(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{})
	openNoticeConn(t, g, "conn-1", "token-1")
	req := baseNotice()
	announceOK(t, g, "conn-1", "token-1", req)
	if _, err := g.OpenSubflow("conn-1", "sf-1", req.AddressID); err != nil {
		t.Fatalf("OpenSubflow failed: %v", err)
	}
	if err := g.RemoveAddress("conn-1", req.AddressID, "wrong-token"); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("wrong token removal error = %v, want ErrNotOwner", err)
	}
	if err := g.RemoveAddress("conn-1", req.AddressID, "token-1"); !errors.Is(err, impl.ErrSubflowActive) {
		t.Fatalf("busy address removal error = %v, want ErrSubflowActive", err)
	}
	if err := g.CloseSubflow("conn-1", "sf-1"); err != nil {
		t.Fatalf("CloseSubflow failed: %v", err)
	}
	if err := g.RemoveAddress("conn-1", req.AddressID, "token-1"); err != nil {
		t.Fatalf("RemoveAddress failed: %v", err)
	}
	if _, ok := g.LookupNotice("conn-1", req.AddressID); ok {
		t.Fatal("removed notice still reported as active")
	}
	if err := g.RemoveAddress("conn-1", req.AddressID, "token-1"); !errors.Is(err, impl.ErrNoticeNotFound) {
		t.Fatalf("second removal error = %v, want ErrNoticeNotFound", err)
	}
}

func TestCloseSubflowKeepsAddressNotice(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{})
	openNoticeConn(t, g, "conn-1", "token-1")
	req := baseNotice()
	announceOK(t, g, "conn-1", "token-1", req)
	if _, err := g.OpenSubflow("conn-1", "sf-1", req.AddressID); err != nil {
		t.Fatalf("OpenSubflow failed: %v", err)
	}
	if err := g.CloseSubflow("conn-1", "sf-1"); err != nil {
		t.Fatalf("CloseSubflow failed: %v", err)
	}
	if _, ok := g.LookupNotice("conn-1", req.AddressID); !ok {
		t.Fatal("closing a subflow removed its address notice")
	}
	if err := g.CloseSubflow("conn-1", "sf-ghost"); !errors.Is(err, impl.ErrSubflowNotFound) {
		t.Fatalf("unknown subflow close error = %v, want ErrSubflowNotFound", err)
	}
	sf, err := g.OpenSubflow("conn-1", "sf-2", req.AddressID)
	if err != nil || sf.SubflowID != "sf-2" {
		t.Fatalf("reopened subflow = %+v/%v, want sf-2", sf, err)
	}
	if stats := g.Stats(); stats.Subflows != 1 || stats.ValidNotices != 1 {
		t.Fatalf("stats = %+v, want one subflow and one notice", stats)
	}
}

func TestCloseConnectionRejectsLaterRequests(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{})
	openNoticeConn(t, g, "conn-1", "token-1")
	req := baseNotice()
	announceOK(t, g, "conn-1", "token-1", req)
	if _, err := g.OpenSubflow("conn-1", "sf-1", req.AddressID); err != nil {
		t.Fatalf("OpenSubflow failed: %v", err)
	}
	if err := g.CloseConnection("conn-1"); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if err := g.CloseConnection("conn-1"); err != nil {
		t.Fatalf("second CloseConnection failed: %v", err)
	}
	if err := g.OpenConnection("conn-1", "token-1"); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("reopen closed connection error = %v, want ErrConnectionExists", err)
	}
	other := impl.NoticeRequest{AddressID: "addr-2", Address: "10.0.0.2", Port: 8443, Generation: 1}
	if _, err := g.Announce("conn-1", other, signNotice(other, "token-1")); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("announce on closed connection error = %v, want ErrConnectionClosed", err)
	}
	if _, err := g.OpenSubflow("conn-1", "sf-2", req.AddressID); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("subflow on closed connection error = %v, want ErrConnectionClosed", err)
	}
	if err := g.RemoveAddress("conn-1", req.AddressID, "token-1"); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("removal on closed connection error = %v, want ErrConnectionClosed", err)
	}
	if _, err := g.RotateToken("conn-1", "token-2"); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("rotation on closed connection error = %v, want ErrConnectionClosed", err)
	}
	stats := g.Stats()
	if stats.Connections != 1 || stats.ValidNotices != 0 || stats.Subflows != 0 {
		t.Fatalf("stats after close = %+v, want one connection and no live state", stats)
	}
}

func TestNoticeLimitCapsAddressIdentifiers(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{MaxNoticesPerConnection: 1})
	openNoticeConn(t, g, "conn-1", "token-1")
	first := baseNotice()
	announceOK(t, g, "conn-1", "token-1", first)
	second := impl.NoticeRequest{AddressID: "addr-2", Address: "10.0.0.2", Port: 8443, Generation: 1}
	if _, err := g.Announce("conn-1", second, signNotice(second, "token-1")); !errors.Is(err, impl.ErrNoticeLimit) {
		t.Fatalf("notice limit error = %v, want ErrNoticeLimit", err)
	}
	if _, ok := g.LookupNotice("conn-1", second.AddressID); ok {
		t.Fatal("rejected notice still occupies an address identifier")
	}
	if stats := g.Stats(); stats.ValidNotices != 1 {
		t.Fatalf("valid notices = %d, want 1", stats.ValidNotices)
	}
}

func TestSubflowLimitCapsSubflows(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{MaxSubflowsPerConnection: 1})
	openNoticeConn(t, g, "conn-1", "token-1")
	first := baseNotice()
	announceOK(t, g, "conn-1", "token-1", first)
	second := impl.NoticeRequest{AddressID: "addr-2", Address: "10.0.0.2", Port: 8443, Generation: 1}
	announceOK(t, g, "conn-1", "token-1", second)
	if _, err := g.OpenSubflow("conn-1", "sf-1", first.AddressID); err != nil {
		t.Fatalf("first subflow failed: %v", err)
	}
	if _, err := g.OpenSubflow("conn-1", "sf-2", second.AddressID); !errors.Is(err, impl.ErrSubflowLimit) {
		t.Fatalf("subflow limit error = %v, want ErrSubflowLimit", err)
	}
	if stats := g.Stats(); stats.Subflows != 1 {
		t.Fatalf("subflow count = %d, want 1", stats.Subflows)
	}
}

func TestRotateTokenAdvancesGeneration(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{})
	openNoticeConn(t, g, "conn-1", "token-1")
	generation, err := g.RotateToken("conn-1", "token-2")
	if err != nil || generation != 2 {
		t.Fatalf("RotateToken = %d/%v, want generation 2", generation, err)
	}
	req := baseNotice()
	announceOK(t, g, "conn-1", "token-2", req)
	if _, err := g.RotateToken("conn-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank token rotation error = %v, want ErrInvalidRequest", err)
	}
	generation, err = g.RotateToken("conn-1", "token-3")
	if err != nil || generation != 3 {
		t.Fatalf("second rotation = %d/%v, want generation 3", generation, err)
	}
}

func TestConcurrentAnnounceCreatesSingleNotice(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{})
	openNoticeConn(t, g, "conn-1", "token-1")
	req := baseNotice()
	code := signNotice(req, "token-1")
	const workers = 32
	var wg sync.WaitGroup
	states := make(chan impl.NoticeState, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			state, err := g.Announce("conn-1", req, code)
			states <- state
			errs <- err
		}()
	}
	wg.Wait()
	close(states)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent announce error = %v, want nil", err)
		}
	}
	for state := range states {
		if state != impl.NoticeValid {
			t.Fatalf("concurrent announce state = %v, want NoticeValid", state)
		}
	}
	stats := g.Stats()
	if stats.ValidNotices != 1 || stats.Conflicts != 0 {
		t.Fatalf("stats after concurrent announce = %+v, want one notice", stats)
	}
}

func TestSnapshotRestorePreservesGuardState(t *testing.T) {
	cfg := impl.GuardConfig{
		MaxNoticesPerConnection:  4,
		MaxSubflowsPerConnection: 2,
		NoticeTTL:                10 * time.Minute,
	}
	g := newNoticeGuard(cfg)
	openNoticeConn(t, g, "conn-1", "token-1")
	req := baseNotice()
	announceOK(t, g, "conn-1", "token-1", req)
	if _, err := g.OpenSubflow("conn-1", "sf-1", req.AddressID); err != nil {
		t.Fatalf("OpenSubflow failed: %v", err)
	}
	if _, err := g.RotateToken("conn-1", "token-2"); err != nil {
		t.Fatalf("first RotateToken failed: %v", err)
	}
	if _, err := g.RotateToken("conn-1", "token-3"); err != nil {
		t.Fatalf("second RotateToken failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNoticeGuard(cfg)
	restored.SetNow(noticeNow.Add(5 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	notice, ok := restored.LookupNotice("conn-1", req.AddressID)
	if !ok || notice.Address != req.Address || notice.Generation != 1 {
		t.Fatalf("restored notice = %+v/%v, want the accepted notice", notice, ok)
	}
	sf, err := restored.OpenSubflow("conn-1", "sf-1", req.AddressID)
	if err != nil || sf.SubflowID != "sf-1" {
		t.Fatalf("restored subflow = %+v/%v, want sf-1", sf, err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	generation, err := restored.RotateToken("conn-1", "token-4")
	if err != nil || generation != 4 {
		t.Fatalf("token generation after restore = %d/%v, want 4", generation, err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newNoticeGuard(impl.GuardConfig{NoticeTTL: time.Minute})
	openNoticeConn(t, g, "conn-1", "token-1")
	req := baseNotice()
	announceOK(t, g, "conn-1", "token-1", req)
	for _, data := range [][]byte{nil, []byte("not-a-notice-snapshot")} {
		if err := g.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	notice, ok := g.LookupNotice("conn-1", req.AddressID)
	if !ok || notice.Generation != 1 {
		t.Fatalf("notice after malformed restore = %+v/%v, want generation 1", notice, ok)
	}
	announceOK(t, g, "conn-1", "token-1", req)
}

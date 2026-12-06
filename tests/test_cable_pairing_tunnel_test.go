package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-auth-04"
)

func newTunnelStore(maxTTL int) *impl.CablePairingTunnel {
	return impl.NewCablePairingTunnel(impl.TunnelConfig{MaxTTLSteps: maxTTL})
}

func mustCreateTunnel(t *testing.T, store *impl.CablePairingTunnel, code, presenterKey string, ttl int) impl.TunnelSession {
	t.Helper()
	session, err := store.Create(code, presenterKey, ttl)
	if err != nil {
		t.Fatalf("Create(%q) failed: %v", code, err)
	}
	return session
}

func mustScanTunnel(t *testing.T, store *impl.CablePairingTunnel, code, scannerKey string) impl.TunnelSession {
	t.Helper()
	session, err := store.Scan(code, scannerKey)
	if err != nil {
		t.Fatalf("Scan(%q) failed: %v", code, err)
	}
	return session
}

func mustConfirmTunnel(t *testing.T, store *impl.CablePairingTunnel, tunnelID string, side impl.TunnelSide, peerKey string) {
	t.Helper()
	if err := store.Confirm(tunnelID, side, peerKey); err != nil {
		t.Fatalf("Confirm(%q, %d) failed: %v", tunnelID, side, err)
	}
}

func TestCreateValidation(t *testing.T) {
	store := newTunnelStore(10)
	if _, err := store.Create("   ", "pk", 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank code error = %v, want ErrInvalidRequest", err)
	}
	if _, err := store.Create("code-1", " ", 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank presenter key error = %v, want ErrInvalidRequest", err)
	}
	if _, err := store.Create("code-1", "pk", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero lifetime error = %v, want ErrInvalidRequest", err)
	}
	if _, err := store.Create("code-1", "pk", 11); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("lifetime above bound error = %v, want ErrInvalidRequest", err)
	}
	session := mustCreateTunnel(t, store, "code-1", "pk", 3)
	if session.TunnelID != "code-1" || session.PresenterKey != "pk" || session.ScannerKey != "" || session.Phase != impl.PhaseIssued || session.ExpiresAt != 3 {
		t.Fatalf("created session = %+v, want issued code-1 with expiry 3", session)
	}
	if _, err := store.Create("code-1", "pk-2", 3); !errors.Is(err, impl.ErrCodeExists) {
		t.Fatalf("duplicate code error = %v, want ErrCodeExists", err)
	}
}

func TestScanJoinsOnce(t *testing.T) {
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-1", "pk", 4)
	session := mustScanTunnel(t, store, "code-1", "sk")
	if session.Phase != impl.PhaseScanned || session.ScannerKey != "sk" {
		t.Fatalf("scanned session = %+v, want phase scanned with key sk", session)
	}
	if _, err := store.Scan("code-1", "sk-2"); !errors.Is(err, impl.ErrTunnelAlreadyScanned) {
		t.Fatalf("second scan error = %v, want ErrTunnelAlreadyScanned", err)
	}
	info, ok := store.Inspect("code-1")
	if !ok || info.ScannerKey != "sk" || info.Phase != impl.PhaseScanned {
		t.Fatalf("session after rejected scan = %+v/%v, want key sk and phase scanned", info, ok)
	}
}

func TestScanRejectsUnknownAndExpired(t *testing.T) {
	store := newTunnelStore(10)
	if _, err := store.Scan("ghost", "sk"); !errors.Is(err, impl.ErrTunnelNotFound) {
		t.Fatalf("scan unknown error = %v, want ErrTunnelNotFound", err)
	}
	mustCreateTunnel(t, store, "code-2", "pk", 2)
	store.SetStep(2)
	if _, err := store.Scan("code-2", "sk"); !errors.Is(err, impl.ErrTunnelExpired) {
		t.Fatalf("scan expired error = %v, want ErrTunnelExpired", err)
	}
	mustCreateTunnel(t, store, "code-3", "pk", 3)
	if _, err := store.Scan("code-3", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank scanner key error = %v, want ErrInvalidRequest", err)
	}
}

func TestConfirmBeforeScan(t *testing.T) {
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-1", "pk", 4)
	if err := store.Confirm("code-1", impl.SidePresenter, "sk"); !errors.Is(err, impl.ErrNotScanned) {
		t.Fatalf("confirm before scan error = %v, want ErrNotScanned", err)
	}
	mustScanTunnel(t, store, "code-1", "sk")
	if err := store.Confirm("code-1", impl.TunnelSide(0), "pk"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown side error = %v, want ErrInvalidRequest", err)
	}
	if err := store.Confirm("ghost", impl.SidePresenter, "sk"); !errors.Is(err, impl.ErrTunnelNotFound) {
		t.Fatalf("confirm unknown tunnel error = %v, want ErrTunnelNotFound", err)
	}
}

func TestConfirmRequiresBothSides(t *testing.T) {
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-1", "pk", 4)
	mustScanTunnel(t, store, "code-1", "sk")
	mustConfirmTunnel(t, store, "code-1", impl.SidePresenter, "sk")
	info, ok := store.Inspect("code-1")
	if !ok || info.Phase != impl.PhaseScanned {
		t.Fatalf("phase after one confirmation = %+v/%v, want scanned", info, ok)
	}
	if _, err := store.Open("code-1"); !errors.Is(err, impl.ErrNotConfirmed) {
		t.Fatalf("open after one confirmation error = %v, want ErrNotConfirmed", err)
	}
	mustConfirmTunnel(t, store, "code-1", impl.SideScanner, "pk")
	info, ok = store.Inspect("code-1")
	if !ok || info.Phase != impl.PhaseConfirmed {
		t.Fatalf("phase after both confirmations = %+v/%v, want confirmed", info, ok)
	}
}

func TestOpenAfterBothConfirmations(t *testing.T) {
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-1", "pk", 4)
	mustScanTunnel(t, store, "code-1", "sk")
	mustConfirmTunnel(t, store, "code-1", impl.SidePresenter, "sk")
	mustConfirmTunnel(t, store, "code-1", impl.SideScanner, "pk")
	session, err := store.Open("code-1")
	if err != nil || session.Phase != impl.PhaseOpen {
		t.Fatalf("Open = %+v/%v, want phase open", session, err)
	}
	info, ok := store.Inspect("code-1")
	if !ok || info.Phase != impl.PhaseOpen {
		t.Fatalf("session after open = %+v/%v, want phase open", info, ok)
	}
}

func TestExchangeOnlyWhenOpen(t *testing.T) {
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-locked", "pk", 4)
	mustScanTunnel(t, store, "code-locked", "sk")
	if _, err := store.Exchange("code-locked", []byte("assertion")); !errors.Is(err, impl.ErrTunnelNotOpen) {
		t.Fatalf("exchange before confirmations error = %v, want ErrTunnelNotOpen", err)
	}
	if stats := store.Stats(); stats.Bytes != 0 {
		t.Fatalf("bytes after rejected exchange = %d, want 0", stats.Bytes)
	}
	mustCreateTunnel(t, store, "code-open", "pk", 4)
	mustScanTunnel(t, store, "code-open", "sk")
	mustConfirmTunnel(t, store, "code-open", impl.SidePresenter, "sk")
	mustConfirmTunnel(t, store, "code-open", impl.SideScanner, "pk")
	if _, err := store.Open("code-open"); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	delivered, err := store.Exchange("code-open", []byte("assertion"))
	if err != nil || delivered != 9 {
		t.Fatalf("Exchange = %d/%v, want 9/nil", delivered, err)
	}
	delivered, err = store.Exchange("code-open", []byte("abc"))
	if err != nil || delivered != 3 {
		t.Fatalf("second Exchange = %d/%v, want 3/nil", delivered, err)
	}
	if stats := store.Stats(); stats.Bytes != 12 {
		t.Fatalf("delivered bytes = %d, want 12", stats.Bytes)
	}
}

func TestExchangeRejectsEmptyPayload(t *testing.T) {
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-1", "pk", 4)
	mustScanTunnel(t, store, "code-1", "sk")
	mustConfirmTunnel(t, store, "code-1", impl.SidePresenter, "sk")
	mustConfirmTunnel(t, store, "code-1", impl.SideScanner, "pk")
	if _, err := store.Open("code-1"); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if _, err := store.Exchange("code-1", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("nil payload error = %v, want ErrInvalidRequest", err)
	}
	if _, err := store.Exchange("code-1", []byte{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty payload error = %v, want ErrInvalidRequest", err)
	}
	if stats := store.Stats(); stats.Bytes != 0 {
		t.Fatalf("bytes after empty exchanges = %d, want 0", stats.Bytes)
	}
}

func TestCloseMakesTunnelUnusable(t *testing.T) {
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-1", "pk", 4)
	mustScanTunnel(t, store, "code-1", "sk")
	mustConfirmTunnel(t, store, "code-1", impl.SidePresenter, "sk")
	mustConfirmTunnel(t, store, "code-1", impl.SideScanner, "pk")
	if _, err := store.Open("code-1"); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if err := store.Close("code-1"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	info, ok := store.Inspect("code-1")
	if !ok || info.Phase != impl.PhaseClosed {
		t.Fatalf("session after close = %+v/%v, want phase closed", info, ok)
	}
	if _, err := store.Exchange("code-1", []byte("late")); !errors.Is(err, impl.ErrTunnelNotOpen) {
		t.Fatalf("exchange after close error = %v, want ErrTunnelNotOpen", err)
	}
	if err := store.Close("code-1"); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	if _, err := store.Create("code-1", "pk", 4); !errors.Is(err, impl.ErrCodeExists) {
		t.Fatalf("reused code error = %v, want ErrCodeExists", err)
	}
}

func TestExpiryVoidsSession(t *testing.T) {
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-1", "pk", 2)
	store.SetStep(2)
	if swept := store.Sweep(); swept != 1 {
		t.Fatalf("Sweep = %d, want 1", swept)
	}
	info, ok := store.Inspect("code-1")
	if !ok || info.Phase != impl.PhaseVoid {
		t.Fatalf("session after expiry = %+v/%v, want phase void", info, ok)
	}
	if _, err := store.Open("code-1"); !errors.Is(err, impl.ErrTunnelExpired) {
		t.Fatalf("open expired error = %v, want ErrTunnelExpired", err)
	}
	if _, err := store.Exchange("code-1", []byte("x")); !errors.Is(err, impl.ErrTunnelExpired) {
		t.Fatalf("exchange expired error = %v, want ErrTunnelExpired", err)
	}
	if stats := store.Stats(); stats.Void != 1 {
		t.Fatalf("void sessions = %d, want 1", stats.Void)
	}
}

func TestConcurrentScansOnlyOneWins(t *testing.T) {
	const workers = 8
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-1", "pk", 4)
	var wg sync.WaitGroup
	results := make(chan struct {
		key string
		err error
	}, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("sk-%d", i)
			_, err := store.Scan("code-1", key)
			results <- struct {
				key string
				err error
			}{key: key, err: err}
		}(i)
	}
	wg.Wait()
	close(results)
	winners := 0
	winnerKey := ""
	for result := range results {
		if result.err == nil {
			winners++
			winnerKey = result.key
			continue
		}
		if !errors.Is(result.err, impl.ErrTunnelAlreadyScanned) {
			t.Fatalf("concurrent scan error = %v, want ErrTunnelAlreadyScanned", result.err)
		}
	}
	if winners != 1 {
		t.Fatalf("successful scans = %d, want exactly 1", winners)
	}
	info, ok := store.Inspect("code-1")
	if !ok || info.ScannerKey != winnerKey || info.Phase != impl.PhaseScanned {
		t.Fatalf("session after concurrent scans = %+v/%v, want key %q", info, ok, winnerKey)
	}
}

func TestSnapshotRestoreSessions(t *testing.T) {
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-1", "pk", 4)
	mustScanTunnel(t, store, "code-1", "sk")
	mustConfirmTunnel(t, store, "code-1", impl.SidePresenter, "sk")
	mustConfirmTunnel(t, store, "code-1", impl.SideScanner, "pk")
	if _, err := store.Open("code-1"); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if _, err := store.Exchange("code-1", []byte("data")); err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	data, err := store.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTunnelStore(1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if cfg := restored.Config(); cfg.MaxTTLSteps != 10 {
		t.Fatalf("restored lifetime bound = %d, want 10", cfg.MaxTTLSteps)
	}
	info, ok := restored.Inspect("code-1")
	if !ok || info.Phase != impl.PhaseOpen || info.ExpiresAt != 4 || info.PresenterKey != "pk" || info.ScannerKey != "sk" {
		t.Fatalf("restored session = %+v/%v, want open code-1 with expiry 4", info, ok)
	}
	if _, err := restored.Exchange("code-1", []byte("xy")); err != nil {
		t.Fatalf("Exchange after restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Bytes != 6 {
		t.Fatalf("restored bytes = %d, want 6", stats.Bytes)
	}
	if _, err := restored.Create("code-1", "pk", 4); !errors.Is(err, impl.ErrCodeExists) {
		t.Fatalf("restored duplicate code error = %v, want ErrCodeExists", err)
	}
	session := mustCreateTunnel(t, restored, "code-2", "pk", 10)
	if session.ExpiresAt != 10 {
		t.Fatalf("new session expiry = %d, want 10", session.ExpiresAt)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-1", "pk", 4)
	if err := store.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := store.Restore([]byte("not-a-tunnel-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := store.Inspect("code-1")
	if !ok || info.Phase != impl.PhaseIssued {
		t.Fatalf("session after bad restore = %+v/%v, want phase issued", info, ok)
	}
	mustScanTunnel(t, store, "code-1", "sk")
}

func TestStatsCountsPhasesAndBytes(t *testing.T) {
	store := newTunnelStore(10)
	mustCreateTunnel(t, store, "code-1", "pk", 5)
	mustCreateTunnel(t, store, "code-2", "pk", 5)
	mustCreateTunnel(t, store, "code-3", "pk", 5)
	mustScanTunnel(t, store, "code-2", "sk")
	mustConfirmTunnel(t, store, "code-2", impl.SidePresenter, "sk")
	mustConfirmTunnel(t, store, "code-2", impl.SideScanner, "pk")
	if _, err := store.Open("code-2"); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if _, err := store.Exchange("code-2", []byte("abc")); err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	if err := store.Close("code-3"); err != nil {
		t.Fatalf("Close issued tunnel failed: %v", err)
	}
	stats := store.Stats()
	if stats.Sessions != 3 || stats.Open != 1 || stats.Closed != 1 || stats.Void != 0 || stats.Bytes != 3 {
		t.Fatalf("stats = %+v, want 3 sessions, 1 open, 1 closed and 3 bytes", stats)
	}
	store.SetStep(5)
	if swept := store.Sweep(); swept != 2 {
		t.Fatalf("Sweep = %d, want 2", swept)
	}
	stats = store.Stats()
	if stats.Open != 0 || stats.Closed != 1 || stats.Void != 2 || stats.Bytes != 3 {
		t.Fatalf("stats after sweep = %+v, want 0 open, 1 closed, 2 void and 3 bytes", stats)
	}
}

func TestConfigAndLogicalStep(t *testing.T) {
	store := newTunnelStore(10)
	session := mustCreateTunnel(t, store, "code-1", "pk", 4)
	if session.ExpiresAt != 4 {
		t.Fatalf("expiry at step zero = %d, want 4", session.ExpiresAt)
	}
	store.SetStep(2)
	second := mustCreateTunnel(t, store, "code-2", "pk", 3)
	if second.ExpiresAt != 5 {
		t.Fatalf("expiry at step two = %d, want 5", second.ExpiresAt)
	}
	if swept := store.Sweep(); swept != 0 {
		t.Fatalf("Sweep before expiry = %d, want 0", swept)
	}
	if cfg := store.Config(); cfg.MaxTTLSteps != 10 {
		t.Fatalf("Config = %+v, want lifetime bound 10", cfg)
	}
}

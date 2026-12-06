package task

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-net-14"
)

var tunnelNow = time.Date(2026, 10, 25, 10, 0, 0, 0, time.UTC)

type tunnelTestVerifier struct{}

func (tunnelTestVerifier) VerifyAssertion(peerID, name, assertion string) bool {
	return assertion == "assertion:"+peerID+":"+name
}

func tunnelAssertion(peerID, name string) string {
	return "assertion:" + peerID + ":" + name
}

func defaultTunnelConfig() impl.TunnelConfig {
	return impl.TunnelConfig{
		MaxNamesPerPeer:    4,
		MaxSessionsPerPeer: 2,
		ReservationTTL:     10 * time.Minute,
		MaxNameLength:      32,
		Verifier:           tunnelTestVerifier{},
	}
}

func newTunnelGuard(cfg impl.TunnelConfig) *impl.ReverseTunnelReservationGuard {
	g := impl.NewReverseTunnelReservationGuard(cfg)
	g.SetNow(tunnelNow)
	return g
}

func reserveTunnel(t *testing.T, g *impl.ReverseTunnelReservationGuard, peerID, name string) impl.Credential {
	t.Helper()
	credential, err := g.RequestReservation(peerID, name, tunnelAssertion(peerID, name))
	if err != nil {
		t.Fatalf("RequestReservation(%q, %q) failed: %v", peerID, name, err)
	}
	return credential
}

func activateTunnel(t *testing.T, g *impl.ReverseTunnelReservationGuard, token string) impl.SessionInfo {
	t.Helper()
	session, err := g.ActivateSession(token)
	if err != nil {
		t.Fatalf("ActivateSession failed: %v", err)
	}
	return session
}

func TestRequestReservationValidates(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	if _, err := g.RequestReservation(" ", "tunnel-a", "assertion"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank peer error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.RequestReservation("peer-1", " ", tunnelAssertion("peer-1", " ")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank name error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.RequestReservation("peer-1", "tunnel-a", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank assertion error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.RequestReservation("peer-1", "tunnel-a", "bogus"); !errors.Is(err, impl.ErrAssertionRejected) {
		t.Fatalf("bad assertion error = %v, want ErrAssertionRejected", err)
	}
	long := strings.Repeat("a", 33)
	if _, err := g.RequestReservation("peer-1", long, tunnelAssertion("peer-1", long)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("overlong name error = %v, want ErrInvalidRequest", err)
	}
	invalid := impl.NewReverseTunnelReservationGuard(impl.TunnelConfig{})
	if _, err := invalid.RequestReservation("peer-1", "tunnel-a", tunnelAssertion("peer-1", "tunnel-a")); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config error = %v, want ErrInvalidConfig", err)
	}
	if stats := g.Stats(); stats.Rejections != 1 {
		t.Fatalf("rejections = %d, want 1", stats.Rejections)
	}
}

func TestRequestReservationIssuesBoundCredential(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	credential := reserveTunnel(t, g, "peer-1", "tunnel-a")
	if credential.Token == "" {
		t.Fatal("issued credential has an empty token")
	}
	if credential.PeerID != "peer-1" || credential.Name != "tunnel-a" || credential.Generation != 1 {
		t.Fatalf("credential = %+v, want peer-1/tunnel-a generation 1", credential)
	}
	if !credential.ExpiresAt.Equal(tunnelNow.Add(10 * time.Minute)) {
		t.Fatalf("credential expiry = %v, want %v", credential.ExpiresAt, tunnelNow.Add(10*time.Minute))
	}
	reservation, ok := g.LookupReservation("tunnel-a")
	if !ok {
		t.Fatal("LookupReservation missed the reserved name")
	}
	if reservation.PeerID != "peer-1" || reservation.State != impl.ReservationReserved || reservation.Generation != 1 {
		t.Fatalf("reservation = %+v, want a reserved name of peer-1", reservation)
	}
	if stats := g.Stats(); stats.Reservations != 1 || stats.ActiveSessions != 0 {
		t.Fatalf("stats = %+v, want one reservation and no session", stats)
	}
}

func TestNameLimitCapsReservedNames(t *testing.T) {
	cfg := defaultTunnelConfig()
	cfg.MaxNamesPerPeer = 1
	g := newTunnelGuard(cfg)
	reserveTunnel(t, g, "peer-1", "tunnel-a")
	if _, err := g.RequestReservation("peer-1", "tunnel-b", tunnelAssertion("peer-1", "tunnel-b")); !errors.Is(err, impl.ErrNameLimit) {
		t.Fatalf("name limit error = %v, want ErrNameLimit", err)
	}
	if _, ok := g.LookupReservation("tunnel-b"); ok {
		t.Fatal("rejected name was registered")
	}
	if stats := g.Stats(); stats.Reservations != 1 {
		t.Fatalf("reservations = %d, want 1", stats.Reservations)
	}
}

func TestActivateSessionMakesReservationActive(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	credential := reserveTunnel(t, g, "peer-1", "tunnel-a")
	session := activateTunnel(t, g, credential.Token)
	if session.SessionID == "" || session.Name != "tunnel-a" || session.PeerID != "peer-1" || session.State != impl.SessionActive {
		t.Fatalf("session = %+v, want an active tunnel-a session", session)
	}
	if session.Generation != 1 {
		t.Fatalf("session generation = %d, want 1", session.Generation)
	}
	routed, err := g.Route("tunnel-a")
	if err != nil {
		t.Fatalf("Route failed: %v", err)
	}
	if routed != session {
		t.Fatalf("routed session = %+v, want %+v", routed, session)
	}
	reservation, ok := g.LookupReservation("tunnel-a")
	if !ok || reservation.State != impl.ReservationActive || reservation.SessionID != session.SessionID {
		t.Fatalf("reservation = %+v/%v, want an active session binding", reservation, ok)
	}
	if stats := g.Stats(); stats.ActiveSessions != 1 {
		t.Fatalf("active sessions = %d, want 1", stats.ActiveSessions)
	}
}

func TestActivateCredentialIsIdempotent(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	credential := reserveTunnel(t, g, "peer-1", "tunnel-a")
	first := activateTunnel(t, g, credential.Token)
	second := activateTunnel(t, g, credential.Token)
	if second.SessionID != first.SessionID {
		t.Fatalf("second activation session = %q, want %q", second.SessionID, first.SessionID)
	}
	stats := g.Stats()
	if stats.ActiveSessions != 1 || stats.Takeovers != 0 {
		t.Fatalf("stats after replay = %+v, want one session and no takeover", stats)
	}
}

func TestActivateRejectsUnknownAndExpiredCredential(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	if _, err := g.ActivateSession("credential-ghost"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	credential := reserveTunnel(t, g, "peer-1", "tunnel-a")
	g.SetNow(tunnelNow.Add(11 * time.Minute))
	if _, err := g.ActivateSession(credential.Token); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("expired credential error = %v, want ErrCredentialExpired", err)
	}
	reservation, ok := g.LookupReservation("tunnel-a")
	if !ok || reservation.State != impl.ReservationExpired {
		t.Fatalf("reservation after expiry = %+v/%v, want expired", reservation, ok)
	}
}

func TestCloseSessionReturnsReservationToReserved(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	credential := reserveTunnel(t, g, "peer-1", "tunnel-a")
	session := activateTunnel(t, g, credential.Token)
	if err := g.CloseSession("peer-1", session.SessionID); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	if err := g.CloseSession("peer-1", session.SessionID); err != nil {
		t.Fatalf("second CloseSession failed: %v", err)
	}
	if _, err := g.Route("tunnel-a"); !errors.Is(err, impl.ErrNoActiveSession) {
		t.Fatalf("route after close error = %v, want ErrNoActiveSession", err)
	}
	reservation, ok := g.LookupReservation("tunnel-a")
	if !ok || reservation.State != impl.ReservationReserved || reservation.SessionID != "" {
		t.Fatalf("reservation after close = %+v/%v, want reserved", reservation, ok)
	}
	if err := g.CloseSession("peer-1", "session-ghost"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session close error = %v, want ErrSessionNotFound", err)
	}
	credential2 := reserveTunnel(t, g, "peer-1", "tunnel-a")
	second := activateTunnel(t, g, credential2.Token)
	if second.SessionID == session.SessionID {
		t.Fatal("reopened session reused the closed session identifier")
	}
	routed, err := g.Route("tunnel-a")
	if err != nil || routed.SessionID != second.SessionID {
		t.Fatalf("route after reopen = %+v/%v, want %q", routed, err, second.SessionID)
	}
}

func TestReleaseReservationFreesName(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	credential := reserveTunnel(t, g, "peer-1", "tunnel-a")
	activateTunnel(t, g, credential.Token)
	if err := g.ReleaseReservation("peer-1", "tunnel-a"); err != nil {
		t.Fatalf("ReleaseReservation failed: %v", err)
	}
	if _, ok := g.LookupReservation("tunnel-a"); ok {
		t.Fatal("released name is still registered")
	}
	if _, err := g.Route("tunnel-a"); !errors.Is(err, impl.ErrReservationNotFound) {
		t.Fatalf("route after release error = %v, want ErrReservationNotFound", err)
	}
	if err := g.ReleaseReservation("peer-1", "tunnel-a"); !errors.Is(err, impl.ErrReservationNotFound) {
		t.Fatalf("second release error = %v, want ErrReservationNotFound", err)
	}
	stats := g.Stats()
	if stats.Reservations != 0 || stats.ActiveSessions != 0 || stats.Released != 1 {
		t.Fatalf("stats after release = %+v, want no reservations and one release", stats)
	}
}

func TestReleaseRequiresOwner(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	reserveTunnel(t, g, "peer-1", "tunnel-a")
	if err := g.ReleaseReservation("peer-2", "tunnel-a"); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("foreign release error = %v, want ErrNotOwner", err)
	}
	reservation, ok := g.LookupReservation("tunnel-a")
	if !ok || reservation.PeerID != "peer-1" || reservation.State != impl.ReservationReserved {
		t.Fatalf("reservation after foreign release = %+v/%v, want peer-1 reserved", reservation, ok)
	}
	if stats := g.Stats(); stats.Released != 0 {
		t.Fatalf("released counter = %d, want 0", stats.Released)
	}
}

func TestSessionLimitCapsActiveSessions(t *testing.T) {
	cfg := defaultTunnelConfig()
	cfg.MaxSessionsPerPeer = 1
	g := newTunnelGuard(cfg)
	first := reserveTunnel(t, g, "peer-1", "tunnel-a")
	second := reserveTunnel(t, g, "peer-1", "tunnel-b")
	activateTunnel(t, g, first.Token)
	if _, err := g.ActivateSession(second.Token); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("session limit error = %v, want ErrSessionLimit", err)
	}
	reservation, ok := g.LookupReservation("tunnel-b")
	if !ok || reservation.State != impl.ReservationReserved {
		t.Fatalf("second reservation = %+v/%v, want reserved", reservation, ok)
	}
	if stats := g.Stats(); stats.ActiveSessions != 1 {
		t.Fatalf("active sessions = %d, want 1", stats.ActiveSessions)
	}
}

func TestRouteRequiresActiveSessionAndHonorsExpiry(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	reserveTunnel(t, g, "peer-1", "tunnel-a")
	if _, err := g.Route("tunnel-a"); !errors.Is(err, impl.ErrNoActiveSession) {
		t.Fatalf("route before activation error = %v, want ErrNoActiveSession", err)
	}
	g.SetNow(tunnelNow.Add(11 * time.Minute))
	if _, err := g.Route("tunnel-a"); !errors.Is(err, impl.ErrReservationExpired) {
		t.Fatalf("route after expiry error = %v, want ErrReservationExpired", err)
	}
	reservation, ok := g.LookupReservation("tunnel-a")
	if !ok || reservation.State != impl.ReservationExpired {
		t.Fatalf("reservation after expiry = %+v/%v, want expired", reservation, ok)
	}
	credential := reserveTunnel(t, g, "peer-2", "tunnel-a")
	if credential.Generation != 2 {
		t.Fatalf("generation after expiry = %d, want 2", credential.Generation)
	}
}

func TestActivationTakeoverRetiresPreviousSession(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	firstCredential := reserveTunnel(t, g, "peer-1", "tunnel-a")
	first := activateTunnel(t, g, firstCredential.Token)
	secondCredential := reserveTunnel(t, g, "peer-1", "tunnel-a")
	second := activateTunnel(t, g, secondCredential.Token)
	if second.SessionID == first.SessionID {
		t.Fatal("takeover reused the previous session identifier")
	}
	routed, err := g.Route("tunnel-a")
	if err != nil || routed.SessionID != second.SessionID {
		t.Fatalf("route after takeover = %+v/%v, want %q", routed, err, second.SessionID)
	}
	replayed, err := g.ActivateSession(firstCredential.Token)
	if err != nil {
		t.Fatalf("replay of first credential failed: %v", err)
	}
	if replayed.SessionID != first.SessionID || replayed.State != impl.SessionTakenOver {
		t.Fatalf("replayed first session = %+v, want %q taken over", replayed, first.SessionID)
	}
	stillRouted, err := g.Route("tunnel-a")
	if err != nil || stillRouted.SessionID != second.SessionID {
		t.Fatalf("route after replay = %+v/%v, want %q", stillRouted, err, second.SessionID)
	}
	stats := g.Stats()
	if stats.ActiveSessions != 1 || stats.Takeovers != 1 {
		t.Fatalf("stats after takeover = %+v, want one active session and one takeover", stats)
	}
}

func TestConcurrentActivationCreatesOneSession(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	credential := reserveTunnel(t, g, "peer-1", "tunnel-a")
	const workers = 32
	var wg sync.WaitGroup
	sessions := make(chan impl.SessionInfo, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			session, err := g.ActivateSession(credential.Token)
			sessions <- session
			errs <- err
		}()
	}
	wg.Wait()
	close(sessions)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent activation error = %v, want nil", err)
		}
	}
	var sessionID string
	for session := range sessions {
		if session.SessionID == "" {
			t.Fatal("concurrent activation returned an empty session identifier")
		}
		if sessionID == "" {
			sessionID = session.SessionID
		}
		if session.SessionID != sessionID {
			t.Fatalf("session identifiers diverged: %q and %q", sessionID, session.SessionID)
		}
	}
	stats := g.Stats()
	if stats.ActiveSessions != 1 || stats.Takeovers != 0 {
		t.Fatalf("stats after concurrent activation = %+v, want one session", stats)
	}
}

func TestSnapshotRestorePreservesReservationsAndCredentials(t *testing.T) {
	cfg := defaultTunnelConfig()
	g := newTunnelGuard(cfg)
	firstCredential := reserveTunnel(t, g, "peer-1", "tunnel-a")
	first := activateTunnel(t, g, firstCredential.Token)
	secondCredential := reserveTunnel(t, g, "peer-1", "tunnel-b")
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTunnelGuard(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	routed, err := restored.Route("tunnel-a")
	if err != nil || routed.SessionID != first.SessionID {
		t.Fatalf("route after restore = %+v/%v, want %q", routed, err, first.SessionID)
	}
	replayed, err := restored.ActivateSession(firstCredential.Token)
	if err != nil || replayed.SessionID != first.SessionID {
		t.Fatalf("credential replay after restore = %+v/%v, want %q", replayed, err, first.SessionID)
	}
	reservation, ok := restored.LookupReservation("tunnel-b")
	if !ok || reservation.State != impl.ReservationReserved {
		t.Fatalf("second reservation after restore = %+v/%v, want reserved", reservation, ok)
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	second := activateTunnel(t, restored, secondCredential.Token)
	if second.SessionID == first.SessionID {
		t.Fatal("restored activation reused the first session identifier")
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newTunnelGuard(defaultTunnelConfig())
	credential := reserveTunnel(t, g, "peer-1", "tunnel-a")
	activateTunnel(t, g, credential.Token)
	before := g.Stats()
	for _, data := range [][]byte{nil, []byte("not-a-tunnel-snapshot")} {
		if err := g.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", data, err)
		}
	}
	reservation, ok := g.LookupReservation("tunnel-a")
	if !ok || reservation.State != impl.ReservationActive {
		t.Fatalf("reservation after malformed restore = %+v/%v, want active", reservation, ok)
	}
	if g.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", g.Stats(), before)
	}
}

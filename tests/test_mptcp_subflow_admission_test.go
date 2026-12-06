package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-net-10"
)

func newSubflowAdmission(max int) *impl.MptcpSubflowAdmission {
	return impl.NewMptcpSubflowAdmission(impl.MptcpConfig{MaxSubflowsPerConnection: max})
}

func mustOpenConnection(t *testing.T, m *impl.MptcpSubflowAdmission, connID string, family int) impl.MptcpConnection {
	t.Helper()
	conn, err := m.OpenConnection(connID, family)
	if err != nil {
		t.Fatalf("OpenConnection(%q, %d) failed: %v", connID, family, err)
	}
	return conn
}

func joinRequest(connID, token, address string, port, family int) impl.MptcpJoinRequest {
	return impl.MptcpJoinRequest{
		ConnID:  connID,
		Token:   token,
		Address: address,
		Port:    port,
		Family:  family,
	}
}

func mustJoinSubflow(t *testing.T, m *impl.MptcpSubflowAdmission, connID, token, address string, port, family int) impl.MptcpSubflow {
	t.Helper()
	subflow, err := m.JoinSubflow(joinRequest(connID, token, address, port, family))
	if err != nil {
		t.Fatalf("JoinSubflow(%q, %q, %d) failed: %v", connID, address, port, err)
	}
	return subflow
}

func TestOpenConnectionValidatesAndRejectsDuplicates(t *testing.T) {
	m := newSubflowAdmission(4)
	if _, err := m.OpenConnection("", 4); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank connection error = %v, want ErrInvalidRequest", err)
	}
	if _, err := m.OpenConnection("conn-1", 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid family error = %v, want ErrInvalidRequest", err)
	}
	conn := mustOpenConnection(t, m, "conn-1", 4)
	if conn.ConnID != "conn-1" || conn.Family != 4 || conn.Generation != 1 || conn.MasterKey == "" {
		t.Fatalf("connection = %+v, want family 4, generation 1 and a master key", conn)
	}
	if _, err := m.OpenConnection("conn-1", 4); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("duplicate connection error = %v, want ErrConnectionExists", err)
	}
	if err := m.CloseConnection("conn-missing"); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("close unknown connection error = %v, want ErrConnectionNotFound", err)
	}
}

func TestDeriveJoinTokenIsDeterministic(t *testing.T) {
	base := impl.DeriveJoinToken("master-key-a", "conn-1", "192.0.2.10", 5000)
	if base == "" {
		t.Fatal("DeriveJoinToken returned an empty token")
	}
	if again := impl.DeriveJoinToken("master-key-a", "conn-1", "192.0.2.10", 5000); again != base {
		t.Fatalf("repeated token = %q, want %q", again, base)
	}
	cases := []string{
		impl.DeriveJoinToken("master-key-b", "conn-1", "192.0.2.10", 5000),
		impl.DeriveJoinToken("master-key-a", "conn-2", "192.0.2.10", 5000),
		impl.DeriveJoinToken("master-key-a", "conn-1", "192.0.2.11", 5000),
		impl.DeriveJoinToken("master-key-a", "conn-1", "192.0.2.10", 5001),
	}
	for _, other := range cases {
		if other == base {
			t.Fatalf("token %q did not change with its inputs", other)
		}
	}
}

func TestJoinAcceptsDerivedToken(t *testing.T) {
	m := newSubflowAdmission(4)
	conn := mustOpenConnection(t, m, "conn-1", 4)
	token := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.10", 5000)
	subflow := mustJoinSubflow(t, m, "conn-1", token, "192.0.2.10", 5000, 4)
	if subflow.ConnID != "conn-1" || subflow.Address != "192.0.2.10" || subflow.Port != 5000 {
		t.Fatalf("subflow = %+v, want conn-1 192.0.2.10:5000", subflow)
	}
	if subflow.Family != 4 || subflow.Generation != 1 || !subflow.Active {
		t.Fatalf("subflow state = %+v, want family 4 generation 1 active", subflow)
	}
	lookup, ok := m.Subflow("conn-1", "192.0.2.10", 5000)
	if !ok || !lookup.Active {
		t.Fatalf("Subflow = %+v/%v, want an active subflow", lookup, ok)
	}
	if stats := m.Stats(); stats.Connections != 1 || stats.ActiveSubflows != 1 {
		t.Fatalf("stats = %+v, want one connection and one subflow", stats)
	}
}

func TestJoinRejectsWrongToken(t *testing.T) {
	m := newSubflowAdmission(4)
	mustOpenConnection(t, m, "conn-1", 4)
	token := impl.DeriveJoinToken("independent-key", "conn-1", "192.0.2.10", 5000)
	if _, err := m.JoinSubflow(joinRequest("conn-1", token, "192.0.2.10", 5000, 4)); !errors.Is(err, impl.ErrTokenMismatch) {
		t.Fatalf("foreign token error = %v, want ErrTokenMismatch", err)
	}
	if _, ok := m.Subflow("conn-1", "192.0.2.10", 5000); ok {
		t.Fatal("rejected subflow entered the address set")
	}
	stats := m.Stats()
	if stats.ActiveSubflows != 0 || stats.RejectedSubflows != 1 {
		t.Fatalf("stats after token rejection = %+v, want no subflow and one rejection", stats)
	}
}

func TestJoinRequiresConnection(t *testing.T) {
	m := newSubflowAdmission(4)
	if _, err := m.JoinSubflow(joinRequest("conn-missing", "token", "192.0.2.10", 5000, 4)); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("unknown connection join error = %v, want ErrConnectionNotFound", err)
	}
	conn := mustOpenConnection(t, m, "conn-1", 4)
	token := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.10", 5000)
	if err := m.CloseConnection("conn-1"); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if _, err := m.JoinSubflow(joinRequest("conn-1", token, "192.0.2.10", 5000, 4)); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("join after close error = %v, want ErrConnectionNotFound", err)
	}
}

func TestDuplicateAddressPortRejected(t *testing.T) {
	m := newSubflowAdmission(4)
	conn := mustOpenConnection(t, m, "conn-1", 4)
	token := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.10", 5000)
	mustJoinSubflow(t, m, "conn-1", token, "192.0.2.10", 5000, 4)
	if _, err := m.JoinSubflow(joinRequest("conn-1", token, "192.0.2.10", 5000, 4)); !errors.Is(err, impl.ErrSubflowExists) {
		t.Fatalf("duplicate address error = %v, want ErrSubflowExists", err)
	}
	if stats := m.Stats(); stats.ActiveSubflows != 1 {
		t.Fatalf("active subflows = %d, want 1", stats.ActiveSubflows)
	}
}

func TestSubflowBudgetPerConnection(t *testing.T) {
	m := newSubflowAdmission(1)
	conn := mustOpenConnection(t, m, "conn-1", 4)
	token := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.10", 5000)
	mustJoinSubflow(t, m, "conn-1", token, "192.0.2.10", 5000, 4)
	other := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.11", 5000)
	if _, err := m.JoinSubflow(joinRequest("conn-1", other, "192.0.2.11", 5000, 4)); !errors.Is(err, impl.ErrSubflowBudget) {
		t.Fatalf("subflow budget error = %v, want ErrSubflowBudget", err)
	}
	if _, ok := m.Subflow("conn-1", "192.0.2.11", 5000); ok {
		t.Fatal("budget rejection still added an address")
	}
}

func TestCloseSubflowRetiresAddress(t *testing.T) {
	m := newSubflowAdmission(4)
	conn := mustOpenConnection(t, m, "conn-1", 4)
	token := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.10", 5000)
	mustJoinSubflow(t, m, "conn-1", token, "192.0.2.10", 5000, 4)
	if err := m.CloseSubflow("conn-1", "192.0.2.10", 5000); err != nil {
		t.Fatalf("CloseSubflow failed: %v", err)
	}
	if _, ok := m.Subflow("conn-1", "192.0.2.10", 5000); ok {
		t.Fatal("closed subflow is still visible")
	}
	if stats := m.Stats(); stats.ActiveSubflows != 0 {
		t.Fatalf("active subflows = %d, want 0", stats.ActiveSubflows)
	}
	if _, err := m.JoinSubflow(joinRequest("conn-1", token, "192.0.2.10", 5000, 4)); !errors.Is(err, impl.ErrSubflowExists) {
		t.Fatalf("rejoin of retired address error = %v, want ErrSubflowExists", err)
	}
	if err := m.CloseSubflow("conn-1", "192.0.2.10", 5000); !errors.Is(err, impl.ErrSubflowNotFound) {
		t.Fatalf("second close error = %v, want ErrSubflowNotFound", err)
	}
}

func TestJoinValidatesRequest(t *testing.T) {
	m := newSubflowAdmission(4)
	conn := mustOpenConnection(t, m, "conn-1", 4)
	token := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.10", 5000)
	if _, err := m.JoinSubflow(joinRequest("conn-1", token, "", 5000, 4)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank address error = %v, want ErrInvalidRequest", err)
	}
	if _, err := m.JoinSubflow(joinRequest("conn-1", token, "192.0.2.10", 0, 4)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero port error = %v, want ErrInvalidRequest", err)
	}
	if _, err := m.JoinSubflow(joinRequest("conn-1", token, "192.0.2.10", -1, 4)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative port error = %v, want ErrInvalidRequest", err)
	}
	if stats := m.Stats(); stats.ActiveSubflows != 0 {
		t.Fatalf("active subflows = %d, want 0", stats.ActiveSubflows)
	}
}

func TestTokenBoundToAddressAndPort(t *testing.T) {
	m := newSubflowAdmission(4)
	conn := mustOpenConnection(t, m, "conn-1", 4)
	token := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.10", 5000)
	if _, err := m.JoinSubflow(joinRequest("conn-1", token, "192.0.2.11", 5000, 4)); !errors.Is(err, impl.ErrTokenMismatch) {
		t.Fatalf("token for another address error = %v, want ErrTokenMismatch", err)
	}
	if _, err := m.JoinSubflow(joinRequest("conn-1", token, "192.0.2.10", 5001, 4)); !errors.Is(err, impl.ErrTokenMismatch) {
		t.Fatalf("token for another port error = %v, want ErrTokenMismatch", err)
	}
	if stats := m.Stats(); stats.ActiveSubflows != 0 {
		t.Fatalf("active subflows = %d, want 0", stats.ActiveSubflows)
	}
}

func TestRotateMasterKeyAdvancesGeneration(t *testing.T) {
	m := newSubflowAdmission(4)
	conn := mustOpenConnection(t, m, "conn-1", 4)
	rotated, err := m.RotateMasterKey("conn-1")
	if err != nil {
		t.Fatalf("RotateMasterKey failed: %v", err)
	}
	if rotated.Generation != 2 {
		t.Fatalf("generation after rotation = %d, want 2", rotated.Generation)
	}
	if rotated.MasterKey == "" || rotated.MasterKey == conn.MasterKey {
		t.Fatalf("master key after rotation = %q, want a new non-empty key", rotated.MasterKey)
	}
	current, ok := m.Connection("conn-1")
	if !ok || current.Generation != 2 || current.MasterKey != rotated.MasterKey {
		t.Fatalf("Connection = %+v/%v, want generation 2 with the rotated key", current, ok)
	}
	if _, err := m.RotateMasterKey("conn-missing"); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("rotate unknown connection error = %v, want ErrConnectionNotFound", err)
	}
}

func TestCloseConnectionClosesSubflows(t *testing.T) {
	m := newSubflowAdmission(4)
	conn := mustOpenConnection(t, m, "conn-1", 4)
	token := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.10", 5000)
	mustJoinSubflow(t, m, "conn-1", token, "192.0.2.10", 5000, 4)
	if err := m.CloseConnection("conn-1"); err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if _, ok := m.Connection("conn-1"); ok {
		t.Fatal("closed connection is still visible")
	}
	if stats := m.Stats(); stats.Connections != 0 || stats.ActiveSubflows != 0 || stats.ClosedConnections != 1 {
		t.Fatalf("stats after close = %+v, want no open connection and one closed", stats)
	}
}

func TestConcurrentJoinSameAddress(t *testing.T) {
	m := newSubflowAdmission(4)
	conn := mustOpenConnection(t, m, "conn-1", 4)
	token := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.10", 5000)

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.JoinSubflow(joinRequest("conn-1", token, "192.0.2.10", 5000, 4))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	joined := 0
	duplicates := 0
	for err := range errs {
		switch {
		case err == nil:
			joined++
		case errors.Is(err, impl.ErrSubflowExists):
			duplicates++
		default:
			t.Fatalf("concurrent join error = %v", err)
		}
	}
	if joined != 1 || duplicates != workers-1 {
		t.Fatalf("joined/duplicates = %d/%d, want 1/%d", joined, duplicates, workers-1)
	}
	if stats := m.Stats(); stats.ActiveSubflows != 1 {
		t.Fatalf("active subflows = %d, want 1", stats.ActiveSubflows)
	}
}

func TestSnapshotRestorePreservesSubflows(t *testing.T) {
	m := newSubflowAdmission(4)
	conn := mustOpenConnection(t, m, "conn-1", 4)
	firstToken := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.10", 5000)
	secondToken := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.11", 5000)
	mustJoinSubflow(t, m, "conn-1", firstToken, "192.0.2.10", 5000, 4)
	mustJoinSubflow(t, m, "conn-1", secondToken, "192.0.2.11", 5000, 4)
	if err := m.CloseSubflow("conn-1", "192.0.2.11", 5000); err != nil {
		t.Fatalf("CloseSubflow failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSubflowAdmission(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != m.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), m.Stats())
	}
	active, ok := restored.Subflow("conn-1", "192.0.2.10", 5000)
	if !ok || !active.Active {
		t.Fatalf("restored active subflow = %+v/%v, want active", active, ok)
	}
	if _, ok := restored.Subflow("conn-1", "192.0.2.11", 5000); ok {
		t.Fatal("restored retired subflow is visible")
	}
	if _, err := restored.JoinSubflow(joinRequest("conn-1", secondToken, "192.0.2.11", 5000, 4)); !errors.Is(err, impl.ErrSubflowExists) {
		t.Fatalf("rejoin of restored retired address error = %v, want ErrSubflowExists", err)
	}
	restoredConn, ok := restored.Connection("conn-1")
	if !ok {
		t.Fatal("restored connection is missing")
	}
	thirdToken := impl.DeriveJoinToken(restoredConn.MasterKey, "conn-1", "192.0.2.12", 5000)
	mustJoinSubflow(t, restored, "conn-1", thirdToken, "192.0.2.12", 5000, 4)
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	m := newSubflowAdmission(4)
	conn := mustOpenConnection(t, m, "conn-1", 4)
	token := impl.DeriveJoinToken(conn.MasterKey, "conn-1", "192.0.2.10", 5000)
	mustJoinSubflow(t, m, "conn-1", token, "192.0.2.10", 5000, 4)
	before := m.Stats()
	if err := m.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := m.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	subflow, ok := m.Subflow("conn-1", "192.0.2.10", 5000)
	if !ok || !subflow.Active {
		t.Fatalf("subflow after bad restore = %+v/%v, want active", subflow, ok)
	}
	if after := m.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}

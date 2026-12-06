package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch63-go-game-other-02"
)

func newFriendGraph(maxFriends, maxBlocked, cooldown int) *impl.FriendGraphArbiter {
	return impl.NewFriendGraphArbiter(impl.FriendConfig{
		MaxFriends:           maxFriends,
		MaxBlocked:           maxBlocked,
		RejectCooldownFrames: cooldown,
	})
}

func mustRequest(t *testing.T, a *impl.FriendGraphArbiter, reqID, from, to string, frame int) {
	t.Helper()
	if err := a.Request(reqID, from, to, frame); err != nil {
		t.Fatalf("Request(%q, %q, %q, %d) failed: %v", reqID, from, to, frame, err)
	}
}

func mustAccept(t *testing.T, a *impl.FriendGraphArbiter, reqID string, frame int) {
	t.Helper()
	if err := a.Accept(reqID, frame); err != nil {
		t.Fatalf("Accept(%q, %d) failed: %v", reqID, frame, err)
	}
}

func TestRequestValidatesInput(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	cases := []struct {
		reqID string
		from  string
		to    string
		frame int
	}{
		{"", "player-a", "player-b", 0},
		{"r1", "", "player-b", 0},
		{"r1", "player-a", "", 0},
		{"r1", "player-a", "player-b", -1},
	}
	for _, c := range cases {
		if err := a.Request(c.reqID, c.from, c.to, c.frame); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Request(%+v) error = %v, want ErrInvalidRequest", c, err)
		}
	}
	if err := a.Request("r1", "player-a", "player-a", 0); !errors.Is(err, impl.ErrSelfRequest) {
		t.Fatalf("self request error = %v, want ErrSelfRequest", err)
	}
	if stats := a.Stats(); stats.Players != 0 || stats.Pending != 0 {
		t.Fatalf("stats after rejected requests = %+v, want empty", stats)
	}
}

func TestRequestRejectsDuplicatePairRequest(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	mustRequest(t, a, "r1", "player-a", "player-b", 0)
	if err := a.Request("r2", "player-a", "player-b", 1); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("second request for the same pair error = %v, want ErrRequestExists", err)
	}
	if pending := a.PendingOf("player-a"); len(pending) != 1 || pending[0].ReqID != "r1" {
		t.Fatalf("pending requests = %+v, want only r1", pending)
	}
}

func TestRequestRegistersPending(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	mustRequest(t, a, "r1", "player-a", "player-b", 7)
	pending := a.PendingOf("player-a")
	if len(pending) != 1 {
		t.Fatalf("pending requests = %d, want 1", len(pending))
	}
	if pending[0].ReqID != "r1" || pending[0].From != "player-a" || pending[0].To != "player-b" || pending[0].Frame != 7 {
		t.Fatalf("pending request = %+v, want r1 from player-a at frame 7", pending[0])
	}
	if other := a.PendingOf("player-b"); len(other) != 0 {
		t.Fatalf("incoming request appeared as outgoing: %+v", other)
	}
	if status := a.Status("player-a", "player-b"); status != "pending" {
		t.Fatalf("status = %q, want pending", status)
	}
	if status := a.Status("player-b", "player-a"); status != "pending" {
		t.Fatalf("reverse status = %q, want pending", status)
	}
	if stats := a.Stats(); stats.Pending != 1 || stats.Players != 2 {
		t.Fatalf("stats = %+v, want one pending between two players", stats)
	}
}

func TestAcceptRequiresPendingRequest(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	if err := a.Accept("", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("Accept() empty request error = %v, want ErrInvalidRequest", err)
	}
	if err := a.Accept("r-missing", 0); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("Accept() unknown request error = %v, want ErrRequestNotFound", err)
	}
}

func TestAcceptCreatesMutualFriendship(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	mustRequest(t, a, "r1", "player-a", "player-b", 1)
	mustAccept(t, a, "r1", 2)
	if !a.IsFriend("player-a", "player-b") || !a.IsFriend("player-b", "player-a") {
		t.Fatal("friendship is not visible from both sides")
	}
	if status := a.Status("player-a", "player-b"); status != "friend" {
		t.Fatalf("status = %q, want friend", status)
	}
	if friends := a.FriendsOf("player-a"); !reflect.DeepEqual(friends, []string{"player-b"}) {
		t.Fatalf("friends of player-a = %v, want [player-b]", friends)
	}
	if pending := a.PendingOf("player-a"); len(pending) != 0 {
		t.Fatalf("pending requests after accept = %+v, want none", pending)
	}
	if stats := a.Stats(); stats.Friends != 1 || stats.Pending != 0 {
		t.Fatalf("stats after accept = %+v, want one friendship", stats)
	}
}

func TestFriendsOfSorted(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	mustRequest(t, a, "r1", "player-a", "player-c", 0)
	mustAccept(t, a, "r1", 1)
	mustRequest(t, a, "r2", "player-a", "player-b", 0)
	mustAccept(t, a, "r2", 1)
	mustRequest(t, a, "r3", "player-a", "player-d", 0)
	mustAccept(t, a, "r3", 1)
	friends := a.FriendsOf("player-a")
	want := []string{"player-b", "player-c", "player-d"}
	if !reflect.DeepEqual(friends, want) {
		t.Fatalf("friends = %v, want %v", friends, want)
	}
	if back := a.FriendsOf("player-b"); !reflect.DeepEqual(back, []string{"player-a"}) {
		t.Fatalf("friends of player-b = %v, want [player-a]", back)
	}
}

func TestRejectClearsPending(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	mustRequest(t, a, "r1", "player-a", "player-b", 0)
	if err := a.Reject("r1", 5); err != nil {
		t.Fatalf("Reject() failed: %v", err)
	}
	if pending := a.PendingOf("player-a"); len(pending) != 0 {
		t.Fatalf("pending requests after reject = %+v, want none", pending)
	}
	if status := a.Status("player-a", "player-b"); status != "none" {
		t.Fatalf("status after reject = %q, want none", status)
	}
	if stats := a.Stats(); stats.Pending != 0 || stats.Friends != 0 {
		t.Fatalf("stats after reject = %+v", stats)
	}
	if err := a.Reject("r1", 5); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("repeated Reject() error = %v, want ErrRequestNotFound", err)
	}
}

func TestRejectStartsCooldown(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	mustRequest(t, a, "r1", "player-a", "player-b", 0)
	if err := a.Reject("r1", 10); err != nil {
		t.Fatalf("Reject() failed: %v", err)
	}
	if err := a.Request("r2", "player-a", "player-b", 12); !errors.Is(err, impl.ErrRejectCooldown) {
		t.Fatalf("request during rejection cooldown error = %v, want ErrRejectCooldown", err)
	}
	if stats := a.Stats(); stats.Pending != 0 {
		t.Fatalf("pending requests = %d, want none", stats.Pending)
	}
}

func TestRejectCooldownExpires(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	mustRequest(t, a, "r1", "player-a", "player-b", 0)
	if err := a.Reject("r1", 10); err != nil {
		t.Fatalf("Reject() failed: %v", err)
	}
	if err := a.Request("r2", "player-a", "player-b", 13); err != nil {
		t.Fatalf("request after cooldown failed: %v", err)
	}
	if pending := a.PendingOf("player-a"); len(pending) != 1 || pending[0].ReqID != "r2" {
		t.Fatalf("pending requests = %+v, want r2", pending)
	}
}

func TestBlockRecordsBlockedPeer(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	if err := a.Block("player-a", "player-b", 0); err != nil {
		t.Fatalf("Block() failed: %v", err)
	}
	if blocked := a.BlockedOf("player-a"); !reflect.DeepEqual(blocked, []string{"player-b"}) {
		t.Fatalf("blocked peers = %v, want [player-b]", blocked)
	}
	if a.IsFriend("player-a", "player-b") {
		t.Fatal("blocked pair reports a friendship")
	}
	if status := a.Status("player-a", "player-b"); status != "blocked" {
		t.Fatalf("status = %q, want blocked", status)
	}
	if status := a.Status("player-b", "player-a"); status != "blocked" {
		t.Fatalf("reverse status = %q, want blocked", status)
	}
}

func TestBlockListLimit(t *testing.T) {
	a := newFriendGraph(5, 1, 3)
	if err := a.Block("player-a", "player-b", 0); err != nil {
		t.Fatalf("first Block() failed: %v", err)
	}
	if err := a.Block("player-a", "player-b", 1); err != nil {
		t.Fatalf("repeated Block() failed: %v", err)
	}
	if err := a.Block("player-a", "player-c", 2); !errors.Is(err, impl.ErrBlockedLimit) {
		t.Fatalf("over-budget Block() error = %v, want ErrBlockedLimit", err)
	}
	if blocked := a.BlockedOf("player-a"); !reflect.DeepEqual(blocked, []string{"player-b"}) {
		t.Fatalf("blocked peers = %v, want [player-b]", blocked)
	}
}

func TestUnblockRemovesBlock(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	if err := a.Block("player-a", "player-b", 0); err != nil {
		t.Fatalf("Block() failed: %v", err)
	}
	if err := a.Unblock("player-a", "player-b"); err != nil {
		t.Fatalf("Unblock() failed: %v", err)
	}
	if blocked := a.BlockedOf("player-a"); len(blocked) != 0 {
		t.Fatalf("blocked peers after unblock = %v, want none", blocked)
	}
	if status := a.Status("player-a", "player-b"); status != "none" {
		t.Fatalf("status after unblock = %q, want none", status)
	}
	if err := a.Unblock("player-a", "player-b"); !errors.Is(err, impl.ErrNotBlocked) {
		t.Fatalf("repeated Unblock() error = %v, want ErrNotBlocked", err)
	}
}

func TestStatsCountsGraph(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	mustRequest(t, a, "r1", "player-a", "player-b", 0)
	mustAccept(t, a, "r1", 1)
	mustRequest(t, a, "r2", "player-c", "player-d", 0)
	mustAccept(t, a, "r2", 1)
	mustRequest(t, a, "r3", "player-e", "player-f", 0)
	if err := a.Block("player-a", "player-g", 0); err != nil {
		t.Fatalf("Block() failed: %v", err)
	}
	stats := a.Stats()
	if stats.Players != 7 {
		t.Fatalf("players = %d, want 7", stats.Players)
	}
	if stats.Friends != 2 || stats.Pending != 1 || stats.Blocked != 1 {
		t.Fatalf("graph stats = %+v, want two friends, one pending and one block", stats)
	}
}

func TestSnapshotRestorePreservesFriendsAndPending(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	mustRequest(t, a, "r1", "player-a", "player-b", 0)
	mustAccept(t, a, "r1", 1)
	mustRequest(t, a, "r2", "player-c", "player-d", 2)
	if err := a.Block("player-a", "player-e", 3); err != nil {
		t.Fatalf("Block() failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newFriendGraph(5, 5, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if !restored.IsFriend("player-a", "player-b") {
		t.Fatal("restored graph lost the friendship")
	}
	if pending := restored.PendingOf("player-c"); len(pending) != 1 || pending[0].ReqID != "r2" {
		t.Fatalf("restored pending requests = %+v, want r2", pending)
	}
	if blocked := restored.BlockedOf("player-a"); !reflect.DeepEqual(blocked, []string{"player-e"}) {
		t.Fatalf("restored blocked peers = %v, want [player-e]", blocked)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newFriendGraph(5, 5, 3)
	mustRequest(t, a, "r1", "player-a", "player-b", 0)
	mustAccept(t, a, "r1", 1)
	before := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore() malformed error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if a.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", a.Stats(), before)
	}
	if !a.IsFriend("player-a", "player-b") {
		t.Fatal("friendship was lost after a rejected restore")
	}
}

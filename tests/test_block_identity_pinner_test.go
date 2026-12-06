package task

import (
	"errors"
	"testing"

	impl "gsb/batch63-go-safety-sys-05"
)

func newBlockPinner(maxNodes, maxBindings, maxIdentityLength, maxConflicts int) *impl.BlockIdentityPinner {
	return impl.NewBlockIdentityPinner(impl.PinnerConfig{
		MaxNodes:          maxNodes,
		MaxBindings:       maxBindings,
		MaxIdentityLength: maxIdentityLength,
		MaxConflicts:      maxConflicts,
	})
}

func blockIdentity(serial, wwn string, size int64) impl.DeviceIdentity {
	return impl.DeviceIdentity{Serial: serial, WWN: wwn, SizeBytes: size}
}

func mustDiscoverNode(t *testing.T, p *impl.BlockIdentityPinner, node string, identity impl.DeviceIdentity) impl.BlockNode {
	t.Helper()
	discovered, err := p.Discover(node, identity)
	if err != nil {
		t.Fatalf("Discover(%q) failed: %v", node, err)
	}
	return discovered
}

func mustBindIdentity(t *testing.T, p *impl.BlockIdentityPinner, identity impl.DeviceIdentity) impl.MountBinding {
	t.Helper()
	binding, err := p.Bind(identity)
	if err != nil {
		t.Fatalf("Bind(%+v) failed: %v", identity, err)
	}
	return binding
}

func TestDiscoverReturnsDeviceNode(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	identity := blockIdentity("SN-1", "WWN-1", 100)
	node := mustDiscoverNode(t, p, "sda", identity)
	if node.Node != "sda" || node.Identity != identity {
		t.Fatalf("node = %+v, want sda with the supplied identity", node)
	}
	if node.DeviceID == 0 || node.Conflict {
		t.Fatalf("node = %+v, want a device id and no conflict", node)
	}
	info, ok := p.Lookup("sda")
	if !ok || info.DeviceID != node.DeviceID || info.Identity != identity {
		t.Fatalf("Lookup = %+v/%v, want the discovered node", info, ok)
	}
	stats := p.Stats()
	if stats.Nodes != 1 || stats.Conflicts != 0 || stats.Bindings != 0 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one node and no conflicts", stats)
	}
	if cfg := p.Config(); cfg.MaxNodes != 8 || cfg.MaxBindings != 4 || cfg.MaxIdentityLength != 32 || cfg.MaxConflicts != 4 {
		t.Fatalf("Config() = %+v, want the construction bounds", cfg)
	}
}

func TestDiscoverRejectsInvalidIdentity(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	if _, err := p.Discover(" ", blockIdentity("SN-1", "WWN-1", 100)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank node error = %v, want ErrInvalidRequest", err)
	}
	if _, err := p.Discover("sda", impl.DeviceIdentity{}); !errors.Is(err, impl.ErrIdentityIncomplete) {
		t.Fatalf("empty identity error = %v, want ErrIdentityIncomplete", err)
	}
	if _, err := p.Discover("sda", blockIdentity("SN-1", "", 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero size error = %v, want ErrInvalidRequest", err)
	}
	short := newBlockPinner(8, 4, 4, 4)
	if _, err := short.Discover("sda", blockIdentity("12345", "", 100)); !errors.Is(err, impl.ErrIdentityTooLong) {
		t.Fatalf("long serial error = %v, want ErrIdentityTooLong", err)
	}
	if _, err := short.Discover("sda", blockIdentity("", "1234567890", 100)); !errors.Is(err, impl.ErrIdentityTooLong) {
		t.Fatalf("long wwn error = %v, want ErrIdentityTooLong", err)
	}
	if stats := short.Stats(); stats.Nodes != 0 {
		t.Fatalf("nodes after invalid identities = %d, want 0", stats.Nodes)
	}
}

func TestDiscoverIsIdempotentForSameIdentity(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	identity := blockIdentity("SN-1", "WWN-1", 100)
	first := mustDiscoverNode(t, p, "sda", identity)
	second := mustDiscoverNode(t, p, "sda", identity)
	if second.DeviceID != first.DeviceID {
		t.Fatalf("device ids = %d/%d, want the same id", first.DeviceID, second.DeviceID)
	}
	stats := p.Stats()
	if second.Conflict || stats.Nodes != 1 {
		t.Fatalf("node = %+v stats = %+v, want one node without conflict", second, stats)
	}
}

func TestDiscoverRejectsChangedIdentityWithoutReidentify(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	first := blockIdentity("SN-1", "WWN-1", 100)
	mustDiscoverNode(t, p, "sda", first)
	if _, err := p.Discover("sda", blockIdentity("SN-2", "WWN-2", 100)); !errors.Is(err, impl.ErrIdentityChanged) {
		t.Fatalf("changed identity error = %v, want ErrIdentityChanged", err)
	}
	info, ok := p.Lookup("sda")
	if !ok || info.Identity != first || info.DeviceID == 0 {
		t.Fatalf("node after rejected change = %+v/%v, want the original identity", info, ok)
	}
	if stats := p.Stats(); stats.Nodes != 1 {
		t.Fatalf("nodes = %d, want 1", stats.Nodes)
	}
}

func TestReidentifyMovesNodeToNewIdentity(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	first := blockIdentity("SN-1", "WWN-1", 100)
	second := blockIdentity("SN-2", "WWN-2", 200)
	node := mustDiscoverNode(t, p, "sda", first)
	binding := mustBindIdentity(t, p, first)
	changed, err := p.Reidentify("sda", second)
	if err != nil {
		t.Fatalf("Reidentify failed: %v", err)
	}
	if changed.Identity != second || changed.DeviceID != node.DeviceID || changed.Conflict {
		t.Fatalf("reidentified node = %+v, want the same device id with the new identity", changed)
	}
	if err := p.AllowMount(binding.ID, "sda"); !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("mount with the old binding error = %v, want ErrIdentityMismatch", err)
	}
	again, err := p.Reidentify("sda", second)
	if err != nil || again.Identity != second {
		t.Fatalf("idempotent reidentify = %+v/%v, want the new identity", again, err)
	}
	if _, err := p.Reidentify("sdb", second); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown node reidentify error = %v, want ErrNodeNotFound", err)
	}
}

func TestSharedIdentityMarksBothNodesConflict(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	identity := blockIdentity("SN-1", "WWN-1", 100)
	first := mustDiscoverNode(t, p, "sda", identity)
	second := mustDiscoverNode(t, p, "sdb", identity)
	if !first.Conflict || !second.Conflict {
		t.Fatalf("nodes = %+v / %+v, want both conflicted", first, second)
	}
	conflicts := p.ConflictNodes()
	if len(conflicts) != 2 {
		t.Fatalf("conflict nodes = %v, want two names", conflicts)
	}
	seen := map[string]bool{}
	for _, node := range conflicts {
		seen[node] = true
	}
	if !seen["sda"] || !seen["sdb"] {
		t.Fatalf("conflict nodes = %v, want sda and sdb", conflicts)
	}
	if stats := p.Stats(); stats.Conflicts != 2 {
		t.Fatalf("conflicts = %d, want 2", stats.Conflicts)
	}
}

func TestBindRejectsConflictedIdentity(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	identity := blockIdentity("SN-1", "WWN-1", 100)
	mustDiscoverNode(t, p, "sda", identity)
	mustDiscoverNode(t, p, "sdb", identity)
	if _, err := p.Bind(identity); !errors.Is(err, impl.ErrIdentityConflict) {
		t.Fatalf("conflicted bind error = %v, want ErrIdentityConflict", err)
	}
	if stats := p.Stats(); stats.Bindings != 0 {
		t.Fatalf("bindings = %d, want 0", stats.Bindings)
	}
}

func TestAllowMountSucceedsForMatchingIdentity(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	identity := blockIdentity("SN-1", "WWN-1", 100)
	mustDiscoverNode(t, p, "sda", identity)
	binding := mustBindIdentity(t, p, identity)
	if binding.ID == 0 || binding.Identity != identity {
		t.Fatalf("binding = %+v, want a real id with the supplied identity", binding)
	}
	if err := p.AllowMount(binding.ID, "sda"); err != nil {
		t.Fatalf("AllowMount failed: %v", err)
	}
	if stats := p.Stats(); stats.Rejected != 0 {
		t.Fatalf("rejected checks = %d, want 0", stats.Rejected)
	}
}

func TestAllowMountRejectsChangedSize(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	original := blockIdentity("SN-1", "WWN-1", 100)
	mustDiscoverNode(t, p, "sda", original)
	binding := mustBindIdentity(t, p, original)
	grown := blockIdentity("SN-1", "WWN-1", 200)
	other := mustDiscoverNode(t, p, "sdb", grown)
	if other.Conflict {
		t.Fatalf("node = %+v, want no conflict because the size differs", other)
	}
	if err := p.AllowMount(binding.ID, "sdb"); !errors.Is(err, impl.ErrIdentityMismatch) {
		t.Fatalf("size mismatch error = %v, want ErrIdentityMismatch", err)
	}
	if err := p.AllowMount(binding.ID, "sda"); err != nil {
		t.Fatalf("matching node mount failed: %v", err)
	}
	if stats := p.Stats(); stats.Rejected != 1 {
		t.Fatalf("rejected checks = %d, want 1", stats.Rejected)
	}
}

func TestAllowMountRejectsUnknownNodeAndBinding(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	identity := blockIdentity("SN-1", "WWN-1", 100)
	mustDiscoverNode(t, p, "sda", identity)
	binding := mustBindIdentity(t, p, identity)
	if err := p.AllowMount(9999, "sda"); !errors.Is(err, impl.ErrBindingNotFound) {
		t.Fatalf("unknown binding error = %v, want ErrBindingNotFound", err)
	}
	if err := p.AllowMount(binding.ID, "sdz"); !errors.Is(err, impl.ErrNodeUnknown) {
		t.Fatalf("unknown node error = %v, want ErrNodeUnknown", err)
	}
	if stats := p.Stats(); stats.Rejected != 2 {
		t.Fatalf("rejected checks = %d, want 2", stats.Rejected)
	}
}

func TestRemoveClearsConflictBetweenRemainingNodes(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	identity := blockIdentity("SN-1", "WWN-1", 100)
	mustDiscoverNode(t, p, "sda", identity)
	mustDiscoverNode(t, p, "sdb", identity)
	if err := p.Remove("sda"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if _, ok := p.Lookup("sda"); ok {
		t.Fatal("removed node is still mapped")
	}
	remaining, ok := p.Lookup("sdb")
	if !ok || remaining.Conflict {
		t.Fatalf("remaining node = %+v/%v, want no conflict", remaining, ok)
	}
	if conflicts := p.ConflictNodes(); len(conflicts) != 0 {
		t.Fatalf("conflicts after remove = %v, want none", conflicts)
	}
	binding := mustBindIdentity(t, p, identity)
	if err := p.AllowMount(binding.ID, "sdb"); err != nil {
		t.Fatalf("mount after conflict cleared failed: %v", err)
	}
	if err := p.Remove("sda"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("second remove error = %v, want ErrNodeNotFound", err)
	}
}

func TestNodeLimitAndBindingLimit(t *testing.T) {
	p := newBlockPinner(1, 1, 32, 4)
	mustDiscoverNode(t, p, "sda", blockIdentity("SN-1", "WWN-1", 100))
	if _, err := p.Discover("sdb", blockIdentity("SN-2", "WWN-2", 100)); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("over node limit error = %v, want ErrNodeLimit", err)
	}
	mustBindIdentity(t, p, blockIdentity("SN-1", "WWN-1", 100))
	if _, err := p.Bind(blockIdentity("SN-2", "WWN-2", 100)); !errors.Is(err, impl.ErrBindingLimit) {
		t.Fatalf("over binding limit error = %v, want ErrBindingLimit", err)
	}
	if stats := p.Stats(); stats.Nodes != 1 || stats.Bindings != 1 {
		t.Fatalf("stats = %+v, want one node and one binding", stats)
	}
}

func TestIdentityLengthLimit(t *testing.T) {
	p := newBlockPinner(8, 4, 4, 4)
	if _, err := p.Discover("sda", blockIdentity("12345", "", 100)); !errors.Is(err, impl.ErrIdentityTooLong) {
		t.Fatalf("long serial error = %v, want ErrIdentityTooLong", err)
	}
	if _, err := p.Discover("sda", blockIdentity("", "1234567890", 100)); !errors.Is(err, impl.ErrIdentityTooLong) {
		t.Fatalf("long wwn error = %v, want ErrIdentityTooLong", err)
	}
	node := mustDiscoverNode(t, p, "sda", blockIdentity("1234", "1234", 100))
	if node.DeviceID == 0 {
		t.Fatalf("node = %+v, want a device id", node)
	}
}

func TestSnapshotRestorePreservesNodesAndConflicts(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	shared := blockIdentity("SN-1", "WWN-1", 100)
	unique := blockIdentity("SN-2", "WWN-2", 200)
	mustDiscoverNode(t, p, "sda", shared)
	mustDiscoverNode(t, p, "sdb", shared)
	mustDiscoverNode(t, p, "sdc", unique)
	binding := mustBindIdentity(t, p, unique)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBlockPinner(8, 4, 32, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if conflicts := restored.ConflictNodes(); len(conflicts) != 2 {
		t.Fatalf("restored conflicts = %v, want two nodes", conflicts)
	}
	for _, node := range []string{"sda", "sdb"} {
		info, ok := restored.Lookup(node)
		if !ok || !info.Conflict {
			t.Fatalf("restored node %q = %+v/%v, want conflicted", node, info, ok)
		}
	}
	info, ok := restored.Lookup("sdc")
	if !ok || info.Conflict || info.Identity != unique {
		t.Fatalf("restored unique node = %+v/%v, want a clean identity", info, ok)
	}
	if err := restored.AllowMount(binding.ID, "sdc"); err != nil {
		t.Fatalf("mount after restore failed: %v", err)
	}
	if restored.Stats() != p.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), p.Stats())
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	p := newBlockPinner(8, 4, 32, 4)
	identity := blockIdentity("SN-1", "WWN-1", 100)
	mustDiscoverNode(t, p, "sda", identity)
	binding := mustBindIdentity(t, p, identity)
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	info, ok := p.Lookup("sda")
	if !ok || info.Identity != identity || info.Conflict {
		t.Fatalf("node after bad restore = %+v/%v, want the original identity", info, ok)
	}
	if err := p.AllowMount(binding.ID, "sda"); err != nil {
		t.Fatalf("mount after bad restore failed: %v", err)
	}
	if _, err := p.Reidentify("sda", blockIdentity("SN-3", "WWN-3", 300)); err != nil {
		t.Fatalf("reidentify after bad restore failed: %v", err)
	}
}

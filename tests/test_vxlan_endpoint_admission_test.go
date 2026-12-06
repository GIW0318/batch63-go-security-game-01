package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-net-07"
)

func newEndpointAdmission(cfg impl.VxlanConfig) *impl.VxlanEndpointAdmission {
	return impl.NewVxlanEndpointAdmission(cfg)
}

func mustRegisterEndpoint(t *testing.T, v *impl.VxlanEndpointAdmission, endpointAddr string, vni int) impl.VxlanEntry {
	t.Helper()
	entry, err := v.RegisterEndpoint(endpointAddr, vni)
	if err != nil {
		t.Fatalf("RegisterEndpoint(%q, %d) failed: %v", endpointAddr, vni, err)
	}
	return entry
}

func mustAllowSource(t *testing.T, v *impl.VxlanEndpointAdmission, endpointAddr string, vni int, sourceAddr string) {
	t.Helper()
	if err := v.AllowSource(endpointAddr, vni, sourceAddr); err != nil {
		t.Fatalf("AllowSource(%q, %d, %q) failed: %v", endpointAddr, vni, sourceAddr, err)
	}
}

func vxlanPacket(endpointAddr string, vni int, sourceAddr string, generation int) impl.VxlanPacket {
	return impl.VxlanPacket{
		EndpointAddr: endpointAddr,
		VNI:          vni,
		SourceAddr:   sourceAddr,
		Generation:   generation,
	}
}

func TestRegisterEndpointValidatesInput(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	if _, err := v.RegisterEndpoint("", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank endpoint error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.RegisterEndpoint("10.0.0.1", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative vni error = %v, want ErrInvalidRequest", err)
	}
	entry := mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	if entry.Generation != 1 || entry.Sources != 0 || entry.EndpointAddr != "10.0.0.1" || entry.VNI != 10 {
		t.Fatalf("registered entry = %+v, want generation 1 with no sources", entry)
	}
	if _, err := v.RegisterEndpoint("10.0.0.1", 10); !errors.Is(err, impl.ErrEndpointExists) {
		t.Fatalf("duplicate endpoint error = %v, want ErrEndpointExists", err)
	}
	if _, ok := v.LookupEndpoint("10.0.0.9", 10); ok {
		t.Fatal("LookupEndpoint returned an unregistered endpoint")
	}
}

func TestRegisterEndpointGenerationAndIndependence(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	first := mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	second := mustRegisterEndpoint(t, v, "10.0.0.1", 20)
	if first.Generation != 1 || second.Generation != 1 {
		t.Fatalf("initial generations = %d/%d, want 1/1", first.Generation, second.Generation)
	}
	firstInfo, ok := v.LookupEndpoint("10.0.0.1", 10)
	if !ok || firstInfo.VNI != 10 {
		t.Fatalf("first entry = %+v/%v, want vni 10", firstInfo, ok)
	}
	secondInfo, ok := v.LookupEndpoint("10.0.0.1", 20)
	if !ok || secondInfo.VNI != 20 {
		t.Fatalf("second entry = %+v/%v, want vni 20", secondInfo, ok)
	}
	if stats := v.Stats(); stats.Entries != 2 || stats.Sources != 0 {
		t.Fatalf("stats = %+v, want two entries and no sources", stats)
	}
}

func TestAllowSourceRules(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	if err := v.AllowSource("10.0.0.1", 10, "10.1.0.5"); !errors.Is(err, impl.ErrEndpointUnknown) {
		t.Fatalf("source on unknown endpoint error = %v, want ErrEndpointUnknown", err)
	}
	if err := v.AllowSource("", 10, "10.1.0.5"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank endpoint error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	if err := v.AllowSource("10.0.0.1", 10, ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank source error = %v, want ErrInvalidRequest", err)
	}
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")
	entry, ok := v.LookupEndpoint("10.0.0.1", 10)
	if !ok || entry.Sources != 1 {
		t.Fatalf("entry after repeated source = %+v/%v, want one source", entry, ok)
	}
	if stats := v.Stats(); stats.Sources != 1 {
		t.Fatalf("sources = %d, want 1", stats.Sources)
	}
}

func TestAdmitRequiresRegisteredEndpointAndSource(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	pkt := vxlanPacket("10.0.0.1", 10, "10.1.0.5", 1)
	if _, err := v.AdmitPacket(pkt); !errors.Is(err, impl.ErrEndpointUnknown) {
		t.Fatalf("unknown endpoint packet error = %v, want ErrEndpointUnknown", err)
	}
	mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	if _, err := v.AdmitPacket(pkt); !errors.Is(err, impl.ErrSourceNotAllowed) {
		t.Fatalf("unlisted source packet error = %v, want ErrSourceNotAllowed", err)
	}
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")
	decision, err := v.AdmitPacket(pkt)
	if err != nil {
		t.Fatalf("AdmitPacket failed: %v", err)
	}
	if !decision.Admitted || decision.SourceAddr != "10.1.0.5" || decision.VNI != 10 {
		t.Fatalf("decision = %+v, want an admitted packet", decision)
	}
	if stats := v.Stats(); stats.Admitted != 1 || stats.Dropped != 2 {
		t.Fatalf("stats = %+v, want one admitted and two dropped", stats)
	}
}

func TestAdmitChecksGeneration(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 1)); err != nil {
		t.Fatalf("current generation packet failed: %v", err)
	}
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 2)); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("future generation packet error = %v, want ErrStaleGeneration", err)
	}
	if stats := v.Stats(); stats.Admitted != 1 || stats.Dropped != 1 {
		t.Fatalf("stats = %+v, want one admitted and one dropped", stats)
	}
}

func TestRevokeAdvancesGeneration(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")
	generation, err := v.RevokeEndpoint("10.0.0.1", 10)
	if err != nil || generation != 2 {
		t.Fatalf("RevokeEndpoint = %d/%v, want generation 2", generation, err)
	}
	entry, ok := v.LookupEndpoint("10.0.0.1", 10)
	if !ok || entry.Generation != 2 || entry.Sources != 1 {
		t.Fatalf("entry after revoke = %+v/%v, want generation 2 with one source", entry, ok)
	}
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 1)); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation packet error = %v, want ErrStaleGeneration", err)
	}
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 2)); err != nil {
		t.Fatalf("new generation packet failed: %v", err)
	}
	generation, err = v.RevokeEndpoint("10.0.0.1", 10)
	if err != nil || generation != 3 {
		t.Fatalf("second RevokeEndpoint = %d/%v, want generation 3", generation, err)
	}
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 2)); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("second old generation packet error = %v, want ErrStaleGeneration", err)
	}
	if stats := v.Stats(); stats.Revoked != 2 {
		t.Fatalf("revocations = %d, want 2", stats.Revoked)
	}
}

func TestRemoveEndpointAndReregister(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")
	if err := v.RemoveEndpoint("10.0.0.1", 10); err != nil {
		t.Fatalf("RemoveEndpoint failed: %v", err)
	}
	if _, ok := v.LookupEndpoint("10.0.0.1", 10); ok {
		t.Fatal("removed endpoint is still registered")
	}
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 1)); !errors.Is(err, impl.ErrEndpointUnknown) {
		t.Fatalf("packet to removed endpoint error = %v, want ErrEndpointUnknown", err)
	}
	if err := v.RemoveEndpoint("10.0.0.1", 10); !errors.Is(err, impl.ErrEndpointUnknown) {
		t.Fatalf("second remove error = %v, want ErrEndpointUnknown", err)
	}
	entry := mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	if entry.Generation != 2 || entry.Sources != 0 {
		t.Fatalf("re-registered entry = %+v, want generation 2 without sources", entry)
	}
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 2)); !errors.Is(err, impl.ErrSourceNotAllowed) {
		t.Fatalf("packet with pre-remove source error = %v, want ErrSourceNotAllowed", err)
	}
}

func TestVxlanIsolationAcrossVNIs(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	mustRegisterEndpoint(t, v, "10.0.0.1", 100)
	mustRegisterEndpoint(t, v, "10.0.0.2", 200)
	mustAllowSource(t, v, "10.0.0.1", 100, "10.1.0.5")
	mustAllowSource(t, v, "10.0.0.2", 200, "10.1.1.5")
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 100, "10.1.0.5", 1)); err != nil {
		t.Fatalf("first vni packet failed: %v", err)
	}
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.2", 200, "10.1.1.5", 1)); err != nil {
		t.Fatalf("second vni packet failed: %v", err)
	}
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 200, "10.1.0.5", 1)); !errors.Is(err, impl.ErrEndpointUnknown) {
		t.Fatalf("cross vni endpoint error = %v, want ErrEndpointUnknown", err)
	}
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.2", 100, "10.1.1.5", 1)); !errors.Is(err, impl.ErrEndpointUnknown) {
		t.Fatalf("cross vni endpoint error = %v, want ErrEndpointUnknown", err)
	}
	if stats := v.Stats(); stats.Admitted != 2 || stats.Dropped != 2 {
		t.Fatalf("stats = %+v, want two admitted and two dropped", stats)
	}
}

func TestSourceCannotCrossEndpoints(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	mustRegisterEndpoint(t, v, "10.0.0.2", 10)
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.2", 10, "10.1.0.5", 1)); !errors.Is(err, impl.ErrSourceNotAllowed) {
		t.Fatalf("source borrowed by another endpoint error = %v, want ErrSourceNotAllowed", err)
	}
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 1)); err != nil {
		t.Fatalf("source on its own endpoint failed: %v", err)
	}
	if stats := v.Stats(); stats.Admitted != 1 || stats.Dropped != 1 {
		t.Fatalf("stats = %+v, want one admitted and one dropped", stats)
	}
}

func TestEntryBudgetPerVNI(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{MaxEntriesPerVNI: 1})
	mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	if _, err := v.RegisterEndpoint("10.0.0.2", 10); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("second entry error = %v, want ErrEntryBudget", err)
	}
	mustRegisterEndpoint(t, v, "10.0.0.2", 20)
	if stats := v.Stats(); stats.Entries != 2 {
		t.Fatalf("entries = %d, want 2", stats.Entries)
	}
}

func TestSourceBudgetPerEntry(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{MaxSourcesPerEntry: 1})
	mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")
	if err := v.AllowSource("10.0.0.1", 10, "10.1.0.6"); !errors.Is(err, impl.ErrSourceBudget) {
		t.Fatalf("second source error = %v, want ErrSourceBudget", err)
	}
	entry, ok := v.LookupEndpoint("10.0.0.1", 10)
	if !ok || entry.Sources != 1 {
		t.Fatalf("entry = %+v/%v, want one source", entry, ok)
	}
}

func TestConcurrentRegisterAndAdmit(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})

	const registrars = 16
	var wg sync.WaitGroup
	errs := make(chan error, registrars)
	for i := 0; i < registrars; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := v.RegisterEndpoint("10.0.0.1", 10)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	created := 0
	duplicates := 0
	for err := range errs {
		switch {
		case err == nil:
			created++
		case errors.Is(err, impl.ErrEndpointExists):
			duplicates++
		default:
			t.Fatalf("concurrent register error = %v", err)
		}
	}
	if created != 1 || duplicates != registrars-1 {
		t.Fatalf("created/duplicates = %d/%d, want 1/%d", created, duplicates, registrars-1)
	}
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")

	const packets = 16
	packetErrs := make(chan error, packets)
	for i := 0; i < packets; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 1))
			packetErrs <- err
		}()
	}
	wg.Wait()
	close(packetErrs)
	for err := range packetErrs {
		if err != nil {
			t.Fatalf("concurrent admit error = %v, want nil", err)
		}
	}
	if stats := v.Stats(); stats.Entries != 1 || stats.Admitted != packets {
		t.Fatalf("stats = %+v, want one entry and %d admitted", stats, packets)
	}
}

func TestSnapshotRestorePreservesGeneration(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")
	if _, err := v.RevokeEndpoint("10.0.0.1", 10); err != nil {
		t.Fatalf("RevokeEndpoint failed: %v", err)
	}
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newEndpointAdmission(impl.VxlanConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != v.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), v.Stats())
	}
	entry, ok := restored.LookupEndpoint("10.0.0.1", 10)
	if !ok || entry.Generation != 2 || entry.Sources != 1 {
		t.Fatalf("restored entry = %+v/%v, want generation 2 with one source", entry, ok)
	}
	if _, err := restored.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 1)); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation after restore error = %v, want ErrStaleGeneration", err)
	}
	if _, err := restored.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 2)); err != nil {
		t.Fatalf("current generation after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 1)); err != nil {
		t.Fatalf("admit failed: %v", err)
	}
	before := v.Stats()
	if err := v.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	entry, ok := v.LookupEndpoint("10.0.0.1", 10)
	if !ok || entry.Generation != 1 || entry.Sources != 1 {
		t.Fatalf("entry after bad restore = %+v/%v, want unchanged generation 1", entry, ok)
	}
	if after := v.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}

func TestStatsCounts(t *testing.T) {
	v := newEndpointAdmission(impl.VxlanConfig{})
	mustRegisterEndpoint(t, v, "10.0.0.1", 10)
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.5")
	mustAllowSource(t, v, "10.0.0.1", 10, "10.1.0.6")
	mustRegisterEndpoint(t, v, "10.0.0.2", 10)
	mustAllowSource(t, v, "10.0.0.2", 10, "10.1.2.5")
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.0.5", 1)); err != nil {
		t.Fatalf("admitted packet failed: %v", err)
	}
	if _, err := v.AdmitPacket(vxlanPacket("10.0.0.1", 10, "10.1.9.9", 1)); !errors.Is(err, impl.ErrSourceNotAllowed) {
		t.Fatalf("unlisted source error = %v, want ErrSourceNotAllowed", err)
	}
	if _, err := v.RevokeEndpoint("10.0.0.2", 10); err != nil {
		t.Fatalf("RevokeEndpoint failed: %v", err)
	}
	stats := v.Stats()
	if stats.Entries != 2 || stats.Sources != 3 || stats.Admitted != 1 || stats.Dropped != 1 || stats.Revoked != 1 {
		t.Fatalf("stats = %+v, want entries 2, sources 3, admitted 1, dropped 1, revoked 1", stats)
	}
}

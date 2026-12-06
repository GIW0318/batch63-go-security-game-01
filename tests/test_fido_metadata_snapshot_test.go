package task

import (
	"errors"
	"testing"

	impl "gsb/batch63-go-safety-auth-05"
)

func newMetadataStore(skew int) *impl.FidoMetadataSnapshot {
	return impl.NewFidoMetadataSnapshot(impl.MetadataConfig{MaxIssuedSkewSteps: skew})
}

func activeMetadataEntry(aaguid, description string) impl.MetadataEntry {
	return impl.MetadataEntry{AAGUID: aaguid, Description: description, Status: impl.StatusActive}
}

func revokedMetadataEntry(aaguid, description string) impl.MetadataEntry {
	return impl.MetadataEntry{AAGUID: aaguid, Description: description, Status: impl.StatusRevoked}
}

func metadataPackage(generation int, digest string, entries ...impl.MetadataEntry) impl.MetadataPayload {
	return impl.MetadataPayload{
		Generation:      generation,
		Digest:          digest,
		SignatureValid:  true,
		IssuedAtStep:    0,
		NextRefreshStep: 10,
		Entries:         entries,
	}
}

func TestApplyRejectsInvalidSignature(t *testing.T) {
	store := newMetadataStore(5)
	payload := metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"))
	payload.SignatureValid = false
	if _, err := store.Apply(payload); !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("invalid signature error = %v, want ErrSignatureInvalid", err)
	}
	if generation := store.Generation(); generation != 0 {
		t.Fatalf("generation after invalid signature = %d, want 0", generation)
	}
	if !store.Stale() {
		t.Fatal("store is not stale after invalid signature")
	}
	if stats := store.Stats(); stats.Entries != 0 || !stats.Stale {
		t.Fatalf("stats after invalid signature = %+v, want no entries and stale", stats)
	}
}

func TestApplyFirstSnapshot(t *testing.T) {
	store := newMetadataStore(5)
	info, err := store.Apply(metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"), revokedMetadataEntry("aaguid-2", "second")))
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if info.Generation != 1 || info.Digest != "digest-a" || info.Entries != 2 || info.Revoked != 1 {
		t.Fatalf("info = %+v, want generation 1 with two entries and one revoked", info)
	}
	entry, ok := store.Entry("aaguid-1", 1)
	if !ok || entry.Status != impl.StatusActive || entry.Description != "first" {
		t.Fatalf("entry aaguid-1 = %+v/%v, want active first", entry, ok)
	}
	if generation := store.Generation(); generation != 1 {
		t.Fatalf("Generation = %d, want 1", generation)
	}
	if count := store.Entries(); count != 2 {
		t.Fatalf("Entries = %d, want 2", count)
	}
	if store.RefreshDue() {
		t.Fatal("RefreshDue is true before the next refresh step")
	}
}

func TestApplyRejectsStaleGeneration(t *testing.T) {
	store := newMetadataStore(5)
	if _, err := store.Apply(metadataPackage(2, "digest-b", activeMetadataEntry("aaguid-1", "second"))); err != nil {
		t.Fatalf("Apply generation 2 failed: %v", err)
	}
	if _, err := store.Apply(metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"))); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation error = %v, want ErrStaleGeneration", err)
	}
	if generation := store.Generation(); generation != 2 {
		t.Fatalf("generation after stale package = %d, want 2", generation)
	}
	entry, ok := store.Entry("aaguid-1", 2)
	if !ok || entry.Description != "second" {
		t.Fatalf("entry after stale package = %+v/%v, want second", entry, ok)
	}
}

func TestApplySameGenerationSameDigestIsIdempotent(t *testing.T) {
	store := newMetadataStore(5)
	first := metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"), revokedMetadataEntry("aaguid-2", "second"))
	if _, err := store.Apply(first); err != nil {
		t.Fatalf("first Apply failed: %v", err)
	}
	info, err := store.Apply(first)
	if err != nil {
		t.Fatalf("repeated Apply failed: %v", err)
	}
	if info.Generation != 1 || info.Entries != 2 || info.Revoked != 1 {
		t.Fatalf("info after repeated Apply = %+v, want generation 1 with two entries", info)
	}
	if generation := store.Generation(); generation != 1 {
		t.Fatalf("generation after repeated Apply = %d, want 1", generation)
	}
	if stats := store.Stats(); stats.Entries != 2 || stats.Revoked != 1 {
		t.Fatalf("stats after repeated Apply = %+v, want two entries with one revoked", stats)
	}
}

func TestApplySameGenerationDifferentDigestConflicts(t *testing.T) {
	store := newMetadataStore(5)
	if _, err := store.Apply(metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"))); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if _, err := store.Apply(metadataPackage(1, "digest-b", activeMetadataEntry("aaguid-1", "first"))); !errors.Is(err, impl.ErrGenerationConflict) {
		t.Fatalf("generation conflict error = %v, want ErrGenerationConflict", err)
	}
	if generation := store.Generation(); generation != 1 {
		t.Fatalf("generation after conflict = %d, want 1", generation)
	}
	if entry, ok := store.Entry("aaguid-1", 1); !ok || entry.Description != "first" {
		t.Fatalf("entry after conflict = %+v/%v, want first", entry, ok)
	}
}

func TestRevokedEntriesAreReported(t *testing.T) {
	store := newMetadataStore(5)
	if _, err := store.Apply(metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"), revokedMetadataEntry("aaguid-2", "second"))); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	status, ok := store.Status("aaguid-2", 1)
	if !ok || status != impl.StatusRevoked {
		t.Fatalf("Status aaguid-2 = %d/%v, want revoked", status, ok)
	}
	entry, ok := store.Entry("aaguid-2", 1)
	if !ok || entry.Status != impl.StatusRevoked {
		t.Fatalf("Entry aaguid-2 = %+v/%v, want revoked", entry, ok)
	}
	if stats := store.Stats(); stats.Revoked != 1 || stats.Entries != 2 {
		t.Fatalf("stats = %+v, want two entries with one revoked", stats)
	}
}

func TestRevocationIsOneWay(t *testing.T) {
	store := newMetadataStore(5)
	if _, err := store.Apply(metadataPackage(1, "digest-a", revokedMetadataEntry("aaguid-1", "first"), activeMetadataEntry("aaguid-2", "second"))); err != nil {
		t.Fatalf("Apply generation 1 failed: %v", err)
	}
	if _, err := store.Apply(metadataPackage(2, "digest-b", activeMetadataEntry("aaguid-1", "first"), activeMetadataEntry("aaguid-2", "second"))); err != nil {
		t.Fatalf("Apply generation 2 failed: %v", err)
	}
	status, ok := store.Status("aaguid-1", 2)
	if !ok || status != impl.StatusRevoked {
		t.Fatalf("Status after revival package = %d/%v, want revoked", status, ok)
	}
	if stats := store.Stats(); stats.Revoked != 1 || stats.Entries != 2 {
		t.Fatalf("stats after revival package = %+v, want one revoked entry", stats)
	}
}

func TestApplyRejectsDuplicateEntries(t *testing.T) {
	store := newMetadataStore(5)
	if _, err := store.Apply(metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"), activeMetadataEntry("aaguid-1", "again"))); !errors.Is(err, impl.ErrDuplicateEntry) {
		t.Fatalf("duplicate entry error = %v, want ErrDuplicateEntry", err)
	}
	if generation := store.Generation(); generation != 0 {
		t.Fatalf("generation after duplicate entry = %d, want 0", generation)
	}
}

func TestApplyRejectsInvalidFields(t *testing.T) {
	store := newMetadataStore(5)
	cases := []impl.MetadataPayload{
		{Generation: 1, Digest: "", SignatureValid: true, NextRefreshStep: 10, Entries: []impl.MetadataEntry{activeMetadataEntry("aaguid-1", "first")}},
		{Generation: 0, Digest: "digest-a", SignatureValid: true, NextRefreshStep: 10, Entries: []impl.MetadataEntry{activeMetadataEntry("aaguid-1", "first")}},
		{Generation: 1, Digest: "digest-a", SignatureValid: true, NextRefreshStep: 10},
		{Generation: 1, Digest: "digest-a", SignatureValid: true, NextRefreshStep: 0, Entries: []impl.MetadataEntry{activeMetadataEntry("aaguid-1", "first")}},
	}
	for i, payload := range cases {
		if _, err := store.Apply(payload); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("invalid field case %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	if generation := store.Generation(); generation != 0 {
		t.Fatalf("generation after invalid fields = %d, want 0", generation)
	}
}

func TestRefreshDueAtNextRefreshStep(t *testing.T) {
	store := newMetadataStore(5)
	if store.RefreshDue() {
		t.Fatal("RefreshDue is true without a snapshot")
	}
	payload := metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"))
	payload.NextRefreshStep = 50
	if _, err := store.Apply(payload); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	store.SetStep(49)
	if store.RefreshDue() {
		t.Fatal("RefreshDue is true before the refresh step")
	}
	store.SetStep(50)
	if !store.RefreshDue() {
		t.Fatal("RefreshDue is false at the refresh step")
	}
}

func TestStatsMirrorsSnapshot(t *testing.T) {
	store := newMetadataStore(5)
	if _, err := store.Apply(metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"), activeMetadataEntry("aaguid-2", "second"), revokedMetadataEntry("aaguid-3", "third"))); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	want := impl.MetadataStats{Generation: 1, Entries: 3, Revoked: 1, Stale: false}
	if stats := store.Stats(); stats != want {
		t.Fatalf("Stats = %+v, want %+v", stats, want)
	}
}

func TestSnapshotRestoreKeepsEntriesAndGeneration(t *testing.T) {
	store := newMetadataStore(5)
	if _, err := store.Apply(metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"), activeMetadataEntry("aaguid-2", "second"))); err != nil {
		t.Fatalf("Apply generation 1 failed: %v", err)
	}
	if _, err := store.Apply(metadataPackage(2, "digest-b", activeMetadataEntry("aaguid-1", "first"), revokedMetadataEntry("aaguid-2", "second"))); err != nil {
		t.Fatalf("Apply generation 2 failed: %v", err)
	}
	data, err := store.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMetadataStore(1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if cfg := restored.Config(); cfg.MaxIssuedSkewSteps != 5 {
		t.Fatalf("restored skew bound = %d, want 5", cfg.MaxIssuedSkewSteps)
	}
	if generation := restored.Generation(); generation != 2 {
		t.Fatalf("restored generation = %d, want 2", generation)
	}
	if entry, ok := restored.Entry("aaguid-1", 2); !ok || entry.Status != impl.StatusActive {
		t.Fatalf("restored active entry = %+v/%v, want active", entry, ok)
	}
	if status, ok := restored.Status("aaguid-2", 2); !ok || status != impl.StatusRevoked {
		t.Fatalf("restored revoked entry = %d/%v, want revoked", status, ok)
	}
	if stats, want := restored.Stats(), store.Stats(); stats != want {
		t.Fatalf("restored stats = %+v, want %+v", stats, want)
	}
	if _, err := restored.Apply(metadataPackage(3, "digest-c", activeMetadataEntry("aaguid-1", "first"), revokedMetadataEntry("aaguid-2", "second"))); err != nil {
		t.Fatalf("Apply after restore failed: %v", err)
	}
	if generation := restored.Generation(); generation != 3 {
		t.Fatalf("generation after restore = %d, want 3", generation)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	store := newMetadataStore(5)
	if _, err := store.Apply(metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"))); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if err := store.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := store.Restore([]byte("not-a-metadata-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if generation := store.Generation(); generation != 1 {
		t.Fatalf("generation after bad restore = %d, want 1", generation)
	}
	if entry, ok := store.Entry("aaguid-1", 1); !ok || entry.Description != "first" {
		t.Fatalf("entry after bad restore = %+v/%v, want first", entry, ok)
	}
}

func TestSignatureFailureKeepsOldSnapshot(t *testing.T) {
	store := newMetadataStore(5)
	if _, err := store.Apply(metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"), activeMetadataEntry("aaguid-2", "second"))); err != nil {
		t.Fatalf("Apply generation 1 failed: %v", err)
	}
	next := metadataPackage(2, "digest-b", activeMetadataEntry("aaguid-1", "first"), activeMetadataEntry("aaguid-2", "second"))
	next.SignatureValid = false
	if _, err := store.Apply(next); !errors.Is(err, impl.ErrSignatureInvalid) {
		t.Fatalf("invalid signature error = %v, want ErrSignatureInvalid", err)
	}
	if generation := store.Generation(); generation != 1 {
		t.Fatalf("generation after failed verification = %d, want 1", generation)
	}
	if count := store.Entries(); count != 2 {
		t.Fatalf("entries after failed verification = %d, want 2", count)
	}
	if !store.Stale() {
		t.Fatal("store did not become stale after failed verification")
	}
}

func TestHigherGenerationWithGapIsAccepted(t *testing.T) {
	store := newMetadataStore(5)
	if _, err := store.Apply(metadataPackage(1, "digest-a", activeMetadataEntry("aaguid-1", "first"), activeMetadataEntry("aaguid-2", "second"))); err != nil {
		t.Fatalf("Apply generation 1 failed: %v", err)
	}
	info, err := store.Apply(metadataPackage(5, "digest-e", activeMetadataEntry("aaguid-1", "first"), activeMetadataEntry("aaguid-2", "second")))
	if err != nil {
		t.Fatalf("Apply generation 5 failed: %v", err)
	}
	if info.Generation != 5 {
		t.Fatalf("info generation = %d, want 5", info.Generation)
	}
	if generation := store.Generation(); generation != 5 {
		t.Fatalf("generation after gap = %d, want 5", generation)
	}
	if entry, ok := store.Entry("aaguid-2", 5); !ok || entry.Status != impl.StatusActive {
		t.Fatalf("entry after gap = %+v/%v, want active", entry, ok)
	}
}

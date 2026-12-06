package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-auth-01"
)

func newSlotStore(defaultQuota int) *impl.FidoLargeBlobSlot {
	return impl.NewFidoLargeBlobSlot(impl.SlotConfig{DefaultQuota: defaultQuota})
}

func mustRegisterCredential(t *testing.T, s *impl.FidoLargeBlobSlot, credentialID string, quota int) {
	t.Helper()
	if err := s.RegisterCredential(credentialID, quota); err != nil {
		t.Fatalf("RegisterCredential(%q, %d) failed: %v", credentialID, quota, err)
	}
}

func mustSlotWrite(t *testing.T, s *impl.FidoLargeBlobSlot, w impl.SlotWrite) impl.SlotRecord {
	t.Helper()
	record, err := s.Write(w)
	if err != nil {
		t.Fatalf("Write(%+v) failed: %v", w, err)
	}
	return record
}

func TestRegisterCredentialValidationAndDefaultQuota(t *testing.T) {
	s := newSlotStore(16)
	if err := s.RegisterCredential("   ", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterCredential(t, s, "cred-1", 0)
	remaining, err := s.RemainingQuota("cred-1")
	if err != nil || remaining != 16 {
		t.Fatalf("RemainingQuota = %d/%v, want 16/nil", remaining, err)
	}
	if err := s.RegisterCredential("cred-1", 32); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	empty := impl.NewFidoLargeBlobSlot(impl.SlotConfig{})
	if err := empty.RegisterCredential("cred-2", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing default quota error = %v, want ErrInvalidRequest", err)
	}
}

func TestUnknownCredentialQueries(t *testing.T) {
	s := newSlotStore(16)
	if _, err := s.RemainingQuota("ghost"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("RemainingQuota ghost error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := s.Write(impl.SlotWrite{CredentialID: "ghost", Source: "sync", DeclaredLength: 1, Payload: []byte("x")}); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Write ghost error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := s.Read("ghost", 1, 1); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Read ghost error = %v, want ErrCredentialNotFound", err)
	}
	if err := s.DeleteCredential("ghost"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("DeleteCredential ghost error = %v, want ErrCredentialNotFound", err)
	}
	if version := s.Version("ghost"); version != 0 {
		t.Fatalf("Version ghost = %d, want 0", version)
	}
	if _, ok := s.Inspect("ghost"); ok {
		t.Fatal("Inspect ghost reported a slot")
	}
}

func TestWriteRejectsBadInput(t *testing.T) {
	s := newSlotStore(16)
	mustRegisterCredential(t, s, "cred-1", 8)
	if _, err := s.Write(impl.SlotWrite{CredentialID: "cred-1", Source: " ", DeclaredLength: 1, Payload: []byte("a")}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank source error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.Write(impl.SlotWrite{CredentialID: "cred-1", Source: "sync", DeclaredLength: 2, Payload: []byte("a")}); !errors.Is(err, impl.ErrLengthMismatch) {
		t.Fatalf("declared length two error = %v, want ErrLengthMismatch", err)
	}
	if _, err := s.Write(impl.SlotWrite{CredentialID: "cred-1", Source: "sync", DeclaredLength: -1}); !errors.Is(err, impl.ErrLengthMismatch) {
		t.Fatalf("negative declared length error = %v, want ErrLengthMismatch", err)
	}
	if _, err := s.Read("cred-1", 1, 1); !errors.Is(err, impl.ErrSlotEmpty) {
		t.Fatalf("read empty slot error = %v, want ErrSlotEmpty", err)
	}
	if version := s.Version("cred-1"); version != 0 {
		t.Fatalf("version after rejected writes = %d, want 0", version)
	}
}

func TestWriteLengthMismatchKeepsOldSlot(t *testing.T) {
	s := newSlotStore(32)
	mustRegisterCredential(t, s, "cred-1", 16)
	mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "enroll", ExpectedVersion: 0, DeclaredLength: 3, Payload: []byte("abc")})
	if _, err := s.Write(impl.SlotWrite{CredentialID: "cred-1", Source: "sync", ExpectedVersion: 1, DeclaredLength: 5, Payload: []byte("zz")}); !errors.Is(err, impl.ErrLengthMismatch) {
		t.Fatalf("mismatched rewrite error = %v, want ErrLengthMismatch", err)
	}
	record, ok := s.Inspect("cred-1")
	if !ok || record.Version != 1 || record.Length != 3 {
		t.Fatalf("slot after mismatch = %+v/%v, want version 1 length 3", record, ok)
	}
	data, err := s.Read("cred-1", 1, 3)
	if err != nil || string(data) != "abc" {
		t.Fatalf("Read after mismatch = %q/%v, want abc", data, err)
	}
}

func TestWriteQuotaExceededKeepsOldSlot(t *testing.T) {
	s := newSlotStore(32)
	mustRegisterCredential(t, s, "cred-1", 5)
	if _, err := s.Write(impl.SlotWrite{CredentialID: "cred-1", Source: "sync", ExpectedVersion: 0, DeclaredLength: 6, Payload: []byte("abcdef")}); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("over quota error = %v, want ErrQuotaExceeded", err)
	}
	if version := s.Version("cred-1"); version != 0 {
		t.Fatalf("version after quota rejection = %d, want 0", version)
	}
	remaining, err := s.RemainingQuota("cred-1")
	if err != nil || remaining != 5 {
		t.Fatalf("RemainingQuota after rejection = %d/%v, want 5/nil", remaining, err)
	}
	if stats := s.Stats(); stats.Slots != 0 || stats.StoredBytes != 0 {
		t.Fatalf("stats after quota rejection = %+v, want no slot", stats)
	}
}

func TestFirstWriteCreatesVersionOneRecord(t *testing.T) {
	s := newSlotStore(32)
	mustRegisterCredential(t, s, "cred-1", 12)
	record := mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "enroll", ExpectedVersion: 0, DeclaredLength: 6, Compressed: true, Payload: []byte("abcdef")})
	if record.Version != 1 || record.Length != 6 || !record.Compressed || record.Source != "enroll" || record.Quota != 12 {
		t.Fatalf("first record = %+v, want version 1 length 6 compressed from enroll with quota 12", record)
	}
	info, ok := s.Inspect("cred-1")
	if !ok || info != record {
		t.Fatalf("Inspect = %+v/%v, want %+v", info, ok, record)
	}
	if version := s.Version("cred-1"); version != 1 {
		t.Fatalf("Version = %d, want 1", version)
	}
}

func TestRewriteBumpsVersionAndReplacesBytes(t *testing.T) {
	s := newSlotStore(32)
	mustRegisterCredential(t, s, "cred-1", 16)
	mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "enroll", ExpectedVersion: 0, DeclaredLength: 3, Payload: []byte("abc")})
	record := mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "sync", ExpectedVersion: 1, DeclaredLength: 6, Payload: []byte("abcdef")})
	if record.Version != 2 || record.Length != 6 || record.Source != "sync" {
		t.Fatalf("second record = %+v, want version 2 length 6 from sync", record)
	}
	if _, err := s.Read("cred-1", 1, 3); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("read old version error = %v, want ErrVersionMismatch", err)
	}
	data, err := s.Read("cred-1", 2, 6)
	if err != nil || string(data) != "abcdef" {
		t.Fatalf("Read current version = %q/%v, want abcdef", data, err)
	}
	if stats := s.Stats(); stats.Slots != 1 || stats.StoredBytes != 6 {
		t.Fatalf("stats after rewrite = %+v, want one slot with six bytes", stats)
	}
}

func TestWriteCompressionMarkerConflict(t *testing.T) {
	s := newSlotStore(32)
	mustRegisterCredential(t, s, "cred-1", 16)
	mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "enroll", ExpectedVersion: 0, DeclaredLength: 3, Compressed: true, Payload: []byte("abc")})
	if _, err := s.Write(impl.SlotWrite{CredentialID: "cred-1", Source: "sync", ExpectedVersion: 1, DeclaredLength: 3, Compressed: false, Payload: []byte("xyz")}); !errors.Is(err, impl.ErrCompressionConflict) {
		t.Fatalf("marker flip error = %v, want ErrCompressionConflict", err)
	}
	record, ok := s.Inspect("cred-1")
	if !ok || record.Version != 1 || !record.Compressed {
		t.Fatalf("slot after conflict = %+v/%v, want version 1 compressed", record, ok)
	}
	data, err := s.Read("cred-1", 1, 3)
	if err != nil || string(data) != "abc" {
		t.Fatalf("Read after conflict = %q/%v, want abc", data, err)
	}
}

func TestReadRequiresMatchingVersion(t *testing.T) {
	s := newSlotStore(32)
	mustRegisterCredential(t, s, "cred-1", 16)
	mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "enroll", ExpectedVersion: 0, DeclaredLength: 3, Payload: []byte("abc")})
	if _, err := s.Read("cred-1", 0, 3); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("read version zero error = %v, want ErrVersionMismatch", err)
	}
	if _, err := s.Read("cred-1", 2, 3); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("read future version error = %v, want ErrVersionMismatch", err)
	}
	data, err := s.Read("cred-1", 1, 3)
	if err != nil || string(data) != "abc" {
		t.Fatalf("Read matching version = %q/%v, want abc", data, err)
	}
}

func TestReadReturnsRequestedPrefixCopy(t *testing.T) {
	s := newSlotStore(32)
	mustRegisterCredential(t, s, "cred-1", 16)
	mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "enroll", ExpectedVersion: 0, DeclaredLength: 8, Payload: []byte("abcdefgh")})
	data, err := s.Read("cred-1", 1, 4)
	if err != nil || string(data) != "abcd" {
		t.Fatalf("Read prefix = %q/%v, want abcd", data, err)
	}
	data[0] = 'z'
	again, err := s.Read("cred-1", 1, 4)
	if err != nil || string(again) != "abcd" {
		t.Fatalf("Read after mutating result = %q/%v, want abcd", again, err)
	}
}

func TestDeleteCredential(t *testing.T) {
	s := newSlotStore(16)
	mustRegisterCredential(t, s, "cred-1", 8)
	mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "enroll", ExpectedVersion: 0, DeclaredLength: 2, Payload: []byte("ab")})
	if err := s.DeleteCredential("cred-1"); err != nil {
		t.Fatalf("DeleteCredential failed: %v", err)
	}
	if err := s.DeleteCredential("cred-1"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("second delete error = %v, want ErrCredentialNotFound", err)
	}
	if stats := s.Stats(); stats.Credentials != 0 {
		t.Fatalf("credential count after delete = %d, want 0", stats.Credentials)
	}
}

func TestRemainingQuotaTracksStoredBytes(t *testing.T) {
	s := newSlotStore(32)
	mustRegisterCredential(t, s, "cred-1", 10)
	mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "enroll", ExpectedVersion: 0, DeclaredLength: 4, Payload: []byte("abcd")})
	remaining, err := s.RemainingQuota("cred-1")
	if err != nil || remaining != 6 {
		t.Fatalf("remaining after first write = %d/%v, want 6/nil", remaining, err)
	}
	mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "sync", ExpectedVersion: 1, DeclaredLength: 4, Payload: []byte("wxyz")})
	remaining, err = s.RemainingQuota("cred-1")
	if err != nil || remaining != 6 {
		t.Fatalf("remaining after replacement = %d/%v, want 6/nil", remaining, err)
	}
	if _, err := s.Write(impl.SlotWrite{CredentialID: "cred-1", Source: "sync", ExpectedVersion: 2, DeclaredLength: 7, Payload: []byte("1234567")}); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("over budget write error = %v, want ErrQuotaExceeded", err)
	}
	remaining, err = s.RemainingQuota("cred-1")
	if err != nil || remaining != 6 {
		t.Fatalf("remaining after rejection = %d/%v, want 6/nil", remaining, err)
	}
}

func TestConcurrentWritesToDistinctCredentials(t *testing.T) {
	const workers = 8
	s := newSlotStore(8)
	for i := 0; i < workers; i++ {
		mustRegisterCredential(t, s, fmt.Sprintf("cred-%d", i), 4)
	}
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.Write(impl.SlotWrite{
				CredentialID:    fmt.Sprintf("cred-%d", i),
				Source:          "sync",
				ExpectedVersion: 0,
				DeclaredLength:  1,
				Payload:         []byte("x"),
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent distinct write error = %v, want nil", err)
		}
	}
	stats := s.Stats()
	if stats.Credentials != workers || stats.Slots != workers || stats.StoredBytes != workers {
		t.Fatalf("stats after concurrent writes = %+v, want %d credentials, slots and bytes", stats, workers)
	}
}

func TestSnapshotRestoreKeepsSlotsAndVersions(t *testing.T) {
	s := newSlotStore(32)
	mustRegisterCredential(t, s, "cred-1", 16)
	mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "enroll", ExpectedVersion: 0, DeclaredLength: 6, Compressed: true, Payload: []byte("abcdef")})
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSlotStore(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if cfg := restored.Config(); cfg.DefaultQuota != 32 {
		t.Fatalf("restored default quota = %d, want 32", cfg.DefaultQuota)
	}
	record, ok := restored.Inspect("cred-1")
	if !ok || record.Version != 1 || record.Length != 6 || !record.Compressed || record.Source != "enroll" {
		t.Fatalf("restored record = %+v/%v, want version 1 compressed six bytes", record, ok)
	}
	got, err := restored.Read("cred-1", 1, 6)
	if err != nil || string(got) != "abcdef" {
		t.Fatalf("restored Read = %q/%v, want abcdef", got, err)
	}
	next := mustSlotWrite(t, restored, impl.SlotWrite{CredentialID: "cred-1", Source: "sync", ExpectedVersion: 1, DeclaredLength: 3, Compressed: true, Payload: []byte("xyz")})
	if next.Version != 2 {
		t.Fatalf("version after restore = %d, want 2", next.Version)
	}
}

func TestRestoreRejectsBadPayload(t *testing.T) {
	s := newSlotStore(32)
	mustRegisterCredential(t, s, "cred-1", 16)
	mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "enroll", ExpectedVersion: 0, DeclaredLength: 3, Payload: []byte("abc")})
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("not-a-slot-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	record, ok := s.Inspect("cred-1")
	if !ok || record.Version != 1 || record.Length != 3 {
		t.Fatalf("slot after bad restore = %+v/%v, want version 1 length 3", record, ok)
	}
	next := mustSlotWrite(t, s, impl.SlotWrite{CredentialID: "cred-1", Source: "sync", ExpectedVersion: 1, DeclaredLength: 2, Payload: []byte("zz")})
	if next.Version != 2 {
		t.Fatalf("version after bad restore = %d, want 2", next.Version)
	}
}

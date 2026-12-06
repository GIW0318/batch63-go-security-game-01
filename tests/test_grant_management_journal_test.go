package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-auth-15"
)

func newJournal(maxDetails int) *impl.GrantManagementJournal {
	return impl.NewGrantManagementJournal(impl.GrantJournalConfig{MaxDetails: maxDetails})
}

func sampleScope() impl.GrantScope {
	return impl.GrantScope{ResourcePrefix: "team/app", Actions: []string{"read", "write"}}
}

func detailA() impl.GrantDetail {
	return impl.GrantDetail{DetailID: "d-a", Resource: "team/app", Action: "read"}
}

func detailB() impl.GrantDetail {
	return impl.GrantDetail{DetailID: "d-b", Resource: "team/app/reports", Action: "read"}
}

func detailC() impl.GrantDetail {
	return impl.GrantDetail{DetailID: "d-c", Resource: "team/app", Action: "write"}
}

func createGrant(t *testing.T, j *impl.GrantManagementJournal, grantID string, details []impl.GrantDetail) impl.GrantRecord {
	t.Helper()
	record, err := j.CreateGrant(grantID, sampleScope(), details)
	if err != nil {
		t.Fatalf("CreateGrant(%q) failed: %v", grantID, err)
	}
	return record
}

func hasDetail(details []impl.GrantDetail, detailID string) bool {
	for _, detail := range details {
		if detail.DetailID == detailID {
			return true
		}
	}
	return false
}

func TestCreateGrantValidatesFields(t *testing.T) {
	j := newJournal(8)
	if _, err := j.CreateGrant("", sampleScope(), nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank grant id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := j.CreateGrant("g1", impl.GrantScope{ResourcePrefix: "", Actions: []string{"read"}}, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank resource prefix error = %v, want ErrInvalidRequest", err)
	}
	if _, err := j.CreateGrant("g1", impl.GrantScope{ResourcePrefix: "team/app"}, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty action set error = %v, want ErrInvalidRequest", err)
	}
	badDetails := []struct {
		name   string
		detail impl.GrantDetail
	}{
		{"blank detail id", impl.GrantDetail{Resource: "team/app", Action: "read"}},
		{"blank resource", impl.GrantDetail{DetailID: "d-a", Action: "read"}},
		{"blank action", impl.GrantDetail{DetailID: "d-a", Resource: "team/app"}},
	}
	for _, tc := range badDetails {
		if _, err := j.CreateGrant("g1", sampleScope(), []impl.GrantDetail{tc.detail}); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("%s error = %v, want ErrInvalidRequest", tc.name, err)
		}
	}
	if _, err := j.CreateGrant("g1", sampleScope(), []impl.GrantDetail{detailA(), detailA()}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate detail ids error = %v, want ErrInvalidRequest", err)
	}
	record := createGrant(t, j, "g1", []impl.GrantDetail{detailA()})
	if record.Version != 1 || len(record.Details) != 1 || record.Revoked {
		t.Fatalf("created grant = %+v, want version 1 with one detail", record)
	}
	if _, err := j.CreateGrant("g1", sampleScope(), nil); !errors.Is(err, impl.ErrGrantExists) {
		t.Fatalf("duplicate grant error = %v, want ErrGrantExists", err)
	}
}

func TestCreateGrantRejectsOutOfScopeDetails(t *testing.T) {
	j := newJournal(8)
	outOfScope := []impl.GrantDetail{
		{DetailID: "d-x", Resource: "team/other", Action: "read"},
		{DetailID: "d-y", Resource: "team/application", Action: "read"},
		{DetailID: "d-z", Resource: "team/app", Action: "admin"},
	}
	for _, detail := range outOfScope {
		if _, err := j.CreateGrant("g1", sampleScope(), []impl.GrantDetail{detail}); !errors.Is(err, impl.ErrScopeViolation) {
			t.Fatalf("detail %+v error = %v, want ErrScopeViolation", detail, err)
		}
	}
	if _, ok := j.Lookup("g1"); ok {
		t.Fatal("a rejected creation left a grant behind")
	}
}

func TestCreateGrantEnforcesDetailBudget(t *testing.T) {
	j := newJournal(2)
	if _, err := j.CreateGrant("g1", sampleScope(), []impl.GrantDetail{detailA(), detailB(), detailC()}); !errors.Is(err, impl.ErrDetailBudget) {
		t.Fatalf("over budget creation error = %v, want ErrDetailBudget", err)
	}
	if _, ok := j.Lookup("g1"); ok {
		t.Fatal("a rejected creation left a grant behind")
	}
	record := createGrant(t, j, "g2", []impl.GrantDetail{detailA(), detailB()})
	if len(record.Details) != 2 {
		t.Fatalf("detail count = %d, want 2", len(record.Details))
	}
}

func TestLookupReturnsGrantCopy(t *testing.T) {
	j := newJournal(8)
	createGrant(t, j, "g1", []impl.GrantDetail{detailA()})
	record, ok := j.Lookup("g1")
	if !ok || record.GrantID != "g1" || record.Version != 1 {
		t.Fatalf("Lookup = %+v/%v, want g1 at version 1", record, ok)
	}
	record.Details[0].DetailID = "hacked"
	again, _ := j.Lookup("g1")
	if again.Details[0].DetailID != "d-a" {
		t.Fatalf("Lookup shared its detail slice: %+v", again.Details)
	}
	if _, ok := j.Lookup("g-missing"); ok {
		t.Fatal("Lookup found an unknown grant")
	}
}

func TestMergeAppendsNewDetails(t *testing.T) {
	j := newJournal(8)
	createGrant(t, j, "g1", []impl.GrantDetail{detailA()})
	record, err := j.Apply(impl.ManageRequest{GrantID: "g1", BaseVersion: 1, Action: impl.ActionMerge, Details: []impl.GrantDetail{detailB()}})
	if err != nil {
		t.Fatalf("Apply merge failed: %v", err)
	}
	if record.Version != 2 || len(record.Details) != 2 {
		t.Fatalf("record after merge = %+v, want version 2 with two details", record)
	}
	if !hasDetail(record.Details, "d-a") || !hasDetail(record.Details, "d-b") {
		t.Fatalf("details after merge = %+v, want d-a and d-b", record.Details)
	}
	stats := j.Stats()
	if stats.Accepted != 1 || stats.Rejected != 0 || stats.Merges != 1 || stats.Replaces != 0 {
		t.Fatalf("stats = %+v, want one accepted merge", stats)
	}
}

func TestMergeRejectsDuplicateDetail(t *testing.T) {
	j := newJournal(8)
	createGrant(t, j, "g1", []impl.GrantDetail{detailA()})
	if _, err := j.Apply(impl.ManageRequest{GrantID: "g1", BaseVersion: 1, Action: impl.ActionMerge, Details: []impl.GrantDetail{detailA()}}); !errors.Is(err, impl.ErrDetailExists) {
		t.Fatalf("duplicate detail error = %v, want ErrDetailExists", err)
	}
	record, _ := j.Lookup("g1")
	if record.Version != 1 || len(record.Details) != 1 {
		t.Fatalf("record after rejected merge = %+v, want the original detail set", record)
	}
	if stats := j.Stats(); stats.Rejected != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
	history := j.History("g1")
	if len(history) != 1 || history[0].Accepted {
		t.Fatalf("history = %+v, want one rejected attempt", history)
	}
}

func TestMergeRejectsOutOfScopeDetail(t *testing.T) {
	j := newJournal(8)
	createGrant(t, j, "g1", []impl.GrantDetail{detailA()})
	outOfScope := impl.GrantDetail{DetailID: "d-x", Resource: "team/other", Action: "read"}
	if _, err := j.Apply(impl.ManageRequest{GrantID: "g1", BaseVersion: 1, Action: impl.ActionMerge, Details: []impl.GrantDetail{outOfScope}}); !errors.Is(err, impl.ErrScopeViolation) {
		t.Fatalf("out of scope merge error = %v, want ErrScopeViolation", err)
	}
	record, _ := j.Lookup("g1")
	if record.Version != 1 || len(record.Details) != 1 || hasDetail(record.Details, "d-x") {
		t.Fatalf("record after out of scope merge = %+v, want no change", record)
	}
}

func TestReplaceAdvancesVersion(t *testing.T) {
	j := newJournal(8)
	createGrant(t, j, "g1", []impl.GrantDetail{detailA(), detailB()})
	record, err := j.Apply(impl.ManageRequest{GrantID: "g1", BaseVersion: 1, Action: impl.ActionReplace, Details: []impl.GrantDetail{detailA(), detailC()}})
	if err != nil {
		t.Fatalf("Apply replace failed: %v", err)
	}
	if record.Version != 2 {
		t.Fatalf("version after replace = %d, want 2", record.Version)
	}
	if !hasDetail(record.Details, "d-a") || !hasDetail(record.Details, "d-c") {
		t.Fatalf("details after replace = %+v, want d-a and d-c", record.Details)
	}
	if stats := j.Stats(); stats.Replaces != 1 || stats.Accepted != 1 {
		t.Fatalf("stats = %+v, want one accepted replace", stats)
	}
}

func TestVersionConflictRejectsStaleRequest(t *testing.T) {
	j := newJournal(8)
	createGrant(t, j, "g1", []impl.GrantDetail{detailA()})
	for _, baseVersion := range []int{0, 5} {
		if _, err := j.Apply(impl.ManageRequest{GrantID: "g1", BaseVersion: baseVersion, Action: impl.ActionMerge, Details: []impl.GrantDetail{detailB()}}); !errors.Is(err, impl.ErrVersionConflict) {
			t.Fatalf("base version %d error = %v, want ErrVersionConflict", baseVersion, err)
		}
	}
	record, _ := j.Lookup("g1")
	if record.Version != 1 || len(record.Details) != 1 {
		t.Fatalf("record after conflicts = %+v, want the original version", record)
	}
	if stats := j.Stats(); stats.Rejected != 2 {
		t.Fatalf("rejected count = %d, want 2", stats.Rejected)
	}
}

func TestApplyRejectsUnknownGrantAndAction(t *testing.T) {
	j := newJournal(8)
	if _, err := j.Apply(impl.ManageRequest{GrantID: "g-missing", BaseVersion: 1, Action: impl.ActionMerge, Details: []impl.GrantDetail{detailA()}}); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("unknown grant error = %v, want ErrGrantNotFound", err)
	}
	createGrant(t, j, "g1", []impl.GrantDetail{detailA()})
	if _, err := j.Apply(impl.ManageRequest{GrantID: "g1", BaseVersion: 1, Action: "append", Details: []impl.GrantDetail{detailB()}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown action error = %v, want ErrInvalidRequest", err)
	}
	if _, err := j.Apply(impl.ManageRequest{GrantID: "", BaseVersion: 1, Action: impl.ActionMerge, Details: []impl.GrantDetail{detailB()}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank grant id error = %v, want ErrInvalidRequest", err)
	}
}

func TestRevokeAdvancesVersionAndRejectsRepeat(t *testing.T) {
	j := newJournal(8)
	createGrant(t, j, "g1", []impl.GrantDetail{detailA()})
	record, err := j.Revoke("g1", 1)
	if err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if record.Version != 2 || !record.Revoked {
		t.Fatalf("record after revoke = %+v, want version 2 and revoked", record)
	}
	if _, err := j.Revoke("g1", 2); !errors.Is(err, impl.ErrGrantRevoked) {
		t.Fatalf("repeated revoke error = %v, want ErrGrantRevoked", err)
	}
	if _, err := j.Revoke("g-missing", 1); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("unknown revoke error = %v, want ErrGrantNotFound", err)
	}
	if stats := j.Stats(); stats.Revoked != 1 {
		t.Fatalf("revoked count = %d, want 1", stats.Revoked)
	}
}

func TestHistoryRecordsAttempts(t *testing.T) {
	j := newJournal(8)
	createGrant(t, j, "g1", []impl.GrantDetail{detailA()})
	if _, err := j.Apply(impl.ManageRequest{GrantID: "g1", BaseVersion: 1, Action: impl.ActionMerge, Details: []impl.GrantDetail{detailB()}}); err != nil {
		t.Fatalf("accepted merge failed: %v", err)
	}
	if _, err := j.Apply(impl.ManageRequest{GrantID: "g1", BaseVersion: 2, Action: impl.ActionMerge, Details: []impl.GrantDetail{detailA()}}); !errors.Is(err, impl.ErrDetailExists) {
		t.Fatalf("duplicate merge error = %v, want ErrDetailExists", err)
	}
	history := j.History("g1")
	if len(history) != 2 {
		t.Fatalf("history length = %d, want 2", len(history))
	}
	if history[0].Action != impl.ActionMerge || !history[0].Accepted || history[0].FromVersion != 1 || history[0].ToVersion != 2 {
		t.Fatalf("first history entry = %+v, want an accepted merge 1->2", history[0])
	}
	if len(history[0].DetailIDs) != 1 || history[0].DetailIDs[0] != "d-b" {
		t.Fatalf("first history details = %v, want d-b", history[0].DetailIDs)
	}
	if history[1].Accepted || history[1].FromVersion != 2 || history[1].ToVersion != 2 {
		t.Fatalf("second history entry = %+v, want a rejected attempt at version 2", history[1])
	}
	if got := j.History("g-missing"); len(got) != 0 {
		t.Fatalf("history of an unknown grant = %+v, want empty", got)
	}
}

func TestSnapshotRestorePreservesJournal(t *testing.T) {
	j := newJournal(8)
	createGrant(t, j, "g1", []impl.GrantDetail{detailA()})
	if _, err := j.Apply(impl.ManageRequest{GrantID: "g1", BaseVersion: 1, Action: impl.ActionMerge, Details: []impl.GrantDetail{detailB()}}); err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	if _, err := j.Revoke("g1", 2); err != nil {
		t.Fatalf("revoke failed: %v", err)
	}
	before := j.Stats()
	data, err := j.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newJournal(8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != j.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), j.Config())
	}
	record, ok := restored.Lookup("g1")
	if !ok || record.Version != 3 || !record.Revoked || len(record.Details) != 2 {
		t.Fatalf("restored record = %+v/%v, want version 3 revoked with two details", record, ok)
	}
	if stats := restored.Stats(); stats != before {
		t.Fatalf("restored stats = %+v, want %+v", stats, before)
	}
	if history := restored.History("g1"); len(history) != 2 {
		t.Fatalf("restored history length = %d, want 2", len(history))
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	j := newJournal(8)
	createGrant(t, j, "g1", []impl.GrantDetail{detailA()})
	before := j.Stats()
	if err := j.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := j.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := j.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if record, ok := j.Lookup("g1"); !ok || record.Version != 1 {
		t.Fatalf("record after bad restore = %+v/%v, want the original grant", record, ok)
	}
}

func TestConcurrentMergesKeepVersionConsistent(t *testing.T) {
	j := newJournal(8)
	createGrant(t, j, "g1", []impl.GrantDetail{detailA()})

	requests := []impl.GrantDetail{detailB(), detailC()}
	var wg sync.WaitGroup
	errs := make(chan error, len(requests))
	for _, detail := range requests {
		wg.Add(1)
		go func(detail impl.GrantDetail) {
			defer wg.Done()
			_, err := j.Apply(impl.ManageRequest{GrantID: "g1", BaseVersion: 1, Action: impl.ActionMerge, Details: []impl.GrantDetail{detail}})
			errs <- err
		}(detail)
	}
	wg.Wait()
	close(errs)

	accepted := 0
	conflicts := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrVersionConflict):
			conflicts++
		default:
			t.Fatalf("concurrent merge error = %v, want nil or ErrVersionConflict", err)
		}
	}
	if accepted < 1 || accepted+conflicts != len(requests) {
		t.Fatalf("outcomes = %d accepted and %d conflicts, want at least one acceptance", accepted, conflicts)
	}
	record, _ := j.Lookup("g1")
	if record.Version != 1+accepted {
		t.Fatalf("version = %d, want %d after %d accepted merges", record.Version, 1+accepted, accepted)
	}
	if len(record.Details) != 1+accepted {
		t.Fatalf("detail count = %d, want %d", len(record.Details), 1+accepted)
	}
	if stats := j.Stats(); stats.Accepted != accepted || stats.Rejected != conflicts {
		t.Fatalf("stats = %+v, want %d accepted and %d rejected", stats, accepted, conflicts)
	}
}

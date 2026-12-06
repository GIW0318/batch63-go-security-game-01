package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-net-09"
)

var leaseClock = time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)

func newPrefixLease(cfg impl.Dhcpv6Config) *impl.Dhcpv6PrefixLease {
	d := impl.NewDhcpv6PrefixLease(cfg)
	d.SetNow(leaseClock)
	return d
}

func mustAllowLength(t *testing.T, d *impl.Dhcpv6PrefixLease, length int) {
	t.Helper()
	if err := d.AllowPrefixLength(length); err != nil {
		t.Fatalf("AllowPrefixLength(%d) failed: %v", length, err)
	}
}

func mustAddPrefix(t *testing.T, d *impl.Dhcpv6PrefixLease, prefix string, length int) {
	t.Helper()
	if err := d.AddPrefix(prefix, length); err != nil {
		t.Fatalf("AddPrefix(%q, %d) failed: %v", prefix, length, err)
	}
}

func mustRequestPrefix(t *testing.T, d *impl.Dhcpv6PrefixLease, requesterID string, length, preferred, valid int) impl.PrefixLease {
	t.Helper()
	lease, err := d.RequestPrefix(requesterID, length, preferred, valid)
	if err != nil {
		t.Fatalf("RequestPrefix(%q, %d, %d, %d) failed: %v", requesterID, length, preferred, valid, err)
	}
	return lease
}

func TestPrefixAndLengthRegistrationValidate(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	if err := d.AllowPrefixLength(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero length error = %v, want ErrInvalidRequest", err)
	}
	if err := d.AllowPrefixLength(129); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("oversized length error = %v, want ErrInvalidRequest", err)
	}
	mustAllowLength(t, d, 48)
	mustAllowLength(t, d, 48)
	if err := d.AddPrefix("", 48); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank prefix error = %v, want ErrInvalidRequest", err)
	}
	if err := d.AddPrefix("2001:db8:10::/48", 56); !errors.Is(err, impl.ErrLengthNotAllowed) {
		t.Fatalf("unregistered length error = %v, want ErrLengthNotAllowed", err)
	}
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	if err := d.AddPrefix("2001:db8:10::/48", 48); !errors.Is(err, impl.ErrPrefixExists) {
		t.Fatalf("duplicate prefix error = %v, want ErrPrefixExists", err)
	}
	stats := d.Stats()
	if stats.Prefixes != 1 || stats.FreePrefixes != 1 || stats.ActiveLeases != 0 {
		t.Fatalf("stats = %+v, want one free prefix and no leases", stats)
	}
}

func TestRequestRequiresRegisteredLength(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	if _, err := d.RequestPrefix("req-1", 56, 600, 1800); !errors.Is(err, impl.ErrLengthNotAllowed) {
		t.Fatalf("unregistered length request error = %v, want ErrLengthNotAllowed", err)
	}
	if stats := d.Stats(); stats.ActiveLeases != 0 || stats.FreePrefixes != 1 {
		t.Fatalf("stats after rejected request = %+v, want the prefix still free", stats)
	}
}

func TestRequestValidatesLifetimes(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	if _, err := d.RequestPrefix("req-1", 48, 0, 1800); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero preferred error = %v, want ErrInvalidRequest", err)
	}
	if _, err := d.RequestPrefix("req-1", 48, 600, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative valid error = %v, want ErrInvalidRequest", err)
	}
	if _, err := d.RequestPrefix("req-1", 48, 600, 599); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("valid below preferred error = %v, want ErrInvalidRequest", err)
	}
	lease := mustRequestPrefix(t, d, "req-1", 48, 600, 600)
	if lease.Preferred != 600 || lease.Valid != 600 {
		t.Fatalf("equal lifetimes lease = %+v, want preferred and valid both 600", lease)
	}
}

func TestRequestPrefixCreatesLease(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	mustAddPrefix(t, d, "2001:db8:20::/48", 48)
	lease := mustRequestPrefix(t, d, "req-1", 48, 600, 1800)
	if lease.RequesterID != "req-1" || lease.DelegationID == "" {
		t.Fatalf("lease identity = %+v, want requester and a delegation identifier", lease)
	}
	if lease.Prefix != "2001:db8:10::/48" || lease.Length != 48 {
		t.Fatalf("lease prefix = %q/%d, want the first registered prefix", lease.Prefix, lease.Length)
	}
	if lease.Preferred != 600 || lease.Valid != 1800 {
		t.Fatalf("lease lifetimes = %d/%d, want 600/1800", lease.Preferred, lease.Valid)
	}
	if !lease.GrantedAt.Equal(leaseClock) || !lease.UpdatedAt.Equal(leaseClock) {
		t.Fatalf("lease times = %v/%v, want %v", lease.GrantedAt, lease.UpdatedAt, leaseClock)
	}
	lookup, ok := d.LookupLease(lease.DelegationID)
	if !ok || lookup.Prefix != lease.Prefix || lookup.Valid != 1800 {
		t.Fatalf("LookupLease = %+v/%v, want %+v", lookup, ok, lease)
	}
	stats := d.Stats()
	if stats.Prefixes != 2 || stats.FreePrefixes != 1 || stats.ActiveLeases != 1 {
		t.Fatalf("stats = %+v, want two prefixes, one free and one active", stats)
	}
}

func TestPrefixExhaustion(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	mustAddPrefix(t, d, "2001:db8:20::/48", 48)
	mustRequestPrefix(t, d, "req-1", 48, 600, 1800)
	mustRequestPrefix(t, d, "req-2", 48, 600, 1800)
	if _, err := d.RequestPrefix("req-3", 48, 600, 1800); !errors.Is(err, impl.ErrPrefixExhausted) {
		t.Fatalf("exhausted request error = %v, want ErrPrefixExhausted", err)
	}
	if stats := d.Stats(); stats.ActiveLeases != 2 || stats.FreePrefixes != 0 {
		t.Fatalf("stats = %+v, want two active leases and no free prefix", stats)
	}
}

func TestRenewRequiresMatchingRequesterAndDelegation(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	lease := mustRequestPrefix(t, d, "req-1", 48, 600, 1800)
	if _, err := d.RenewLease("req-2", lease.DelegationID, 48, 600, 1800); !errors.Is(err, impl.ErrLeaseMismatch) {
		t.Fatalf("foreign requester renewal error = %v, want ErrLeaseMismatch", err)
	}
	if _, err := d.RenewLease("req-1", "delegation-ghost", 48, 600, 1800); !errors.Is(err, impl.ErrLeaseNotFound) {
		t.Fatalf("unknown delegation renewal error = %v, want ErrLeaseNotFound", err)
	}
	if _, err := d.RenewLease("", lease.DelegationID, 48, 600, 1800); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank requester renewal error = %v, want ErrInvalidRequest", err)
	}
	if _, err := d.RenewLease("req-1", "", 48, 600, 1800); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank delegation renewal error = %v, want ErrInvalidRequest", err)
	}
}

func TestRenewUpdatesLifetimes(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	lease := mustRequestPrefix(t, d, "req-1", 48, 600, 1800)
	later := leaseClock.Add(2 * time.Hour)
	d.SetNow(later)
	updated, err := d.RenewLease("req-1", lease.DelegationID, 48, 900, 2700)
	if err != nil {
		t.Fatalf("RenewLease failed: %v", err)
	}
	if updated.Preferred != 900 || updated.Valid != 2700 {
		t.Fatalf("renewed lifetimes = %d/%d, want 900/2700", updated.Preferred, updated.Valid)
	}
	if !updated.GrantedAt.Equal(leaseClock) || !updated.UpdatedAt.Equal(later) {
		t.Fatalf("renewed times = %v/%v, want %v/%v", updated.GrantedAt, updated.UpdatedAt, leaseClock, later)
	}
	lookup, ok := d.LookupLease(lease.DelegationID)
	if !ok || lookup.Preferred != 900 || lookup.Valid != 2700 {
		t.Fatalf("LookupLease after renewal = %+v/%v, want updated lifetimes", lookup, ok)
	}
}

func TestRenewRejectsShorterValid(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	lease := mustRequestPrefix(t, d, "req-1", 48, 600, 1800)
	if _, err := d.RenewLease("req-1", lease.DelegationID, 48, 1200, 900); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("short valid renewal error = %v, want ErrInvalidRequest", err)
	}
	lookup, ok := d.LookupLease(lease.DelegationID)
	if !ok || lookup.Preferred != 600 || lookup.Valid != 1800 {
		t.Fatalf("lease after rejected renewal = %+v/%v, want original lifetimes", lookup, ok)
	}
}

func TestRenewLengthChangeRequiresRedelegation(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAllowLength(t, d, 56)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	lease := mustRequestPrefix(t, d, "req-1", 48, 600, 1800)
	if _, err := d.RenewLease("req-1", lease.DelegationID, 56, 600, 1800); !errors.Is(err, impl.ErrRedelegationRequired) {
		t.Fatalf("length change renewal error = %v, want ErrRedelegationRequired", err)
	}
	lookup, ok := d.LookupLease(lease.DelegationID)
	if !ok || lookup.Length != 48 {
		t.Fatalf("lease after length change = %+v/%v, want length 48", lookup, ok)
	}
}

func TestReleaseLease(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	lease := mustRequestPrefix(t, d, "req-1", 48, 600, 1800)
	if err := d.ReleaseLease("req-2", lease.DelegationID); !errors.Is(err, impl.ErrLeaseMismatch) {
		t.Fatalf("foreign requester release error = %v, want ErrLeaseMismatch", err)
	}
	if _, ok := d.LookupLease(lease.DelegationID); !ok {
		t.Fatal("rejected release removed the lease")
	}
	if err := d.ReleaseLease("req-1", lease.DelegationID); err != nil {
		t.Fatalf("ReleaseLease failed: %v", err)
	}
	if _, ok := d.LookupLease(lease.DelegationID); ok {
		t.Fatal("released lease is still visible")
	}
	if err := d.ReleaseLease("req-1", lease.DelegationID); !errors.Is(err, impl.ErrLeaseNotFound) {
		t.Fatalf("second release error = %v, want ErrLeaseNotFound", err)
	}
	stats := d.Stats()
	if stats.ActiveLeases != 0 || stats.ReleasedLeases != 1 || stats.FreePrefixes != 1 {
		t.Fatalf("stats after release = %+v, want no active lease and one free prefix", stats)
	}
}

func TestLeaseExpiry(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	lease := mustRequestPrefix(t, d, "req-1", 48, 600, 1800)
	d.SetNow(leaseClock.Add(1800 * time.Second))
	if _, ok := d.LookupLease(lease.DelegationID); ok {
		t.Fatal("expired lease is still visible")
	}
	if _, err := d.RenewLease("req-1", lease.DelegationID, 48, 600, 1800); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("expired renewal error = %v, want ErrLeaseExpired", err)
	}
	if err := d.ReleaseLease("req-1", lease.DelegationID); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("expired release error = %v, want ErrLeaseExpired", err)
	}
	stats := d.Stats()
	if stats.ActiveLeases != 0 || stats.ExpiredLeases != 1 {
		t.Fatalf("stats after expiry = %+v, want one expired lease", stats)
	}
}

func TestLeaseBudgetPerRequester(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{MaxLeasesPerRequester: 1})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	mustAddPrefix(t, d, "2001:db8:20::/48", 48)
	mustRequestPrefix(t, d, "req-1", 48, 600, 1800)
	if _, err := d.RequestPrefix("req-1", 48, 600, 1800); !errors.Is(err, impl.ErrLeaseBudget) {
		t.Fatalf("budget request error = %v, want ErrLeaseBudget", err)
	}
	mustRequestPrefix(t, d, "req-2", 48, 600, 1800)
	if stats := d.Stats(); stats.ActiveLeases != 2 {
		t.Fatalf("active leases = %d, want 2", stats.ActiveLeases)
	}
}

func TestConcurrentRequestPrefixesAreDistinct(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)

	const workers = 8
	for i := 0; i < workers; i++ {
		mustAddPrefix(t, d, fmt.Sprintf("2001:db8:%x0::/48", i+1), 48)
	}

	var wg sync.WaitGroup
	leases := make(chan impl.PrefixLease, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		requesterID := fmt.Sprintf("req-%d", i)
		wg.Add(1)
		go func(requester string) {
			defer wg.Done()
			lease, err := d.RequestPrefix(requester, 48, 600, 1800)
			leases <- lease
			errs <- err
		}(requesterID)
	}
	wg.Wait()
	close(leases)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent request error = %v, want nil", err)
		}
	}
	seen := make(map[string]bool, workers)
	for lease := range leases {
		if lease.Prefix == "" {
			t.Fatal("concurrent request returned an empty prefix")
		}
		if seen[lease.Prefix] {
			t.Fatalf("prefix %q was delegated twice", lease.Prefix)
		}
		seen[lease.Prefix] = true
	}
	if len(seen) != workers {
		t.Fatalf("distinct prefixes = %d, want %d", len(seen), workers)
	}
	if stats := d.Stats(); stats.ActiveLeases != workers || stats.FreePrefixes != 0 {
		t.Fatalf("stats = %+v, want %d active leases and no free prefix", stats, workers)
	}
}

func TestSnapshotRestorePreservesLeases(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	mustAddPrefix(t, d, "2001:db8:20::/48", 48)
	first := mustRequestPrefix(t, d, "req-1", 48, 600, 1800)
	second := mustRequestPrefix(t, d, "req-2", 48, 600, 1800)
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewDhcpv6PrefixLease(impl.Dhcpv6Config{})
	restored.SetNow(leaseClock.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	d.SetNow(leaseClock.Add(time.Minute))
	if restored.Stats() != d.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), d.Stats())
	}
	lookup, ok := restored.LookupLease(first.DelegationID)
	if !ok || lookup.Prefix != first.Prefix || lookup.Valid != 1800 {
		t.Fatalf("restored first lease = %+v/%v, want %+v", lookup, ok, first)
	}
	if _, ok := restored.LookupLease(second.DelegationID); !ok {
		t.Fatalf("restored second lease %q is missing", second.DelegationID)
	}
	if _, err := restored.RenewLease("req-1", first.DelegationID, 48, 900, 2700); err != nil {
		t.Fatalf("renewal after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	d := newPrefixLease(impl.Dhcpv6Config{})
	mustAllowLength(t, d, 48)
	mustAddPrefix(t, d, "2001:db8:10::/48", 48)
	lease := mustRequestPrefix(t, d, "req-1", 48, 600, 1800)
	before := d.Stats()
	if err := d.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := d.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	lookup, ok := d.LookupLease(lease.DelegationID)
	if !ok || lookup.Prefix != lease.Prefix {
		t.Fatalf("lease after bad restore = %+v/%v, want %+v", lookup, ok, lease)
	}
	if after := d.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}

package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors returned while registering prefixes and while delegating, renewing
// or releasing a prefix.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrLengthNotAllowed     = errors.New("prefix length not allowed")
	ErrPrefixExists         = errors.New("prefix already registered")
	ErrPrefixExhausted      = errors.New("no free prefix of the requested length")
	ErrLeaseNotFound        = errors.New("prefix lease not found")
	ErrLeaseMismatch        = errors.New("requester or delegation identifier mismatch")
	ErrLeaseExpired         = errors.New("prefix lease expired")
	ErrLeaseBudget          = errors.New("prefix lease budget exhausted")
	ErrRedelegationRequired = errors.New("prefix length change needs a new delegation")
	ErrBadSnapshot          = errors.New("malformed prefix lease snapshot")
)

// Dhcpv6Config carries the per requester bound and the reclaim cooldown. A
// non-positive lease bound means no bound.
type Dhcpv6Config struct {
	MaxLeasesPerRequester int
	CooldownSeconds       int
}

// PrefixLease is one delegated prefix together with its lifetimes.
type PrefixLease struct {
	RequesterID  string
	DelegationID string
	Prefix       string
	Length       int
	Preferred    int
	Valid        int
	GrantedAt    time.Time
	UpdatedAt    time.Time
}

// LeaseStats reports the current prefix delegation occupancy.
type LeaseStats struct {
	Prefixes       int
	FreePrefixes   int
	ActiveLeases   int
	ExpiredLeases  int
	ReleasedLeases int
}

// Dhcpv6PrefixLease owns the prefix set, the allowed length set and the
// delegated leases.
type Dhcpv6PrefixLease struct {
	cfg Dhcpv6Config
	now time.Time
	mu  sync.Mutex
}

// NewDhcpv6PrefixLease builds an empty delegation table with the given
// policy.
func NewDhcpv6PrefixLease(cfg Dhcpv6Config) *Dhcpv6PrefixLease {
	return &Dhcpv6PrefixLease{cfg: cfg}
}

// Config returns the policy the table was built with.
func (d *Dhcpv6PrefixLease) Config() Dhcpv6Config {
	return d.cfg
}

// SetNow moves the logical clock used for grant, renewal and expiry.
func (d *Dhcpv6PrefixLease) SetNow(now time.Time) {
	d.now = now
}

// AllowPrefixLength adds one length to the allowed length set.
func (d *Dhcpv6PrefixLease) AllowPrefixLength(length int) error {
	return errNotImplemented
}

// AddPrefix registers one available prefix with its length.
func (d *Dhcpv6PrefixLease) AddPrefix(prefix string, length int) error {
	return errNotImplemented
}

// RequestPrefix delegates the first free prefix of the requested length.
func (d *Dhcpv6PrefixLease) RequestPrefix(requesterID string, length, preferred, valid int) (PrefixLease, error) {
	return PrefixLease{}, errNotImplemented
}

// RenewLease renews one existing delegation for the same requester.
func (d *Dhcpv6PrefixLease) RenewLease(requesterID, delegationID string, length, preferred, valid int) (PrefixLease, error) {
	return PrefixLease{}, errNotImplemented
}

// ReleaseLease releases one delegation of one requester.
func (d *Dhcpv6PrefixLease) ReleaseLease(requesterID, delegationID string) error {
	return errNotImplemented
}

// LookupLease returns the active lease of one delegation identifier.
func (d *Dhcpv6PrefixLease) LookupLease(delegationID string) (PrefixLease, bool) {
	return PrefixLease{}, false
}

// Stats reports prefixes, free prefixes, active, expired and released
// leases.
func (d *Dhcpv6PrefixLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Snapshot exports prefixes, lengths, leases and their lifetimes.
func (d *Dhcpv6PrefixLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole delegation table from a snapshot.
func (d *Dhcpv6PrefixLease) Restore(data []byte) error {
	return errNotImplemented
}

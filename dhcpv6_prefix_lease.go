package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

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

type prefixEntry struct {
	Prefix string `json:"prefix"`
	Length int    `json:"length"`
}

type leaseSnapshot struct {
	Lengths    []int                `json:"lengths"`
	Prefixes   []prefixEntry        `json:"prefixes"`
	Leases     []PrefixLease        `json:"leases"`
	Cooldowns  map[string]time.Time `json:"cooldowns,omitempty"`
	ExpiredIDs []string             `json:"expiredDelegations,omitempty"`
	Sequence   uint64               `json:"sequence"`
	Expired    int                  `json:"expired"`
	Released   int                  `json:"released"`
}

// Dhcpv6PrefixLease owns the prefix set, the allowed length set and the
// delegated leases.
type Dhcpv6PrefixLease struct {
	cfg Dhcpv6Config
	now time.Time
	mu  sync.Mutex

	lengths       map[int]bool
	prefixes      []prefixEntry
	prefixIndex   map[string]int
	leases        map[string]*PrefixLease
	prefixLease   map[string]string
	cooldowns     map[string]time.Time
	expiredIDs    map[string]bool
	sequence      uint64
	expiredCount  int
	releasedCount int
}

// NewDhcpv6PrefixLease builds an empty delegation table with the given
// policy.
func NewDhcpv6PrefixLease(cfg Dhcpv6Config) *Dhcpv6PrefixLease {
	return &Dhcpv6PrefixLease{
		cfg:         cfg,
		lengths:     make(map[int]bool),
		prefixIndex: make(map[string]int),
		leases:      make(map[string]*PrefixLease),
		prefixLease: make(map[string]string),
		cooldowns:   make(map[string]time.Time),
		expiredIDs:  make(map[string]bool),
	}
}

// Config returns the policy the table was built with.
func (d *Dhcpv6PrefixLease) Config() Dhcpv6Config {
	return d.cfg
}

// SetNow moves the logical clock used for grant, renewal and expiry.
func (d *Dhcpv6PrefixLease) SetNow(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.now = now
}

// AllowPrefixLength adds one length to the allowed length set.
func (d *Dhcpv6PrefixLease) AllowPrefixLength(length int) error {
	if length < 1 || length > 128 {
		return ErrInvalidRequest
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lengths[length] = true
	return nil
}

// AddPrefix registers one available prefix with its length.
func (d *Dhcpv6PrefixLease) AddPrefix(prefix string, length int) error {
	if prefix == "" {
		return ErrInvalidRequest
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.lengths[length] {
		return ErrLengthNotAllowed
	}
	if _, ok := d.prefixIndex[prefix]; ok {
		return ErrPrefixExists
	}
	d.prefixIndex[prefix] = len(d.prefixes)
	d.prefixes = append(d.prefixes, prefixEntry{Prefix: prefix, Length: length})
	return nil
}

func validLifetimes(preferred, valid int) bool {
	return preferred > 0 && valid >= preferred
}

// reclaimLocked removes one expired lease and puts its prefix into cooldown.
func (d *Dhcpv6PrefixLease) reclaimLocked(lease *PrefixLease) {
	delete(d.leases, lease.DelegationID)
	delete(d.prefixLease, lease.Prefix)
	cooldownEnd := lease.UpdatedAt.Add(time.Duration(lease.Valid) * time.Second).
		Add(time.Duration(d.cfg.CooldownSeconds) * time.Second)
	d.cooldowns[lease.Prefix] = cooldownEnd
	d.expiredIDs[lease.DelegationID] = true
	d.expiredCount++
}

// expiredLocked reports whether the lease has expired at the current clock.
func (d *Dhcpv6PrefixLease) expiredLocked(lease *PrefixLease) bool {
	deadline := lease.UpdatedAt.Add(time.Duration(lease.Valid) * time.Second)
	return !d.now.Before(deadline)
}

// inCooldownLocked reports whether the prefix is still cooling down.
func (d *Dhcpv6PrefixLease) inCooldownLocked(prefix string) bool {
	end, ok := d.cooldowns[prefix]
	if !ok {
		return false
	}
	if !d.now.Before(end) {
		delete(d.cooldowns, prefix)
		return false
	}
	return true
}

// RequestPrefix delegates the first free prefix of the requested length.
func (d *Dhcpv6PrefixLease) RequestPrefix(requesterID string, length, preferred, valid int) (PrefixLease, error) {
	if requesterID == "" {
		return PrefixLease{}, ErrInvalidRequest
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.lengths[length] {
		return PrefixLease{}, ErrLengthNotAllowed
	}
	if !validLifetimes(preferred, valid) {
		return PrefixLease{}, ErrInvalidRequest
	}
	if d.cfg.MaxLeasesPerRequester > 0 {
		active := 0
		for _, lease := range d.leases {
			if lease.RequesterID == requesterID && !d.expiredLocked(lease) {
				active++
			}
		}
		if active >= d.cfg.MaxLeasesPerRequester {
			return PrefixLease{}, ErrLeaseBudget
		}
	}
	chosen := ""
	for _, entry := range d.prefixes {
		if entry.Length != length {
			continue
		}
		if delegationID, ok := d.prefixLease[entry.Prefix]; ok {
			if lease, live := d.leases[delegationID]; live {
				if !d.expiredLocked(lease) {
					continue
				}
				d.reclaimLocked(lease)
			}
		}
		if d.inCooldownLocked(entry.Prefix) {
			continue
		}
		chosen = entry.Prefix
		break
	}
	if chosen == "" {
		return PrefixLease{}, ErrPrefixExhausted
	}
	d.sequence++
	lease := &PrefixLease{
		RequesterID:  requesterID,
		DelegationID: fmt.Sprintf("delegation-%d", d.sequence),
		Prefix:       chosen,
		Length:       length,
		Preferred:    preferred,
		Valid:        valid,
		GrantedAt:    d.now,
		UpdatedAt:    d.now,
	}
	d.leases[lease.DelegationID] = lease
	d.prefixLease[chosen] = lease.DelegationID
	return *lease, nil
}

// RenewLease renews one existing delegation for the same requester.
func (d *Dhcpv6PrefixLease) RenewLease(requesterID, delegationID string, length, preferred, valid int) (PrefixLease, error) {
	if requesterID == "" || delegationID == "" {
		return PrefixLease{}, ErrInvalidRequest
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	lease, ok := d.leases[delegationID]
	if !ok {
		if d.expiredIDs[delegationID] {
			return PrefixLease{}, ErrLeaseExpired
		}
		return PrefixLease{}, ErrLeaseNotFound
	}
	if lease.RequesterID != requesterID {
		return PrefixLease{}, ErrLeaseMismatch
	}
	if !validLifetimes(preferred, valid) {
		return PrefixLease{}, ErrInvalidRequest
	}
	if lease.Length != length {
		return PrefixLease{}, ErrRedelegationRequired
	}
	lease.Preferred = preferred
	lease.Valid = valid
	lease.UpdatedAt = d.now
	return *lease, nil
}

// ReleaseLease releases one delegation of one requester.
func (d *Dhcpv6PrefixLease) ReleaseLease(requesterID, delegationID string) error {
	if requesterID == "" || delegationID == "" {
		return ErrInvalidRequest
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	lease, ok := d.leases[delegationID]
	if !ok {
		if d.expiredIDs[delegationID] {
			return ErrLeaseExpired
		}
		return ErrLeaseNotFound
	}
	if d.expiredLocked(lease) {
		d.reclaimLocked(lease)
		return ErrLeaseExpired
	}
	if lease.RequesterID != requesterID {
		return ErrLeaseMismatch
	}
	delete(d.leases, delegationID)
	delete(d.prefixLease, lease.Prefix)
	d.releasedCount++
	return nil
}

// LookupLease returns the active lease of one delegation identifier.
func (d *Dhcpv6PrefixLease) LookupLease(delegationID string) (PrefixLease, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	lease, ok := d.leases[delegationID]
	if !ok {
		return PrefixLease{}, false
	}
	if d.expiredLocked(lease) {
		d.reclaimLocked(lease)
		return PrefixLease{}, false
	}
	return *lease, true
}

// Stats reports prefixes, free prefixes, active, expired and released
// leases.
func (d *Dhcpv6PrefixLease) Stats() LeaseStats {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, lease := range d.leases {
		if d.expiredLocked(lease) {
			d.reclaimLocked(lease)
		}
	}
	stats := LeaseStats{
		Prefixes:       len(d.prefixes),
		ActiveLeases:   len(d.leases),
		ExpiredLeases:  d.expiredCount,
		ReleasedLeases: d.releasedCount,
	}
	for _, entry := range d.prefixes {
		if _, ok := d.prefixLease[entry.Prefix]; ok {
			continue
		}
		if d.inCooldownLocked(entry.Prefix) {
			continue
		}
		stats.FreePrefixes++
	}
	return stats
}

// Snapshot exports prefixes, lengths, leases and their lifetimes.
func (d *Dhcpv6PrefixLease) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	lengths := make([]int, 0, len(d.lengths))
	for length := range d.lengths {
		lengths = append(lengths, length)
	}
	sort.Ints(lengths)
	prefixes := make([]prefixEntry, len(d.prefixes))
	copy(prefixes, d.prefixes)
	leases := make([]PrefixLease, 0, len(d.leases))
	for _, lease := range d.leases {
		leases = append(leases, *lease)
	}
	sort.Slice(leases, func(i, j int) bool { return leases[i].DelegationID < leases[j].DelegationID })
	cooldowns := make(map[string]time.Time, len(d.cooldowns))
	for prefix, end := range d.cooldowns {
		cooldowns[prefix] = end
	}
	expiredIDs := make([]string, 0, len(d.expiredIDs))
	for delegationID := range d.expiredIDs {
		expiredIDs = append(expiredIDs, delegationID)
	}
	sort.Strings(expiredIDs)
	snap := leaseSnapshot{
		Lengths:    lengths,
		Prefixes:   prefixes,
		Leases:     leases,
		Sequence:   d.sequence,
		Expired:    d.expiredCount,
		Released:   d.releasedCount,
		ExpiredIDs: expiredIDs,
	}
	if len(cooldowns) > 0 {
		snap.Cooldowns = cooldowns
	}
	return json.Marshal(snap)
}

// Restore replaces the whole delegation table from a snapshot.
func (d *Dhcpv6PrefixLease) Restore(data []byte) error {
	var snap leaseSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	lengths := make(map[int]bool, len(snap.Lengths))
	for _, length := range snap.Lengths {
		if length < 1 || length > 128 {
			return ErrBadSnapshot
		}
		lengths[length] = true
	}
	prefixIndex := make(map[string]int, len(snap.Prefixes))
	for i, entry := range snap.Prefixes {
		if entry.Prefix == "" || !lengths[entry.Length] {
			return ErrBadSnapshot
		}
		if _, dup := prefixIndex[entry.Prefix]; dup {
			return ErrBadSnapshot
		}
		prefixIndex[entry.Prefix] = i
	}
	leases := make(map[string]*PrefixLease, len(snap.Leases))
	prefixLease := make(map[string]string, len(snap.Leases))
	for i := range snap.Leases {
		lease := snap.Leases[i]
		if lease.RequesterID == "" || lease.DelegationID == "" {
			return ErrBadSnapshot
		}
		if _, ok := prefixIndex[lease.Prefix]; !ok {
			return ErrBadSnapshot
		}
		if _, dup := leases[lease.DelegationID]; dup {
			return ErrBadSnapshot
		}
		if _, dup := prefixLease[lease.Prefix]; dup {
			return ErrBadSnapshot
		}
		copy := lease
		leases[lease.DelegationID] = &copy
		prefixLease[lease.Prefix] = lease.DelegationID
	}
	cooldowns := make(map[string]time.Time, len(snap.Cooldowns))
	for prefix, end := range snap.Cooldowns {
		if _, ok := prefixIndex[prefix]; !ok {
			return ErrBadSnapshot
		}
		cooldowns[prefix] = end
	}
	expiredIDs := make(map[string]bool, len(snap.ExpiredIDs))
	for _, delegationID := range snap.ExpiredIDs {
		if delegationID == "" {
			return ErrBadSnapshot
		}
		expiredIDs[delegationID] = true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lengths = lengths
	d.prefixes = append([]prefixEntry(nil), snap.Prefixes...)
	d.prefixIndex = prefixIndex
	d.leases = leases
	d.prefixLease = prefixLease
	d.cooldowns = cooldowns
	d.expiredIDs = expiredIDs
	d.sequence = snap.Sequence
	d.expiredCount = snap.Expired
	d.releasedCount = snap.Released
	return nil
}

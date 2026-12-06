package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while normalizing partition keys and while storing, reading
// and retiring partitioned session cookies.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrPartitionRequired = errors.New("both top-level and embedded site are required")
	ErrPartitionBudget   = errors.New("partition budget exhausted")
	ErrCookieBudget      = errors.New("cookie budget exhausted")
	ErrPartitionNotFound = errors.New("partition not found")
	ErrCookieNotFound    = errors.New("cookie not found")
	ErrBadSnapshot       = errors.New("malformed partitioned cookie snapshot")
)

// PartitionKey identifies one storage partition by the top-level site and the
// embedded site that are both involved in the request.
type PartitionKey struct {
	TopLevelSite string
	EmbeddedSite string
}

// PartitionedCookie is one stored session cookie together with the partition
// it belongs to and the write generation it was created in.
type PartitionedCookie struct {
	Name        string
	Partition   PartitionKey
	ValueDigest string
	Generation  int
	WrittenAt   time.Time
}

// JarConfig carries the bounds of the jar. A non-positive value means no
// bound.
type JarConfig struct {
	MaxCookiesPerPartition int
	MaxPartitions          int
}

// JarStats reports the current jar occupancy and rejected writes.
type JarStats struct {
	Partitions     int
	Cookies        int
	RejectedWrites int
}

// PartitionedCookieJar stores session cookies under a partition key built from
// the top-level site and the embedded site.
type PartitionedCookieJar struct {
	cfg JarConfig
	now time.Time
	mu  sync.Mutex
}

// NewPartitionedCookieJar builds an empty jar with the given bounds.
func NewPartitionedCookieJar(cfg JarConfig) *PartitionedCookieJar {
	return &PartitionedCookieJar{cfg: cfg}
}

// Config returns the bounds the jar was built with.
func (j *PartitionedCookieJar) Config() JarConfig {
	return j.cfg
}

// SetNow moves the module clock used for write timestamps.
func (j *PartitionedCookieJar) SetNow(now time.Time) {
	j.now = now
}

// NormalizePartition lowercases scheme and host, drops default ports and
// returns the partition key. Both sites must be present.
func (j *PartitionedCookieJar) NormalizePartition(topLevelSite, embeddedSite string) (PartitionKey, error) {
	return PartitionKey{}, errNotImplemented
}

// Write stores or overwrites one cookie inside one partition.
func (j *PartitionedCookieJar) Write(partition PartitionKey, name, value string) (PartitionedCookie, error) {
	return PartitionedCookie{}, errNotImplemented
}

// Read returns the cookie stored under the exact partition key.
func (j *PartitionedCookieJar) Read(partition PartitionKey, name string) (PartitionedCookie, bool) {
	return PartitionedCookie{}, false
}

// Delete removes one cookie from one partition.
func (j *PartitionedCookieJar) Delete(partition PartitionKey, name string) error {
	return errNotImplemented
}

// DeletePartition removes every cookie of one partition.
func (j *PartitionedCookieJar) DeletePartition(partition PartitionKey) error {
	return errNotImplemented
}

// RotateGeneration advances the write generation of one partition and retires
// every cookie written in the previous generation.
func (j *PartitionedCookieJar) RotateGeneration(partition PartitionKey) (int, error) {
	return 0, errNotImplemented
}

// Stats reports partitions, readable cookies and rejected writes.
func (j *PartitionedCookieJar) Stats() JarStats {
	return JarStats{}
}

// Snapshot exports partitions, cookies and write generations.
func (j *PartitionedCookieJar) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole jar state from a snapshot.
func (j *PartitionedCookieJar) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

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

type cookieRecord struct {
	digest     string
	generation int
	writtenAt  time.Time
}

type partitionState struct {
	key        PartitionKey
	generation int
	cookies    map[string]cookieRecord
}

// PartitionedCookieJar stores session cookies under a partition key built from
// the top-level site and the embedded site.
type PartitionedCookieJar struct {
	cfg            JarConfig
	now            time.Time
	mu             sync.Mutex
	partitions     map[PartitionKey]*partitionState
	rejectedWrites int
}

// NewPartitionedCookieJar builds an empty jar with the given bounds.
func NewPartitionedCookieJar(cfg JarConfig) *PartitionedCookieJar {
	return &PartitionedCookieJar{
		cfg:        cfg,
		partitions: make(map[PartitionKey]*partitionState),
	}
}

// Config returns the bounds the jar was built with.
func (j *PartitionedCookieJar) Config() JarConfig {
	return j.cfg
}

// SetNow moves the module clock used for write timestamps.
func (j *PartitionedCookieJar) SetNow(now time.Time) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.now = now
}

// NormalizePartition lowercases scheme and host, drops default ports and
// returns the partition key. Both sites must be present.
func (j *PartitionedCookieJar) NormalizePartition(topLevelSite, embeddedSite string) (PartitionKey, error) {
	top, err := normalizeSite(topLevelSite)
	if err != nil {
		return PartitionKey{}, err
	}
	embedded, err := normalizeSite(embeddedSite)
	if err != nil {
		return PartitionKey{}, err
	}
	return PartitionKey{TopLevelSite: top, EmbeddedSite: embedded}, nil
}

// Write stores or overwrites one cookie inside one partition.
func (j *PartitionedCookieJar) Write(partition PartitionKey, name, value string) (PartitionedCookie, error) {
	if !validCookieName(name) || value == "" {
		return PartitionedCookie{}, ErrInvalidRequest
	}
	key, err := j.NormalizePartition(partition.TopLevelSite, partition.EmbeddedSite)
	if err != nil {
		return PartitionedCookie{}, err
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	state, exists := j.partitions[key]
	if !exists {
		if j.cfg.MaxPartitions > 0 && len(j.partitions) >= j.cfg.MaxPartitions {
			j.rejectedWrites++
			return PartitionedCookie{}, ErrPartitionBudget
		}
	} else if _, ok := state.cookies[name]; !ok {
		if j.cfg.MaxCookiesPerPartition > 0 && len(state.cookies) >= j.cfg.MaxCookiesPerPartition {
			j.rejectedWrites++
			return PartitionedCookie{}, ErrCookieBudget
		}
	}

	if !exists {
		state = &partitionState{
			key:        key,
			generation: 1,
			cookies:    make(map[string]cookieRecord),
		}
		j.partitions[key] = state
	}

	digest := valueDigest(key, value)
	if existing, ok := state.cookies[name]; ok {
		existing.digest = digest
		state.cookies[name] = existing
		return PartitionedCookie{
			Name:        name,
			Partition:   key,
			ValueDigest: existing.digest,
			Generation:  existing.generation,
			WrittenAt:   existing.writtenAt,
		}, nil
	}

	record := cookieRecord{
		digest:     digest,
		generation: state.generation,
		writtenAt:  j.now,
	}
	state.cookies[name] = record
	return PartitionedCookie{
		Name:        name,
		Partition:   key,
		ValueDigest: record.digest,
		Generation:  record.generation,
		WrittenAt:   record.writtenAt,
	}, nil
}

// Read returns the cookie stored under the exact partition key.
func (j *PartitionedCookieJar) Read(partition PartitionKey, name string) (PartitionedCookie, bool) {
	key, err := j.NormalizePartition(partition.TopLevelSite, partition.EmbeddedSite)
	if err != nil {
		return PartitionedCookie{}, false
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	state, ok := j.partitions[key]
	if !ok {
		return PartitionedCookie{}, false
	}
	record, ok := state.cookies[name]
	if !ok || record.generation != state.generation {
		return PartitionedCookie{}, false
	}
	return PartitionedCookie{
		Name:        name,
		Partition:   key,
		ValueDigest: record.digest,
		Generation:  record.generation,
		WrittenAt:   record.writtenAt,
	}, true
}

// Delete removes one cookie from one partition.
func (j *PartitionedCookieJar) Delete(partition PartitionKey, name string) error {
	key, err := j.NormalizePartition(partition.TopLevelSite, partition.EmbeddedSite)
	if err != nil {
		return err
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	state, ok := j.partitions[key]
	if !ok {
		return ErrCookieNotFound
	}
	if _, ok := state.cookies[name]; !ok {
		return ErrCookieNotFound
	}
	delete(state.cookies, name)
	return nil
}

// DeletePartition removes every cookie of one partition.
func (j *PartitionedCookieJar) DeletePartition(partition PartitionKey) error {
	key, err := j.NormalizePartition(partition.TopLevelSite, partition.EmbeddedSite)
	if err != nil {
		return err
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	if _, ok := j.partitions[key]; !ok {
		return ErrPartitionNotFound
	}
	delete(j.partitions, key)
	return nil
}

// RotateGeneration advances the write generation of one partition and retires
// every cookie written in the previous generation.
func (j *PartitionedCookieJar) RotateGeneration(partition PartitionKey) (int, error) {
	key, err := j.NormalizePartition(partition.TopLevelSite, partition.EmbeddedSite)
	if err != nil {
		return 0, err
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	state, ok := j.partitions[key]
	if !ok {
		return 0, ErrPartitionNotFound
	}
	state.generation++
	state.cookies = make(map[string]cookieRecord)
	return state.generation, nil
}

// Stats reports partitions, readable cookies and rejected writes.
func (j *PartitionedCookieJar) Stats() JarStats {
	j.mu.Lock()
	defer j.mu.Unlock()

	stats := JarStats{
		Partitions:     len(j.partitions),
		RejectedWrites: j.rejectedWrites,
	}
	for _, state := range j.partitions {
		for _, record := range state.cookies {
			if record.generation == state.generation {
				stats.Cookies++
			}
		}
	}
	return stats
}

const snapshotVersion = 1

type jarSnapshot struct {
	Version        int                 `json:"version"`
	Partitions     []partitionSnapshot `json:"partitions"`
	RejectedWrites int                 `json:"rejected_writes,omitempty"`
}

type partitionSnapshot struct {
	TopLevelSite string           `json:"top_level_site"`
	EmbeddedSite string           `json:"embedded_site"`
	Generation   int              `json:"generation"`
	Cookies      []cookieSnapshot `json:"cookies"`
}

type cookieSnapshot struct {
	Name        string    `json:"name"`
	ValueDigest string    `json:"value_digest"`
	Generation  int       `json:"generation"`
	WrittenAt   time.Time `json:"written_at"`
}

// Snapshot exports partitions, cookies and write generations.
func (j *PartitionedCookieJar) Snapshot() ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	keys := make([]PartitionKey, 0, len(j.partitions))
	for key := range j.partitions {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].TopLevelSite != keys[b].TopLevelSite {
			return keys[a].TopLevelSite < keys[b].TopLevelSite
		}
		return keys[a].EmbeddedSite < keys[b].EmbeddedSite
	})

	snapshot := jarSnapshot{
		Version:        snapshotVersion,
		Partitions:     make([]partitionSnapshot, 0, len(keys)),
		RejectedWrites: j.rejectedWrites,
	}
	for _, key := range keys {
		state := j.partitions[key]
		names := make([]string, 0, len(state.cookies))
		for name := range state.cookies {
			names = append(names, name)
		}
		sort.Strings(names)

		cookies := make([]cookieSnapshot, 0, len(names))
		for _, name := range names {
			record := state.cookies[name]
			cookies = append(cookies, cookieSnapshot{
				Name:        name,
				ValueDigest: record.digest,
				Generation:  record.generation,
				WrittenAt:   record.writtenAt,
			})
		}
		snapshot.Partitions = append(snapshot.Partitions, partitionSnapshot{
			TopLevelSite: key.TopLevelSite,
			EmbeddedSite: key.EmbeddedSite,
			Generation:   state.generation,
			Cookies:      cookies,
		})
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole jar state from a snapshot.
func (j *PartitionedCookieJar) Restore(data []byte) error {
	state, rejectedWrites, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	j.partitions = state
	j.rejectedWrites = rejectedWrites
	return nil
}

func normalizeSite(raw string) (string, error) {
	site := strings.TrimSpace(raw)
	if site == "" {
		return "", ErrPartitionRequired
	}
	if site == "null" {
		return site, nil
	}

	parsed, err := url.Parse(site)
	if err != nil || parsed.Scheme == "" {
		return "", ErrPartitionRequired
	}
	scheme := strings.ToLower(parsed.Scheme)
	if parsed.Host == "" {
		if parsed.Opaque != "" && !isHierarchicalScheme(scheme) {
			return scheme + ":" + parsed.Opaque, nil
		}
		return "", ErrPartitionRequired
	}

	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", ErrPartitionRequired
	}
	port := parsed.Port()
	if port != "" && !isDefaultPort(scheme, port) {
		return scheme + "://" + net.JoinHostPort(host, port), nil
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host, nil
}

func isHierarchicalScheme(scheme string) bool {
	switch scheme {
	case "http", "https":
		return true
	default:
		return false
	}
}

func isDefaultPort(scheme, port string) bool {
	number, err := strconv.Atoi(port)
	if err != nil {
		return false
	}
	return (scheme == "https" && number == 443) || (scheme == "http" && number == 80)
}

func validCookieName(name string) bool {
	return name != "" && !strings.ContainsFunc(name, unicode.IsSpace)
}

func valueDigest(partition PartitionKey, value string) string {
	hash := sha256.New()
	writeHashString(hash, partition.TopLevelSite)
	writeHashString(hash, partition.EmbeddedSite)
	writeHashString(hash, value)
	return hex.EncodeToString(hash.Sum(nil))
}

func writeHashString(writer io.Writer, value string) {
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(value)))
	_, _ = writer.Write(size[:])
	_, _ = io.WriteString(writer, value)
}

func decodeSnapshot(data []byte) (map[PartitionKey]*partitionState, int, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, 0, ErrBadSnapshot
	}

	var snapshot jarSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, 0, ErrBadSnapshot
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return nil, 0, ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.RejectedWrites < 0 {
		return nil, 0, ErrBadSnapshot
	}

	partitions := make(map[PartitionKey]*partitionState, len(snapshot.Partitions))
	for _, partition := range snapshot.Partitions {
		if partition.Generation < 1 {
			return nil, 0, ErrBadSnapshot
		}
		top, err := normalizeSite(partition.TopLevelSite)
		if err != nil {
			return nil, 0, ErrBadSnapshot
		}
		embedded, err := normalizeSite(partition.EmbeddedSite)
		if err != nil {
			return nil, 0, ErrBadSnapshot
		}
		if top != partition.TopLevelSite || embedded != partition.EmbeddedSite {
			return nil, 0, ErrBadSnapshot
		}
		key := PartitionKey{TopLevelSite: top, EmbeddedSite: embedded}
		if _, exists := partitions[key]; exists {
			return nil, 0, ErrBadSnapshot
		}

		state := &partitionState{
			key:        key,
			generation: partition.Generation,
			cookies:    make(map[string]cookieRecord, len(partition.Cookies)),
		}
		for _, cookie := range partition.Cookies {
			if !validCookieName(cookie.Name) || cookie.ValueDigest == "" ||
				cookie.Generation < 1 || cookie.Generation > partition.Generation {
				return nil, 0, ErrBadSnapshot
			}
			if _, exists := state.cookies[cookie.Name]; exists {
				return nil, 0, ErrBadSnapshot
			}
			state.cookies[cookie.Name] = cookieRecord{
				digest:     cookie.ValueDigest,
				generation: cookie.Generation,
				writtenAt:  cookie.WrittenAt,
			}
		}
		partitions[key] = state
	}
	return partitions, snapshot.RejectedWrites, nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("trailing JSON value")
		}
		return err
	}
	return nil
}

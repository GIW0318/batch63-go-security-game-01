package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while opening connections, verifying address notices and
// admitting subflows.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrConnectionExists   = errors.New("connection already exists")
	ErrConnectionNotFound = errors.New("connection not found")
	ErrConnectionClosed   = errors.New("connection closed")
	ErrAuthFailed         = errors.New("address notice authentication failed")
	ErrStaleGeneration    = errors.New("stale notice generation")
	ErrAddressConflict    = errors.New("address identifier conflict")
	ErrNoticeNotFound     = errors.New("address notice not found")
	ErrNoticeExpired      = errors.New("address notice expired")
	ErrSubflowExists      = errors.New("subflow already exists for address identifier")
	ErrSubflowNotFound    = errors.New("subflow not found")
	ErrSubflowLimit       = errors.New("subflow limit reached")
	ErrNoticeLimit        = errors.New("notice limit reached")
	ErrSubflowActive      = errors.New("subflow still active")
	ErrNotOwner           = errors.New("caller does not own the address notice")
	ErrBadSnapshot        = errors.New("malformed snapshot")
)

// NoticeState is the lifecycle state of one address notice.
type NoticeState int

const (
	NoticePending NoticeState = iota
	NoticeValid
	NoticeConflict
	NoticeExpired
)

// NoticeMaterial carries every field covered by an address notice signature.
type NoticeMaterial struct {
	ConnectionID string
	AddressID    string
	Address      string
	Port         int
	Token        string
	Generation   int
}

// NoticeSigner produces and checks the authentication code of an address
// notice.
type NoticeSigner interface {
	Sign(m NoticeMaterial) string
	Verify(m NoticeMaterial, code string) bool
}

// GuardConfig carries the per-connection limits and the notice signer.
// Non-positive limits mean no bound.
type GuardConfig struct {
	MaxNoticesPerConnection   int
	MaxSubflowsPerConnection  int
	MaxConflictsPerConnection int
	NoticeTTL                 time.Duration
	Signer                    NoticeSigner
}

// NoticeRequest is one address announcement submitted by a peer.
type NoticeRequest struct {
	AddressID  string
	Address    string
	Port       int
	Generation int
}

// AddressNotice is one accepted announcement.
type AddressNotice struct {
	AddressID  string
	Address    string
	Port       int
	Generation int
	State      NoticeState
	ExpiresAt  time.Time
}

// SubflowInfo describes one subflow bound to an address identifier.
type SubflowInfo struct {
	SubflowID string
	AddressID string
	Address   string
	Port      int
}

// ConflictRecord records one rejected announcement that collided with an
// occupied address identifier.
type ConflictRecord struct {
	AddressID  string
	Address    string
	Port       int
	Generation int
}

// GuardStats reports the current occupancy of the guard.
type GuardStats struct {
	Connections  int
	ValidNotices int
	Conflicts    int
	Subflows     int
}

const snapshotVersion = 1

type guardConnection struct {
	id        string
	token     string
	tokenGen  int
	closed    bool
	notices   map[string]*AddressNotice
	subflows  map[string]*SubflowInfo
	addrBound map[string]string
	conflicts []ConflictRecord
}

type guardSnapshot struct {
	Version     int                 `json:"version"`
	Connections []guardConnSnapshot `json:"connections"`
}

type guardConnSnapshot struct {
	ID        string           `json:"id"`
	Token     string           `json:"token"`
	TokenGen  int              `json:"token_gen"`
	Closed    bool             `json:"closed"`
	Notices   []AddressNotice  `json:"notices"`
	Subflows  []SubflowInfo    `json:"subflows"`
	Conflicts []ConflictRecord `json:"conflicts"`
}

// MptcpAddressNoticeGuard owns connection tokens, verified address notices,
// address identifier ownership and admitted subflows.
type MptcpAddressNoticeGuard struct {
	cfg   GuardConfig
	now   time.Time
	mu    sync.Mutex
	conns map[string]*guardConnection
}

// NewMptcpAddressNoticeGuard builds an empty guard with the given limits and
// signer.
func NewMptcpAddressNoticeGuard(cfg GuardConfig) *MptcpAddressNoticeGuard {
	return &MptcpAddressNoticeGuard{
		cfg:   cfg,
		now:   time.Now(),
		conns: make(map[string]*guardConnection),
	}
}

// Config returns the limits and signer the guard was built with.
func (g *MptcpAddressNoticeGuard) Config() GuardConfig {
	return g.cfg
}

// SetNow moves the module clock used for notice expiry.
func (g *MptcpAddressNoticeGuard) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// OpenConnection registers one connection and its initial token.
func (g *MptcpAddressNoticeGuard) OpenConnection(connID, token string) error {
	if isBlank(connID) || isBlank(token) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.conns[connID]; exists {
		return ErrConnectionExists
	}
	g.conns[connID] = &guardConnection{
		id:        connID,
		token:     token,
		tokenGen:  1,
		notices:   make(map[string]*AddressNotice),
		subflows:  make(map[string]*SubflowInfo),
		addrBound: make(map[string]string),
	}
	return nil
}

// RotateToken replaces the connection token and returns the new token
// generation.
func (g *MptcpAddressNoticeGuard) RotateToken(connID, newToken string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	if conn == nil {
		return 0, ErrConnectionNotFound
	}
	if conn.closed {
		return 0, ErrConnectionClosed
	}
	if isBlank(newToken) {
		return 0, ErrInvalidRequest
	}

	conn.token = newToken
	conn.tokenGen++
	return conn.tokenGen, nil
}

// Announce verifies one address notice and records it when it is admissible.
func (g *MptcpAddressNoticeGuard) Announce(connID string, req NoticeRequest, authCode string) (NoticeState, error) {
	if !validNoticeRequest(req) {
		return NoticePending, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	if conn == nil {
		return NoticePending, ErrConnectionNotFound
	}
	if conn.closed {
		return NoticePending, ErrConnectionClosed
	}

	material := NoticeMaterial{
		ConnectionID: connID,
		AddressID:    req.AddressID,
		Address:      req.Address,
		Port:         req.Port,
		Token:        conn.token,
		Generation:   req.Generation,
	}
	if g.cfg.Signer == nil || !g.cfg.Signer.Verify(material, authCode) {
		return NoticePending, ErrAuthFailed
	}

	now := g.currentTime()
	existing := conn.notices[req.AddressID]
	if existing != nil && noticeIsLive(existing, now) {
		if existing.Address != req.Address || existing.Port != req.Port {
			conn.addConflict(ConflictRecord{
				AddressID:  req.AddressID,
				Address:    req.Address,
				Port:       req.Port,
				Generation: req.Generation,
			}, g.cfg.MaxConflictsPerConnection)
			return NoticeConflict, ErrAddressConflict
		}

		switch {
		case req.Generation == existing.Generation:
			return NoticeValid, nil
		case req.Generation < existing.Generation:
			return NoticePending, ErrStaleGeneration
		default:
			existing.Address = req.Address
			existing.Port = req.Port
			existing.Generation = req.Generation
			existing.State = NoticeValid
			existing.ExpiresAt = g.expiryAt(now)
			return NoticeValid, nil
		}
	}

	if g.cfg.MaxNoticesPerConnection > 0 && conn.liveNoticeCount(now) >= g.cfg.MaxNoticesPerConnection {
		return NoticePending, ErrNoticeLimit
	}

	conn.notices[req.AddressID] = &AddressNotice{
		AddressID:  req.AddressID,
		Address:    req.Address,
		Port:       req.Port,
		Generation: req.Generation,
		State:      NoticeValid,
		ExpiresAt:  g.expiryAt(now),
	}
	return NoticeValid, nil
}

// OpenSubflow admits one subflow for an address identifier with an active
// notice.
func (g *MptcpAddressNoticeGuard) OpenSubflow(connID, subflowID, addressID string) (SubflowInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	if conn == nil {
		return SubflowInfo{}, ErrConnectionNotFound
	}
	if conn.closed {
		return SubflowInfo{}, ErrConnectionClosed
	}

	if existing, ok := conn.subflows[subflowID]; ok {
		return *existing, nil
	}

	notice := conn.notices[addressID]
	if notice == nil {
		return SubflowInfo{}, ErrNoticeNotFound
	}
	if !noticeIsLive(notice, g.currentTime()) {
		return SubflowInfo{}, ErrNoticeExpired
	}

	if boundSubflowID, bound := conn.addrBound[addressID]; bound && boundSubflowID != subflowID {
		return SubflowInfo{}, ErrSubflowExists
	}

	if g.cfg.MaxSubflowsPerConnection > 0 && len(conn.subflows) >= g.cfg.MaxSubflowsPerConnection {
		return SubflowInfo{}, ErrSubflowLimit
	}

	info := &SubflowInfo{
		SubflowID: subflowID,
		AddressID: addressID,
		Address:   notice.Address,
		Port:      notice.Port,
	}
	conn.subflows[subflowID] = info
	conn.addrBound[addressID] = subflowID
	return *info, nil
}

// RemoveAddress revokes the notice of one address identifier.
func (g *MptcpAddressNoticeGuard) RemoveAddress(connID, addressID, token string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	if conn == nil {
		return ErrConnectionNotFound
	}
	if conn.closed {
		return ErrConnectionClosed
	}
	if token != conn.token {
		return ErrNotOwner
	}
	if _, ok := conn.notices[addressID]; !ok {
		return ErrNoticeNotFound
	}
	if _, active := conn.addrBound[addressID]; active {
		return ErrSubflowActive
	}

	delete(conn.notices, addressID)
	return nil
}

// CloseSubflow closes one subflow without removing its address notice.
func (g *MptcpAddressNoticeGuard) CloseSubflow(connID, subflowID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	if conn == nil {
		return ErrConnectionNotFound
	}
	if conn.closed {
		return ErrConnectionClosed
	}

	subflow, ok := conn.subflows[subflowID]
	if !ok {
		return ErrSubflowNotFound
	}

	delete(conn.subflows, subflowID)
	if conn.addrBound[subflow.AddressID] == subflowID {
		delete(conn.addrBound, subflow.AddressID)
	}
	return nil
}

// CloseConnection closes a connection and clears its notices and subflows.
func (g *MptcpAddressNoticeGuard) CloseConnection(connID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	if conn == nil {
		return ErrConnectionNotFound
	}
	if conn.closed {
		return nil
	}

	conn.closed = true
	conn.notices = make(map[string]*AddressNotice)
	conn.subflows = make(map[string]*SubflowInfo)
	conn.addrBound = make(map[string]string)
	conn.conflicts = nil
	return nil
}

// LookupNotice returns the active notice of one address identifier.
func (g *MptcpAddressNoticeGuard) LookupNotice(connID, addressID string) (AddressNotice, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	if conn == nil {
		return AddressNotice{}, false
	}
	notice := conn.notices[addressID]
	if notice == nil || !noticeIsLive(notice, g.currentTime()) {
		return AddressNotice{}, false
	}
	return *notice, true
}

// Conflicts returns the retained conflict records of one connection.
func (g *MptcpAddressNoticeGuard) Conflicts(connID string) []ConflictRecord {
	g.mu.Lock()
	defer g.mu.Unlock()

	conn := g.conns[connID]
	if conn == nil || len(conn.conflicts) == 0 {
		return nil
	}
	records := make([]ConflictRecord, len(conn.conflicts))
	copy(records, conn.conflicts)
	return records
}

// Stats reports connections, valid notices, retained conflicts and subflows.
func (g *MptcpAddressNoticeGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GuardStats{Connections: len(g.conns)}
	now := g.currentTime()
	for _, conn := range g.conns {
		stats.Conflicts += len(conn.conflicts)
		stats.Subflows += len(conn.subflows)
		for _, notice := range conn.notices {
			if noticeIsLive(notice, now) {
				stats.ValidNotices++
			}
		}
	}
	return stats
}

// Snapshot exports connections, tokens, notices, subflows and conflicts.
func (g *MptcpAddressNoticeGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := guardSnapshot{Version: snapshotVersion}
	connIDs := make([]string, 0, len(g.conns))
	for connID := range g.conns {
		connIDs = append(connIDs, connID)
	}
	sort.Strings(connIDs)

	for _, connID := range connIDs {
		conn := g.conns[connID]
		entry := guardConnSnapshot{
			ID:        conn.id,
			Token:     conn.token,
			TokenGen:  conn.tokenGen,
			Closed:    conn.closed,
			Conflicts: append([]ConflictRecord(nil), conn.conflicts...),
		}

		addressIDs := make([]string, 0, len(conn.notices))
		for addressID := range conn.notices {
			addressIDs = append(addressIDs, addressID)
		}
		sort.Strings(addressIDs)
		for _, addressID := range addressIDs {
			entry.Notices = append(entry.Notices, *conn.notices[addressID])
		}

		subflowIDs := make([]string, 0, len(conn.subflows))
		for subflowID := range conn.subflows {
			subflowIDs = append(subflowIDs, subflowID)
		}
		sort.Strings(subflowIDs)
		for _, subflowID := range subflowIDs {
			entry.Subflows = append(entry.Subflows, *conn.subflows[subflowID])
		}

		snapshot.Connections = append(snapshot.Connections, entry)
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole guard state from a snapshot.
func (g *MptcpAddressNoticeGuard) Restore(data []byte) error {
	var snapshot guardSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	conns := make(map[string]*guardConnection, len(snapshot.Connections))
	for _, entry := range snapshot.Connections {
		if isBlank(entry.ID) || entry.Token == "" || entry.TokenGen < 1 {
			return ErrBadSnapshot
		}
		if _, exists := conns[entry.ID]; exists {
			return ErrBadSnapshot
		}

		conn := &guardConnection{
			id:        entry.ID,
			token:     entry.Token,
			tokenGen:  entry.TokenGen,
			closed:    entry.Closed,
			notices:   make(map[string]*AddressNotice, len(entry.Notices)),
			subflows:  make(map[string]*SubflowInfo, len(entry.Subflows)),
			addrBound: make(map[string]string),
			conflicts: append([]ConflictRecord(nil), entry.Conflicts...),
		}

		for i := range entry.Notices {
			notice := entry.Notices[i]
			if isBlank(notice.AddressID) || isBlank(notice.Address) ||
				notice.Port < 1 || notice.Port > 65535 || notice.Generation < 1 {
				return ErrBadSnapshot
			}
			notice.State = NoticeValid
			conn.notices[notice.AddressID] = &notice
		}

		for i := range entry.Subflows {
			subflow := entry.Subflows[i]
			if subflow.SubflowID == "" || subflow.AddressID == "" {
				return ErrBadSnapshot
			}
			if _, exists := conn.subflows[subflow.SubflowID]; exists {
				return ErrBadSnapshot
			}
			if boundID, bound := conn.addrBound[subflow.AddressID]; bound && boundID != subflow.SubflowID {
				return ErrBadSnapshot
			}
			subflowCopy := subflow
			conn.subflows[subflowCopy.SubflowID] = &subflowCopy
			conn.addrBound[subflowCopy.AddressID] = subflowCopy.SubflowID
		}

		conns[entry.ID] = conn
	}

	g.mu.Lock()
	g.conns = conns
	g.mu.Unlock()
	return nil
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validNoticeRequest(req NoticeRequest) bool {
	return !isBlank(req.AddressID) &&
		!isBlank(req.Address) &&
		req.Port >= 1 && req.Port <= 65535 &&
		req.Generation >= 1
}

func (g *MptcpAddressNoticeGuard) currentTime() time.Time {
	if g.now.IsZero() {
		return time.Now()
	}
	return g.now
}

func (g *MptcpAddressNoticeGuard) expiryAt(now time.Time) time.Time {
	if g.cfg.NoticeTTL <= 0 {
		return time.Time{}
	}
	return now.Add(g.cfg.NoticeTTL)
}

func noticeIsLive(notice *AddressNotice, now time.Time) bool {
	if notice.ExpiresAt.IsZero() {
		return true
	}
	return now.Before(notice.ExpiresAt)
}

func (c *guardConnection) liveNoticeCount(now time.Time) int {
	count := 0
	for _, notice := range c.notices {
		if noticeIsLive(notice, now) {
			count++
		}
	}
	return count
}

func (c *guardConnection) addConflict(record ConflictRecord, maxRecords int) {
	c.conflicts = append(c.conflicts, record)
	if maxRecords > 0 && len(c.conflicts) > maxRecords {
		c.conflicts = c.conflicts[len(c.conflicts)-maxRecords:]
	}
}

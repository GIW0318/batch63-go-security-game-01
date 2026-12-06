package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors returned while opening connections and while admitting subflows.
var (
	ErrInvalidRequest        = errors.New("invalid request")
	ErrConnectionExists      = errors.New("connection already open")
	ErrConnectionNotFound    = errors.New("connection not found")
	ErrAddressFamilyMismatch = errors.New("subflow address family differs from the connection")
	ErrTokenMismatch         = errors.New("join token mismatch")
	ErrSubflowExists         = errors.New("address and port already joined")
	ErrSubflowNotFound       = errors.New("subflow not found")
	ErrSubflowBudget         = errors.New("subflow budget exhausted")
	ErrBadSnapshot           = errors.New("malformed subflow snapshot")
)

// MptcpConfig carries the per connection bound on active subflows. A
// non-positive value means no bound.
type MptcpConfig struct {
	MaxSubflowsPerConnection int
}

// MptcpConnection is one multipath connection record.
type MptcpConnection struct {
	ConnID     string
	Family     int
	MasterKey  string
	Generation int
}

// MptcpJoinRequest is one subflow join request.
type MptcpJoinRequest struct {
	ConnID  string
	Token   string
	Address string
	Port    int
	Family  int
}

// MptcpSubflow is one admitted subflow.
type MptcpSubflow struct {
	ConnID     string
	Address    string
	Port       int
	Family     int
	Generation int
	Active     bool
}

// MptcpStats reports the current multipath occupancy.
type MptcpStats struct {
	Connections       int
	ActiveSubflows    int
	RejectedSubflows  int
	ClosedConnections int
}

type subflowAddress struct {
	Address string
	Port    int
}

type connectionState struct {
	conn   MptcpConnection
	used   map[subflowAddress]struct{}
	active map[subflowAddress]MptcpSubflow
}

// MptcpSubflowAdmission owns connections, master keys, join tokens and the
// per connection address sets.
type MptcpSubflowAdmission struct {
	cfg               MptcpConfig
	mu                sync.Mutex
	connections       map[string]*connectionState
	rejectedSubflows  int
	closedConnections int
}

// NewMptcpSubflowAdmission builds an empty admission with the given bound.
func NewMptcpSubflowAdmission(cfg MptcpConfig) *MptcpSubflowAdmission {
	return &MptcpSubflowAdmission{
		cfg:         cfg,
		connections: make(map[string]*connectionState),
	}
}

// Config returns the bound the admission was built with.
func (m *MptcpSubflowAdmission) Config() MptcpConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// OpenConnection registers one multipath connection.
func (m *MptcpSubflowAdmission) OpenConnection(connID string, family int) (MptcpConnection, error) {
	if connID == "" || !validFamily(family) {
		return MptcpConnection{}, ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.connections[connID]; ok {
		return MptcpConnection{}, ErrConnectionExists
	}

	conn := MptcpConnection{
		ConnID:     connID,
		Family:     family,
		MasterKey:  deriveMasterKey(connID, 1),
		Generation: 1,
	}
	m.connections[connID] = &connectionState{
		conn:   conn,
		used:   make(map[subflowAddress]struct{}),
		active: make(map[subflowAddress]MptcpSubflow),
	}
	return conn, nil
}

// CloseConnection closes one connection and its active subflows.
func (m *MptcpSubflowAdmission) CloseConnection(connID string) error {
	if connID == "" {
		return ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.connections[connID]; !ok {
		return ErrConnectionNotFound
	}
	delete(m.connections, connID)
	m.closedConnections++
	return nil
}

// DeriveJoinToken derives the join token of one address and port from the
// master key of the connection.
func DeriveJoinToken(masterKey, connID, address string, port int) string {
	var message bytes.Buffer
	writeTokenField(&message, "mptcp-join-token-v1")
	writeTokenField(&message, connID)
	writeTokenField(&message, address)
	var portBytes [8]byte
	binary.BigEndian.PutUint64(portBytes[:], uint64(port))
	message.Write(portBytes[:])

	mac := hmac.New(sha256.New, []byte(masterKey))
	mac.Write(message.Bytes())
	return hex.EncodeToString(mac.Sum(nil))
}

// JoinSubflow verifies and admits one subflow.
func (m *MptcpSubflowAdmission) JoinSubflow(req MptcpJoinRequest) (MptcpSubflow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	reject := func(err error) (MptcpSubflow, error) {
		m.rejectedSubflows++
		return MptcpSubflow{}, err
	}

	if req.ConnID == "" || req.Address == "" || req.Port <= 0 || !validFamily(req.Family) {
		return reject(ErrInvalidRequest)
	}

	state, ok := m.connections[req.ConnID]
	if !ok {
		return reject(ErrConnectionNotFound)
	}
	if req.Family != state.conn.Family {
		return reject(ErrAddressFamilyMismatch)
	}

	want := DeriveJoinToken(state.conn.MasterKey, state.conn.ConnID, req.Address, req.Port)
	if !hmac.Equal([]byte(want), []byte(req.Token)) {
		return reject(ErrTokenMismatch)
	}

	key := subflowAddress{Address: req.Address, Port: req.Port}
	if _, used := state.used[key]; used {
		return reject(ErrSubflowExists)
	}
	if m.cfg.MaxSubflowsPerConnection > 0 && len(state.active) >= m.cfg.MaxSubflowsPerConnection {
		return reject(ErrSubflowBudget)
	}

	subflow := MptcpSubflow{
		ConnID:     state.conn.ConnID,
		Address:    req.Address,
		Port:       req.Port,
		Family:     state.conn.Family,
		Generation: state.conn.Generation,
		Active:     true,
	}
	state.used[key] = struct{}{}
	state.active[key] = subflow
	return subflow, nil
}

// RotateMasterKey advances the connection generation and returns the new
// master key.
func (m *MptcpSubflowAdmission) RotateMasterKey(connID string) (MptcpConnection, error) {
	if connID == "" {
		return MptcpConnection{}, ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.connections[connID]
	if !ok {
		return MptcpConnection{}, ErrConnectionNotFound
	}

	state.conn.Generation++
	state.conn.MasterKey = deriveMasterKey(connID, state.conn.Generation)
	return state.conn, nil
}

// Connection returns one open connection record.
func (m *MptcpSubflowAdmission) Connection(connID string) (MptcpConnection, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.connections[connID]
	if !ok {
		return MptcpConnection{}, false
	}
	return state.conn, true
}

// Subflow returns one active subflow.
func (m *MptcpSubflowAdmission) Subflow(connID, address string, port int) (MptcpSubflow, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.connections[connID]
	if !ok {
		return MptcpSubflow{}, false
	}
	subflow, ok := state.active[subflowAddress{Address: address, Port: port}]
	if !ok {
		return MptcpSubflow{}, false
	}
	return subflow, true
}

// CloseSubflow closes one active subflow.
func (m *MptcpSubflowAdmission) CloseSubflow(connID, address string, port int) error {
	if connID == "" {
		return ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.connections[connID]
	if !ok {
		return ErrConnectionNotFound
	}
	key := subflowAddress{Address: address, Port: port}
	if _, ok := state.active[key]; !ok {
		return ErrSubflowNotFound
	}
	delete(state.active, key)
	return nil
}

// Stats reports connections, active subflows, rejections and closed
// connections.
func (m *MptcpSubflowAdmission) Stats() MptcpStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	stats := MptcpStats{
		Connections:       len(m.connections),
		RejectedSubflows:  m.rejectedSubflows,
		ClosedConnections: m.closedConnections,
	}
	for _, state := range m.connections {
		stats.ActiveSubflows += len(state.active)
	}
	return stats
}

// Snapshot exports connections, master keys, subflows and address sets.
func (m *MptcpSubflowAdmission) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := snapshotState{
		Version:                  snapshotVersion,
		MaxSubflowsPerConnection: m.cfg.MaxSubflowsPerConnection,
		RejectedSubflows:         m.rejectedSubflows,
		ClosedConnections:        m.closedConnections,
		Connections:              make([]snapshotConnection, 0, len(m.connections)),
	}
	for _, state := range m.connections {
		record := snapshotConnection{
			ConnID:     state.conn.ConnID,
			Family:     state.conn.Family,
			MasterKey:  state.conn.MasterKey,
			Generation: state.conn.Generation,
			Used:       make([]snapshotAddress, 0, len(state.used)),
			Active:     make([]snapshotSubflow, 0, len(state.active)),
		}
		for key := range state.used {
			record.Used = append(record.Used, snapshotAddress{Address: key.Address, Port: key.Port})
		}
		for _, subflow := range state.active {
			record.Active = append(record.Active, snapshotSubflow{
				Address:    subflow.Address,
				Port:       subflow.Port,
				Family:     subflow.Family,
				Generation: subflow.Generation,
			})
		}
		sortSnapshotConnection(&record)
		snapshot.Connections = append(snapshot.Connections, record)
	}
	sort.Slice(snapshot.Connections, func(i, j int) bool {
		return snapshot.Connections[i].ConnID < snapshot.Connections[j].ConnID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole admission state from a snapshot.
func (m *MptcpSubflowAdmission) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotState
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return ErrBadSnapshot
	}

	connections := make(map[string]*connectionState, len(snapshot.Connections))
	for _, record := range snapshot.Connections {
		state := &connectionState{
			conn: MptcpConnection{
				ConnID:     record.ConnID,
				Family:     record.Family,
				MasterKey:  record.MasterKey,
				Generation: record.Generation,
			},
			used:   make(map[subflowAddress]struct{}, len(record.Used)),
			active: make(map[subflowAddress]MptcpSubflow, len(record.Active)),
		}
		for _, used := range record.Used {
			state.used[subflowAddress{Address: used.Address, Port: used.Port}] = struct{}{}
		}
		for _, active := range record.Active {
			key := subflowAddress{Address: active.Address, Port: active.Port}
			state.active[key] = MptcpSubflow{
				ConnID:     record.ConnID,
				Address:    active.Address,
				Port:       active.Port,
				Family:     active.Family,
				Generation: active.Generation,
				Active:     true,
			}
		}
		connections[record.ConnID] = state
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = MptcpConfig{MaxSubflowsPerConnection: snapshot.MaxSubflowsPerConnection}
	m.connections = connections
	m.rejectedSubflows = snapshot.RejectedSubflows
	m.closedConnections = snapshot.ClosedConnections
	return nil
}

const snapshotVersion = 1

type snapshotAddress struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
}

type snapshotSubflow struct {
	Address    string `json:"address"`
	Port       int    `json:"port"`
	Family     int    `json:"family"`
	Generation int    `json:"generation"`
}

type snapshotConnection struct {
	ConnID     string            `json:"conn_id"`
	Family     int               `json:"family"`
	MasterKey  string            `json:"master_key"`
	Generation int               `json:"generation"`
	Used       []snapshotAddress `json:"used"`
	Active     []snapshotSubflow `json:"active"`
}

type snapshotState struct {
	Version                  int                  `json:"version"`
	MaxSubflowsPerConnection int                  `json:"max_subflows_per_connection"`
	RejectedSubflows         int                  `json:"rejected_subflows"`
	ClosedConnections        int                  `json:"closed_connections"`
	Connections              []snapshotConnection `json:"connections"`
}

func validFamily(family int) bool {
	return family == 4 || family == 6
}

func deriveMasterKey(connID string, generation int) string {
	var material bytes.Buffer
	writeTokenField(&material, "mptcp-master-key-v1")
	writeTokenField(&material, connID)
	var generationBytes [8]byte
	binary.BigEndian.PutUint64(generationBytes[:], uint64(generation))
	material.Write(generationBytes[:])

	sum := sha256.Sum256(material.Bytes())
	return hex.EncodeToString(sum[:])
}

func writeTokenField(buffer *bytes.Buffer, value string) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(value)))
	buffer.Write(length[:])
	buffer.WriteString(value)
}

func sortSnapshotConnection(record *snapshotConnection) {
	sort.Slice(record.Used, func(i, j int) bool {
		if record.Used[i].Address != record.Used[j].Address {
			return record.Used[i].Address < record.Used[j].Address
		}
		return record.Used[i].Port < record.Used[j].Port
	})
	sort.Slice(record.Active, func(i, j int) bool {
		if record.Active[i].Address != record.Active[j].Address {
			return record.Active[i].Address < record.Active[j].Address
		}
		return record.Active[i].Port < record.Active[j].Port
	})
}

func validateSnapshot(snapshot snapshotState) error {
	if snapshot.Version != snapshotVersion ||
		snapshot.RejectedSubflows < 0 ||
		snapshot.ClosedConnections < 0 {
		return ErrBadSnapshot
	}

	seenConnections := make(map[string]struct{}, len(snapshot.Connections))
	for _, record := range snapshot.Connections {
		if record.ConnID == "" || !validFamily(record.Family) ||
			record.MasterKey == "" || record.Generation < 1 {
			return ErrBadSnapshot
		}
		if _, exists := seenConnections[record.ConnID]; exists {
			return ErrBadSnapshot
		}
		seenConnections[record.ConnID] = struct{}{}

		used := make(map[subflowAddress]struct{}, len(record.Used))
		for _, address := range record.Used {
			if address.Address == "" || address.Port <= 0 {
				return ErrBadSnapshot
			}
			key := subflowAddress{Address: address.Address, Port: address.Port}
			if _, exists := used[key]; exists {
				return ErrBadSnapshot
			}
			used[key] = struct{}{}
		}

		active := make(map[subflowAddress]struct{}, len(record.Active))
		for _, subflow := range record.Active {
			if subflow.Address == "" || subflow.Port <= 0 ||
				subflow.Family != record.Family ||
				subflow.Generation < 1 || subflow.Generation > record.Generation {
				return ErrBadSnapshot
			}
			key := subflowAddress{Address: subflow.Address, Port: subflow.Port}
			if _, exists := active[key]; exists {
				return ErrBadSnapshot
			}
			if _, inUsed := used[key]; !inUsed {
				return ErrBadSnapshot
			}
			active[key] = struct{}{}
		}
	}
	return nil
}

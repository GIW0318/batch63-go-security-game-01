package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// MptcpSubflowAdmission owns connections, master keys, join tokens and the
// per connection address sets.
type MptcpSubflowAdmission struct {
	cfg MptcpConfig
	mu  sync.Mutex
}

// NewMptcpSubflowAdmission builds an empty admission with the given bound.
func NewMptcpSubflowAdmission(cfg MptcpConfig) *MptcpSubflowAdmission {
	return &MptcpSubflowAdmission{cfg: cfg}
}

// Config returns the bound the admission was built with.
func (m *MptcpSubflowAdmission) Config() MptcpConfig {
	return m.cfg
}

// OpenConnection registers one multipath connection.
func (m *MptcpSubflowAdmission) OpenConnection(connID string, family int) (MptcpConnection, error) {
	return MptcpConnection{}, errNotImplemented
}

// CloseConnection closes one connection and its active subflows.
func (m *MptcpSubflowAdmission) CloseConnection(connID string) error {
	return errNotImplemented
}

// DeriveJoinToken derives the join token of one address and port from the
// master key of the connection.
func DeriveJoinToken(masterKey, connID, address string, port int) string {
	return ""
}

// JoinSubflow verifies and admits one subflow.
func (m *MptcpSubflowAdmission) JoinSubflow(req MptcpJoinRequest) (MptcpSubflow, error) {
	return MptcpSubflow{}, errNotImplemented
}

// RotateMasterKey advances the connection generation and returns the new
// master key.
func (m *MptcpSubflowAdmission) RotateMasterKey(connID string) (MptcpConnection, error) {
	return MptcpConnection{}, errNotImplemented
}

// Connection returns one open connection record.
func (m *MptcpSubflowAdmission) Connection(connID string) (MptcpConnection, bool) {
	return MptcpConnection{}, false
}

// Subflow returns one active subflow.
func (m *MptcpSubflowAdmission) Subflow(connID, address string, port int) (MptcpSubflow, bool) {
	return MptcpSubflow{}, false
}

// CloseSubflow closes one active subflow.
func (m *MptcpSubflowAdmission) CloseSubflow(connID, address string, port int) error {
	return errNotImplemented
}

// Stats reports connections, active subflows, rejections and closed
// connections.
func (m *MptcpSubflowAdmission) Stats() MptcpStats {
	return MptcpStats{}
}

// Snapshot exports connections, master keys, subflows and address sets.
func (m *MptcpSubflowAdmission) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole admission state from a snapshot.
func (m *MptcpSubflowAdmission) Restore(data []byte) error {
	return errNotImplemented
}

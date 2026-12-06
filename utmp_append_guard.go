package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering boots and appending login records.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrFieldTooLong    = errors.New("record field too long")
	ErrTimeBeforeBoot  = errors.New("record time before boot")
	ErrTimeOrder       = errors.New("record time out of order")
	ErrBootExists      = errors.New("boot already registered")
	ErrBootNotFound    = errors.New("boot not found")
	ErrNoActiveSession = errors.New("no active session on terminal")
	ErrRepairBudget    = errors.New("repair marker budget exhausted")
	ErrBadSnapshot     = errors.New("malformed login record snapshot")
)

// RecordType is the kind of one appended login record.
type RecordType int

const (
	RecordStart RecordType = iota
	RecordEnd
	RecordRepair
)

// UtmpConfig carries the field length and terminal activity bounds.
type UtmpConfig struct {
	MaxFieldLen          int
	MaxActivePerTerminal int
	MaxRepairs           int
}

// LoginRecord is one append-only entry of the login record chain.
type LoginRecord struct {
	BootID   string
	Seq      uint64
	Type     RecordType
	User     string
	Terminal string
	Host     string
	At       time.Time
	Active   bool
}

// BootState is the accounting kept for one boot identifier.
type BootState struct {
	BootID   string
	BootTime time.Time
	Records  int
	Active   int
	Repairs  int
}

// SessionState is the current active session of one terminal.
type SessionState struct {
	BootID    string
	Terminal  string
	User      string
	Seq       uint64
	StartedAt time.Time
	Active    bool
}

// UtmpStats aggregates boots, records and active sessions.
type UtmpStats struct {
	Boots          int
	Records        int
	ActiveSessions int
	Repairs        int
}

// UtmpAppendGuard owns the append-only login record chains of several boots
// and the active session attached to each terminal.
type UtmpAppendGuard struct {
	cfg UtmpConfig
}

// NewUtmpAppendGuard builds an empty guard with the given bounds.
func NewUtmpAppendGuard(cfg UtmpConfig) *UtmpAppendGuard {
	return &UtmpAppendGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *UtmpAppendGuard) Config() UtmpConfig {
	return g.cfg
}

// BeginBoot registers one boot identifier and its start time.
func (g *UtmpAppendGuard) BeginBoot(bootID string, bootTime time.Time) error {
	return errNotImplemented
}

// Boot returns the accounting of one boot.
func (g *UtmpAppendGuard) Boot(bootID string) (BootState, bool) {
	return BootState{}, false
}

// StartSession appends a start record and ends any older active session on the
// same terminal first.
func (g *UtmpAppendGuard) StartSession(bootID, terminal, user, host string, at time.Time) (LoginRecord, error) {
	return LoginRecord{}, errNotImplemented
}

// EndSession appends an end record for the active session of one terminal.
func (g *UtmpAppendGuard) EndSession(bootID, terminal string, at time.Time) (LoginRecord, error) {
	return LoginRecord{}, errNotImplemented
}

// Repair appends one repair marker at the next sequence of a boot.
func (g *UtmpAppendGuard) Repair(bootID string, at time.Time) (LoginRecord, error) {
	return LoginRecord{}, errNotImplemented
}

// Record returns one appended record by boot and sequence.
func (g *UtmpAppendGuard) Record(bootID string, seq uint64) (LoginRecord, bool) {
	return LoginRecord{}, false
}

// ActiveSession returns the active session of one terminal in one boot.
func (g *UtmpAppendGuard) ActiveSession(bootID, terminal string) (SessionState, bool) {
	return SessionState{}, false
}

// Records returns a copy of the append-only chain of one boot.
func (g *UtmpAppendGuard) Records(bootID string) []LoginRecord {
	return nil
}

// Stats reports boot, record and active session totals.
func (g *UtmpAppendGuard) Stats() UtmpStats {
	return UtmpStats{}
}

// Snapshot exports boots, record chains and active sessions.
func (g *UtmpAppendGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *UtmpAppendGuard) Restore(data []byte) error {
	return errNotImplemented
}

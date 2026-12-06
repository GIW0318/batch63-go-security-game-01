package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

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

const utmpSnapshotVersion = 1

// utmpBootSnapshot is the persisted form of one boot chain.
type utmpBootSnapshot struct {
	BootID   string        `json:"boot_id"`
	BootTime time.Time     `json:"boot_time"`
	NextSeq  uint64        `json:"next_seq"`
	Repairs  int           `json:"repairs"`
	Records  []LoginRecord `json:"records"`
}

// utmpSnapshot is the persisted form of the whole guard.
type utmpSnapshot struct {
	Version int                `json:"version"`
	Config  UtmpConfig         `json:"config"`
	Boots   []utmpBootSnapshot `json:"boots"`
	Orphans []LoginRecord      `json:"orphans,omitempty"`
}

// bootChain keeps the append-only logical chain and the live sessions of one boot.
type bootChain struct {
	bootID   string
	bootTime time.Time
	// nextSeq is the logical sequence handed to the next appended record.
	// Sequence identity is the Seq field; physical slice position only mirrors
	// append order because records are never inserted in the middle.
	nextSeq uint64
	repairs int
	records []LoginRecord
	// active maps a terminal to its current start record.
	active map[string]LoginRecord
}

// UtmpAppendGuard owns the append-only login record chains of several boots
// and the active session attached to each terminal.
type UtmpAppendGuard struct {
	mu        sync.Mutex
	cfg       UtmpConfig
	boots     map[string]*bootChain
	bootOrder []string
	// orphans retains history records whose boot identifier is missing.
	// They are never used for active-session determination.
	orphans []LoginRecord
}

// NewUtmpAppendGuard builds an empty guard with the given bounds.
func NewUtmpAppendGuard(cfg UtmpConfig) *UtmpAppendGuard {
	return &UtmpAppendGuard{
		cfg:   cfg,
		boots: make(map[string]*bootChain),
	}
}

// Config returns the bounds the guard was built with.
func (g *UtmpAppendGuard) Config() UtmpConfig {
	return g.cfg
}

// checkField validates the required-ness and the configured length cap of one
// record field. Length is measured in bytes, matching len(string).
func checkField(value string, maxLen int, required bool) error {
	if required && strings.TrimSpace(value) == "" {
		return ErrInvalidRequest
	}
	if len(value) > maxLen {
		return ErrFieldTooLong
	}
	return nil
}

// BeginBoot registers one boot identifier and its start time.
func (g *UtmpAppendGuard) BeginBoot(bootID string, bootTime time.Time) error {
	if strings.TrimSpace(bootID) == "" {
		return ErrInvalidRequest
	}
	if bootTime.IsZero() {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.boots[bootID]; exists {
		return ErrBootExists
	}
	g.boots[bootID] = &bootChain{
		bootID:   bootID,
		bootTime: bootTime,
		nextSeq:  1,
		active:   make(map[string]LoginRecord),
	}
	g.bootOrder = append(g.bootOrder, bootID)
	return nil
}

// Boot returns the accounting of one boot.
func (g *UtmpAppendGuard) Boot(bootID string) (BootState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	boot, ok := g.boots[bootID]
	if !ok {
		return BootState{}, false
	}
	return BootState{
		BootID:   boot.bootID,
		BootTime: boot.bootTime,
		Records:  len(boot.records),
		Active:   len(boot.active),
		Repairs:  boot.repairs,
	}, true
}

// StartSession appends a start record and ends any older active session on the
// same terminal first. The old end record and the new start record are appended
// in one critical section, so no other record can be inserted between them and
// concurrent starts leave exactly one active session.
func (g *UtmpAppendGuard) StartSession(bootID, terminal, user, host string, at time.Time) (LoginRecord, error) {
	if err := checkField(terminal, g.cfg.MaxFieldLen, true); err != nil {
		return LoginRecord{}, err
	}
	if err := checkField(user, g.cfg.MaxFieldLen, true); err != nil {
		return LoginRecord{}, err
	}
	if err := checkField(host, g.cfg.MaxFieldLen, false); err != nil {
		return LoginRecord{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	boot, ok := g.boots[bootID]
	if !ok {
		return LoginRecord{}, ErrBootNotFound
	}
	if at.Before(boot.bootTime) {
		return LoginRecord{}, ErrTimeBeforeBoot
	}

	if previous, occupied := boot.active[terminal]; occupied {
		if at.Before(previous.At) {
			return LoginRecord{}, ErrTimeOrder
		}
		// Close the previous session inheriting its user/terminal/host. This
		// append and the following start share the same locked section.
		endRecord := LoginRecord{
			BootID:   bootID,
			Seq:      boot.nextSeq,
			Type:     RecordEnd,
			User:     previous.User,
			Terminal: previous.Terminal,
			Host:     previous.Host,
			At:       at,
			Active:   false,
		}
		boot.nextSeq++
		boot.records = append(boot.records, endRecord)
	}

	startRecord := LoginRecord{
		BootID:   bootID,
		Seq:      boot.nextSeq,
		Type:     RecordStart,
		User:     user,
		Terminal: terminal,
		Host:     host,
		At:       at,
		Active:   true,
	}
	boot.nextSeq++
	boot.records = append(boot.records, startRecord)
	boot.active[terminal] = startRecord

	return startRecord, nil
}

// EndSession appends an end record for the active session of one terminal.
// The end record inherits the active session's user ownership and marks it
// inactive; the terminal then has no active session.
func (g *UtmpAppendGuard) EndSession(bootID, terminal string, at time.Time) (LoginRecord, error) {
	if strings.TrimSpace(terminal) == "" {
		return LoginRecord{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	boot, ok := g.boots[bootID]
	if !ok {
		return LoginRecord{}, ErrBootNotFound
	}
	current, active := boot.active[terminal]
	if !active {
		return LoginRecord{}, ErrNoActiveSession
	}
	if at.Before(current.At) {
		return LoginRecord{}, ErrTimeOrder
	}

	endRecord := LoginRecord{
		BootID:   bootID,
		Seq:      boot.nextSeq,
		Type:     RecordEnd,
		User:     current.User,
		Terminal: current.Terminal,
		Host:     current.Host,
		At:       at,
		Active:   false,
	}
	boot.nextSeq++
	boot.records = append(boot.records, endRecord)
	delete(boot.active, terminal)

	return endRecord, nil
}

// Repair appends one repair marker at the next logical sequence of a boot.
// Markers are append-only and capped per boot; they never rewrite history.
func (g *UtmpAppendGuard) Repair(bootID string, at time.Time) (LoginRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	boot, ok := g.boots[bootID]
	if !ok {
		return LoginRecord{}, ErrBootNotFound
	}
	if at.Before(boot.bootTime) {
		return LoginRecord{}, ErrTimeBeforeBoot
	}
	if boot.repairs >= g.cfg.MaxRepairs {
		return LoginRecord{}, ErrRepairBudget
	}

	marker := LoginRecord{
		BootID: bootID,
		Seq:    boot.nextSeq,
		Type:   RecordRepair,
		At:     at,
		Active: false,
	}
	boot.nextSeq++
	boot.records = append(boot.records, marker)
	boot.repairs++
	return marker, nil
}

// Record returns one appended record by boot and logical sequence.
func (g *UtmpAppendGuard) Record(bootID string, seq uint64) (LoginRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	boot, ok := g.boots[bootID]
	if !ok {
		return LoginRecord{}, false
	}
	for _, record := range boot.records {
		if record.Seq == seq {
			return record, true
		}
	}
	return LoginRecord{}, false
}

// ActiveSession returns the active session of one terminal in one boot.
func (g *UtmpAppendGuard) ActiveSession(bootID, terminal string) (SessionState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	boot, ok := g.boots[bootID]
	if !ok {
		return SessionState{}, false
	}
	current, ok := boot.active[terminal]
	if !ok {
		return SessionState{}, false
	}
	return SessionState{
		BootID:    current.BootID,
		Terminal:  current.Terminal,
		User:      current.User,
		Seq:       current.Seq,
		StartedAt: current.At,
		Active:    true,
	}, true
}

// Records returns a copy of the append-only chain of one boot. Records with an
// empty boot identifier are kept in the orphan chain reachable via Records("").
func (g *UtmpAppendGuard) Records(bootID string) []LoginRecord {
	g.mu.Lock()
	defer g.mu.Unlock()
	if bootID == "" {
		return append([]LoginRecord(nil), g.orphans...)
	}
	boot, ok := g.boots[bootID]
	if !ok {
		return nil
	}
	return append([]LoginRecord(nil), boot.records...)
}

// Stats reports boot, record and active session totals.
func (g *UtmpAppendGuard) Stats() UtmpStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := UtmpStats{
		Boots:   len(g.boots),
		Records: len(g.orphans),
	}
	for _, boot := range g.boots {
		stats.Records += len(boot.records)
		stats.ActiveSessions += len(boot.active)
		stats.Repairs += boot.repairs
	}
	return stats
}

// Snapshot exports boots, record chains and repair counts. Active sessions are
// re-derived from the chains on restore.
func (g *UtmpAppendGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	snap := utmpSnapshot{
		Version: utmpSnapshotVersion,
		Config:  g.cfg,
		Boots:   make([]utmpBootSnapshot, 0, len(g.bootOrder)),
		Orphans: append([]LoginRecord(nil), g.orphans...),
	}
	for _, bootID := range g.bootOrder {
		boot := g.boots[bootID]
		snap.Boots = append(snap.Boots, utmpBootSnapshot{
			BootID:   boot.bootID,
			BootTime: boot.bootTime,
			NextSeq:  boot.nextSeq,
			Repairs:  boot.repairs,
			Records:  append([]LoginRecord(nil), boot.records...),
		})
	}
	g.mu.Unlock()

	return json.Marshal(snap)
}

// Restore replaces the whole guard state from a snapshot. Any decode or
// structural failure returns ErrBadSnapshot and leaves the current state intact.
func (g *UtmpAppendGuard) Restore(data []byte) error {
	var snap utmpSnapshot
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version > utmpSnapshotVersion {
		return ErrBadSnapshot
	}

	boots := make(map[string]*bootChain, len(snap.Boots))
	order := make([]string, 0, len(snap.Boots))
	orphans := append([]LoginRecord(nil), snap.Orphans...)
	seenBoots := make(map[string]struct{}, len(snap.Boots))

	for _, bootSnap := range snap.Boots {
		if bootSnap.BootID == "" || bootSnap.BootTime.IsZero() {
			return ErrBadSnapshot
		}
		if _, duplicate := seenBoots[bootSnap.BootID]; duplicate {
			return ErrBadSnapshot
		}
		seenBoots[bootSnap.BootID] = struct{}{}

		chain := &bootChain{
			bootID:   bootSnap.BootID,
			bootTime: bootSnap.BootTime,
			nextSeq:  bootSnap.NextSeq,
			repairs:  bootSnap.Repairs,
			active:   make(map[string]LoginRecord),
		}

		// Records missing a boot identifier are legacy history: retain them in
		// the orphan chain and never attribute them to a boot or activity.
		for _, record := range bootSnap.Records {
			if record.BootID == "" {
				orphans = append(orphans, record)
				continue
			}
			chain.records = append(chain.records, record)
		}

		// Pin the sequence criterion to the logical Seq field: the next
		// sequence continues after the largest observed logical sequence.
		var maxSeq uint64
		for _, record := range chain.records {
			if record.Seq > maxSeq {
				maxSeq = record.Seq
			}
		}
		if chain.nextSeq <= maxSeq {
			chain.nextSeq = maxSeq + 1
		}

		// Re-determine active sessions by replaying the attributed chain in
		// append order.
		for _, record := range chain.records {
			switch record.Type {
			case RecordStart:
				chain.active[record.Terminal] = record
			case RecordEnd:
				delete(chain.active, record.Terminal)
			}
		}

		boots[bootSnap.BootID] = chain
		order = append(order, bootSnap.BootID)
	}

	g.mu.Lock()
	g.boots = boots
	g.bootOrder = order
	g.orphans = orphans
	g.mu.Unlock()
	return nil
}

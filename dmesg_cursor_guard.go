package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Errors reported while starting boots, appending records and reading through
// reader cursors.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrNoBoot         = errors.New("no boot has been started")
	ErrReaderExists   = errors.New("log reader already registered")
	ErrReaderLimit    = errors.New("log reader limit reached")
	ErrReaderNotFound = errors.New("log reader not found")
	ErrCursorValid    = errors.New("cursor does not need resynchronisation")
	ErrBadSnapshot    = errors.New("malformed dmesg cursor snapshot")
)

// DmesgConfig carries the ring and reader bounds.
type DmesgConfig struct {
	Capacity      int
	MaxReaders    int
	MaxReadBatch  int
	MaxRecordSize int
}

// DmesgRecord is one kernel log record tagged with boot and sequence.
type DmesgRecord struct {
	BootGeneration int
	Seq            uint64
	Severity       int
	Message        string
}

// DmesgCursor is one reader's independent position in the ring.
type DmesgCursor struct {
	ReaderID       string
	BootGeneration int
	NextSeq        uint64
	Authorized     bool
}

// DmesgReadView is the result of one read through a reader cursor.
type DmesgReadView struct {
	ReaderID       string
	BootGeneration int
	Authorized     bool
	Redacted       bool
	Resync         bool
	Records        []DmesgRecord
}

// DmesgStats reports the current ring and reader occupancy.
type DmesgStats struct {
	BootGeneration int
	Buffered       int
	Readers        int
	Authorized     int
	Records        uint64
	Reads          uint64
	Resyncs        uint64
}

const (
	// dmesgSeverityMin/Max are the kernel log severity bounds (EMERG..DEBUG).
	dmesgSeverityMin = 0
	dmesgSeverityMax = 7

	snapshotMagic   = "gsb-dmesg-cursor-guard-snapshot"
	snapshotVersion = 1

	// redactionMarker prefixes the summary shown to unauthorised readers.
	redactionMarker = "[REDACTED]"
)

// readerState is one reader's independent cursor and grant, guarded by mu.
type readerState struct {
	ID         string
	Generation int
	NextSeq    uint64
	Authorized bool
}

// snapshotReader is the serialisable form of one reader cursor.
type snapshotReader struct {
	ID         string `json:"id"`
	Generation int    `json:"generation"`
	NextSeq    uint64 `json:"next_seq"`
	Authorized bool   `json:"authorized"`
}

// snapshotData is the versioned envelope used by Snapshot and Restore.
type snapshotData struct {
	Magic          string           `json:"magic"`
	Version        int              `json:"version"`
	BootGeneration int              `json:"boot_generation"`
	NextSeq        uint64           `json:"next_seq"`
	Records        []DmesgRecord    `json:"records"`
	Readers        []snapshotReader `json:"readers"`
	TotalWritten   uint64           `json:"total_written"`
	TotalReads     uint64           `json:"total_reads"`
	TotalResyncs   uint64           `json:"total_resyncs"`
}

// DmesgCursorGuard owns boot generations, the ring buffer and reader cursors.
type DmesgCursorGuard struct {
	cfg DmesgConfig

	mu sync.Mutex

	bootGen int
	nextSeq uint64

	// records holds the retained ring in oldest-first order with contiguous
	// per-boot sequence numbers; it is trimmed from the front on wrap.
	records []DmesgRecord

	readers     map[string]*readerState
	readerOrder []string

	totalWritten uint64
	totalReads   uint64
	totalResyncs uint64
}

// NewDmesgCursorGuard builds an empty guard with the given bounds.
func NewDmesgCursorGuard(cfg DmesgConfig) *DmesgCursorGuard {
	return &DmesgCursorGuard{
		cfg:     cfg,
		readers: make(map[string]*readerState),
	}
}

// Config returns the bounds the guard was built with.
func (g *DmesgCursorGuard) Config() DmesgConfig {
	return g.cfg
}

// oldestSeqLocked returns the sequence of the oldest retained record, or zero
// when the ring is empty. The caller must hold g.mu.
func (g *DmesgCursorGuard) oldestSeqLocked() uint64 {
	if len(g.records) == 0 {
		return 0
	}
	return g.records[0].Seq
}

// redactedSummary builds the non-sensitive summary exposed to unauthorised
// readers. It carries only metadata and never embeds the raw message.
func redactedSummary(record DmesgRecord) string {
	return fmt.Sprintf("%s summary: severity=%d size=%d bytes",
		redactionMarker, record.Severity, len(record.Message))
}

// StartBoot starts a new boot generation and clears the ring.
func (g *DmesgCursorGuard) StartBoot(generation int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if generation <= 0 || generation <= g.bootGen {
		return ErrInvalidRequest
	}

	g.bootGen = generation
	g.nextSeq = 1
	g.records = nil
	return nil
}

// Append writes one record into the ring, overwriting the oldest when full.
func (g *DmesgCursorGuard) Append(severity int, message string) (DmesgRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.bootGen == 0 {
		return DmesgRecord{}, ErrNoBoot
	}
	if severity < dmesgSeverityMin || severity > dmesgSeverityMax {
		return DmesgRecord{}, ErrInvalidRequest
	}
	if len(message) > g.cfg.MaxRecordSize {
		return DmesgRecord{}, ErrInvalidRequest
	}

	record := DmesgRecord{
		BootGeneration: g.bootGen,
		Seq:            g.nextSeq,
		Severity:       severity,
		Message:        message,
	}
	g.nextSeq++

	g.records = append(g.records, record)
	if capacity := g.cfg.Capacity; capacity > 0 && len(g.records) > capacity {
		g.records = g.records[len(g.records)-capacity:]
	}

	g.totalWritten++
	return record, nil
}

// RegisterReader creates one reader and its cursor.
func (g *DmesgCursorGuard) RegisterReader(readerID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.bootGen == 0 {
		return ErrNoBoot
	}
	if strings.TrimSpace(readerID) == "" {
		return ErrInvalidRequest
	}
	if _, exists := g.readers[readerID]; exists {
		return ErrReaderExists
	}
	if len(g.readers) >= g.cfg.MaxReaders {
		return ErrReaderLimit
	}

	// A fresh cursor starts at the oldest sequence still retained; with an
	// empty ring that is the sequence the next append will receive.
	nextSeq := g.nextSeq
	if oldest := g.oldestSeqLocked(); oldest != 0 {
		nextSeq = oldest
	}

	if g.readers == nil {
		g.readers = make(map[string]*readerState)
	}
	g.readers[readerID] = &readerState{
		ID:         readerID,
		Generation: g.bootGen,
		NextSeq:    nextSeq,
	}
	g.readerOrder = append(g.readerOrder, readerID)
	return nil
}

// Grant authorises raw reads for one reader.
func (g *DmesgCursorGuard) Grant(readerID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	reader, ok := g.readers[readerID]
	if !ok {
		return ErrReaderNotFound
	}
	reader.Authorized = true
	return nil
}

// Revoke removes raw read authorisation for one reader.
func (g *DmesgCursorGuard) Revoke(readerID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	reader, ok := g.readers[readerID]
	if !ok {
		return ErrReaderNotFound
	}
	reader.Authorized = false
	return nil
}

// Read returns records after the reader cursor, redacted when unauthorised.
func (g *DmesgCursorGuard) Read(readerID string, max int) (DmesgReadView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	reader, ok := g.readers[readerID]
	if !ok {
		return DmesgReadView{}, ErrReaderNotFound
	}
	if max <= 0 || max > g.cfg.MaxReadBatch {
		return DmesgReadView{}, ErrInvalidRequest
	}
	g.totalReads++

	// The flags always describe the reader's current access mode; the records
	// attached below are masked exactly when the reader is unauthorised.
	view := DmesgReadView{
		ReaderID:       readerID,
		BootGeneration: g.bootGen,
		Authorized:     reader.Authorized,
		Redacted:       !reader.Authorized,
	}

	// An invalid cursor (stale generation or wrap-evicted position) cannot be
	// read directly: report the resync signal and leave the cursor untouched.
	if g.cursorNeedsResyncLocked(reader) {
		view.Resync = true
		return view, nil
	}

	start := 0
	for start < len(g.records) && g.records[start].Seq < reader.NextSeq {
		start++
	}
	if start == len(g.records) {
		// At the tail: an empty result and the cursor does not move.
		return view, nil
	}

	end := start + max
	if end > len(g.records) || end < start {
		end = len(g.records)
	}

	records := make([]DmesgRecord, 0, end-start)
	for i := start; i < end; i++ {
		record := g.records[i]
		if !reader.Authorized {
			record.Message = redactedSummary(record)
		}
		records = append(records, record)
	}
	view.Records = records

	// Advance strictly past every returned sequence.
	reader.NextSeq = records[len(records)-1].Seq + 1
	return view, nil
}

// cursorNeedsResyncLocked reports whether a cursor cannot be read directly: its
// boot generation is stale or its next sequence was evicted by a ring wrap.
// The caller must hold g.mu.
func (g *DmesgCursorGuard) cursorNeedsResyncLocked(reader *readerState) bool {
	if reader.Generation != g.bootGen {
		return true
	}
	if oldest := g.oldestSeqLocked(); oldest != 0 && reader.NextSeq < oldest {
		return true
	}
	return false
}

// Resync repairs an invalid cursor by aligning it to the current boot and the
// oldest retained sequence. A cursor that is already readable reports
// ErrCursorValid and is left untouched.
func (g *DmesgCursorGuard) Resync(readerID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	reader, ok := g.readers[readerID]
	if !ok {
		return ErrReaderNotFound
	}
	if !g.cursorNeedsResyncLocked(reader) {
		return ErrCursorValid
	}

	targetGeneration := g.bootGen
	targetSeq := g.nextSeq
	if oldest := g.oldestSeqLocked(); oldest != 0 {
		targetSeq = oldest
	}

	reader.Generation = targetGeneration
	reader.NextSeq = targetSeq
	g.totalResyncs++
	return nil
}

// Cursor returns one reader's cursor.
func (g *DmesgCursorGuard) Cursor(readerID string) (DmesgCursor, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	reader, ok := g.readers[readerID]
	if !ok {
		return DmesgCursor{}, false
	}
	return DmesgCursor{
		ReaderID:       reader.ID,
		BootGeneration: reader.Generation,
		NextSeq:        reader.NextSeq,
		Authorized:     reader.Authorized,
	}, true
}

// Stats reports the boot, ring, readers and read counters.
func (g *DmesgCursorGuard) Stats() DmesgStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	authorized := 0
	for _, readerID := range g.readerOrder {
		if g.readers[readerID].Authorized {
			authorized++
		}
	}

	return DmesgStats{
		BootGeneration: g.bootGen,
		Buffered:       len(g.records),
		Readers:        len(g.readers),
		Authorized:     authorized,
		Records:        g.totalWritten,
		Reads:          g.totalReads,
		Resyncs:        g.totalResyncs,
	}
}

// Snapshot exports the boot, ring, readers, grants and cursors.
func (g *DmesgCursorGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := snapshotData{
		Magic:          snapshotMagic,
		Version:        snapshotVersion,
		BootGeneration: g.bootGen,
		NextSeq:        g.nextSeq,
		Records:        append([]DmesgRecord(nil), g.records...),
		Readers:        make([]snapshotReader, 0, len(g.readerOrder)),
		TotalWritten:   g.totalWritten,
		TotalReads:     g.totalReads,
		TotalResyncs:   g.totalResyncs,
	}
	for _, readerID := range g.readerOrder {
		reader := g.readers[readerID]
		snap.Readers = append(snap.Readers, snapshotReader{
			ID:         reader.ID,
			Generation: reader.Generation,
			NextSeq:    reader.NextSeq,
			Authorized: reader.Authorized,
		})
	}

	data, err := json.Marshal(&snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// validateSnapshot checks that a decoded envelope is one of ours and is
// internally consistent. It never inspects or mutates the live guard.
func validateSnapshot(snap *snapshotData) error {
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snap.BootGeneration <= 0 || snap.NextSeq == 0 {
		return ErrBadSnapshot
	}

	previousSeq := uint64(0)
	for i := range snap.Records {
		record := &snap.Records[i]
		if record.BootGeneration != snap.BootGeneration || record.Seq == 0 {
			return ErrBadSnapshot
		}
		if record.Seq <= previousSeq {
			return ErrBadSnapshot
		}
		previousSeq = record.Seq
	}
	if len(snap.Records) > 0 && snap.Records[len(snap.Records)-1].Seq != snap.NextSeq-1 {
		return ErrBadSnapshot
	}

	seen := make(map[string]struct{}, len(snap.Readers))
	for _, reader := range snap.Readers {
		if strings.TrimSpace(reader.ID) == "" || reader.Generation <= 0 || reader.NextSeq == 0 {
			return ErrBadSnapshot
		}
		if _, dup := seen[reader.ID]; dup {
			return ErrBadSnapshot
		}
		seen[reader.ID] = struct{}{}
	}
	return nil
}

// Restore replaces the whole guard state from a snapshot. Any unrecognisable
// or malformed payload leaves the existing guard content untouched.
func (g *DmesgCursorGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snap); err != nil {
		return err
	}

	readers := make(map[string]*readerState, len(snap.Readers))
	order := make([]string, 0, len(snap.Readers))
	for _, reader := range snap.Readers {
		readers[reader.ID] = &readerState{
			ID:         reader.ID,
			Generation: reader.Generation,
			NextSeq:    reader.NextSeq,
			Authorized: reader.Authorized,
		}
		order = append(order, reader.ID)
	}
	records := append([]DmesgRecord(nil), snap.Records...)

	g.mu.Lock()
	defer g.mu.Unlock()

	g.bootGen = snap.BootGeneration
	g.nextSeq = snap.NextSeq
	g.records = records
	g.readers = readers
	g.readerOrder = order
	g.totalWritten = snap.TotalWritten
	g.totalReads = snap.TotalReads
	g.totalResyncs = snap.TotalResyncs
	return nil
}

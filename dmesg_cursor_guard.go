package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// DmesgCursorGuard owns boot generations, the ring buffer and reader cursors.
type DmesgCursorGuard struct {
	cfg DmesgConfig
	mu  sync.Mutex
}

// NewDmesgCursorGuard builds an empty guard with the given bounds.
func NewDmesgCursorGuard(cfg DmesgConfig) *DmesgCursorGuard {
	return &DmesgCursorGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *DmesgCursorGuard) Config() DmesgConfig {
	return g.cfg
}

// StartBoot starts a new boot generation and clears the ring.
func (g *DmesgCursorGuard) StartBoot(generation int) error {
	return errNotImplemented
}

// Append writes one record into the ring, overwriting the oldest when full.
func (g *DmesgCursorGuard) Append(severity int, message string) (DmesgRecord, error) {
	return DmesgRecord{}, errNotImplemented
}

// RegisterReader creates one reader and its cursor.
func (g *DmesgCursorGuard) RegisterReader(readerID string) error {
	return errNotImplemented
}

// Grant authorises raw reads for one reader.
func (g *DmesgCursorGuard) Grant(readerID string) error {
	return errNotImplemented
}

// Revoke removes raw read authorisation for one reader.
func (g *DmesgCursorGuard) Revoke(readerID string) error {
	return errNotImplemented
}

// Read returns records after the reader cursor, redacted when unauthorised.
func (g *DmesgCursorGuard) Read(readerID string, max int) (DmesgReadView, error) {
	return DmesgReadView{}, errNotImplemented
}

// Resync aligns one cursor to the current boot and oldest retained sequence.
func (g *DmesgCursorGuard) Resync(readerID string) error {
	return errNotImplemented
}

// Cursor returns one reader's cursor.
func (g *DmesgCursorGuard) Cursor(readerID string) (DmesgCursor, bool) {
	return DmesgCursor{}, false
}

// Stats reports the boot, ring, readers and read counters.
func (g *DmesgCursorGuard) Stats() DmesgStats {
	return DmesgStats{}
}

// Snapshot exports the boot, ring, readers, grants and cursors.
func (g *DmesgCursorGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *DmesgCursorGuard) Restore(data []byte) error {
	return errNotImplemented
}

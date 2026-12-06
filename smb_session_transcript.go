package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while appending session establishment segments.
var (
	ErrInvalidSegment    = errors.New("invalid transcript segment")
	ErrUnexpectedSegment = errors.New("segment does not match the expected position")
	ErrDigestMismatch    = errors.New("transcript digest mismatch")
	ErrDialectMismatch   = errors.New("transcript dialect mismatch")
	ErrNoSharedDialect   = errors.New("no shared dialect")
	ErrChainIncomplete   = errors.New("transcript chain is incomplete")
	ErrChainComplete     = errors.New("transcript chain is complete")
	ErrChainBroken       = errors.New("transcript chain is broken")
	ErrTranscriptBudget  = errors.New("transcript byte budget exhausted")
	ErrBadSnapshot       = errors.New("malformed transcript snapshot")
)

// The four segments of the session establishment transcript, in the only
// order the chain accepts.
const (
	KindNegotiateRequest  = "negotiate_request"
	KindNegotiateResponse = "negotiate_response"
	KindSessionSetup1     = "session_setup_1"
	KindSessionSetup2     = "session_setup_2"
)

// TranscriptConfig carries the registered dialects and the byte budget.
type TranscriptConfig struct {
	SupportedDialects  []string
	MaxTranscriptBytes int
}

// Field is one ordered name/value pair of a transcript segment.
type Field struct {
	Name  string
	Value string
}

// Segment is one message of the transcript together with the rolling digest
// that covers every segment up to and including this one.
type Segment struct {
	Kind    string
	Dialect string
	Fields  []Field
	Digest  []byte
}

// TranscriptStatus describes the current state of the chain.
type TranscriptStatus struct {
	Phase         string
	Dialect       string
	Segments      int
	Digest        []byte
	Authenticated bool
}

// TranscriptStats reports the accepted and rejected segment counts.
type TranscriptStats struct {
	Appended int
	Rejected int
	Bytes    int
}

// SmbSessionTranscript owns one rolling transcript chain.
type SmbSessionTranscript struct {
	cfg TranscriptConfig
	mu  sync.Mutex
}

// NewSmbSessionTranscript builds an idle transcript with the given dialects
// and byte budget.
func NewSmbSessionTranscript(cfg TranscriptConfig) *SmbSessionTranscript {
	return &SmbSessionTranscript{cfg: cfg}
}

// Config returns the dialects and byte budget the transcript was built with.
func (t *SmbSessionTranscript) Config() TranscriptConfig {
	return t.cfg
}

// Negotiate starts the chain with the negotiate request segment and records
// the dialects proposed by the initiator.
func (t *SmbSessionTranscript) Negotiate(dialects []string, fields []Field) (Segment, error) {
	return Segment{}, errNotImplemented
}

// NegotiateReply selects one offered dialect and appends the negotiate
// response segment.
func (t *SmbSessionTranscript) NegotiateReply(dialect string, fields []Field) (Segment, error) {
	return Segment{}, errNotImplemented
}

// FirstSetup appends the first session setup segment.
func (t *SmbSessionTranscript) FirstSetup(fields []Field) (Segment, error) {
	return Segment{}, errNotImplemented
}

// SecondSetup appends the second session setup segment and completes the
// chain.
func (t *SmbSessionTranscript) SecondSetup(fields []Field) (Segment, error) {
	return Segment{}, errNotImplemented
}

// Append verifies and appends an externally built segment.
func (t *SmbSessionTranscript) Append(seg Segment) error {
	return errNotImplemented
}

// ExpectedDigest returns the digest the next segment must chain from.
func (t *SmbSessionTranscript) ExpectedDigest() []byte {
	return nil
}

// Status reports the current phase, dialect, segment count and digest.
func (t *SmbSessionTranscript) Status() TranscriptStatus {
	return TranscriptStatus{}
}

// Verify recomputes the whole chain.
func (t *SmbSessionTranscript) Verify() error {
	return errNotImplemented
}

// Stats reports the appended and rejected counts and the accumulated bytes.
func (t *SmbSessionTranscript) Stats() TranscriptStats {
	return TranscriptStats{}
}

// Snapshot exports the chain state.
func (t *SmbSessionTranscript) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the chain state from a snapshot.
func (t *SmbSessionTranscript) Restore(data []byte) error {
	return errNotImplemented
}

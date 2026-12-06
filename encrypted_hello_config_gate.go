package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering encrypted hello configs and while
// accepting outer hellos.
var (
	ErrInvalidConfig       = errors.New("invalid hello config")
	ErrConfigExists        = errors.New("config generation already registered")
	ErrStaleConfig         = errors.New("config generation is older than the active one")
	ErrPublicNameTaken     = errors.New("public name already registered")
	ErrConfigNotFound      = errors.New("config generation not found")
	ErrUnknownPublicName   = errors.New("outer hello public name is not registered")
	ErrDecryptFailed       = errors.New("encapsulated hello cannot be decrypted")
	ErrHandshakeComplete   = errors.New("handshake already accepted")
	ErrHandshakeClosed     = errors.New("handshake is closed")
	ErrUnexpectedHello     = errors.New("unexpected hello for the current phase")
	ErrHandshakeIncomplete = errors.New("handshake is not complete")
	ErrBadSnapshot         = errors.New("malformed hello snapshot")
)

// HelloConfig is one registered configuration generation. The public name is
// the only name the outer hello may expose; the inner name stays encapsulated.
type HelloConfig struct {
	PublicName string
	InnerName  string
	Generation int
	Key        []byte
}

// EncapsulatedHello is one masked copy of the inner hello for one generation.
type EncapsulatedHello struct {
	Generation int
	Payload    []byte
}

// OuterHello carries the public name and the per-generation encapsulated
// blocks.
type OuterHello struct {
	PublicName string
	Blocks     []EncapsulatedHello
}

// HelloResult reports the outcome of one outer hello.
type HelloResult struct {
	State      string
	Generation int
	InnerName  string
	Candidates []int
}

// HelloStats reports the registered configs and the accepted, candidate and
// rejected counts.
type HelloStats struct {
	Configs   int
	Accepted  int
	Candidate int
	Rejected  int
	ActiveGen int
}

// EncryptedHelloConfigGate owns the registered generations and the handshake
// phase of one connection.
type EncryptedHelloConfigGate struct {
	mu sync.Mutex
}

// NewEncryptedHelloConfigGate builds an empty gate.
func NewEncryptedHelloConfigGate() *EncryptedHelloConfigGate {
	return &EncryptedHelloConfigGate{}
}

// Config returns the configuration registered for one generation.
func (g *EncryptedHelloConfigGate) Config(gen int) (HelloConfig, bool) {
	return HelloConfig{}, false
}

// Configs returns every registered configuration ordered by generation.
func (g *EncryptedHelloConfigGate) Configs() []HelloConfig {
	return nil
}

// ActiveGeneration returns the newest registered generation, or zero when no
// configuration has been registered.
func (g *EncryptedHelloConfigGate) ActiveGeneration() int {
	return 0
}

// RegisterConfig registers one generation and makes it the active one.
func (g *EncryptedHelloConfigGate) RegisterConfig(cfg HelloConfig) error {
	return errNotImplemented
}

// BuildOuterHello builds an outer hello for the given generations. The public
// name is taken from the highest requested generation.
func (g *EncryptedHelloConfigGate) BuildOuterHello(generations []int) (OuterHello, error) {
	return OuterHello{}, errNotImplemented
}

// AcceptOuterHello accepts the first outer hello of a connection.
func (g *EncryptedHelloConfigGate) AcceptOuterHello(h OuterHello) (HelloResult, error) {
	return HelloResult{}, errNotImplemented
}

// AcceptCandidateHello accepts the single follow-up outer hello sent after a
// candidate list was returned.
func (g *EncryptedHelloConfigGate) AcceptCandidateHello(h OuterHello) (HelloResult, error) {
	return HelloResult{}, errNotImplemented
}

// ApplicationData reports whether application data may flow.
func (g *EncryptedHelloConfigGate) ApplicationData() error {
	return errNotImplemented
}

// State returns the current handshake phase.
func (g *EncryptedHelloConfigGate) State() string {
	return ""
}

// Stats returns the current counters.
func (g *EncryptedHelloConfigGate) Stats() HelloStats {
	return HelloStats{}
}

// Snapshot exports configs, active generation, phase and counters.
func (g *EncryptedHelloConfigGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the gate state from a snapshot.
func (g *EncryptedHelloConfigGate) Restore(data []byte) error {
	return errNotImplemented
}

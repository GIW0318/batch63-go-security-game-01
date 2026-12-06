package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering signers, accepting tree heads and
// verifying module records against the cached head.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrSignerExists       = errors.New("signer already registered")
	ErrSignerBudget       = errors.New("signer budget exhausted")
	ErrUnknownSigner      = errors.New("signer not registered")
	ErrBadSignature       = errors.New("signature does not match tree head")
	ErrTreeSizeRegression = errors.New("tree size moved backwards")
	ErrEquivocation       = errors.New("same tree size with a different root")
	ErrProofTooLong       = errors.New("proof longer than the configured bound")
	ErrProofInvalid       = errors.New("proof does not reach the head root")
	ErrProofConflict      = errors.New("cached node differs at the same level")
	ErrProofBudget        = errors.New("proof node cache budget exhausted")
	ErrHeadMissing        = errors.New("no accepted head at the requested size")
	ErrFrozen             = errors.New("module downloads are frozen")
	ErrNotFrozen          = errors.New("module downloads are not frozen")
	ErrBadSnapshot        = errors.New("malformed treehead guard snapshot")
)

// TreeheadConfig bounds the proof node cache, the head history, one proof and
// the signer set. A non-positive bound means the dimension is not bounded.
type TreeheadConfig struct {
	MaxProofNodes  int
	MaxHeadHistory int
	MaxProofLength int
	MaxSigners     int
}

// SignedTreehead is one candidate head as published by a signer.
type SignedTreehead struct {
	SignerID string
	Size     int64
	RootHash string
	Sig      string
}

// TreeheadRecord is one head the guard accepted.
type TreeheadRecord struct {
	SignerID string
	Size     int64
	RootHash string
}

// ProofNode is one node of a containment proof. Nodes must carry strictly
// increasing levels.
type ProofNode struct {
	Level int
	Hash  string
}

// GuardianStats reports what the guard accepted, cached and froze.
type GuardianStats struct {
	Heads           int
	CacheNodes      int
	CacheHits       int
	ConflictFreezes int
	Rejections      int
}

// SumdbTreeheadGuard owns the trusted signers, the accepted head history, the
// node cache and the per-module frozen marks.
type SumdbTreeheadGuard struct {
	cfg TreeheadConfig
	mu  sync.Mutex
}

// NewSumdbTreeheadGuard builds an empty guard with the given bounds.
func NewSumdbTreeheadGuard(cfg TreeheadConfig) *SumdbTreeheadGuard {
	return &SumdbTreeheadGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *SumdbTreeheadGuard) Config() TreeheadConfig {
	return g.cfg
}

// AddSigner adds one trusted signer with the key used for signature checks.
func (g *SumdbTreeheadGuard) AddSigner(signerID, key string) error {
	return errNotImplemented
}

// SignerCount returns the number of trusted signers.
func (g *SumdbTreeheadGuard) SignerCount() int {
	return 0
}

// SignatureFor renders the signature a signer is expected to publish for one
// head. It is the encoding both the guard and the peers use.
func (g *SumdbTreeheadGuard) SignatureFor(signerID, key, rootHash string, size int64) string {
	return ""
}

// CombineNodes folds the current root and one proof node into the next root.
func (g *SumdbTreeheadGuard) CombineNodes(left, right string) string {
	return ""
}

// AcceptTreehead validates and records one head, growing the tree or freezing
// the requesting module path on a conflicting head of the same size.
func (g *SumdbTreeheadGuard) AcceptTreehead(modulePath string, head SignedTreehead, proof []ProofNode) (TreeheadRecord, error) {
	return TreeheadRecord{}, errNotImplemented
}

// VerifyModule proves that one module record at the given tree size belongs to
// the accepted head, reusing cached proof nodes where possible.
func (g *SumdbTreeheadGuard) VerifyModule(modulePath, recordHash string, size int64, proof []ProofNode) error {
	return errNotImplemented
}

// LookupHead returns the retained head accepted at exactly size.
func (g *SumdbTreeheadGuard) LookupHead(size int64) (TreeheadRecord, bool) {
	return TreeheadRecord{}, false
}

// CurrentHead returns the newest accepted head.
func (g *SumdbTreeheadGuard) CurrentHead() (TreeheadRecord, bool) {
	return TreeheadRecord{}, false
}

// Freeze stops module downloads for one module path.
func (g *SumdbTreeheadGuard) Freeze(modulePath string) error {
	return errNotImplemented
}

// Unfreeze lifts the frozen mark of one module path.
func (g *SumdbTreeheadGuard) Unfreeze(modulePath string) error {
	return errNotImplemented
}

// IsFrozen reports whether module downloads are frozen for one module path.
func (g *SumdbTreeheadGuard) IsFrozen(modulePath string) bool {
	return false
}

// Stats reports accepted heads, cache occupancy and freeze counters.
func (g *SumdbTreeheadGuard) Stats() GuardianStats {
	return GuardianStats{}
}

// Snapshot exports signers, heads, node cache, frozen marks and counters.
func (g *SumdbTreeheadGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *SumdbTreeheadGuard) Restore(data []byte) error {
	return errNotImplemented
}

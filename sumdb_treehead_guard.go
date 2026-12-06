package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
)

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

// cacheKey identifies one cached proof node by tree size and level.
type cacheKey struct {
	size  int64
	level int
}

// SumdbTreeheadGuard owns the trusted signers, the accepted head history, the
// node cache and the per-module frozen marks.
type SumdbTreeheadGuard struct {
	cfg             TreeheadConfig
	mu              sync.Mutex
	signers         map[string]string
	heads           []TreeheadRecord
	cache           map[cacheKey]string
	frozen          map[string]bool
	cacheHits       int
	conflictFreezes int
	rejections      int
}

// NewSumdbTreeheadGuard builds an empty guard with the given bounds.
func NewSumdbTreeheadGuard(cfg TreeheadConfig) *SumdbTreeheadGuard {
	return &SumdbTreeheadGuard{
		cfg:     cfg,
		signers: make(map[string]string),
		cache:   make(map[cacheKey]string),
		frozen:  make(map[string]bool),
	}
}

// Config returns the bounds the guard was built with.
func (g *SumdbTreeheadGuard) Config() TreeheadConfig {
	return g.cfg
}

// AddSigner adds one trusted signer with the key used for signature checks.
func (g *SumdbTreeheadGuard) AddSigner(signerID, key string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if signerID == "" || key == "" {
		return ErrInvalidRequest
	}
	if _, ok := g.signers[signerID]; ok {
		return ErrSignerExists
	}
	if g.cfg.MaxSigners > 0 && len(g.signers) >= g.cfg.MaxSigners {
		return ErrSignerBudget
	}
	g.signers[signerID] = key
	return nil
}

// SignerCount returns the number of trusted signers.
func (g *SumdbTreeheadGuard) SignerCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.signers)
}

// SignatureFor renders the signature a signer is expected to publish for one
// head. It is the encoding both the guard and the peers use.
func (g *SumdbTreeheadGuard) SignatureFor(signerID, key, rootHash string, size int64) string {
	sum := sha256.Sum256([]byte("sig\x00" + signerID + "\x00" + key + "\x00" + rootHash + "\x00" + strconv.FormatInt(size, 10)))
	return hex.EncodeToString(sum[:])
}

// CombineNodes folds the current root and one proof node into the next root.
func (g *SumdbTreeheadGuard) CombineNodes(left, right string) string {
	sum := sha256.Sum256([]byte("node\x00" + left + "\x00" + right))
	return hex.EncodeToString(sum[:])
}

// reject counts one refused submission and reports why.
func (g *SumdbTreeheadGuard) reject(err error) (TreeheadRecord, error) {
	g.rejections++
	return TreeheadRecord{}, err
}

// AcceptTreehead validates and records one head, growing the tree or freezing
// the requesting module path on a conflicting head of the same size.
func (g *SumdbTreeheadGuard) AcceptTreehead(modulePath string, head SignedTreehead, proof []ProofNode) (TreeheadRecord, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if modulePath == "" || head.Size <= 0 || head.RootHash == "" {
		return g.reject(ErrInvalidRequest)
	}
	if g.frozen[modulePath] {
		return g.reject(ErrFrozen)
	}
	key, ok := g.signers[head.SignerID]
	if !ok {
		return g.reject(ErrUnknownSigner)
	}
	if head.Sig == "" || head.Sig != g.SignatureFor(head.SignerID, key, head.RootHash, head.Size) {
		return g.reject(ErrBadSignature)
	}

	record := TreeheadRecord{SignerID: head.SignerID, Size: head.Size, RootHash: head.RootHash}

	if len(g.heads) == 0 {
		if len(proof) != 0 {
			return g.reject(ErrProofInvalid)
		}
		g.heads = append(g.heads, record)
		return record, nil
	}

	current := g.heads[len(g.heads)-1]
	if head.Size < current.Size {
		return g.reject(ErrTreeSizeRegression)
	}
	if head.Size == current.Size {
		if head.RootHash == current.RootHash {
			return current, nil
		}
		g.frozen[modulePath] = true
		g.conflictFreezes++
		return g.reject(ErrEquivocation)
	}

	if g.cfg.MaxProofLength > 0 && len(proof) > g.cfg.MaxProofLength {
		return g.reject(ErrProofTooLong)
	}
	folded := current.RootHash
	prevLevel := -1
	for _, node := range proof {
		if node.Level <= prevLevel || node.Hash == "" {
			return g.reject(ErrProofInvalid)
		}
		prevLevel = node.Level
		folded = g.CombineNodes(folded, node.Hash)
	}
	if folded != head.RootHash {
		return g.reject(ErrProofInvalid)
	}

	newNodes := make(map[cacheKey]string, len(proof))
	for _, node := range proof {
		k := cacheKey{size: head.Size, level: node.Level}
		if existing, ok := g.cache[k]; ok {
			if existing != node.Hash {
				return g.reject(ErrProofConflict)
			}
			continue
		}
		newNodes[k] = node.Hash
	}
	if g.cfg.MaxProofNodes > 0 && len(g.cache)+len(newNodes) > g.cfg.MaxProofNodes {
		return g.reject(ErrProofBudget)
	}

	g.heads = append(g.heads, record)
	if g.cfg.MaxHeadHistory > 0 && len(g.heads) > g.cfg.MaxHeadHistory {
		g.heads = g.heads[len(g.heads)-g.cfg.MaxHeadHistory:]
	}
	for k, hash := range newNodes {
		g.cache[k] = hash
	}
	return record, nil
}

// VerifyModule proves that one module record at the given tree size belongs to
// the accepted head, reusing cached proof nodes where possible.
func (g *SumdbTreeheadGuard) VerifyModule(modulePath, recordHash string, size int64, proof []ProofNode) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if modulePath == "" || recordHash == "" || size <= 0 {
		return ErrInvalidRequest
	}
	if g.frozen[modulePath] {
		return ErrFrozen
	}
	var head TreeheadRecord
	found := false
	for _, record := range g.heads {
		if record.Size == size {
			head = record
			found = true
		}
	}
	if !found {
		return ErrHeadMissing
	}

	folded := recordHash
	prevLevel := -1
	for _, node := range proof {
		if node.Level <= prevLevel || node.Hash == "" {
			return ErrProofInvalid
		}
		prevLevel = node.Level
		if cached, ok := g.cache[cacheKey{size: size, level: node.Level}]; ok {
			if cached != node.Hash {
				return ErrProofConflict
			}
			g.cacheHits++
		}
		folded = g.CombineNodes(folded, node.Hash)
	}
	if folded != head.RootHash {
		return ErrProofInvalid
	}
	return nil
}

// LookupHead returns the retained head accepted at exactly size.
func (g *SumdbTreeheadGuard) LookupHead(size int64) (TreeheadRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, record := range g.heads {
		if record.Size == size {
			return record, true
		}
	}
	return TreeheadRecord{}, false
}

// CurrentHead returns the newest accepted head.
func (g *SumdbTreeheadGuard) CurrentHead() (TreeheadRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.heads) == 0 {
		return TreeheadRecord{}, false
	}
	return g.heads[len(g.heads)-1], true
}

// Freeze stops module downloads for one module path.
func (g *SumdbTreeheadGuard) Freeze(modulePath string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if modulePath == "" {
		return ErrInvalidRequest
	}
	g.frozen[modulePath] = true
	return nil
}

// Unfreeze lifts the frozen mark of one module path.
func (g *SumdbTreeheadGuard) Unfreeze(modulePath string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if modulePath == "" {
		return ErrInvalidRequest
	}
	if !g.frozen[modulePath] {
		return ErrNotFrozen
	}
	delete(g.frozen, modulePath)
	return nil
}

// IsFrozen reports whether module downloads are frozen for one module path.
func (g *SumdbTreeheadGuard) IsFrozen(modulePath string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.frozen[modulePath]
}

// Stats reports accepted heads, cache occupancy and freeze counters.
func (g *SumdbTreeheadGuard) Stats() GuardianStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return GuardianStats{
		Heads:           len(g.heads),
		CacheNodes:      len(g.cache),
		CacheHits:       g.cacheHits,
		ConflictFreezes: g.conflictFreezes,
		Rejections:      g.rejections,
	}
}

type snapshotCacheEntry struct {
	Size  int64  `json:"size"`
	Level int    `json:"level"`
	Hash  string `json:"hash"`
}

type snapshotState struct {
	Version         int                  `json:"version"`
	Signers         map[string]string    `json:"signers"`
	Heads           []TreeheadRecord     `json:"heads"`
	Cache           []snapshotCacheEntry `json:"cache"`
	Frozen          map[string]bool      `json:"frozen"`
	CacheHits       int                  `json:"cacheHits"`
	ConflictFreezes int                  `json:"conflictFreezes"`
	Rejections      int                  `json:"rejections"`
}

const snapshotVersion = 1

// Snapshot exports signers, heads, node cache, frozen marks and counters.
func (g *SumdbTreeheadGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := snapshotState{
		Version:         snapshotVersion,
		Signers:         make(map[string]string, len(g.signers)),
		Heads:           append([]TreeheadRecord(nil), g.heads...),
		Cache:           make([]snapshotCacheEntry, 0, len(g.cache)),
		Frozen:          make(map[string]bool, len(g.frozen)),
		CacheHits:       g.cacheHits,
		ConflictFreezes: g.conflictFreezes,
		Rejections:      g.rejections,
	}
	for id, key := range g.signers {
		state.Signers[id] = key
	}
	for k, hash := range g.cache {
		state.Cache = append(state.Cache, snapshotCacheEntry{Size: k.size, Level: k.level, Hash: hash})
	}
	for path, frozen := range g.frozen {
		state.Frozen[path] = frozen
	}
	return json.Marshal(state)
}

// Restore replaces the whole guard state from a snapshot.
func (g *SumdbTreeheadGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	signers := make(map[string]string, len(state.Signers))
	for id, key := range state.Signers {
		signers[id] = key
	}
	cache := make(map[cacheKey]string, len(state.Cache))
	for _, entry := range state.Cache {
		cache[cacheKey{size: entry.Size, level: entry.Level}] = entry.Hash
	}
	frozen := make(map[string]bool, len(state.Frozen))
	for path, mark := range state.Frozen {
		frozen[path] = mark
	}
	heads := append([]TreeheadRecord(nil), state.Heads...)

	g.mu.Lock()
	defer g.mu.Unlock()
	g.signers = signers
	g.heads = heads
	g.cache = cache
	g.frozen = frozen
	g.cacheHits = state.CacheHits
	g.conflictFreezes = state.ConflictFreezes
	g.rejections = state.Rejections
	return nil
}

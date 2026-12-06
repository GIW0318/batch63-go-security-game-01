package task

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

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

const (
	stateIdle          = "idle"
	stateCandidateSent = "candidate_sent"
	stateAccepted      = "accepted"
	stateRejected      = "rejected"

	snapshotVersion   = 1
	sealFormatVersion = byte(1)
	sealNonceSize     = 12
	sealGCMTagSize    = 16
	sealDomain        = "gsb/batch63-go-safety-net-01/encrypted-hello-config-gate/v1"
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
	mu             sync.Mutex
	configs        map[int]HelloConfig
	publicNames    map[string]int
	activeGen      int
	state          string
	acceptedCount  int
	candidateCount int
	rejectedCount  int
}

type sealedHelloPlaintext struct {
	Version    int    `json:"version"`
	Generation int    `json:"generation"`
	InnerName  string `json:"inner_name"`
}

type snapshotDocument struct {
	Version          int           `json:"version"`
	ActiveGeneration int           `json:"active_generation"`
	State            string        `json:"state"`
	Configs          []HelloConfig `json:"configs"`
	Stats            HelloStats    `json:"stats"`
}

type restoredSnapshot struct {
	configs        map[int]HelloConfig
	publicNames    map[string]int
	activeGen      int
	state          string
	acceptedCount  int
	candidateCount int
	rejectedCount  int
}

type decryptableHello struct {
	config    HelloConfig
	plaintext sealedHelloPlaintext
}

// NewEncryptedHelloConfigGate builds an empty gate.
func NewEncryptedHelloConfigGate() *EncryptedHelloConfigGate {
	return &EncryptedHelloConfigGate{
		configs:     make(map[int]HelloConfig),
		publicNames: make(map[string]int),
		state:       stateIdle,
	}
}

func (g *EncryptedHelloConfigGate) ensureLocked() {
	if g.configs == nil {
		g.configs = make(map[int]HelloConfig)
	}
	if g.publicNames == nil {
		g.publicNames = make(map[string]int)
	}
	if g.state == "" {
		g.state = stateIdle
	}
}

func cloneHelloConfig(cfg HelloConfig) HelloConfig {
	cloned := cfg
	if cfg.Key != nil {
		cloned.Key = append(make([]byte, 0, len(cfg.Key)), cfg.Key...)
	}
	return cloned
}

func validateHelloConfig(cfg HelloConfig) error {
	if cfg.PublicName == "" || cfg.InnerName == "" || cfg.Generation <= 0 || len(cfg.Key) < 16 {
		return ErrInvalidConfig
	}
	return nil
}

func sortedConfigGenerations(configs map[int]HelloConfig) []int {
	generations := make([]int, 0, len(configs))
	for generation := range configs {
		generations = append(generations, generation)
	}
	sort.Ints(generations)
	return generations
}

func (g *EncryptedHelloConfigGate) configsSortedLocked() []HelloConfig {
	generations := sortedConfigGenerations(g.configs)
	configs := make([]HelloConfig, 0, len(generations))
	for _, generation := range generations {
		configs = append(configs, cloneHelloConfig(g.configs[generation]))
	}
	return configs
}

func (g *EncryptedHelloConfigGate) statsLocked() HelloStats {
	return HelloStats{
		Configs:   len(g.configs),
		Accepted:  g.acceptedCount,
		Candidate: g.candidateCount,
		Rejected:  g.rejectedCount,
		ActiveGen: g.activeGen,
	}
}

func deriveBlockKey(secret []byte, generation int) []byte {
	hasher := sha256.New()
	_, _ = hasher.Write([]byte(sealDomain + ":key"))
	var generationBytes [8]byte
	binary.BigEndian.PutUint64(generationBytes[:], uint64(generation))
	_, _ = hasher.Write(generationBytes[:])
	_, _ = hasher.Write(secret)
	return hasher.Sum(nil)
}

func deriveDeterministicNonce(blockKey []byte, generation int, plaintext []byte) []byte {
	hasher := sha256.New()
	_, _ = hasher.Write([]byte(sealDomain + ":nonce"))
	_, _ = hasher.Write(blockKey)
	var generationBytes [8]byte
	binary.BigEndian.PutUint64(generationBytes[:], uint64(generation))
	_, _ = hasher.Write(generationBytes[:])
	_, _ = hasher.Write(plaintext)
	sum := hasher.Sum(nil)
	return append(make([]byte, 0, sealNonceSize), sum[:sealNonceSize]...)
}

func sealHello(cfg HelloConfig, generation int) ([]byte, error) {
	plaintext, err := json.Marshal(sealedHelloPlaintext{
		Version:    int(sealFormatVersion),
		Generation: generation,
		InnerName:  cfg.InnerName,
	})
	if err != nil {
		return nil, err
	}

	blockKey := deriveBlockKey(cfg.Key, generation)
	blockCipher, err := aes.NewCipher(blockKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blockCipher)
	if err != nil {
		return nil, err
	}

	nonce := deriveDeterministicNonce(blockKey, generation, plaintext)
	sealed := gcm.Seal(nil, nonce, plaintext, []byte(sealDomain+":aad"))

	payload := make([]byte, 0, 1+sealNonceSize+len(sealed))
	payload = append(payload, sealFormatVersion)
	payload = append(payload, nonce...)
	payload = append(payload, sealed...)
	return payload, nil
}

func openHello(payload []byte, cfg HelloConfig, generation int) (sealedHelloPlaintext, error) {
	var plaintext sealedHelloPlaintext
	minimumLength := 1 + sealNonceSize + sealGCMTagSize
	if len(payload) < minimumLength || payload[0] != sealFormatVersion {
		return plaintext, ErrDecryptFailed
	}

	nonce := append(make([]byte, 0, sealNonceSize), payload[1:1+sealNonceSize]...)
	ciphertext := payload[1+sealNonceSize:]
	blockKey := deriveBlockKey(cfg.Key, generation)
	blockCipher, err := aes.NewCipher(blockKey)
	if err != nil {
		return plaintext, ErrDecryptFailed
	}
	gcm, err := cipher.NewGCM(blockCipher)
	if err != nil {
		return plaintext, ErrDecryptFailed
	}

	rawPlaintext, err := gcm.Open(nil, nonce, ciphertext, []byte(sealDomain+":aad"))
	if err != nil {
		return plaintext, ErrDecryptFailed
	}
	if err := json.Unmarshal(rawPlaintext, &plaintext); err != nil {
		return plaintext, ErrDecryptFailed
	}
	if plaintext.Version != int(sealFormatVersion) ||
		plaintext.Generation != generation ||
		plaintext.InnerName == "" ||
		plaintext.InnerName != cfg.InnerName {
		return plaintext, ErrDecryptFailed
	}
	return plaintext, nil
}

func (g *EncryptedHelloConfigGate) chooseDecryptableLocked(h OuterHello) (decryptableHello, bool) {
	blocks := append(make([]EncapsulatedHello, 0, len(h.Blocks)), h.Blocks...)
	sort.SliceStable(blocks, func(i, j int) bool {
		return blocks[i].Generation > blocks[j].Generation
	})

	for _, block := range blocks {
		cfg, ok := g.configs[block.Generation]
		if !ok {
			continue
		}
		plaintext, err := openHello(block.Payload, cfg, block.Generation)
		if err != nil {
			continue
		}
		return decryptableHello{config: cloneHelloConfig(cfg), plaintext: plaintext}, true
	}
	return decryptableHello{}, false
}

func (g *EncryptedHelloConfigGate) rejectLocked() HelloResult {
	g.state = stateRejected
	g.rejectedCount++
	return HelloResult{State: stateRejected}
}

// Config returns the configuration registered for one generation.
func (g *EncryptedHelloConfigGate) Config(gen int) (HelloConfig, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	cfg, ok := g.configs[gen]
	if !ok {
		return HelloConfig{}, false
	}
	return cloneHelloConfig(cfg), true
}

// Configs returns every registered configuration ordered by generation.
func (g *EncryptedHelloConfigGate) Configs() []HelloConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()
	return g.configsSortedLocked()
}

// ActiveGeneration returns the newest registered generation, or zero when no
// configuration has been registered.
func (g *EncryptedHelloConfigGate) ActiveGeneration() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()
	return g.activeGen
}

// RegisterConfig registers one generation and makes it the active one.
func (g *EncryptedHelloConfigGate) RegisterConfig(cfg HelloConfig) error {
	if err := validateHelloConfig(cfg); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	if _, exists := g.configs[cfg.Generation]; exists {
		return ErrConfigExists
	}
	if owner, exists := g.publicNames[cfg.PublicName]; exists && owner != cfg.Generation {
		return ErrPublicNameTaken
	}
	if cfg.Generation <= g.activeGen {
		return ErrStaleConfig
	}

	stored := cloneHelloConfig(cfg)
	g.configs[cfg.Generation] = stored
	g.publicNames[cfg.PublicName] = cfg.Generation
	g.activeGen = cfg.Generation
	return nil
}

// BuildOuterHello builds an outer hello for the given generations. The public
// name is taken from the highest requested generation.
func (g *EncryptedHelloConfigGate) BuildOuterHello(generations []int) (OuterHello, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	if len(generations) == 0 {
		return OuterHello{}, ErrInvalidConfig
	}

	requested := make([]HelloConfig, len(generations))
	highestGeneration := 0
	for index, generation := range generations {
		cfg, ok := g.configs[generation]
		if !ok {
			return OuterHello{}, ErrConfigNotFound
		}
		requested[index] = cfg
		if generation > highestGeneration {
			highestGeneration = generation
		}
	}

	publicName := g.configs[highestGeneration].PublicName
	blocks := make([]EncapsulatedHello, 0, len(generations))
	for index, generation := range generations {
		payload, err := sealHello(requested[index], generation)
		if err != nil {
			return OuterHello{}, err
		}
		blocks = append(blocks, EncapsulatedHello{
			Generation: generation,
			Payload:    payload,
		})
	}

	return OuterHello{
		PublicName: publicName,
		Blocks:     blocks,
	}, nil
}

// AcceptOuterHello accepts the first outer hello of a connection.
func (g *EncryptedHelloConfigGate) AcceptOuterHello(h OuterHello) (HelloResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	switch g.state {
	case stateAccepted:
		return HelloResult{}, ErrHandshakeComplete
	case stateCandidateSent:
		return HelloResult{}, ErrUnexpectedHello
	case stateRejected:
		return HelloResult{}, ErrHandshakeClosed
	}

	if _, ok := g.publicNames[h.PublicName]; !ok {
		return g.rejectLocked(), ErrUnknownPublicName
	}

	chosen, ok := g.chooseDecryptableLocked(h)
	if !ok {
		return g.rejectLocked(), ErrDecryptFailed
	}

	if chosen.config.Generation == g.activeGen {
		g.state = stateAccepted
		g.acceptedCount++
		return HelloResult{
			State:      stateAccepted,
			Generation: chosen.config.Generation,
			InnerName:  chosen.plaintext.InnerName,
			Candidates: []int{},
		}, nil
	}

	g.state = stateCandidateSent
	g.candidateCount++
	return HelloResult{
		State:      stateCandidateSent,
		Candidates: []int{g.activeGen},
	}, nil
}

// AcceptCandidateHello accepts the single follow-up outer hello sent after a
// candidate list was returned.
func (g *EncryptedHelloConfigGate) AcceptCandidateHello(h OuterHello) (HelloResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	switch g.state {
	case stateIdle:
		return HelloResult{}, ErrUnexpectedHello
	case stateAccepted:
		return HelloResult{}, ErrHandshakeComplete
	case stateRejected:
		return HelloResult{}, ErrHandshakeClosed
	}

	if _, ok := g.publicNames[h.PublicName]; !ok {
		return g.rejectLocked(), ErrUnknownPublicName
	}

	activeConfig := g.configs[g.activeGen]
	chosen, ok := g.chooseDecryptableLocked(h)
	if !ok {
		return g.rejectLocked(), ErrDecryptFailed
	}
	if chosen.config.Generation != g.activeGen || h.PublicName != activeConfig.PublicName {
		return g.rejectLocked(), ErrStaleConfig
	}

	g.state = stateAccepted
	g.acceptedCount++
	return HelloResult{
		State:      stateAccepted,
		Generation: g.activeGen,
		InnerName:  chosen.plaintext.InnerName,
		Candidates: []int{},
	}, nil
}

// ApplicationData reports whether application data may flow.
func (g *EncryptedHelloConfigGate) ApplicationData() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	switch g.state {
	case stateAccepted:
		return nil
	case stateIdle, stateCandidateSent:
		return ErrHandshakeIncomplete
	case stateRejected:
		return ErrHandshakeClosed
	default:
		return ErrHandshakeIncomplete
	}
}

// State returns the current handshake phase.
func (g *EncryptedHelloConfigGate) State() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()
	return g.state
}

// Stats returns the current counters.
func (g *EncryptedHelloConfigGate) Stats() HelloStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()
	return g.statsLocked()
}

func decodeSnapshot(data []byte) (restoredSnapshot, error) {
	var snapshot restoredSnapshot
	if len(bytes.TrimSpace(data)) == 0 {
		return snapshot, ErrBadSnapshot
	}

	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return snapshot, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if document.ActiveGeneration <= 0 || len(document.Configs) == 0 {
		return snapshot, fmt.Errorf("%w: active generation is missing", ErrBadSnapshot)
	}
	if document.State != stateIdle &&
		document.State != stateCandidateSent &&
		document.State != stateAccepted &&
		document.State != stateRejected {
		return snapshot, fmt.Errorf("%w: unknown handshake state", ErrBadSnapshot)
	}
	if document.Stats.Accepted < 0 || document.Stats.Candidate < 0 || document.Stats.Rejected < 0 {
		return snapshot, fmt.Errorf("%w: invalid counters", ErrBadSnapshot)
	}

	configs := make(map[int]HelloConfig, len(document.Configs))
	publicNames := make(map[string]int, len(document.Configs))
	highestGeneration := 0
	for _, cfg := range document.Configs {
		if err := validateHelloConfig(cfg); err != nil {
			return snapshot, fmt.Errorf("%w: invalid snapshot configuration", ErrBadSnapshot)
		}
		if _, exists := configs[cfg.Generation]; exists {
			return snapshot, fmt.Errorf("%w: duplicate generation", ErrBadSnapshot)
		}
		if owner, exists := publicNames[cfg.PublicName]; exists && owner != cfg.Generation {
			return snapshot, fmt.Errorf("%w: duplicate public name", ErrBadSnapshot)
		}

		configs[cfg.Generation] = cloneHelloConfig(cfg)
		publicNames[cfg.PublicName] = cfg.Generation
		if cfg.Generation > highestGeneration {
			highestGeneration = cfg.Generation
		}
	}

	activeConfig, exists := configs[document.ActiveGeneration]
	if !exists {
		return snapshot, fmt.Errorf("%w: active generation does not exist", ErrBadSnapshot)
	}
	if document.ActiveGeneration != highestGeneration {
		return snapshot, fmt.Errorf("%w: active generation is not the newest generation", ErrBadSnapshot)
	}

	snapshot.configs = configs
	snapshot.publicNames = publicNames
	snapshot.activeGen = activeConfig.Generation
	snapshot.state = document.State
	snapshot.acceptedCount = document.Stats.Accepted
	snapshot.candidateCount = document.Stats.Candidate
	snapshot.rejectedCount = document.Stats.Rejected
	return snapshot, nil
}

// Snapshot exports configs, active generation, phase and counters.
func (g *EncryptedHelloConfigGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	document := snapshotDocument{
		Version:          snapshotVersion,
		ActiveGeneration: g.activeGen,
		State:            g.state,
		Configs:          g.configsSortedLocked(),
		Stats:            g.statsLocked(),
	}
	data, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the gate state from a snapshot.
func (g *EncryptedHelloConfigGate) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	g.configs = restored.configs
	g.publicNames = restored.publicNames
	g.activeGen = restored.activeGen
	g.state = restored.state
	g.acceptedCount = restored.acceptedCount
	g.candidateCount = restored.candidateCount
	g.rejectedCount = restored.rejectedCount
	return nil
}

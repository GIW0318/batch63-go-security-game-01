package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while tightening the formatting policy and rendering kernel
// pointers.
var (
	ErrInvalidStrength = errors.New("unknown policy strength")
	ErrStrengthRelax   = errors.New("policy strength cannot be relaxed")
	ErrInvalidRequest  = errors.New("invalid format request")
	ErrBadSnapshot     = errors.New("malformed pointer format snapshot")
)

// KptrConfig carries the bounds on salt length, request context length and the
// number of format calls in one boot. Non-positive values mean no bound.
type KptrConfig struct {
	MaxSaltLength    int
	MaxContextLength int
	MaxFormatCalls   int
}

// PolicyStrength is the monotonic formatting policy strength of one boot.
type PolicyStrength int

// Policy strengths from the loosest to the strictest.
const (
	StrengthPermissive PolicyStrength = iota
	StrengthRestricted
	StrengthStrict
)

// OutputMode is one pointer rendering mode.
type OutputMode string

// Pointer output modes.
const (
	ModePlaintext OutputMode = "plaintext"
	ModeHashed    OutputMode = "hashed"
	ModeHidden    OutputMode = "hidden"
)

// FormatRequest is one pointer formatting request.
type FormatRequest struct {
	Pointer       uint64
	Privilege     int
	WantPlaintext bool
	Context       string
}

// FormatResult is the fixed width rendering of one pointer.
type FormatResult struct {
	Mode     OutputMode
	Rendered string
}

// KptrStats reports boot salt, policy and rendering counters.
type KptrStats struct {
	BootSaltLength int
	Strength       PolicyStrength
	HiddenMarks    int
	Formatted      uint64
	Plaintext      uint64
	Hashed         uint64
	Hidden         uint64
	Refused        uint64
}

const (
	// outputWidth is the fixed character width of every rendered pointer.
	outputWidth = 16
	// hiddenPlaceholder is the fixed 16-character replacement used for
	// hidden, refused and invalid renders. It never encodes pointer bits.
	hiddenPlaceholder = "kptr-hidden-0000"

	snapshotMagic   = "gsb/batch63-go-safety-sys-13/kptr-format-policy-guard"
	snapshotVersion = 1
	hashDomain      = "kptr-format-hash/1"
)

// KptrFormatPolicyGuard owns the per-boot salt, the monotonic policy strength,
// the hidden pointer set and the rendering counters.
type KptrFormatPolicyGuard struct {
	salt string
	cfg  KptrConfig
	mu   sync.Mutex

	strength      PolicyStrength
	hidden        map[uint64]struct{}
	formatted     uint64
	plaintext     uint64
	hashed        uint64
	hiddenRenders uint64
	refused       uint64
}

// NewKptrFormatPolicyGuard builds a guard for one boot with the given salt.
// The salt is fixed for the boot and truncated by bytes when it exceeds
// cfg.MaxSaltLength; a non-positive bound means no truncation.
func NewKptrFormatPolicyGuard(bootSalt string, cfg KptrConfig) *KptrFormatPolicyGuard {
	return &KptrFormatPolicyGuard{
		salt:     effectiveSalt(bootSalt, cfg.MaxSaltLength),
		cfg:      cfg,
		strength: StrengthPermissive,
		hidden:   make(map[uint64]struct{}),
	}
}

func effectiveSalt(salt string, maxSaltLength int) string {
	if maxSaltLength > 0 && len(salt) > maxSaltLength {
		return salt[:maxSaltLength]
	}
	return salt
}

// Config returns the bounds the guard was built with.
func (g *KptrFormatPolicyGuard) Config() KptrConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// BootSalt returns the effective salt of this boot.
func (g *KptrFormatPolicyGuard) BootSalt() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.salt
}

// Strength returns the policy strength currently in force.
func (g *KptrFormatPolicyGuard) Strength() PolicyStrength {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.strength
}

func validStrength(strength PolicyStrength) bool {
	return strength == StrengthPermissive ||
		strength == StrengthRestricted ||
		strength == StrengthStrict
}

// Tighten raises the policy strength; relaxing it is rejected. Tightening to
// the current strength is a successful no-op.
func (g *KptrFormatPolicyGuard) Tighten(to PolicyStrength) error {
	if !validStrength(to) {
		return ErrInvalidStrength
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if to < g.strength {
		return ErrStrengthRelax
	}
	g.strength = to
	return nil
}

// Hide marks one pointer so that every rendering of it is hidden.
func (g *KptrFormatPolicyGuard) Hide(pointer uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.hidden[pointer] = struct{}{}
	return nil
}

// IsHidden reports whether one pointer is marked hidden.
func (g *KptrFormatPolicyGuard) IsHidden(pointer uint64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.hidden[pointer]
	return ok
}

// ModeFor reports the mode Format would use, without rendering or counting.
// It deliberately ignores the call budget: the budget only forces a hidden
// placeholder inside Format after the limit is reached.
func (g *KptrFormatPolicyGuard) ModeFor(req FormatRequest) OutputMode {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.decideModeLocked(req)
}

// Format renders one pointer with fixed width output.
func (g *KptrFormatPolicyGuard) Format(req FormatRequest) (FormatResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validRequestLocked(req, g.cfg) {
		return FormatResult{Mode: ModeHidden, Rendered: hiddenPlaceholder}, ErrInvalidRequest
	}

	if g.cfg.MaxFormatCalls > 0 && g.formatted >= uint64(g.cfg.MaxFormatCalls) {
		g.refused++
		g.hiddenRenders++
		return FormatResult{Mode: ModeHidden, Rendered: hiddenPlaceholder}, nil
	}

	mode := g.decideModeLocked(req)
	rendered := g.renderLocked(mode, req.Pointer)

	g.formatted++
	switch mode {
	case ModePlaintext:
		g.plaintext++
	case ModeHashed:
		g.hashed++
	case ModeHidden:
		g.hiddenRenders++
	}
	return FormatResult{Mode: mode, Rendered: rendered}, nil
}

// decideModeLocked is the single policy decision point. The strength read and
// the mode selection happen while holding g.mu, so a concurrent Tighten can
// never leave a request on the plaintext path after the strength has risen.
func (g *KptrFormatPolicyGuard) decideModeLocked(req FormatRequest) OutputMode {
	if _, ok := g.hidden[req.Pointer]; ok {
		return ModeHidden
	}
	if req.WantPlaintext && g.plaintextAllowedLocked(req.Privilege) {
		return ModePlaintext
	}
	return ModeHashed
}

// plaintextAllowedLocked encodes the privilege floor for each strength.
// Strict has no plaintext exception at any privilege level.
func (g *KptrFormatPolicyGuard) plaintextAllowedLocked(privilege int) bool {
	switch g.strength {
	case StrengthPermissive:
		return privilege >= 1
	case StrengthRestricted:
		return privilege >= 2
	case StrengthStrict:
		return false
	default:
		return false
	}
}

func validRequestLocked(req FormatRequest, cfg KptrConfig) bool {
	if req.Context == "" {
		return false
	}
	if cfg.MaxContextLength > 0 && len(req.Context) > cfg.MaxContextLength {
		return false
	}
	return req.Privilege >= 0
}

func (g *KptrFormatPolicyGuard) renderLocked(mode OutputMode, pointer uint64) string {
	switch mode {
	case ModePlaintext:
		return formatFixedLowerHex(pointer)
	case ModeHashed:
		return hashPointer(g.salt, pointer)
	default:
		return hiddenPlaceholder
	}
}

// formatFixedLowerHex renders a pointer as exactly outputWidth lowercase hex
// digits, zero padded, carrying no width or position metadata.
func formatFixedLowerHex(pointer uint64) string {
	const digits = "0123456789abcdef"
	var rendered [outputWidth]byte
	for index := outputWidth - 1; index >= 0; index-- {
		rendered[index] = digits[pointer&0x0f]
		pointer >>= 4
	}
	return string(rendered[:])
}

// hashPointer derives the stable per-boot pseudonym for one pointer. The
// output is the first 8 bytes of a domain-separated SHA-256 over the
// effective salt and the big-endian pointer, encoded as 16 lowercase hex
// characters. The context and all counters never participate.
func hashPointer(salt string, pointer uint64) string {
	hasher := sha256.New()
	_, _ = hasher.Write([]byte(hashDomain))
	_, _ = hasher.Write([]byte{0})
	_, _ = hasher.Write([]byte(salt))
	_, _ = hasher.Write([]byte{0})
	var pointerBytes [8]byte
	binary.BigEndian.PutUint64(pointerBytes[:], pointer)
	_, _ = hasher.Write(pointerBytes[:])
	sum := hasher.Sum(nil)
	return hex.EncodeToString(sum[:outputWidth/2])
}

// HashOf returns the boot scoped hash of one pointer without counting a
// format call or touching any counter.
func (g *KptrFormatPolicyGuard) HashOf(pointer uint64) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return hashPointer(g.salt, pointer)
}

// Stats reports salt, policy and rendering counters.
func (g *KptrFormatPolicyGuard) Stats() KptrStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return KptrStats{
		BootSaltLength: len(g.salt),
		Strength:       g.strength,
		HiddenMarks:    len(g.hidden),
		Formatted:      g.formatted,
		Plaintext:      g.plaintext,
		Hashed:         g.hashed,
		Hidden:         g.hiddenRenders,
		Refused:        g.refused,
	}
}

// kptrSnapshot is the versioned, self-describing on-disk representation of
// the whole guard state. The config bounds are included so a restored guard
// can keep enforcing the same caps even if it was constructed with different
// ones.
type kptrSnapshot struct {
	Magic          string         `json:"magic"`
	Version        int            `json:"version"`
	Config         KptrConfig     `json:"config"`
	Salt           string         `json:"salt"`
	Strength       PolicyStrength `json:"strength"`
	HiddenPointers []uint64       `json:"hidden_pointers"`
	Formatted      uint64         `json:"formatted"`
	Plaintext      uint64         `json:"plaintext"`
	Hashed         uint64         `json:"hashed"`
	HiddenRenders  uint64         `json:"hidden_renders"`
	Refused        uint64         `json:"refused"`
}

// Snapshot exports salt, strength, hidden pointers, config bounds and all
// counters as deterministic JSON.
func (g *KptrFormatPolicyGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	hiddenPointers := make([]uint64, 0, len(g.hidden))
	for pointer := range g.hidden {
		hiddenPointers = append(hiddenPointers, pointer)
	}
	sort.Slice(hiddenPointers, func(i, j int) bool {
		return hiddenPointers[i] < hiddenPointers[j]
	})

	snapshot := kptrSnapshot{
		Magic:          snapshotMagic,
		Version:        snapshotVersion,
		Config:         g.cfg,
		Salt:           g.salt,
		Strength:       g.strength,
		HiddenPointers: hiddenPointers,
		Formatted:      g.formatted,
		Plaintext:      g.plaintext,
		Hashed:         g.hashed,
		HiddenRenders:  g.hiddenRenders,
		Refused:        g.refused,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot. Empty, unknown or
// self-contradictory payloads leave the guard untouched. A snapshot whose
// strength is below the current strength is rejected with ErrStrengthRelax
// and also leaves the state untouched.
func (g *KptrFormatPolicyGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot kptrSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if !validStrength(snapshot.Strength) {
		return ErrBadSnapshot
	}
	if !snapshotCountsConsistent(snapshot) {
		return ErrBadSnapshot
	}

	hidden := make(map[uint64]struct{}, len(snapshot.HiddenPointers))
	for _, pointer := range snapshot.HiddenPointers {
		hidden[pointer] = struct{}{}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if snapshot.Strength < g.strength {
		return ErrStrengthRelax
	}

	g.cfg = snapshot.Config
	g.salt = snapshot.Salt
	g.strength = snapshot.Strength
	g.hidden = hidden
	g.formatted = snapshot.Formatted
	g.plaintext = snapshot.Plaintext
	g.hashed = snapshot.Hashed
	g.hiddenRenders = snapshot.HiddenRenders
	g.refused = snapshot.Refused
	return nil
}

// snapshotCountsConsistent verifies the accounting identity maintained by
// Format: each admitted call increments Formatted and exactly one mode
// counter, while each budget refusal increments Refused and HiddenRenders.
func snapshotCountsConsistent(snapshot kptrSnapshot) bool {
	if snapshot.Plaintext > snapshot.Formatted ||
		snapshot.Hashed > snapshot.Formatted ||
		snapshot.HiddenRenders < snapshot.Refused ||
		snapshot.HiddenRenders > snapshot.Formatted+snapshot.Refused {
		return false
	}
	return snapshot.Formatted+snapshot.Refused ==
		snapshot.Plaintext+snapshot.Hashed+snapshot.HiddenRenders
}

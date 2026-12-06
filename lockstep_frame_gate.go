package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"sort"
	"strings"
	"sync"
)

// Errors reported while admitting peers and while advancing or skipping the
// lockstep frame gate.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrPeerUnknown      = errors.New("peer unknown")
	ErrPeerExists       = errors.New("peer already online")
	ErrPeerBudget       = errors.New("peer budget exhausted")
	ErrHostLeave        = errors.New("host peer cannot leave")
	ErrFrameClosed      = errors.New("frame already closed")
	ErrFrameAhead       = errors.New("frame ahead of the gate")
	ErrDuplicateInput   = errors.New("duplicate input for the current frame")
	ErrSkipNotEligible  = errors.New("stall threshold not reached")
	ErrHostInputPending = errors.New("host input pending for the current frame")
	ErrBadSnapshot      = errors.New("malformed frame gate snapshot")
)

const (
	snapshotVersion = 1
	snapshotMagic   = "gsb-lockstep-frame-gate-v1\n"
)

// GateConfig carries the stall threshold, the number of frames one host skip
// may cover, and the number of online peers the gate accepts. Non-positive
// values fall back to one.
type GateConfig struct {
	StallLimit   int
	MaxSkipBurst int
	MaxPeers     int
}

// SubmitReport describes the outcome of one input submission.
type SubmitReport struct {
	Frame     uint64
	PeerID    string
	Digest    string
	Accepted  bool
	Duplicate bool
	Online    int
	Ready     bool
}

// AdvanceReport describes one attempt to advance the frame gate.
type AdvanceReport struct {
	Frame        uint64
	Advanced     bool
	Digest       string
	Missing      []string
	StallFrames  int
	SkipEligible bool
}

// SkipReport describes a host-initiated skip.
type SkipReport struct {
	FromFrame uint64
	Count     int
	ToFrame   uint64
	Remaining []string
}

// FrameMarker records one committed frame. A skipped frame carries the skip
// flag and is never rewritten afterwards.
type FrameMarker struct {
	Frame   uint64
	Digest  string
	Skipped bool
}

// GateStats reports the gate occupancy and the cumulative counters.
type GateStats struct {
	CurrentFrame uint64
	Online       int
	Advanced     int
	Skipped      int
	Duplicates   int
	Stall        int
}

// LockstepFrameGate owns the online peer set, the pending frame inputs and the
// committed frame markers.
type LockstepFrameGate struct {
	cfg  GateConfig
	host string

	mu         sync.Mutex
	current    uint64
	online     map[string]struct{}
	inputs     map[string]string
	stall      int
	advanced   int
	skipped    int
	duplicates int
	markers    map[uint64]FrameMarker
}

// NewLockstepFrameGate builds an empty gate whose host peer is online from the
// start.
func NewLockstepFrameGate(cfg GateConfig, hostPeerID string) *LockstepFrameGate {
	cfg = normalizeConfig(cfg)
	g := &LockstepFrameGate{
		cfg:     cfg,
		host:    hostPeerID,
		online:  make(map[string]struct{}),
		inputs:  make(map[string]string),
		markers: make(map[uint64]FrameMarker),
	}
	if validIdentity(hostPeerID) {
		g.online[hostPeerID] = struct{}{}
	}
	return g
}

func normalizeConfig(cfg GateConfig) GateConfig {
	if cfg.StallLimit <= 0 {
		cfg.StallLimit = 1
	}
	if cfg.MaxSkipBurst <= 0 {
		cfg.MaxSkipBurst = 1
	}
	if cfg.MaxPeers <= 0 {
		cfg.MaxPeers = 1
	}
	return cfg
}

func validIdentity(value string) bool {
	return strings.TrimSpace(value) != ""
}

func (g *LockstepFrameGate) invalidHost() bool {
	return !validIdentity(g.host)
}

// Config returns the limits the gate was built with.
func (g *LockstepFrameGate) Config() GateConfig {
	return g.cfg
}

// HostPeer returns the host peer identifier.
func (g *LockstepFrameGate) HostPeer() string {
	return g.host
}

// JoinPeer admits one peer to the online set.
func (g *LockstepFrameGate) JoinPeer(peerID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.invalidHost() {
		return ErrInvalidRequest
	}
	if !validIdentity(peerID) {
		return ErrInvalidRequest
	}
	if _, ok := g.online[peerID]; ok {
		return ErrPeerExists
	}
	if len(g.online) >= g.cfg.MaxPeers {
		return ErrPeerBudget
	}
	g.online[peerID] = struct{}{}
	return nil
}

// LeavePeer removes one peer from the online set. The host cannot leave.
func (g *LockstepFrameGate) LeavePeer(peerID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.invalidHost() {
		return ErrInvalidRequest
	}
	if !validIdentity(peerID) {
		return ErrInvalidRequest
	}
	if peerID == g.host {
		return ErrHostLeave
	}
	if _, ok := g.online[peerID]; !ok {
		return ErrPeerUnknown
	}
	delete(g.online, peerID)
	delete(g.inputs, peerID)
	return nil
}

// OnlinePeers returns the online peer identifiers in ascending order.
func (g *LockstepFrameGate) OnlinePeers() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.onlinePeersLocked()
}

func (g *LockstepFrameGate) onlinePeersLocked() []string {
	peers := make([]string, 0, len(g.online))
	for peerID := range g.online {
		peers = append(peers, peerID)
	}
	sort.Strings(peers)
	return peers
}

// SubmitInput records the input digest of one peer for one frame.
func (g *LockstepFrameGate) SubmitInput(frame uint64, peerID, digest string) (SubmitReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	report := SubmitReport{Frame: frame, PeerID: peerID, Digest: digest, Online: len(g.online)}
	if g.invalidHost() {
		return SubmitReport{}, ErrInvalidRequest
	}
	if frame < g.current {
		return report, ErrFrameClosed
	}
	if frame > g.current {
		return report, ErrFrameAhead
	}
	if _, ok := g.online[peerID]; !ok {
		return report, ErrPeerUnknown
	}
	if !validIdentity(digest) {
		return report, ErrInvalidRequest
	}

	if firstDigest, ok := g.inputs[peerID]; ok {
		g.duplicates++
		report.Digest = firstDigest
		report.Accepted = false
		report.Duplicate = true
		report.Ready = g.readyLocked()
		return report, nil
	}

	g.inputs[peerID] = digest
	report.Accepted = true
	report.Ready = g.readyLocked()
	return report, nil
}

func (g *LockstepFrameGate) missingLocked() []string {
	missing := make([]string, 0)
	for peerID := range g.online {
		if _, ok := g.inputs[peerID]; !ok {
			missing = append(missing, peerID)
		}
	}
	sort.Strings(missing)
	return missing
}

func (g *LockstepFrameGate) readyLocked() bool {
	for peerID := range g.online {
		if _, ok := g.inputs[peerID]; !ok {
			return false
		}
	}
	return true
}

// Advance commits the current frame when every online peer has submitted its
// input, otherwise it records one stalled attempt.
func (g *LockstepFrameGate) Advance() AdvanceReport {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.invalidHost() {
		return AdvanceReport{Frame: g.current}
	}

	frame := g.current
	missing := g.missingLocked()
	if len(missing) != 0 {
		g.stall++
		return AdvanceReport{
			Frame:        frame,
			Missing:      missing,
			StallFrames:  g.stall,
			SkipEligible: g.stall > g.cfg.StallLimit,
		}
	}

	peers := g.onlinePeersLocked()
	digest := composeDigest(frame, peers, g.inputs, false)
	g.markers[frame] = FrameMarker{Frame: frame, Digest: digest}
	g.advanced++
	g.current++
	g.inputs = make(map[string]string)
	g.stall = 0

	return AdvanceReport{Frame: frame, Advanced: true, Digest: digest}
}

// Skip lets the host skip frames after the stall threshold has been exceeded.
func (g *LockstepFrameGate) Skip(frames int) (SkipReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.invalidHost() {
		return SkipReport{}, ErrInvalidRequest
	}
	if frames <= 0 {
		return SkipReport{}, ErrInvalidRequest
	}
	if g.stall <= g.cfg.StallLimit {
		return SkipReport{}, ErrSkipNotEligible
	}
	if _, ok := g.inputs[g.host]; !ok {
		return SkipReport{}, ErrHostInputPending
	}

	count := frames
	if count > g.cfg.MaxSkipBurst {
		count = g.cfg.MaxSkipBurst
	}
	fromFrame := g.current
	peers := g.onlinePeersLocked()
	for i := 0; i < count; i++ {
		frame := g.current
		digest := composeDigest(frame, peers, nil, true)
		g.markers[frame] = FrameMarker{Frame: frame, Digest: digest, Skipped: true}
		g.current++
	}

	g.inputs = make(map[string]string)
	g.skipped += count
	g.stall = 0

	return SkipReport{
		FromFrame: fromFrame,
		Count:     count,
		ToFrame:   g.current,
		Remaining: g.missingLocked(),
	}, nil
}

func composeDigest(frame uint64, peers []string, inputs map[string]string, skipped bool) string {
	h := sha256.New()
	if skipped {
		_, _ = h.Write([]byte{1})
	} else {
		_, _ = h.Write([]byte{0})
	}
	writeHashUint64(h, frame)
	writeHashUint64(h, uint64(len(peers)))
	for _, peerID := range peers {
		writeHashString(h, peerID)
		digest := ""
		if !skipped {
			digest = inputs[peerID]
		}
		writeHashString(h, digest)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func writeHashUint64(h hash.Hash, value uint64) {
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], value)
	_, _ = h.Write(raw[:])
}

func writeHashString(h hash.Hash, value string) {
	writeHashUint64(h, uint64(len(value)))
	_, _ = h.Write([]byte(value))
}

// CurrentFrame returns the frame that is currently accepting input.
func (g *LockstepFrameGate) CurrentFrame() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.current
}

// FrameRecord returns the committed marker of one frame.
func (g *LockstepFrameGate) FrameRecord(frame uint64) (FrameMarker, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	marker, ok := g.markers[frame]
	return marker, ok
}

// Stats reports the current frame and the cumulative counters.
func (g *LockstepFrameGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return GateStats{
		CurrentFrame: g.current,
		Online:       len(g.online),
		Advanced:     g.advanced,
		Skipped:      g.skipped,
		Duplicates:   g.duplicates,
		Stall:        g.stall,
	}
}

type gateSnapshot struct {
	Version      int               `json:"version"`
	Host         string            `json:"host"`
	CurrentFrame uint64            `json:"current_frame"`
	OnlinePeers  []string          `json:"online_peers"`
	Inputs       map[string]string `json:"inputs"`
	Stall        int               `json:"stall"`
	Advanced     int               `json:"advanced"`
	Skipped      int               `json:"skipped"`
	Duplicates   int               `json:"duplicates"`
	Markers      []FrameMarker     `json:"markers"`
}

// Snapshot exports peers, pending inputs, markers and counters.
func (g *LockstepFrameGate) Snapshot() ([]byte, error) {
	if g.invalidHost() {
		return nil, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	peers := g.onlinePeersLocked()
	inputs := make(map[string]string, len(g.inputs))
	for peerID, digest := range g.inputs {
		if _, ok := g.online[peerID]; ok {
			inputs[peerID] = digest
		}
	}
	markers := make([]FrameMarker, 0, len(g.markers))
	for _, marker := range g.markers {
		markers = append(markers, marker)
	}
	sort.Slice(markers, func(i, j int) bool {
		return markers[i].Frame < markers[j].Frame
	})

	payload, err := json.Marshal(gateSnapshot{
		Version:      snapshotVersion,
		Host:         g.host,
		CurrentFrame: g.current,
		OnlinePeers:  peers,
		Inputs:       inputs,
		Stall:        g.stall,
		Advanced:     g.advanced,
		Skipped:      g.skipped,
		Duplicates:   g.duplicates,
		Markers:      markers,
	})
	if err != nil {
		return nil, err
	}
	return append([]byte(snapshotMagic), payload...), nil
}

// Restore replaces the whole gate state from a snapshot.
func (g *LockstepFrameGate) Restore(data []byte) error {
	if g.invalidHost() {
		return ErrInvalidRequest
	}
	if !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data[len(snapshotMagic):]))
	decoder.DisallowUnknownFields()
	var snap gateSnapshot
	if err := decoder.Decode(&snap); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}

	if snap.Version != snapshotVersion || snap.Host != g.host {
		return ErrBadSnapshot
	}
	if snap.Stall < 0 || snap.Advanced < 0 || snap.Skipped < 0 || snap.Duplicates < 0 {
		return ErrBadSnapshot
	}
	if len(snap.OnlinePeers) == 0 || len(snap.OnlinePeers) > g.cfg.MaxPeers {
		return ErrBadSnapshot
	}

	online := make(map[string]struct{}, len(snap.OnlinePeers))
	for _, peerID := range snap.OnlinePeers {
		if !validIdentity(peerID) {
			return ErrBadSnapshot
		}
		if _, ok := online[peerID]; ok {
			return ErrBadSnapshot
		}
		online[peerID] = struct{}{}
	}
	if _, ok := online[g.host]; !ok {
		return ErrBadSnapshot
	}

	inputs := make(map[string]string, len(snap.Inputs))
	for peerID, digest := range snap.Inputs {
		if _, ok := online[peerID]; !ok || !validIdentity(digest) {
			return ErrBadSnapshot
		}
		inputs[peerID] = digest
	}

	markers := make(map[uint64]FrameMarker, len(snap.Markers))
	committed := 0
	skipped := 0
	for _, marker := range snap.Markers {
		if marker.Frame >= snap.CurrentFrame || !validIdentity(marker.Digest) {
			return ErrBadSnapshot
		}
		if _, ok := markers[marker.Frame]; ok {
			return ErrBadSnapshot
		}
		markers[marker.Frame] = marker
		if marker.Skipped {
			skipped++
		} else {
			committed++
		}
	}
	if uint64(len(markers)) != snap.CurrentFrame {
		return ErrBadSnapshot
	}
	if committed != snap.Advanced || skipped != snap.Skipped {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.current = snap.CurrentFrame
	g.online = online
	g.inputs = inputs
	g.stall = snap.Stall
	g.advanced = snap.Advanced
	g.skipped = snap.Skipped
	g.duplicates = snap.Duplicates
	g.markers = markers
	return nil
}

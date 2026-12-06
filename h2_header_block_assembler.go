package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors reported while assembling header blocks across frames.
var (
	ErrInvalidFrame      = errors.New("invalid header frame")
	ErrFrameTooLarge     = errors.New("header frame exceeds the frame byte limit")
	ErrStreamInterleaved = errors.New("another stream interrupted the header block")
	ErrBudgetExceeded    = errors.New("header block budget exhausted")
	ErrConnectionBudget  = errors.New("connection header budget exhausted")
	ErrStreamReset       = errors.New("stream header block was reset")
	ErrStreamComplete    = errors.New("stream header block is already complete")
	ErrStreamNotFound    = errors.New("stream has no header block")
	ErrAssemblerClosed   = errors.New("assembler is closed")
	ErrBadSnapshot       = errors.New("malformed assembler snapshot")
)

// AssemblerConfig carries the frame, block, continuation and connection
// budgets. A non-positive value means the corresponding bound is not applied.
type AssemblerConfig struct {
	MaxFrameBytes      int
	MaxBlockBytes      int
	MaxContinuations   int
	MaxConnectionBytes int
}

// HeaderFrame is one HEADERS or CONTINUATION frame.
type HeaderFrame struct {
	StreamID   uint32
	Payload    []byte
	EndHeaders bool
	EndStream  bool
}

// BlockResult reports the assembly progress of one stream.
type BlockResult struct {
	StreamID uint32
	Block    []byte
	Complete bool
	Frames   int
}

// StreamStatus describes one stream's assembly slot.
type StreamStatus struct {
	StreamID uint32
	Active   bool
	Bytes    int
	Frames   int
	Complete bool
	Reset    bool
}

// AssemblerStats reports the accepted frames and completed blocks.
type AssemblerStats struct {
	Frames    int
	Completed int
	Resets    int
	Bytes     int
}

type streamSlot struct {
	id            uint32
	payload       []byte
	frames        int
	continuations int
	complete      bool
	reset         bool
}

// H2HeaderBlockAssembler owns the single open header block window of one
// connection.
type H2HeaderBlockAssembler struct {
	cfg AssemblerConfig
	mu  sync.Mutex

	closed   bool
	activeID uint32
	streams  map[uint32]*streamSlot
	stats    AssemblerStats
}

// NewH2HeaderBlockAssembler builds an idle assembler.
func NewH2HeaderBlockAssembler(cfg AssemblerConfig) *H2HeaderBlockAssembler {
	return &H2HeaderBlockAssembler{
		cfg:     cfg,
		streams: make(map[uint32]*streamSlot),
	}
}

// Config returns the assembled budgets.
func (a *H2HeaderBlockAssembler) Config() AssemblerConfig {
	return a.cfg
}

// AcceptFrame consumes one header frame.
func (a *H2HeaderBlockAssembler) AcceptFrame(frame HeaderFrame) (BlockResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.closed {
		return BlockResult{}, ErrAssemblerClosed
	}
	if frame.StreamID == 0 || len(frame.Payload) == 0 {
		return BlockResult{}, ErrInvalidFrame
	}
	if a.cfg.MaxFrameBytes > 0 && len(frame.Payload) > a.cfg.MaxFrameBytes {
		return BlockResult{}, ErrFrameTooLarge
	}
	if a.streams == nil {
		a.streams = make(map[uint32]*streamSlot)
	}

	if a.activeID != 0 {
		slot := a.streams[a.activeID]
		if slot == nil {
			a.activeID = 0
			return BlockResult{}, ErrStreamNotFound
		}
		if frame.StreamID != a.activeID {
			a.resetSlotLocked(slot)
			return BlockResult{}, ErrStreamInterleaved
		}
		return a.acceptContinuationLocked(slot, frame)
	}

	if slot, ok := a.streams[frame.StreamID]; ok {
		switch {
		case slot.reset:
			return BlockResult{}, ErrStreamReset
		case slot.complete:
			return BlockResult{}, ErrStreamComplete
		}
	}

	return a.openWindowLocked(frame)
}

func (a *H2HeaderBlockAssembler) openWindowLocked(frame HeaderFrame) (BlockResult, error) {
	frameBytes := len(frame.Payload)

	if a.cfg.MaxBlockBytes > 0 && frameBytes > a.cfg.MaxBlockBytes {
		a.failNewStreamLocked(frame.StreamID)
		return BlockResult{}, ErrBudgetExceeded
	}
	if a.cfg.MaxConnectionBytes > 0 && frameBytes > a.cfg.MaxConnectionBytes-a.stats.Bytes {
		a.failNewStreamLocked(frame.StreamID)
		return BlockResult{}, ErrConnectionBudget
	}

	slot := &streamSlot{
		id:      frame.StreamID,
		payload: append([]byte(nil), frame.Payload...),
		frames:  1,
	}
	a.streams[frame.StreamID] = slot
	a.stats.Frames++
	a.stats.Bytes += frameBytes

	if frame.EndHeaders {
		a.completeSlotLocked(slot)
	} else {
		a.activeID = slot.id
	}

	return blockResultLocked(slot), nil
}

func (a *H2HeaderBlockAssembler) acceptContinuationLocked(slot *streamSlot, frame HeaderFrame) (BlockResult, error) {
	frameBytes := len(frame.Payload)
	nextContinuations := slot.continuations + 1

	if a.cfg.MaxContinuations > 0 && nextContinuations > a.cfg.MaxContinuations {
		a.resetSlotLocked(slot)
		return BlockResult{}, ErrBudgetExceeded
	}
	if a.cfg.MaxBlockBytes > 0 && frameBytes > a.cfg.MaxBlockBytes-len(slot.payload) {
		a.resetSlotLocked(slot)
		return BlockResult{}, ErrBudgetExceeded
	}
	if a.cfg.MaxConnectionBytes > 0 && frameBytes > a.cfg.MaxConnectionBytes-a.stats.Bytes {
		a.resetSlotLocked(slot)
		return BlockResult{}, ErrConnectionBudget
	}

	slot.payload = append(slot.payload, frame.Payload...)
	slot.frames++
	slot.continuations = nextContinuations
	a.stats.Frames++
	a.stats.Bytes += frameBytes

	if frame.EndHeaders {
		a.completeSlotLocked(slot)
	}

	return blockResultLocked(slot), nil
}

func (a *H2HeaderBlockAssembler) completeSlotLocked(slot *streamSlot) {
	slot.complete = true
	slot.reset = false
	if a.activeID == slot.id {
		a.activeID = 0
	}
	a.stats.Completed++
}

func (a *H2HeaderBlockAssembler) resetSlotLocked(slot *streamSlot) {
	if a.activeID == slot.id {
		a.activeID = 0
	}
	slot.payload = nil
	slot.complete = false
	slot.reset = true
	a.stats.Resets++
}

func (a *H2HeaderBlockAssembler) failNewStreamLocked(streamID uint32) {
	a.streams[streamID] = &streamSlot{id: streamID, reset: true}
	a.stats.Resets++
}

func blockResultLocked(slot *streamSlot) BlockResult {
	return BlockResult{
		StreamID: slot.id,
		Block:    append([]byte(nil), slot.payload...),
		Complete: slot.complete,
		Frames:   slot.frames,
	}
}

// ActiveStream returns the stream that owns the open window.
func (a *H2HeaderBlockAssembler) ActiveStream() (uint32, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeID == 0 {
		return 0, false
	}
	return a.activeID, true
}

// StreamState returns the assembly slot of one stream.
func (a *H2HeaderBlockAssembler) StreamState(streamID uint32) (StreamStatus, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	slot, ok := a.streams[streamID]
	if !ok {
		return StreamStatus{}, false
	}
	return StreamStatus{
		StreamID: slot.id,
		Active:   a.activeID == slot.id,
		Bytes:    len(slot.payload),
		Frames:   slot.frames,
		Complete: slot.complete,
		Reset:    slot.reset,
	}, true
}

// CompletedBlock returns the finished header block of one stream.
func (a *H2HeaderBlockAssembler) CompletedBlock(streamID uint32) ([]byte, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	slot, ok := a.streams[streamID]
	if !ok || !slot.complete || slot.reset {
		return nil, false
	}
	return append([]byte(nil), slot.payload...), true
}

// ResetStream marks one stream as reset and drops any partial or completed
// payload.
func (a *H2HeaderBlockAssembler) ResetStream(streamID uint32) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	slot, ok := a.streams[streamID]
	if !ok {
		return ErrStreamNotFound
	}
	if slot.reset {
		return nil
	}
	a.resetSlotLocked(slot)
	return nil
}

// ConnectionBytes returns the bytes accepted across all streams.
func (a *H2HeaderBlockAssembler) ConnectionBytes() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats.Bytes
}

// Stats returns the assembler counters.
func (a *H2HeaderBlockAssembler) Stats() AssemblerStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

const (
	snapshotMagic   = "GSB63H2A"
	snapshotVersion = 1
	snapshotHeader  = len(snapshotMagic) + 4
	checksumSize    = sha256.Size
)

type snapshotEnvelope struct {
	Version      int              `json:"version"`
	Closed       bool             `json:"closed"`
	ActiveStream uint32           `json:"active_stream"`
	Stats        AssemblerStats   `json:"stats"`
	Streams      []snapshotStream `json:"streams"`
}

type snapshotStream struct {
	StreamID      uint32 `json:"stream_id"`
	Active        bool   `json:"active"`
	Bytes         int    `json:"bytes"`
	Frames        int    `json:"frames"`
	Continuations int    `json:"continuations"`
	Complete      bool   `json:"complete"`
	Reset         bool   `json:"reset"`
	Block         []byte `json:"block,omitempty"`
}

// Snapshot exports the window, stream slots and counters.
func (a *H2HeaderBlockAssembler) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	env := snapshotEnvelope{
		Version:      snapshotVersion,
		Closed:       a.closed,
		ActiveStream: a.activeID,
		Stats:        a.stats,
	}
	ids := make([]uint32, 0, len(a.streams))
	for id := range a.streams {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	env.Streams = make([]snapshotStream, 0, len(ids))
	for _, id := range ids {
		slot := a.streams[id]
		if slot == nil {
			continue
		}
		env.Streams = append(env.Streams, snapshotStream{
			StreamID:      slot.id,
			Active:        a.activeID == slot.id,
			Bytes:         len(slot.payload),
			Frames:        slot.frames,
			Continuations: slot.continuations,
			Complete:      slot.complete,
			Reset:         slot.reset,
			Block:         append([]byte(nil), slot.payload...),
		})
	}

	payload, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	if uint64(len(payload)) > uint64(^uint32(0)) {
		return nil, errors.New("snapshot payload is too large")
	}

	out := make([]byte, 0, snapshotHeader+len(payload)+checksumSize)
	out = append(out, snapshotMagic...)
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(payload)))
	out = append(out, size[:]...)
	out = append(out, payload...)
	sum := sha256.Sum256(out)
	out = append(out, sum[:]...)
	return out, nil
}

// Restore replaces the assembler state from a snapshot.
func (a *H2HeaderBlockAssembler) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(data) < snapshotHeader+checksumSize {
		return ErrBadSnapshot
	}
	if string(data[:len(snapshotMagic)]) != snapshotMagic {
		return ErrBadSnapshot
	}
	payloadLen := int(binary.BigEndian.Uint32(data[len(snapshotMagic):snapshotHeader]))
	if payloadLen > len(data)-snapshotHeader-checksumSize {
		return ErrBadSnapshot
	}
	if len(data) != snapshotHeader+payloadLen+checksumSize {
		return ErrBadSnapshot
	}

	payloadEnd := snapshotHeader + payloadLen
	wantSum := sha256.Sum256(data[:payloadEnd])
	if !bytes.Equal(data[payloadEnd:], wantSum[:]) {
		return ErrBadSnapshot
	}

	var env snapshotEnvelope
	dec := json.NewDecoder(bytes.NewReader(data[snapshotHeader:payloadEnd]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&env); err != nil {
		return ErrBadSnapshot
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}

	streams, err := validateSnapshot(&env)
	if err != nil {
		return ErrBadSnapshot
	}

	a.closed = env.Closed
	a.activeID = env.ActiveStream
	a.streams = streams
	a.stats = env.Stats
	return nil
}

func validateSnapshot(env *snapshotEnvelope) (map[uint32]*streamSlot, error) {
	if env.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if env.Stats.Frames < 0 || env.Stats.Completed < 0 || env.Stats.Resets < 0 || env.Stats.Bytes < 0 {
		return nil, ErrBadSnapshot
	}

	streams := make(map[uint32]*streamSlot, len(env.Streams))
	activeCount := 0
	completeCount := 0
	resetCount := 0
	frameSum := int64(0)
	payloadSum := int64(0)

	for _, saved := range env.Streams {
		if saved.StreamID == 0 || saved.Bytes < 0 || saved.Frames < 0 || saved.Continuations < 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := streams[saved.StreamID]; exists {
			return nil, ErrBadSnapshot
		}
		if saved.Complete && (saved.Active || saved.Reset) {
			return nil, ErrBadSnapshot
		}
		if saved.Active && saved.Reset {
			return nil, ErrBadSnapshot
		}

		if saved.Reset {
			if saved.Bytes != 0 || len(saved.Block) != 0 {
				return nil, ErrBadSnapshot
			}
			if saved.Frames == 0 {
				if saved.Continuations != 0 {
					return nil, ErrBadSnapshot
				}
			} else if saved.Continuations != saved.Frames-1 {
				return nil, ErrBadSnapshot
			}
			resetCount++
		} else {
			if saved.Bytes != len(saved.Block) || saved.Bytes == 0 || saved.Frames == 0 {
				return nil, ErrBadSnapshot
			}
			if saved.Continuations != saved.Frames-1 {
				return nil, ErrBadSnapshot
			}
		}
		if !saved.Active && !saved.Complete && !saved.Reset {
			return nil, ErrBadSnapshot
		}
		if saved.Active {
			activeCount++
			if env.ActiveStream != saved.StreamID {
				return nil, ErrBadSnapshot
			}
		}
		if saved.Complete {
			completeCount++
		}

		slot := &streamSlot{
			id:            saved.StreamID,
			payload:       append([]byte(nil), saved.Block...),
			frames:        saved.Frames,
			continuations: saved.Continuations,
			complete:      saved.Complete,
			reset:         saved.Reset,
		}
		streams[saved.StreamID] = slot
		frameSum += int64(saved.Frames)
		payloadSum += int64(saved.Bytes)
	}

	if activeCount > 1 {
		return nil, ErrBadSnapshot
	}
	if env.ActiveStream != 0 && activeCount != 1 {
		return nil, ErrBadSnapshot
	}
	if env.ActiveStream == 0 && activeCount != 0 {
		return nil, ErrBadSnapshot
	}
	if env.Closed && env.ActiveStream != 0 {
		return nil, ErrBadSnapshot
	}
	if frameSum != int64(env.Stats.Frames) {
		return nil, ErrBadSnapshot
	}
	if payloadSum > int64(env.Stats.Bytes) {
		return nil, ErrBadSnapshot
	}
	if completeCount > env.Stats.Completed || resetCount > env.Stats.Resets {
		return nil, ErrBadSnapshot
	}

	return streams, nil
}

// Close resets the open window and closes the assembler.
func (a *H2HeaderBlockAssembler) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.closed {
		return nil
	}
	if a.activeID != 0 {
		if slot := a.streams[a.activeID]; slot != nil {
			a.resetSlotLocked(slot)
		}
		a.activeID = 0
	}
	a.closed = true
	return nil
}

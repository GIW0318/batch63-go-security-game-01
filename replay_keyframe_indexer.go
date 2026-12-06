package task

import (
	"encoding/json"
	"errors"
)

// Errors reported while recording a replay, sealing segments and locating
// frames through the keyframe index.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrFrameOrder      = errors.New("frame order violated")
	ErrFrameOutOfRange = errors.New("frame outside the recorded range")
	ErrNoOpenSegment   = errors.New("no open segment")
	ErrIndexFull       = errors.New("index entry budget exhausted")
	ErrReplayBudget    = errors.New("replay frame budget exhausted")
	ErrBadSnapshot     = errors.New("malformed replay snapshot")
)

// ReplayConfig carries the segment length, the replay frame budget and the
// index entry budget. A non-positive SegmentFrames means one frame per
// segment; non-positive budgets mean no limit.
type ReplayConfig struct {
	SegmentFrames   int
	ReplayBudget    int
	MaxIndexEntries int
}

// FrameState is the deterministic world state after one frame.
type FrameState struct {
	Frame int64
	X     int
	Ammo  int
}

// SegmentInfo describes one replay segment and the keyframe written at its
// head. Keyframe is the state at KeyframeFrame, which is the frame before the
// segment starts.
type SegmentInfo struct {
	Seq           int
	StartFrame    int64
	EndFrame      int64
	KeyframeFrame int64
	Frames        int
	Keyframe      FrameState
	Sealed        bool
	Indexed       bool
}

// LocateResult reports the located frame, the replayed state and the keyframe
// the replay started from.
type LocateResult struct {
	Frame         int64
	State         FrameState
	KeyframeFrame int64
	Replayed      int
}

// ReplayStats reports the recorded input count and the index progress.
type ReplayStats struct {
	Inputs          int
	Segments        int
	SealedSegments  int
	IndexedSegments int
	LastFrame       int64
}

const snapshotVersion = 1

// replayInput is the deterministic input recorded for one frame.
type replayInput struct {
	Frame int64 `json:"frame"`
	Move  int   `json:"move"`
	Fire  bool  `json:"fire"`
}

// replaySnapshot is the serialized form of the whole indexer state.
type replaySnapshot struct {
	Version   int           `json:"version"`
	Config    ReplayConfig  `json:"config"`
	Initial   FrameState    `json:"initial"`
	Position  int64         `json:"position"`
	LastFrame int64         `json:"lastFrame"`
	Inputs    []replayInput `json:"inputs"`
	Segments  []SegmentInfo `json:"segments"`
}

// ReplayKeyframeIndexer owns the recorded inputs, the fixed-length segments
// and the keyframe index used to locate arbitrary frames.
type ReplayKeyframeIndexer struct {
	cfg ReplayConfig

	initial   FrameState
	inputs    []replayInput
	segments  []SegmentInfo
	lastFrame int64

	// state is the deterministic state after the last recorded frame.
	state FrameState
	// pendingKey/pendingFrame are the head keyframe for the next segment to
	// open: the initial state at frame zero before the first segment, and the
	// boundary state at the sealing frame afterwards.
	pendingKey   FrameState
	pendingFrame int64

	position int64
}

// NewReplayKeyframeIndexer starts an empty recording from the given state at
// frame zero.
func NewReplayKeyframeIndexer(cfg ReplayConfig, initial FrameState) *ReplayKeyframeIndexer {
	return &ReplayKeyframeIndexer{
		cfg:          cfg,
		initial:      initial,
		state:        initial,
		pendingKey:   initial,
		pendingFrame: 0,
	}
}

// Config returns the configuration the indexer was constructed with.
func (r *ReplayKeyframeIndexer) Config() ReplayConfig {
	return r.cfg
}

// segmentLength returns the effective fixed segment length: a non-positive
// configured value collapses to one frame per segment.
func (r *ReplayKeyframeIndexer) segmentLength() int {
	if r.cfg.SegmentFrames <= 0 {
		return 1
	}
	return r.cfg.SegmentFrames
}

// applyReplayFrame advances one deterministic frame: movement accumulates and
// a shot consumes one unit of ammo while ammo is available.
func applyReplayFrame(state FrameState, input replayInput) FrameState {
	state.X += input.Move
	if input.Fire && state.Ammo > 0 {
		state.Ammo--
	}
	state.Frame = input.Frame
	return state
}

// Record appends the input of the next contiguous frame and returns the state
// after applying it.
func (r *ReplayKeyframeIndexer) Record(frame int64, move int, fire bool) (FrameState, error) {
	if frame != r.lastFrame+1 {
		return FrameState{}, ErrFrameOrder
	}

	input := replayInput{Frame: frame, Move: move, Fire: fire}
	r.inputs = append(r.inputs, input)
	r.state = applyReplayFrame(r.state, input)
	r.lastFrame = frame

	// A new segment is opened on the first frame after a seal. Its head
	// keyframe is the boundary state captured when the previous segment
	// ended (the initial state for the very first segment).
	if len(r.segments) == 0 || r.segments[len(r.segments)-1].Sealed {
		r.segments = append(r.segments, SegmentInfo{
			Seq:           len(r.segments) + 1,
			StartFrame:    frame,
			KeyframeFrame: r.pendingFrame,
			Keyframe:      r.pendingKey,
		})
	}

	current := &r.segments[len(r.segments)-1]
	current.Frames++
	if current.Frames >= r.segmentLength() {
		r.sealCurrentSegment()
	}

	return r.state, nil
}

// sealCurrentSegment closes the open tail segment and, in the same step,
// captures the ending state as the next segment's head keyframe.
func (r *ReplayKeyframeIndexer) sealCurrentSegment() SegmentInfo {
	index := len(r.segments) - 1
	segment := &r.segments[index]
	segment.Sealed = true
	segment.EndFrame = r.lastFrame
	r.pendingKey = r.state
	r.pendingFrame = r.lastFrame
	return *segment
}

// SealSegment closes the open segment even when it is shorter than the fixed
// segment length.
func (r *ReplayKeyframeIndexer) SealSegment() (SegmentInfo, error) {
	if len(r.segments) == 0 {
		return SegmentInfo{}, ErrNoOpenSegment
	}
	current := &r.segments[len(r.segments)-1]
	if current.Sealed {
		return SegmentInfo{}, ErrNoOpenSegment
	}
	return r.sealCurrentSegment(), nil
}

// BuildIndex adds index entries for every sealed segment that is not indexed
// yet. When the entry budget would be exceeded by this batch the whole batch
// is rejected and the existing index is left untouched.
func (r *ReplayKeyframeIndexer) BuildIndex() (int, error) {
	indexed := 0
	pending := make([]int, 0)
	for index := range r.segments {
		segment := &r.segments[index]
		if segment.Indexed {
			indexed++
		}
		if segment.Sealed && !segment.Indexed {
			pending = append(pending, index)
		}
	}

	if r.cfg.MaxIndexEntries > 0 && indexed+len(pending) > r.cfg.MaxIndexEntries {
		return 0, ErrIndexFull
	}

	for _, index := range pending {
		r.segments[index].Indexed = true
	}
	return len(pending), nil
}

// Locate locates one recorded frame by jumping to the keyframe at the head of
// the segment containing the target (the nearest segment start not after the
// target). When that segment is missing from the index or is the unsealed
// tail, replay starts from the previous segment's head keyframe. The replay
// only reads the recorded inputs; the playback position advances only after a
// successful replay.
func (r *ReplayKeyframeIndexer) Locate(frame int64) (LocateResult, error) {
	if frame < 1 || frame > r.lastFrame {
		return LocateResult{}, ErrFrameOutOfRange
	}

	containIndex := -1
	for index := range r.segments {
		segment := &r.segments[index]
		endFrame := segment.EndFrame
		if !segment.Sealed {
			endFrame = segment.StartFrame + int64(segment.Frames) - 1
		}
		if frame >= segment.StartFrame && frame <= endFrame {
			containIndex = index
			break
		}
	}
	if containIndex < 0 {
		return LocateResult{}, ErrFrameOutOfRange
	}

	containing := r.segments[containIndex]
	startFrame := containing.KeyframeFrame
	startState := containing.Keyframe

	if !containing.Indexed && containIndex > 0 {
		// Index-missing segment or unsealed tail: fall back to the immediately
		// preceding segment's head keyframe, never to the start of the whole
		// recording.
		previous := r.segments[containIndex-1]
		startFrame = previous.KeyframeFrame
		startState = previous.Keyframe
	}

	replayed := int(frame - startFrame)
	if replayed < 0 {
		return LocateResult{}, ErrFrameOutOfRange
	}
	if r.cfg.ReplayBudget > 0 && replayed > r.cfg.ReplayBudget {
		return LocateResult{}, ErrReplayBudget
	}

	state := startState
	for _, input := range r.inputs {
		if input.Frame <= startFrame {
			continue
		}
		if input.Frame > frame {
			break
		}
		state = applyReplayFrame(state, input)
	}

	result := LocateResult{
		Frame:         frame,
		State:         state,
		KeyframeFrame: startFrame,
		Replayed:      replayed,
	}
	r.position = frame
	return result, nil
}

// Position returns the frame of the last successful locate.
func (r *ReplayKeyframeIndexer) Position() int64 {
	return r.position
}

// Segments returns every segment in ascending sequence order as a value copy.
func (r *ReplayKeyframeIndexer) Segments() []SegmentInfo {
	result := make([]SegmentInfo, len(r.segments))
	copy(result, r.segments)
	return result
}

// Segment returns one segment by its one-based sequence number.
func (r *ReplayKeyframeIndexer) Segment(seq int) (SegmentInfo, bool) {
	if seq < 1 || seq > len(r.segments) {
		return SegmentInfo{}, false
	}
	return r.segments[seq-1], true
}

// Snapshot exports the recorded inputs, segment table, index marks, last
// frame and playback position.
func (r *ReplayKeyframeIndexer) Snapshot() ([]byte, error) {
	snapshot := replaySnapshot{
		Version:   snapshotVersion,
		Config:    r.cfg,
		Initial:   r.initial,
		Position:  r.position,
		LastFrame: r.lastFrame,
		Inputs:    r.inputs,
		Segments:  r.segments,
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the recording and index state from a snapshot raised by
// Snapshot. Any malformed or self-contradictory snapshot is rejected with
// ErrBadSnapshot and the current state is left untouched.
func (r *ReplayKeyframeIndexer) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot replaySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateReplaySnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	r.initial = snapshot.Initial
	r.inputs = snapshot.Inputs
	r.segments = snapshot.Segments
	r.lastFrame = snapshot.LastFrame
	r.position = snapshot.Position

	state := snapshot.Initial
	for _, input := range snapshot.Inputs {
		state = applyReplayFrame(state, input)
	}
	r.state = state
	r.pendingKey = state
	r.pendingFrame = snapshot.LastFrame
	return nil
}

// Stats reports recorded inputs, segment counts and the index progress.
func (r *ReplayKeyframeIndexer) Stats() ReplayStats {
	stats := ReplayStats{
		Inputs:    len(r.inputs),
		LastFrame: r.lastFrame,
	}
	for _, segment := range r.segments {
		stats.Segments++
		if segment.Sealed {
			stats.SealedSegments++
		}
		if segment.Indexed {
			stats.IndexedSegments++
		}
	}
	return stats
}

// stateAtFrame replays the recorded inputs up to target and returns the
// deterministic state at that frame.
func stateAtFrame(initial FrameState, inputs []replayInput, target int64) FrameState {
	state := initial
	for _, input := range inputs {
		if input.Frame > target {
			break
		}
		state = applyReplayFrame(state, input)
	}
	return state
}

// validateReplaySnapshot checks parse-level invariants and the continuity of
// frame numbering and segment intervals before the restored state is
// committed.
func validateReplaySnapshot(snapshot *replaySnapshot) error {
	if snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	inputs := snapshot.Inputs
	if int64(len(inputs)) != snapshot.LastFrame {
		return ErrBadSnapshot
	}
	for index, input := range inputs {
		if input.Frame != int64(index+1) {
			return ErrBadSnapshot
		}
	}

	if snapshot.Position < 0 || snapshot.Position > snapshot.LastFrame {
		return ErrBadSnapshot
	}

	segments := snapshot.Segments
	if len(segments) == 0 {
		if snapshot.LastFrame != 0 || len(inputs) != 0 {
			return ErrBadSnapshot
		}
		return nil
	}

	for index := range segments {
		segment := segments[index]
		if segment.Seq != index+1 || segment.Frames <= 0 {
			return ErrBadSnapshot
		}
		if segment.KeyframeFrame != segment.StartFrame-1 {
			return ErrBadSnapshot
		}

		var effectiveEnd int64
		if segment.Sealed {
			effectiveEnd = segment.EndFrame
			if effectiveEnd != segment.StartFrame+int64(segment.Frames)-1 {
				return ErrBadSnapshot
			}
		} else {
			// The open tail keeps no recorded end frame in memory.
			if segment.EndFrame != 0 {
				return ErrBadSnapshot
			}
			effectiveEnd = segment.StartFrame + int64(segment.Frames) - 1
			if effectiveEnd > snapshot.LastFrame {
				return ErrBadSnapshot
			}
		}

		// An unsealed segment must never carry an index entry.
		if segment.Indexed && !segment.Sealed {
			return ErrBadSnapshot
		}

		if index == 0 {
			if segment.StartFrame != 1 || segment.KeyframeFrame != 0 {
				return ErrBadSnapshot
			}
			if segment.Keyframe != snapshot.Initial {
				return ErrBadSnapshot
			}
			continue
		}

		previous := segments[index-1]
		var previousEnd int64
		if previous.Sealed {
			previousEnd = previous.EndFrame
		} else {
			previousEnd = previous.StartFrame + int64(previous.Frames) - 1
		}
		if segment.StartFrame != previousEnd+1 {
			return ErrBadSnapshot
		}

		wantKeyframe := stateAtFrame(snapshot.Initial, inputs, segment.KeyframeFrame)
		if segment.Keyframe != wantKeyframe {
			return ErrBadSnapshot
		}
	}

	last := segments[len(segments)-1]
	lastEnd := last.EndFrame
	if !last.Sealed {
		lastEnd = last.StartFrame + int64(last.Frames) - 1
	}
	if lastEnd != snapshot.LastFrame {
		return ErrBadSnapshot
	}

	return nil
}

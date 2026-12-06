package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// ReplayKeyframeIndexer owns the recorded inputs, the fixed-length segments
// and the keyframe index used to locate arbitrary frames.
type ReplayKeyframeIndexer struct {
	cfg ReplayConfig
}

// NewReplayKeyframeIndexer starts an empty recording from the given state at
// frame zero.
func NewReplayKeyframeIndexer(cfg ReplayConfig, initial FrameState) *ReplayKeyframeIndexer {
	return &ReplayKeyframeIndexer{}
}

// Config returns the effective configuration.
func (r *ReplayKeyframeIndexer) Config() ReplayConfig {
	return r.cfg
}

// Record appends the input of the next contiguous frame and returns the state
// after applying it.
func (r *ReplayKeyframeIndexer) Record(frame int64, move int, fire bool) (FrameState, error) {
	return FrameState{}, errNotImplemented
}

// SealSegment closes the open segment even when it is shorter than the fixed
// segment length.
func (r *ReplayKeyframeIndexer) SealSegment() (SegmentInfo, error) {
	return SegmentInfo{}, errNotImplemented
}

// BuildIndex adds index entries for every sealed segment that is not indexed
// yet, or adds none when the entry budget would be exceeded.
func (r *ReplayKeyframeIndexer) BuildIndex() (int, error) {
	return 0, errNotImplemented
}

// Locate locates one recorded frame by jumping to the nearest indexed keyframe
// that is not later than the target and replaying the segment inputs.
func (r *ReplayKeyframeIndexer) Locate(frame int64) (LocateResult, error) {
	return LocateResult{}, errNotImplemented
}

// Position returns the frame of the last successful locate.
func (r *ReplayKeyframeIndexer) Position() int64 {
	return 0
}

// Segments returns every segment in ascending sequence order.
func (r *ReplayKeyframeIndexer) Segments() []SegmentInfo {
	return nil
}

// Segment returns one segment by its one-based sequence number.
func (r *ReplayKeyframeIndexer) Segment(seq int) (SegmentInfo, bool) {
	return SegmentInfo{}, false
}

// Snapshot exports the recorded inputs, segment table and index state.
func (r *ReplayKeyframeIndexer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the recording and index state from a snapshot raised by
// Snapshot.
func (r *ReplayKeyframeIndexer) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports recorded inputs, segment counts and the index progress.
func (r *ReplayKeyframeIndexer) Stats() ReplayStats {
	return ReplayStats{}
}

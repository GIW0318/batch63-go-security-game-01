package task

import (
	"errors"
	"testing"

	impl "gsb/batch63-go-game-dev-12"
)

func newReplay(cfg impl.ReplayConfig, initial impl.FrameState) *impl.ReplayKeyframeIndexer {
	return impl.NewReplayKeyframeIndexer(cfg, initial)
}

func recordRange(t *testing.T, r *impl.ReplayKeyframeIndexer, from, to int64) {
	t.Helper()
	for frame := from; frame <= to; frame++ {
		if _, err := r.Record(frame, int(frame%3)-1, frame%2 == 0); err != nil {
			t.Fatalf("Record(%d) failed: %v", frame, err)
		}
	}
}

func TestRecordRejectsNonContiguousFrames(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 2}, impl.FrameState{Ammo: 3})
	if _, err := r.Record(2, 0, false); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("first frame 2 error = %v, want ErrFrameOrder", err)
	}
	if _, err := r.Record(1, 0, false); err != nil {
		t.Fatalf("Record(1) failed: %v", err)
	}
	if _, err := r.Record(3, 0, false); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("skipped frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := r.Record(1, 0, false); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if stats := r.Stats(); stats.Inputs != 1 || stats.LastFrame != 1 {
		t.Fatalf("stats after rejected frames = %+v, want one recorded frame", stats)
	}
}

func TestRecordAppliesInputsDeterministically(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 3}, impl.FrameState{Ammo: 3})
	steps := []struct {
		frame int64
		move  int
		fire  bool
		want  impl.FrameState
	}{
		{1, 2, true, impl.FrameState{Frame: 1, X: 2, Ammo: 2}},
		{2, -1, true, impl.FrameState{Frame: 2, X: 1, Ammo: 1}},
		{3, 0, true, impl.FrameState{Frame: 3, X: 1, Ammo: 0}},
		{4, 5, true, impl.FrameState{Frame: 4, X: 6, Ammo: 0}},
	}
	for _, step := range steps {
		got, err := r.Record(step.frame, step.move, step.fire)
		if err != nil {
			t.Fatalf("Record(%d) failed: %v", step.frame, err)
		}
		if got != step.want {
			t.Fatalf("state at frame %d = %+v, want %+v", step.frame, got, step.want)
		}
	}
	if stats := r.Stats(); stats.Inputs != 4 || stats.LastFrame != 4 {
		t.Fatalf("stats = %+v, want four inputs and last frame 4", stats)
	}
}

func TestFirstSegmentOpensAtFrameOne(t *testing.T) {
	initial := impl.FrameState{Ammo: 2}
	r := newReplay(impl.ReplayConfig{SegmentFrames: 4}, initial)
	if _, err := r.Record(1, 1, false); err != nil {
		t.Fatalf("Record(1) failed: %v", err)
	}
	seg, ok := r.Segment(1)
	if !ok {
		t.Fatal("first segment is missing")
	}
	if seg.Seq != 1 || seg.StartFrame != 1 || seg.KeyframeFrame != 0 || seg.Frames != 1 {
		t.Fatalf("first segment = %+v, want start 1 and keyframe frame 0", seg)
	}
	if seg.Keyframe != initial {
		t.Fatalf("first keyframe = %+v, want the initial state %+v", seg.Keyframe, initial)
	}
	if seg.Sealed || seg.Indexed {
		t.Fatalf("first segment = %+v, want an open unindexed segment", seg)
	}
	if stats := r.Stats(); stats.Segments != 1 || stats.SealedSegments != 0 || stats.IndexedSegments != 0 {
		t.Fatalf("stats = %+v, want one open segment", stats)
	}
}

func TestSegmentsAutoSealAtFrameLimit(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 2}, impl.FrameState{Ammo: 5})
	recordRange(t, r, 1, 4)
	list := r.Segments()
	if len(list) != 2 {
		t.Fatalf("segment count = %d, want 2", len(list))
	}
	if list[0].StartFrame != 1 || list[0].EndFrame != 2 || list[0].Frames != 2 || !list[0].Sealed {
		t.Fatalf("first segment = %+v, want sealed frames 1-2", list[0])
	}
	if list[1].StartFrame != 3 || list[1].EndFrame != 4 || list[1].KeyframeFrame != 2 || !list[1].Sealed {
		t.Fatalf("second segment = %+v, want sealed frames 3-4 with keyframe frame 2", list[1])
	}
	if stats := r.Stats(); stats.Segments != 2 || stats.SealedSegments != 2 {
		t.Fatalf("stats = %+v, want two sealed segments", stats)
	}
	if _, err := r.Record(5, 0, false); err != nil {
		t.Fatalf("Record(5) failed: %v", err)
	}
	if stats := r.Stats(); stats.Segments != 3 || stats.SealedSegments != 2 {
		t.Fatalf("stats after frame 5 = %+v, want a third open segment", stats)
	}
	tail, ok := r.Segment(3)
	if !ok || tail.StartFrame != 5 || tail.KeyframeFrame != 4 || tail.Sealed {
		t.Fatalf("tail segment = %+v/%v, want open from frame 5", tail, ok)
	}
}

func TestSealSegmentClosesOpenSegment(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 5}, impl.FrameState{Ammo: 1})
	recordRange(t, r, 1, 2)
	seg, err := r.SealSegment()
	if err != nil {
		t.Fatalf("SealSegment failed: %v", err)
	}
	if seg.Seq != 1 || seg.StartFrame != 1 || seg.EndFrame != 2 || seg.Frames != 2 || !seg.Sealed {
		t.Fatalf("sealed segment = %+v, want frames 1-2", seg)
	}
	if _, err := r.SealSegment(); !errors.Is(err, impl.ErrNoOpenSegment) {
		t.Fatalf("second seal error = %v, want ErrNoOpenSegment", err)
	}
	if _, err := r.Record(3, 1, false); err != nil {
		t.Fatalf("Record(3) failed: %v", err)
	}
	next, ok := r.Segment(2)
	if !ok || next.StartFrame != 3 || next.KeyframeFrame != 2 || next.Sealed {
		t.Fatalf("segment after manual seal = %+v/%v, want open from frame 3", next, ok)
	}
}

func TestSealSegmentWithoutRecordingRejected(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 2}, impl.FrameState{})
	if _, err := r.SealSegment(); !errors.Is(err, impl.ErrNoOpenSegment) {
		t.Fatalf("seal on empty replay error = %v, want ErrNoOpenSegment", err)
	}
	if stats := r.Stats(); stats.Segments != 0 || stats.LastFrame != 0 {
		t.Fatalf("stats after rejected seal = %+v, want an empty replay", stats)
	}
}

func TestBuildIndexCountsSealedSegments(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 2}, impl.FrameState{Ammo: 4})
	recordRange(t, r, 1, 6)
	added, err := r.BuildIndex()
	if err != nil {
		t.Fatalf("BuildIndex failed: %v", err)
	}
	if added != 3 {
		t.Fatalf("indexed segments = %d, want 3", added)
	}
	stats := r.Stats()
	if stats.Segments != 3 || stats.SealedSegments != 3 || stats.IndexedSegments != 3 {
		t.Fatalf("stats = %+v, want three sealed and indexed segments", stats)
	}
	for seq := 1; seq <= 3; seq++ {
		seg, ok := r.Segment(seq)
		if !ok || !seg.Sealed || !seg.Indexed {
			t.Fatalf("segment %d = %+v/%v, want sealed and indexed", seq, seg, ok)
		}
	}
}

func TestBuildIndexRespectsEntryLimit(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 2, MaxIndexEntries: 1}, impl.FrameState{Ammo: 2})
	recordRange(t, r, 1, 4)
	if _, err := r.BuildIndex(); !errors.Is(err, impl.ErrIndexFull) {
		t.Fatalf("over-budget index error = %v, want ErrIndexFull", err)
	}
	stats := r.Stats()
	if stats.SealedSegments != 2 || stats.IndexedSegments != 0 {
		t.Fatalf("stats after rejected index = %+v, want two sealed and no indexed segments", stats)
	}
	if seg, ok := r.Segment(1); !ok || seg.Indexed {
		t.Fatalf("segment 1 = %+v/%v, want sealed but not indexed", seg, ok)
	}
}

func TestBuildIndexIsIdempotent(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 2}, impl.FrameState{Ammo: 3})
	recordRange(t, r, 1, 6)
	first, err := r.BuildIndex()
	if err != nil || first != 3 {
		t.Fatalf("first BuildIndex = %d/%v, want 3", first, err)
	}
	second, err := r.BuildIndex()
	if err != nil {
		t.Fatalf("second BuildIndex failed: %v", err)
	}
	if second != 0 {
		t.Fatalf("second BuildIndex = %d, want 0", second)
	}
	if stats := r.Stats(); stats.IndexedSegments != 3 {
		t.Fatalf("indexed segments = %d, want 3", stats.IndexedSegments)
	}
}

func TestSeekUsesNearestIndexedKeyframe(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 2}, impl.FrameState{Ammo: 6})
	recordRange(t, r, 1, 6)
	if _, err := r.BuildIndex(); err != nil {
		t.Fatalf("BuildIndex failed: %v", err)
	}
	middle, err := r.Locate(4)
	if err != nil {
		t.Fatalf("Locate(4) failed: %v", err)
	}
	if middle.Frame != 4 || middle.KeyframeFrame != 2 || middle.Replayed != 2 {
		t.Fatalf("Locate(4) = %+v, want keyframe 2 and two replayed frames", middle)
	}
	if middle.State.Frame != 4 {
		t.Fatalf("seek state frame = %d, want 4", middle.State.Frame)
	}
	head, err := r.Locate(1)
	if err != nil {
		t.Fatalf("Locate(1) failed: %v", err)
	}
	if head.KeyframeFrame != 0 || head.Replayed != 1 {
		t.Fatalf("Locate(1) = %+v, want the initial keyframe and one replayed frame", head)
	}
	tail, err := r.Locate(6)
	if err != nil {
		t.Fatalf("Locate(6) failed: %v", err)
	}
	if tail.KeyframeFrame != 4 || tail.Replayed != 2 {
		t.Fatalf("Locate(6) = %+v, want keyframe 4 and two replayed frames", tail)
	}
}

func TestSeekUpdatesPlaybackPosition(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 2}, impl.FrameState{Ammo: 4})
	if r.Position() != 0 {
		t.Fatalf("initial position = %d, want 0", r.Position())
	}
	recordRange(t, r, 1, 6)
	if _, err := r.BuildIndex(); err != nil {
		t.Fatalf("BuildIndex failed: %v", err)
	}
	if _, err := r.Locate(5); err != nil {
		t.Fatalf("Locate(5) failed: %v", err)
	}
	if r.Position() != 5 {
		t.Fatalf("position after Locate(5) = %d, want 5", r.Position())
	}
	if _, err := r.Locate(2); err != nil {
		t.Fatalf("Locate(2) failed: %v", err)
	}
	if r.Position() != 2 {
		t.Fatalf("position after Locate(2) = %d, want 2", r.Position())
	}
}

func TestSeekRejectsFramesOutsideRecording(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 2}, impl.FrameState{Ammo: 2})
	recordRange(t, r, 1, 3)
	if _, err := r.Locate(0); !errors.Is(err, impl.ErrFrameOutOfRange) {
		t.Fatalf("Locate(0) error = %v, want ErrFrameOutOfRange", err)
	}
	if _, err := r.Locate(4); !errors.Is(err, impl.ErrFrameOutOfRange) {
		t.Fatalf("Locate(4) error = %v, want ErrFrameOutOfRange", err)
	}
	if r.Position() != 0 {
		t.Fatalf("position after rejected seeks = %d, want 0", r.Position())
	}
}

func TestUnsealedTailSegmentStaysOutOfIndex(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 2}, impl.FrameState{Ammo: 5})
	recordRange(t, r, 1, 5)
	added, err := r.BuildIndex()
	if err != nil {
		t.Fatalf("BuildIndex failed: %v", err)
	}
	if added != 2 {
		t.Fatalf("indexed segments = %d, want 2", added)
	}
	stats := r.Stats()
	if stats.Segments != 3 || stats.SealedSegments != 2 || stats.IndexedSegments != 2 {
		t.Fatalf("stats = %+v, want two sealed segments out of three", stats)
	}
	tail, ok := r.Segment(3)
	if !ok || tail.Sealed || tail.Indexed || tail.StartFrame != 5 || tail.Frames != 1 {
		t.Fatalf("tail segment = %+v/%v, want an unsealed unindexed tail", tail, ok)
	}
}

func TestSnapshotRestorePreservesReplayIndex(t *testing.T) {
	cfg := impl.ReplayConfig{SegmentFrames: 2}
	r := newReplay(cfg, impl.FrameState{Ammo: 6})
	recordRange(t, r, 1, 6)
	if _, err := r.BuildIndex(); err != nil {
		t.Fatalf("BuildIndex failed: %v", err)
	}
	if _, err := r.Locate(4); err != nil {
		t.Fatalf("Locate(4) failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newReplay(cfg, impl.FrameState{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != r.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), r.Stats())
	}
	if restored.Position() != 4 {
		t.Fatalf("restored position = %d, want 4", restored.Position())
	}
	before := r.Segments()
	after := restored.Segments()
	if len(after) != len(before) {
		t.Fatalf("restored segments = %+v, want %+v", after, before)
	}
	for i := range before {
		if after[i] != before[i] {
			t.Fatalf("restored segment %d = %+v, want %+v", i, after[i], before[i])
		}
	}
	result, err := restored.Locate(5)
	if err != nil {
		t.Fatalf("Seek after restore failed: %v", err)
	}
	if result.KeyframeFrame != 4 || result.Replayed != 1 {
		t.Fatalf("seek after restore = %+v, want keyframe 4 and one replayed frame", result)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	r := newReplay(impl.ReplayConfig{SegmentFrames: 2}, impl.FrameState{Ammo: 3})
	recordRange(t, r, 1, 4)
	if _, err := r.BuildIndex(); err != nil {
		t.Fatalf("BuildIndex failed: %v", err)
	}
	if _, err := r.Locate(3); err != nil {
		t.Fatalf("Locate(3) failed: %v", err)
	}
	before := r.Stats()
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore([]byte("not-a-replay")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if r.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", r.Stats(), before)
	}
	if r.Position() != 3 {
		t.Fatalf("position after bad restore = %d, want 3", r.Position())
	}
	seg, ok := r.Segment(1)
	if !ok || !seg.Sealed || !seg.Indexed {
		t.Fatalf("segment 1 after bad restore = %+v/%v, want sealed and indexed", seg, ok)
	}
}

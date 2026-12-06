package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-render-09"
)

func newAllocator(width int) *impl.StencilBitAllocator {
	return impl.NewStencilBitAllocator(impl.StencilConfig{Width: width})
}

func reserveEffect(t *testing.T, a *impl.StencilBitAllocator, req impl.EffectRequest) impl.EffectSegment {
	t.Helper()
	segment, err := a.Reserve(req)
	if err != nil {
		t.Fatalf("Reserve(%q) failed: %v", req.EffectID, err)
	}
	return segment
}

func segmentMask(start, width int) uint64 {
	if width >= 64 {
		return ^uint64(0)
	}
	return (uint64(1)<<uint(width) - 1) << uint(start)
}

func TestConfigAndValidation(t *testing.T) {
	cfg := impl.StencilConfig{Width: 8}
	a := impl.NewStencilBitAllocator(cfg)
	if got := a.Config(); got != cfg {
		t.Fatalf("Config() = %+v, want %+v", got, cfg)
	}
	if err := impl.ValidateStencilConfig(cfg); err != nil {
		t.Fatalf("ValidateStencilConfig(valid) = %v, want nil", err)
	}
	for _, candidate := range []impl.StencilConfig{{Width: 0}, {Width: -2}, {Width: 65}} {
		if err := impl.ValidateStencilConfig(candidate); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("ValidateStencilConfig(%+v) = %v, want ErrInvalidConfig", candidate, err)
		}
	}
}

func TestReserveValidation(t *testing.T) {
	a := newAllocator(8)
	bad := []impl.EffectRequest{
		{EffectID: "", Width: 2},
		{EffectID: "effect-a", Width: -1},
		{EffectID: "effect-a", Width: 9},
	}
	for _, req := range bad {
		if _, err := a.Reserve(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Reserve(%+v) = %v, want ErrInvalidRequest", req, err)
		}
	}
	segment := reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-a", Width: 4, Priority: 1, RestoreValue: 0x5})
	if segment.Start != 0 || segment.Width != 4 || segment.Mask != segmentMask(0, 4) || segment.RestoreValue != 0x5 {
		t.Fatalf("segment = %+v, want start 0, width 4 and mask 0xF", segment)
	}
	if _, err := a.Reserve(impl.EffectRequest{EffectID: "effect-a", Width: 2}); !errors.Is(err, impl.ErrEffectExists) {
		t.Fatalf("duplicate Reserve = %v, want ErrEffectExists", err)
	}
}

func TestLowestContiguousSegment(t *testing.T) {
	a := newAllocator(8)
	first := reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-a", Width: 4, Priority: 1})
	second := reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-b", Width: 4, Priority: 1})
	if first.Start != 0 || first.Mask != segmentMask(0, 4) {
		t.Fatalf("first segment = %+v, want start 0", first)
	}
	if second.Start != 4 || second.Mask != segmentMask(4, 4) {
		t.Fatalf("second segment = %+v, want start 4", second)
	}
	segments := a.Segments()
	if len(segments) != 2 || segments[0].EffectID != "effect-a" || segments[1].EffectID != "effect-b" {
		t.Fatalf("Segments() = %+v, want effect-a then effect-b", segments)
	}
}

func TestFragmentedSpaceIsRejected(t *testing.T) {
	a := newAllocator(8)
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-a", Width: 4, Priority: 5})
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-b", Width: 4, Priority: 5})
	if _, err := a.Reserve(impl.EffectRequest{EffectID: "effect-c", Width: 2, Priority: 9}); !errors.Is(err, impl.ErrNoContiguousSegment) {
		t.Fatalf("fragmented Reserve = %v, want ErrNoContiguousSegment", err)
	}
	segments := a.Segments()
	if len(segments) != 2 || segments[0].Start != 0 || segments[1].Start != 4 {
		t.Fatalf("segments after rejection = %+v, want the two original segments", segments)
	}
	if stats := a.Stats(); stats.Rejected != 1 || stats.Preemptions != 0 || stats.Effects != 2 {
		t.Fatalf("stats after rejection = %+v, want one rejection and no preemption", stats)
	}
}

func TestSamePriorityDoesNotPreempt(t *testing.T) {
	a := newAllocator(8)
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-a", Width: 4, Priority: 5, Preemptible: true})
	if _, err := a.Reserve(impl.EffectRequest{EffectID: "effect-b", Width: 6, Priority: 5}); !errors.Is(err, impl.ErrNoContiguousSegment) {
		t.Fatalf("same priority Reserve = %v, want ErrNoContiguousSegment", err)
	}
	if _, ok := a.Segment("effect-a"); !ok {
		t.Fatal("same priority request preempted the earlier effect")
	}
	segment := reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-c", Width: 4, Priority: 5})
	if segment.Start != 4 {
		t.Fatalf("same priority follow-up segment = %+v, want start 4", segment)
	}
}

func TestPreemptsLowerPriorityPreemptibleEffect(t *testing.T) {
	a := newAllocator(8)
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-low", Width: 4, Priority: 1, Preemptible: true})
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-high", Width: 4, Priority: 2})
	segment := reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-new", Width: 4, Priority: 9})
	if segment.Start != 0 {
		t.Fatalf("new segment = %+v, want start 0", segment)
	}
	if _, ok := a.Segment("effect-low"); ok {
		t.Fatal("lower priority preemptible effect is still active")
	}
	if _, ok := a.Segment("effect-high"); !ok {
		t.Fatal("higher priority effect was preempted")
	}
	stats := a.Stats()
	if stats.Effects != 2 || stats.Preemptions != 1 {
		t.Fatalf("stats after preemption = %+v, want two effects and one preemption", stats)
	}
}

func TestHigherOrEqualPriorityIsNotPreempted(t *testing.T) {
	a := newAllocator(8)
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-a", Width: 4, Priority: 5, Preemptible: true})
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-b", Width: 4, Priority: 5, Preemptible: true})
	if _, err := a.Reserve(impl.EffectRequest{EffectID: "effect-c", Width: 6, Priority: 5}); !errors.Is(err, impl.ErrNoContiguousSegment) {
		t.Fatalf("equal priority Reserve = %v, want ErrNoContiguousSegment", err)
	}
	if _, err := a.Reserve(impl.EffectRequest{EffectID: "effect-d", Width: 6, Priority: 4}); !errors.Is(err, impl.ErrNoContiguousSegment) {
		t.Fatalf("lower priority Reserve = %v, want ErrNoContiguousSegment", err)
	}
	if _, ok := a.Segment("effect-a"); !ok {
		t.Fatal("effect-a was preempted by an equal or lower priority request")
	}
	if _, ok := a.Segment("effect-b"); !ok {
		t.Fatal("effect-b was preempted by an equal or lower priority request")
	}
}

func TestNonPreemptibleEffectIsNeverPreempted(t *testing.T) {
	a := newAllocator(8)
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-fixed", Width: 4, Priority: 1, Preemptible: false})
	if _, err := a.Reserve(impl.EffectRequest{EffectID: "effect-new", Width: 6, Priority: 9}); !errors.Is(err, impl.ErrNoContiguousSegment) {
		t.Fatalf("Reserve over non-preemptible effect = %v, want ErrNoContiguousSegment", err)
	}
	if _, ok := a.Segment("effect-fixed"); !ok {
		t.Fatal("non-preemptible effect was preempted")
	}
	if stats := a.Stats(); stats.Rejected != 1 || stats.Preemptions != 0 {
		t.Fatalf("stats = %+v, want one rejection and no preemption", stats)
	}
}

func TestReleaseFreesLowestStart(t *testing.T) {
	a := newAllocator(8)
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-a", Width: 2, Priority: 1})
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-b", Width: 2, Priority: 1})
	if err := a.Release("effect-a"); err != nil {
		t.Fatalf("Release(effect-a) = %v, want nil", err)
	}
	if _, ok := a.Segment("effect-a"); ok {
		t.Fatal("released effect is still active")
	}
	if err := a.Release("effect-a"); !errors.Is(err, impl.ErrEffectNotFound) {
		t.Fatalf("second Release(effect-a) = %v, want ErrEffectNotFound", err)
	}
	reused := reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-c", Width: 2, Priority: 1})
	if reused.Start != 0 {
		t.Fatalf("reused segment = %+v, want start 0", reused)
	}
	tail := reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-d", Width: 4, Priority: 1})
	if tail.Start != 4 {
		t.Fatalf("tail segment = %+v, want start 4", tail)
	}
}

func TestEndFrameReclaimsTemporaryEffects(t *testing.T) {
	a := newAllocator(8)
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-temp", Width: 2, Priority: 1, Persistent: false})
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-keep", Width: 3, Priority: 1, Persistent: true})
	if err := a.BeginFrame(0); err != nil {
		t.Fatalf("BeginFrame(0) = %v, want nil", err)
	}
	result, err := a.EndFrame()
	if err != nil {
		t.Fatalf("EndFrame() = %v, want nil", err)
	}
	if len(result.Reclaimed) != 1 || result.Reclaimed[0] != "effect-temp" {
		t.Fatalf("reclaimed = %v, want [effect-temp]", result.Reclaimed)
	}
	if len(result.Kept) != 1 || result.Kept[0] != "effect-keep" {
		t.Fatalf("kept = %v, want [effect-keep]", result.Kept)
	}
	segments := a.Segments()
	if len(segments) != 1 || segments[0].EffectID != "effect-keep" {
		t.Fatalf("segments after EndFrame = %+v, want only effect-keep", segments)
	}
	second, err := a.EndFrame()
	if err != nil {
		t.Fatalf("second EndFrame() = %v, want nil", err)
	}
	if len(second.Reclaimed) != 0 || len(second.Kept) != 1 {
		t.Fatalf("second reclaim = %+v, want no reclaimed effects and one kept", second)
	}
	if stats := a.Stats(); stats.Reclaimed != 1 || stats.Effects != 1 {
		t.Fatalf("stats after reclaim = %+v, want one reclaimed effect", stats)
	}
}

func TestFrameNumberMustIncrease(t *testing.T) {
	a := newAllocator(8)
	if err := a.BeginFrame(2); err != nil {
		t.Fatalf("BeginFrame(2) = %v, want nil", err)
	}
	if err := a.BeginFrame(2); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("repeated BeginFrame(2) = %v, want ErrInvalidFrame", err)
	}
	if err := a.BeginFrame(1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("BeginFrame(1) = %v, want ErrInvalidFrame", err)
	}
	if err := a.BeginFrame(-1); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("BeginFrame(-1) = %v, want ErrInvalidFrame", err)
	}
	if err := a.BeginFrame(3); err != nil {
		t.Fatalf("BeginFrame(3) = %v, want nil", err)
	}
	if stats := a.Stats(); stats.Frame != 3 {
		t.Fatalf("frame = %d, want 3", stats.Frame)
	}
}

func TestStatsCountPreemptionsAndRejections(t *testing.T) {
	a := newAllocator(8)
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-low", Width: 4, Priority: 1, Preemptible: true})
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-fixed", Width: 4, Priority: 2})
	preempting := reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-new", Width: 4, Priority: 5})
	if preempting.Start != 0 {
		t.Fatalf("preempting segment = %+v, want start 0", preempting)
	}
	stats := a.Stats()
	if stats.Effects != 2 || stats.Preemptions != 1 || stats.Rejected != 0 {
		t.Fatalf("stats after preemption = %+v, want two effects and one preemption", stats)
	}
	if err := a.Release("effect-new"); err != nil {
		t.Fatalf("Release(effect-new) = %v, want nil", err)
	}
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-fill", Width: 4, Priority: 3})
	if _, err := a.Reserve(impl.EffectRequest{EffectID: "effect-over", Width: 4, Priority: 3}); !errors.Is(err, impl.ErrNoContiguousSegment) {
		t.Fatalf("Reserve over full width = %v, want ErrNoContiguousSegment", err)
	}
	stats = a.Stats()
	if stats.Effects != 2 || stats.Preemptions != 1 || stats.Rejected != 1 {
		t.Fatalf("final stats = %+v, want two effects, one preemption and one rejection", stats)
	}
}

func TestResetClearsState(t *testing.T) {
	a := newAllocator(8)
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-a", Width: 3, Priority: 1})
	if err := a.BeginFrame(5); err != nil {
		t.Fatalf("BeginFrame(5) = %v, want nil", err)
	}
	if err := a.Reset(); err != nil {
		t.Fatalf("Reset() = %v, want nil", err)
	}
	if stats := a.Stats(); stats != (impl.AllocatorStats{}) {
		t.Fatalf("stats after Reset = %+v, want zero", stats)
	}
	if len(a.Segments()) != 0 {
		t.Fatalf("segments after Reset = %+v, want none", a.Segments())
	}
	if got := a.Config(); got != (impl.StencilConfig{Width: 8}) {
		t.Fatalf("config after Reset = %+v, want width 8", got)
	}
	if err := a.BeginFrame(0); err != nil {
		t.Fatalf("BeginFrame(0) after Reset = %v, want nil", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	a := newAllocator(8)
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-a", Width: 4, Priority: 1, Persistent: true, RestoreValue: 0x3})
	reserveEffect(t, a, impl.EffectRequest{EffectID: "effect-b", Width: 2, Priority: 2, RestoreValue: 0x1})
	if err := a.BeginFrame(2); err != nil {
		t.Fatalf("BeginFrame(2) = %v, want nil", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() = %v, want nil", err)
	}
	restored := newAllocator(8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() = %v, want nil", err)
	}
	if got := restored.Config(); got != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", got, a.Config())
	}
	originalSegments := a.Segments()
	restoredSegments := restored.Segments()
	if len(originalSegments) != len(restoredSegments) {
		t.Fatalf("restored segments = %d, want %d", len(restoredSegments), len(originalSegments))
	}
	for i := range originalSegments {
		if originalSegments[i] != restoredSegments[i] {
			t.Fatalf("restored segment %d = %+v, want %+v", i, restoredSegments[i], originalSegments[i])
		}
	}
	if got, want := restored.Stats(), a.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
	segment := reserveEffect(t, restored, impl.EffectRequest{EffectID: "effect-c", Width: 2, Priority: 3})
	if segment.Start != 6 {
		t.Fatalf("segment after restore = %+v, want start 6", segment)
	}
	beforeSegments := restored.Segments()
	beforeStats := restored.Stats()
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(garbage) = %v, want ErrBadSnapshot", err)
	}
	afterSegments := restored.Segments()
	if len(afterSegments) != len(beforeSegments) {
		t.Fatalf("segments after rejected restore = %d, want %d", len(afterSegments), len(beforeSegments))
	}
	for i := range beforeSegments {
		if beforeSegments[i] != afterSegments[i] {
			t.Fatalf("segment %d after rejected restore = %+v, want %+v", i, afterSegments[i], beforeSegments[i])
		}
	}
	if after := restored.Stats(); after != beforeStats {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, beforeStats)
	}
}

func TestConcurrentReserveNeverOverlaps(t *testing.T) {
	a := newAllocator(16)
	const workers = 8
	var wg sync.WaitGroup
	successes := make(chan impl.EffectSegment, workers)
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			req := impl.EffectRequest{
				EffectID: "effect-" + string(rune('a'+id)),
				Width:    3,
				Priority: 1,
			}
			segment, err := a.Reserve(req)
			if err != nil {
				failures <- err
				return
			}
			successes <- segment
		}(i)
	}
	wg.Wait()
	close(successes)
	close(failures)
	for err := range failures {
		if !errors.Is(err, impl.ErrNoContiguousSegment) {
			t.Fatalf("concurrent reserve error = %v, want ErrNoContiguousSegment", err)
		}
	}
	occupied := make([]bool, 16)
	count := 0
	widthSum := 0
	for segment := range successes {
		count++
		widthSum += segment.Width
		if segment.Mask != segmentMask(segment.Start, segment.Width) {
			t.Fatalf("segment mask = %x, want %x for start %d width %d", segment.Mask, segmentMask(segment.Start, segment.Width), segment.Start, segment.Width)
		}
		for bit := segment.Start; bit < segment.Start+segment.Width; bit++ {
			if bit < 0 || bit >= len(occupied) {
				t.Fatalf("segment %+v is outside the bit plane", segment)
			}
			if occupied[bit] {
				t.Fatalf("bit %d was handed to two effects", bit)
			}
			occupied[bit] = true
		}
	}
	if count != 5 || widthSum != 15 {
		t.Fatalf("successful reservations = %d/%d, want 5 reservations and 15 bits", count, widthSum)
	}
	if stats := a.Stats(); stats.Effects != 5 || stats.Preemptions != 0 {
		t.Fatalf("stats after concurrent reserve = %+v, want five effects and no preemption", stats)
	}
}

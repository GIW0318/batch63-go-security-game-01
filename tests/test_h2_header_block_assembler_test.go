package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-net-04"
)

func newAssembler() *impl.H2HeaderBlockAssembler {
	return impl.NewH2HeaderBlockAssembler(impl.AssemblerConfig{
		MaxFrameBytes:      16,
		MaxBlockBytes:      64,
		MaxContinuations:   4,
		MaxConnectionBytes: 256,
	})
}

func headerFrame(streamID uint32, payload string, endHeaders bool) impl.HeaderFrame {
	return impl.HeaderFrame{StreamID: streamID, Payload: []byte(payload), EndHeaders: endHeaders}
}

func TestAcceptFirstFrameOpensWindow(t *testing.T) {
	a := newAssembler()
	res, err := a.AcceptFrame(headerFrame(1, "abc", false))
	if err != nil {
		t.Fatalf("AcceptFrame failed: %v", err)
	}
	if res.StreamID != 1 || res.Complete || res.Frames != 1 || string(res.Block) != "abc" {
		t.Fatalf("result = %+v, want an open window with abc", res)
	}
	if streamID, ok := a.ActiveStream(); !ok || streamID != 1 {
		t.Fatalf("ActiveStream = %d/%v, want stream 1", streamID, ok)
	}
	status, ok := a.StreamState(1)
	if !ok || !status.Active || status.Bytes != 3 || status.Frames != 1 || status.Complete || status.Reset {
		t.Fatalf("stream state = %+v/%v, want an active three-byte window", status, ok)
	}
	stats := a.Stats()
	if stats.Frames != 1 || stats.Bytes != 3 || stats.Completed != 0 || stats.Resets != 0 {
		t.Fatalf("stats = %+v, want one accepted frame", stats)
	}
}

func TestContinuationAccumulatesPayload(t *testing.T) {
	a := newAssembler()
	if _, err := a.AcceptFrame(headerFrame(1, "ab", false)); err != nil {
		t.Fatalf("first frame failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(1, "cd", false)); err != nil {
		t.Fatalf("second frame failed: %v", err)
	}
	res, err := a.AcceptFrame(headerFrame(1, "ef", true))
	if err != nil {
		t.Fatalf("end frame failed: %v", err)
	}
	if !res.Complete || string(res.Block) != "abcdef" || res.Frames != 3 {
		t.Fatalf("result = %+v, want a complete abcdef block", res)
	}
	if _, ok := a.ActiveStream(); ok {
		t.Fatal("completed stream still owns the window")
	}
	block, ok := a.CompletedBlock(1)
	if !ok || string(block) != "abcdef" {
		t.Fatalf("CompletedBlock = %q/%v, want abcdef", string(block), ok)
	}
	status, ok := a.StreamState(1)
	if !ok || !status.Complete || status.Bytes != 6 || status.Frames != 3 {
		t.Fatalf("stream state = %+v/%v, want a completed six-byte block", status, ok)
	}
}

func TestEndHeadersOnFirstFrameCompletes(t *testing.T) {
	a := newAssembler()
	res, err := a.AcceptFrame(headerFrame(1, "hdr", true))
	if err != nil {
		t.Fatalf("AcceptFrame failed: %v", err)
	}
	if !res.Complete || res.Frames != 1 || string(res.Block) != "hdr" {
		t.Fatalf("result = %+v, want an immediately complete block", res)
	}
	if stats := a.Stats(); stats.Completed != 1 || stats.Frames != 1 || stats.Bytes != 3 {
		t.Fatalf("stats = %+v, want one completed block", stats)
	}
}

func TestAcceptFrameRejectsInvalidFrame(t *testing.T) {
	a := newAssembler()
	if _, err := a.AcceptFrame(headerFrame(0, "abc", false)); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("stream zero error = %v, want ErrInvalidFrame", err)
	}
	if _, err := a.AcceptFrame(headerFrame(1, "", false)); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("empty payload error = %v, want ErrInvalidFrame", err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(1, "abc", false)); !errors.Is(err, impl.ErrAssemblerClosed) {
		t.Fatalf("closed assembler error = %v, want ErrAssemblerClosed", err)
	}
}

func TestFrameSizeLimitRejectsOversizedPayload(t *testing.T) {
	a := impl.NewH2HeaderBlockAssembler(impl.AssemblerConfig{
		MaxFrameBytes:      4,
		MaxBlockBytes:      64,
		MaxContinuations:   4,
		MaxConnectionBytes: 256,
	})
	if _, err := a.AcceptFrame(headerFrame(1, "abcde", false)); !errors.Is(err, impl.ErrFrameTooLarge) {
		t.Fatalf("oversized frame error = %v, want ErrFrameTooLarge", err)
	}
	if _, ok := a.ActiveStream(); ok {
		t.Fatal("oversized frame opened a window")
	}
	if stats := a.Stats(); stats.Frames != 0 || stats.Bytes != 0 {
		t.Fatalf("stats = %+v, want no accepted frame", stats)
	}
}

func TestInterleavedStreamResetsWindow(t *testing.T) {
	a := newAssembler()
	if _, err := a.AcceptFrame(headerFrame(1, "aa", false)); err != nil {
		t.Fatalf("first frame failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(2, "bb", false)); !errors.Is(err, impl.ErrStreamInterleaved) {
		t.Fatalf("interleaved frame error = %v, want ErrStreamInterleaved", err)
	}
	if _, ok := a.ActiveStream(); ok {
		t.Fatal("interleaved frame left a window open")
	}
	status, ok := a.StreamState(1)
	if !ok || !status.Reset || status.Active || status.Bytes != 0 {
		t.Fatalf("stream state = %+v/%v, want a reset slot with no payload", status, ok)
	}
	if stats := a.Stats(); stats.Resets != 1 || stats.Frames != 1 {
		t.Fatalf("stats = %+v, want one reset after one accepted frame", stats)
	}
}

func TestPostCompletionFrameRejected(t *testing.T) {
	a := newAssembler()
	if _, err := a.AcceptFrame(headerFrame(1, "a", false)); err != nil {
		t.Fatalf("first frame failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(1, "b", true)); err != nil {
		t.Fatalf("completing frame failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(1, "c", false)); !errors.Is(err, impl.ErrStreamComplete) {
		t.Fatalf("frame after completion error = %v, want ErrStreamComplete", err)
	}
	block, ok := a.CompletedBlock(1)
	if !ok || string(block) != "ab" {
		t.Fatalf("CompletedBlock = %q/%v, want ab", string(block), ok)
	}
}

func TestStreamByteBudgetResets(t *testing.T) {
	a := impl.NewH2HeaderBlockAssembler(impl.AssemblerConfig{
		MaxFrameBytes:      16,
		MaxBlockBytes:      6,
		MaxContinuations:   4,
		MaxConnectionBytes: 256,
	})
	if _, err := a.AcceptFrame(headerFrame(1, "abcd", false)); err != nil {
		t.Fatalf("first frame failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(1, "efgh", true)); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("byte budget error = %v, want ErrBudgetExceeded", err)
	}
	if _, ok := a.ActiveStream(); ok {
		t.Fatal("budget failure left a window open")
	}
	status, ok := a.StreamState(1)
	if !ok || !status.Reset || status.Complete {
		t.Fatalf("stream state = %+v/%v, want a reset slot", status, ok)
	}
	if stats := a.Stats(); stats.Resets != 1 || stats.Completed != 0 {
		t.Fatalf("stats = %+v, want one reset and no completion", stats)
	}
}

func TestContinuationCountBudget(t *testing.T) {
	a := impl.NewH2HeaderBlockAssembler(impl.AssemblerConfig{
		MaxFrameBytes:      16,
		MaxBlockBytes:      64,
		MaxContinuations:   2,
		MaxConnectionBytes: 256,
	})
	if _, err := a.AcceptFrame(headerFrame(1, "a", false)); err != nil {
		t.Fatalf("first frame failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(1, "b", false)); err != nil {
		t.Fatalf("first continuation failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(1, "c", false)); err != nil {
		t.Fatalf("second continuation failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(1, "d", false)); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("continuation budget error = %v, want ErrBudgetExceeded", err)
	}
	if _, ok := a.ActiveStream(); ok {
		t.Fatal("continuation budget failure left a window open")
	}
}

func TestResetStreamMarksResetAndIsIdempotent(t *testing.T) {
	a := newAssembler()
	if _, err := a.AcceptFrame(headerFrame(1, "abc", false)); err != nil {
		t.Fatalf("first frame failed: %v", err)
	}
	if err := a.ResetStream(1); err != nil {
		t.Fatalf("ResetStream failed: %v", err)
	}
	status, ok := a.StreamState(1)
	if !ok || !status.Reset || status.Active || status.Bytes != 0 {
		t.Fatalf("stream state = %+v/%v, want a reset slot", status, ok)
	}
	if _, ok := a.ActiveStream(); ok {
		t.Fatal("reset stream still owns the window")
	}
	if err := a.ResetStream(1); err != nil {
		t.Fatalf("second ResetStream failed: %v", err)
	}
	if err := a.ResetStream(9); !errors.Is(err, impl.ErrStreamNotFound) {
		t.Fatalf("unknown stream reset error = %v, want ErrStreamNotFound", err)
	}
	if _, ok := a.CompletedBlock(1); ok {
		t.Fatal("reset stream still exposes a completed block")
	}
}

func TestCloseRejectsFurtherFrames(t *testing.T) {
	a := newAssembler()
	if err := a.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(1, "abc", false)); !errors.Is(err, impl.ErrAssemblerClosed) {
		t.Fatalf("closed frame error = %v, want ErrAssemblerClosed", err)
	}
}

func TestStatsCountsFramesBytesAndCompletions(t *testing.T) {
	a := newAssembler()
	if _, err := a.AcceptFrame(headerFrame(1, "one", true)); err != nil {
		t.Fatalf("first stream failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(2, "two", true)); err != nil {
		t.Fatalf("second stream failed: %v", err)
	}
	stats := a.Stats()
	if stats.Frames != 2 || stats.Completed != 2 || stats.Resets != 0 || stats.Bytes != 6 {
		t.Fatalf("stats = %+v, want two completed six-byte blocks", stats)
	}
	if got := a.ConnectionBytes(); got != 6 {
		t.Fatalf("ConnectionBytes = %d, want 6", got)
	}
}

func TestSnapshotRestoreActiveWindow(t *testing.T) {
	a := newAssembler()
	if _, err := a.AcceptFrame(headerFrame(1, "ab", false)); err != nil {
		t.Fatalf("first frame failed: %v", err)
	}
	if _, err := a.AcceptFrame(headerFrame(1, "cd", false)); err != nil {
		t.Fatalf("second frame failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newAssembler()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if streamID, ok := restored.ActiveStream(); !ok || streamID != 1 {
		t.Fatalf("restored ActiveStream = %d/%v, want stream 1", streamID, ok)
	}
	res, err := restored.AcceptFrame(headerFrame(1, "ef", true))
	if err != nil {
		t.Fatalf("restored end frame failed: %v", err)
	}
	if !res.Complete || string(res.Block) != "abcdef" {
		t.Fatalf("restored block = %q/%v, want abcdef", string(res.Block), res.Complete)
	}
	stats := restored.Stats()
	if stats.Frames != 3 || stats.Bytes != 6 || stats.Completed != 1 {
		t.Fatalf("restored stats = %+v, want three frames and one completed block", stats)
	}
}

func TestRestoreRejectsMalformedAndKeepsWindow(t *testing.T) {
	a := newAssembler()
	if _, err := a.AcceptFrame(headerFrame(1, "ab", false)); err != nil {
		t.Fatalf("first frame failed: %v", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("text restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty object restore error = %v, want ErrBadSnapshot", err)
	}
	if streamID, ok := a.ActiveStream(); !ok || streamID != 1 {
		t.Fatalf("ActiveStream after failed restore = %d/%v, want stream 1", streamID, ok)
	}
	if status, ok := a.StreamState(1); !ok || status.Bytes != 2 {
		t.Fatalf("stream state after failed restore = %+v/%v, want two bytes", status, ok)
	}
}

func TestConcurrentSameStreamFramesAreAtomic(t *testing.T) {
	a := impl.NewH2HeaderBlockAssembler(impl.AssemblerConfig{
		MaxFrameBytes:      16,
		MaxBlockBytes:      256,
		MaxContinuations:   64,
		MaxConnectionBytes: 1024,
	})

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.AcceptFrame(headerFrame(1, "xx", false))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent frame error = %v, want nil", err)
		}
	}
	stats := a.Stats()
	if stats.Frames != workers || stats.Bytes != workers*2 {
		t.Fatalf("stats = %+v, want %d frames and %d bytes", stats, workers, workers*2)
	}
	status, ok := a.StreamState(1)
	if !ok || status.Frames != workers || status.Bytes != workers*2 {
		t.Fatalf("stream state = %+v/%v, want %d frames and %d bytes", status, ok, workers, workers*2)
	}
	res, err := a.AcceptFrame(headerFrame(1, "!", true))
	if err != nil {
		t.Fatalf("end frame failed: %v", err)
	}
	want := strings.Repeat("xx", workers) + "!"
	if !res.Complete || string(res.Block) != want {
		t.Fatalf("block length = %d, want %d", len(res.Block), len(want))
	}
}

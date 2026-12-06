package task

import (
	"math"
	"testing"

	impl "gsb/batch63-go-game-render-05"
)

func newShadowAccumulator(maxOccluders int) *impl.TranslucentShadowAccumulator {
	return impl.NewTranslucentShadowAccumulator(impl.ShadowConfig{
		MaxOccludersPerReceiver: maxOccluders,
	})
}

func mustLight(t *testing.T, a *impl.TranslucentShadowAccumulator, id string) {
	t.Helper()
	if err := a.RegisterLight(id); err != nil {
		t.Fatalf("RegisterLight(%q) failed: %v", id, err)
	}
}

func mustReceiver(t *testing.T, a *impl.TranslucentShadowAccumulator, id string) {
	t.Helper()
	if err := a.RegisterReceiver(id); err != nil {
		t.Fatalf("RegisterReceiver(%q) failed: %v", id, err)
	}
}

func filterOccluder(id, receiverID, lightID string, distance, r, g, b float64) impl.Occluder {
	return impl.Occluder{
		ID:           id,
		ReceiverID:   receiverID,
		LightID:      lightID,
		Transmission: impl.RGB{R: r, G: g, B: b},
		Distance:     distance,
	}
}

func mustSubmit(t *testing.T, a *impl.TranslucentShadowAccumulator, occ impl.Occluder) {
	t.Helper()
	if err := a.Submit(occ); err != nil {
		t.Fatalf("Submit(%q) failed: %v", occ.ID, err)
	}
}

func mustFlush(t *testing.T, a *impl.TranslucentShadowAccumulator) impl.FlushReport {
	t.Helper()
	report, err := a.Flush()
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	return report
}

func requireRGB(t *testing.T, got, want impl.RGB) {
	t.Helper()
	if math.Abs(got.R-want.R) > 1e-9 || math.Abs(got.G-want.G) > 1e-9 || math.Abs(got.B-want.B) > 1e-9 {
		t.Fatalf("rgb = %+v, want %+v", got, want)
	}
}

func TestRegisterLightValidatesAndRejectsDuplicates(t *testing.T) {
	a := newShadowAccumulator(0)
	if err := a.RegisterLight(" "); err != impl.ErrInvalidRequest {
		t.Fatalf("blank light error = %v, want ErrInvalidRequest", err)
	}
	mustLight(t, a, "light-a")
	if err := a.RegisterLight("light-a"); err != impl.ErrDuplicateLight {
		t.Fatalf("duplicate light error = %v, want ErrDuplicateLight", err)
	}
	if stats := a.Stats(); stats.Lights != 1 {
		t.Fatalf("lights = %d, want 1", stats.Lights)
	}
}

func TestRegisterReceiverValidatesAndRejectsDuplicates(t *testing.T) {
	a := newShadowAccumulator(0)
	if err := a.RegisterReceiver(""); err != impl.ErrInvalidRequest {
		t.Fatalf("blank receiver error = %v, want ErrInvalidRequest", err)
	}
	mustReceiver(t, a, "receiver-a")
	if err := a.RegisterReceiver("receiver-a"); err != impl.ErrDuplicateReceiver {
		t.Fatalf("duplicate receiver error = %v, want ErrDuplicateReceiver", err)
	}
	if stats := a.Stats(); stats.Receivers != 1 {
		t.Fatalf("receivers = %d, want 1", stats.Receivers)
	}
}

func TestSubmitValidatesOccluder(t *testing.T) {
	a := newShadowAccumulator(0)
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	if err := a.Submit(filterOccluder("", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5)); err != impl.ErrInvalidRequest {
		t.Fatalf("blank occluder error = %v, want ErrInvalidRequest", err)
	}
	if err := a.Submit(filterOccluder("occ-a", "receiver-ghost", "light-a", 1, 0.5, 0.5, 0.5)); err != impl.ErrReceiverNotFound {
		t.Fatalf("unknown receiver error = %v, want ErrReceiverNotFound", err)
	}
	if err := a.Submit(filterOccluder("occ-a", "receiver-a", "light-ghost", 1, 0.5, 0.5, 0.5)); err != impl.ErrLightNotFound {
		t.Fatalf("unknown light error = %v, want ErrLightNotFound", err)
	}
	if err := a.Submit(filterOccluder("occ-a", "receiver-a", "light-a", -1, 0.5, 0.5, 0.5)); err != impl.ErrInvalidRequest {
		t.Fatalf("negative distance error = %v, want ErrInvalidRequest", err)
	}
	if err := a.Submit(filterOccluder("occ-a", "receiver-a", "light-a", 1, 1.2, 0.5, 0.5)); err != impl.ErrInvalidRequest {
		t.Fatalf("channel above one error = %v, want ErrInvalidRequest", err)
	}
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	if stats := a.Stats(); stats.Pending != 1 {
		t.Fatalf("pending = %d, want 1", stats.Pending)
	}
}

func TestFlushMultipliesChannels(t *testing.T) {
	a := newShadowAccumulator(0)
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.2, 0.8))
	mustSubmit(t, a, filterOccluder("occ-b", "receiver-a", "light-a", 2, 0.2, 0.5, 0.5))
	report := mustFlush(t, a)
	if report.Applied != 2 || report.Dropped != 0 || report.Receivers != 1 {
		t.Fatalf("report = %+v, want two applied occluders", report)
	}
	transmission, ok := a.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("missing transmission after flush")
	}
	requireRGB(t, transmission.RGB, impl.RGB{R: 0.1, G: 0.1, B: 0.4})
	if transmission.Occluders != 2 {
		t.Fatalf("occluders = %d, want 2", transmission.Occluders)
	}
}

func TestFlushIsOrderIndependent(t *testing.T) {
	first := newShadowAccumulator(0)
	mustLight(t, first, "light-a")
	mustReceiver(t, first, "receiver-a")
	occA := filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.2, 0.8)
	occB := filterOccluder("occ-b", "receiver-a", "light-a", 2, 0.2, 0.5, 0.5)
	mustSubmit(t, first, occA)
	mustSubmit(t, first, occB)
	mustFlush(t, first)

	second := newShadowAccumulator(0)
	mustLight(t, second, "light-a")
	mustReceiver(t, second, "receiver-a")
	mustSubmit(t, second, occB)
	mustSubmit(t, second, occA)
	mustFlush(t, second)

	a, ok := first.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("first accumulator is missing its transmission")
	}
	b, ok := second.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("second accumulator is missing its transmission")
	}
	if a != b {
		t.Fatalf("transmissions differ: %+v vs %+v", a, b)
	}
}

func TestOpaqueOccluderZerosLight(t *testing.T) {
	a := newShadowAccumulator(0)
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	opaque := filterOccluder("occ-opaque", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5)
	opaque.Opaque = true
	mustSubmit(t, a, opaque)
	mustFlush(t, a)
	transmission, ok := a.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("missing transmission after opaque flush")
	}
	requireRGB(t, transmission.RGB, impl.RGB{})
}

func TestFlushIsIdempotent(t *testing.T) {
	a := newShadowAccumulator(0)
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	mustFlush(t, a)
	first, ok := a.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("missing first transmission")
	}
	mustFlush(t, a)
	second, ok := a.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("missing second transmission")
	}
	if first != second {
		t.Fatalf("transmission changed: %+v vs %+v", first, second)
	}
	if stats := a.Stats(); stats.Pending != 1 {
		t.Fatalf("pending = %d, want the submission to remain until the next frame", stats.Pending)
	}
}

func TestBudgetTruncatesByDistanceAndID(t *testing.T) {
	a := newShadowAccumulator(2)
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	mustSubmit(t, a, filterOccluder("occ-c", "receiver-a", "light-a", 1, 0.8, 0.8, 0.8))
	mustSubmit(t, a, filterOccluder("occ-b", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	report := mustFlush(t, a)
	if report.Applied != 2 || report.Dropped != 1 {
		t.Fatalf("report = %+v, want two applied and one dropped", report)
	}
	transmission, ok := a.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("missing transmission after budgeted flush")
	}
	requireRGB(t, transmission.RGB, impl.RGB{R: 0.25, G: 0.25, B: 0.25})
	if transmission.Occluders != 2 {
		t.Fatalf("occluders = %d, want 2", transmission.Occluders)
	}
}

func TestResultMissesUnknownPairs(t *testing.T) {
	a := newShadowAccumulator(0)
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	mustFlush(t, a)
	if _, ok := a.Result("receiver-a", "light-a"); !ok {
		t.Fatal("registered pair is missing")
	}
	if _, ok := a.Result("receiver-a", "light-ghost"); ok {
		t.Fatal("unknown light returned a transmission")
	}
	if _, ok := a.Result("receiver-ghost", "light-a"); ok {
		t.Fatal("unknown receiver returned a transmission")
	}
}

func TestResultsListsEveryRegisteredLight(t *testing.T) {
	a := newShadowAccumulator(0)
	mustLight(t, a, "light-b")
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	mustFlush(t, a)
	results := a.Results("receiver-a")
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	if results[0].LightID != "light-a" || results[1].LightID != "light-b" {
		t.Fatalf("light order = %q/%q, want light-a then light-b", results[0].LightID, results[1].LightID)
	}
	requireRGB(t, results[0].RGB, impl.RGB{R: 0.5, G: 0.5, B: 0.5})
	requireRGB(t, results[1].RGB, impl.RGB{R: 1, G: 1, B: 1})
	if results[0].Occluders != 1 || results[1].Occluders != 0 {
		t.Fatalf("occluder counts = %d/%d, want 1/0", results[0].Occluders, results[1].Occluders)
	}
}

func TestBeginFrameClearsPendingSubmissions(t *testing.T) {
	a := newShadowAccumulator(0)
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	mustFlush(t, a)
	a.BeginFrame()
	if stats := a.Stats(); stats.Pending != 0 {
		t.Fatalf("pending after begin frame = %d, want 0", stats.Pending)
	}
	mustFlush(t, a)
	transmission, ok := a.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("missing transmission after empty frame")
	}
	requireRGB(t, transmission.RGB, impl.RGB{R: 1, G: 1, B: 1})
	if transmission.Frame != 1 {
		t.Fatalf("frame = %d, want 1", transmission.Frame)
	}
	mustSubmit(t, a, filterOccluder("occ-b", "receiver-a", "light-a", 1, 0.2, 0.2, 0.2))
	mustFlush(t, a)
	transmission, ok = a.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("missing transmission after second frame")
	}
	requireRGB(t, transmission.RGB, impl.RGB{R: 0.2, G: 0.2, B: 0.2})
}

func TestSnapshotRestorePreservesPendingAndResults(t *testing.T) {
	a := newShadowAccumulator(0)
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	mustFlush(t, a)
	mustSubmit(t, a, filterOccluder("occ-b", "receiver-a", "light-a", 2, 0.5, 0.5, 0.5))
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newShadowAccumulator(0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Pending != 2 {
		t.Fatalf("restored pending = %d, want 2", stats.Pending)
	}
	if cached, ok := restored.Result("receiver-a", "light-a"); !ok || cached.RGB.R != 0.5 {
		t.Fatalf("restored result = %+v/%v, want the frozen half transmission", cached, ok)
	}
	mustFlush(t, restored)
	mustFlush(t, a)
	want, ok := a.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("original accumulator is missing its transmission")
	}
	got, ok := restored.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("restored accumulator is missing its transmission")
	}
	if got != want {
		t.Fatalf("restored transmission = %+v, want %+v", got, want)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	a := newShadowAccumulator(0)
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	mustFlush(t, a)
	before, ok := a.Result("receiver-a", "light-a")
	if !ok {
		t.Fatal("missing transmission before rejected restore")
	}
	if err := a.Restore([]byte("broken-shadow-snapshot")); err != impl.ErrBadSnapshot {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); err != impl.ErrBadSnapshot {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, ok := a.Result("receiver-a", "light-a")
	if !ok || after != before {
		t.Fatalf("transmission after rejected restore = %+v/%v, want %+v", after, ok, before)
	}
}

func TestStatsReportsCounts(t *testing.T) {
	a := newShadowAccumulator(0)
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	mustSubmit(t, a, filterOccluder("occ-b", "receiver-a", "light-a", 2, 0.5, 0.5, 0.5))
	stats := a.Stats()
	if stats.Lights != 1 || stats.Receivers != 1 || stats.Pending != 2 || stats.Flushes != 0 {
		t.Fatalf("stats before flush = %+v, want one light, one receiver and two pending occluders", stats)
	}
	mustFlush(t, a)
	stats = a.Stats()
	if stats.Results != 1 || stats.Flushes != 1 || stats.Pending != 2 {
		t.Fatalf("stats after flush = %+v, want one result and one flush", stats)
	}
}

func TestResetClearsState(t *testing.T) {
	a := newShadowAccumulator(0)
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	mustFlush(t, a)
	a.Reset()
	if stats := a.Stats(); stats != (impl.ShadowStats{}) {
		t.Fatalf("stats after reset = %+v, want zero", stats)
	}
	if _, ok := a.Result("receiver-a", "light-a"); ok {
		t.Fatal("transmission survived reset")
	}
	mustLight(t, a, "light-a")
	mustReceiver(t, a, "receiver-a")
	mustSubmit(t, a, filterOccluder("occ-a", "receiver-a", "light-a", 1, 0.5, 0.5, 0.5))
	mustFlush(t, a)
	if transmission, ok := a.Result("receiver-a", "light-a"); !ok || transmission.RGB.R != 0.5 {
		t.Fatalf("transmission after reset = %+v/%v, want 0.5", transmission, ok)
	}
}

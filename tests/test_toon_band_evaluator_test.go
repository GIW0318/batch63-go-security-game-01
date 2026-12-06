package task

import (
	"math"
	"reflect"
	"testing"

	impl "gsb/batch63-go-game-render-04"
)

func newToonEvaluator(maxSamples int) *impl.ToonBandEvaluator {
	return impl.NewToonBandEvaluator(impl.ToonConfig{MaxSamplesPerFrame: maxSamples})
}

func standardTable() impl.BandTable {
	return impl.BandTable{
		Thresholds:      []float64{0.2, 0.6},
		Width:           0.05,
		BandIntensities: []float64{0.1, 0.5, 0.9},
		RimIntensity:    0,
	}
}

func mustMaterial(t *testing.T, e *impl.ToonBandEvaluator, id string, table impl.BandTable) {
	t.Helper()
	if err := e.RegisterMaterial(impl.MaterialSpec{ID: id, Table: table}); err != nil {
		t.Fatalf("RegisterMaterial(%q) failed: %v", id, err)
	}
}

func shadeRequest(materialID, sampleID string, light float64) impl.ShadeRequest {
	return impl.ShadeRequest{
		MaterialID: materialID,
		SampleID:   sampleID,
		Diffuse:    light,
		Hemisphere: light,
		Normal:     impl.Vec3{Z: 1},
		View:       impl.Vec3{Z: 1},
	}
}

func TestRegisterMaterialValidatesSpec(t *testing.T) {
	e := newToonEvaluator(0)
	if err := e.RegisterMaterial(impl.MaterialSpec{Table: standardTable()}); err != impl.ErrInvalidRequest {
		t.Fatalf("empty material id error = %v, want ErrInvalidRequest", err)
	}
	badLength := impl.BandTable{
		Thresholds:      []float64{0.2, 0.6},
		Width:           0.05,
		BandIntensities: []float64{0.1, 0.5},
	}
	if err := e.RegisterMaterial(impl.MaterialSpec{ID: "mat", Table: badLength}); err != impl.ErrInvalidTable {
		t.Fatalf("bad intensity length error = %v, want ErrInvalidTable", err)
	}
	badRim := standardTable()
	badRim.RimIntensity = -1
	if err := e.RegisterMaterial(impl.MaterialSpec{ID: "mat", Table: badRim}); err != impl.ErrInvalidTable {
		t.Fatalf("negative rim error = %v, want ErrInvalidTable", err)
	}
	mustMaterial(t, e, "mat", standardTable())
	if err := e.RegisterMaterial(impl.MaterialSpec{ID: "mat", Table: standardTable()}); err != impl.ErrMaterialExists {
		t.Fatalf("duplicate material error = %v, want ErrMaterialExists", err)
	}
}

func TestSetBandTableRequiresKnownMaterial(t *testing.T) {
	e := newToonEvaluator(0)
	if err := e.SetBandTable("ghost", standardTable()); err != impl.ErrMaterialNotFound {
		t.Fatalf("unknown material error = %v, want ErrMaterialNotFound", err)
	}
	if _, ok := e.Table("ghost"); ok {
		t.Fatal("unknown material returned a table")
	}
	mustMaterial(t, e, "mat", standardTable())
	if _, ok := e.Table("mat"); !ok {
		t.Fatal("registered material is missing")
	}
	bad := standardTable()
	bad.Thresholds = []float64{0.6, 0.2}
	if err := e.SetBandTable("mat", bad); err != impl.ErrInvalidTable {
		t.Fatalf("unordered table error = %v, want ErrInvalidTable", err)
	}
}

func TestBandTableRejectsUnorderedThresholds(t *testing.T) {
	e := newToonEvaluator(0)
	cases := [][]float64{
		{0.5, 0.3},
		{0.2, 0.2},
		{-0.1, 0.5},
		{0.2, 1.2},
	}
	for _, thresholds := range cases {
		table := impl.BandTable{
			Thresholds:      thresholds,
			Width:           0.01,
			BandIntensities: []float64{0.1, 0.5, 0.9},
		}
		if err := e.RegisterMaterial(impl.MaterialSpec{ID: "mat", Table: table}); err != impl.ErrInvalidTable {
			t.Fatalf("thresholds %v error = %v, want ErrInvalidTable", thresholds, err)
		}
	}
}

func TestBandTableRejectsNarrowSpacing(t *testing.T) {
	e := newToonEvaluator(0)
	narrow := impl.BandTable{
		Thresholds:      []float64{0.2, 0.21},
		Width:           0.01,
		BandIntensities: []float64{0.1, 0.5, 0.9},
	}
	if err := e.RegisterMaterial(impl.MaterialSpec{ID: "mat", Table: narrow}); err != impl.ErrInvalidTable {
		t.Fatalf("narrow spacing error = %v, want ErrInvalidTable", err)
	}
	negative := standardTable()
	negative.Width = -0.1
	if err := e.RegisterMaterial(impl.MaterialSpec{ID: "mat", Table: negative}); err != impl.ErrInvalidTable {
		t.Fatalf("negative width error = %v, want ErrInvalidTable", err)
	}
}

func TestEvaluateRejectsUnknownMaterial(t *testing.T) {
	e := newToonEvaluator(0)
	if _, err := e.Evaluate(shadeRequest("ghost", "sample-1", 0.4)); err != impl.ErrMaterialNotFound {
		t.Fatalf("unknown material error = %v, want ErrMaterialNotFound", err)
	}
	mustMaterial(t, e, "mat", standardTable())
	if _, err := e.Evaluate(shadeRequest("mat", "", 0.4)); err != impl.ErrInvalidRequest {
		t.Fatalf("empty sample error = %v, want ErrInvalidRequest", err)
	}
}

func TestEvaluateRejectsOutOfRangeLight(t *testing.T) {
	e := newToonEvaluator(0)
	mustMaterial(t, e, "mat", standardTable())
	if _, err := e.Evaluate(shadeRequest("mat", "sample-1", 1.2)); err != impl.ErrInvalidRequest {
		t.Fatalf("diffuse above one error = %v, want ErrInvalidRequest", err)
	}
	negative := shadeRequest("mat", "sample-1", 0.4)
	negative.Hemisphere = -0.1
	if _, err := e.Evaluate(negative); err != impl.ErrInvalidRequest {
		t.Fatalf("negative hemisphere error = %v, want ErrInvalidRequest", err)
	}
	notFinite := shadeRequest("mat", "sample-1", 0.4)
	notFinite.Normal = impl.Vec3{X: math.NaN()}
	if _, err := e.Evaluate(notFinite); err != impl.ErrInvalidRequest {
		t.Fatalf("NaN normal error = %v, want ErrInvalidRequest", err)
	}
}

func TestEvaluateComputesBandWithoutBlend(t *testing.T) {
	e := newToonEvaluator(0)
	mustMaterial(t, e, "mat", standardTable())
	result, err := e.Evaluate(shadeRequest("mat", "sample-1", 0.4))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if result.Band != 1 || result.LowerMixQ != 0 || result.UpperMixQ != 0 {
		t.Fatalf("result = %+v, want band 1 without a blend", result)
	}
	if math.Abs(result.BaseIntensity-0.5) > 1e-9 || math.Abs(result.FinalIntensity-0.5) > 1e-9 {
		t.Fatalf("intensities = %v/%v, want 0.5", result.BaseIntensity, result.FinalIntensity)
	}
	if !result.Updated {
		t.Fatal("fresh result is marked stale")
	}
	cached, ok := e.Result("mat", "sample-1")
	if !ok || cached != result {
		t.Fatalf("cached result = %+v/%v, want %+v", cached, ok, result)
	}
}

func TestEvaluateBlendsNearThreshold(t *testing.T) {
	e := newToonEvaluator(0)
	mustMaterial(t, e, "mat", standardTable())
	result, err := e.Evaluate(shadeRequest("mat", "sample-1", 0.58))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if result.Band != 1 {
		t.Fatalf("band = %d, want 1", result.Band)
	}
	if result.LowerMixQ != 0 || result.UpperMixQ != 300 {
		t.Fatalf("mix = %d/%d, want 0/300", result.LowerMixQ, result.UpperMixQ)
	}
	if math.Abs(result.BaseIntensity-0.62) > 1e-9 {
		t.Fatalf("base intensity = %v, want 0.62", result.BaseIntensity)
	}
	if math.Abs(result.FinalIntensity-0.62) > 1e-9 {
		t.Fatalf("final intensity = %v, want 0.62", result.FinalIntensity)
	}
}

func TestEvaluateIsDeterministic(t *testing.T) {
	first := newToonEvaluator(0)
	second := newToonEvaluator(0)
	mustMaterial(t, first, "mat", standardTable())
	mustMaterial(t, second, "mat", standardTable())
	a, err := first.Evaluate(shadeRequest("mat", "sample-1", 0.58))
	if err != nil {
		t.Fatalf("first Evaluate failed: %v", err)
	}
	b, err := second.Evaluate(shadeRequest("mat", "sample-1", 0.58))
	if err != nil {
		t.Fatalf("second Evaluate failed: %v", err)
	}
	if a != b {
		t.Fatalf("results differ: %+v vs %+v", a, b)
	}
}

func TestMaterialTablesAreIsolated(t *testing.T) {
	e := newToonEvaluator(0)
	mustMaterial(t, e, "mat-a", standardTable())
	second := impl.BandTable{
		Thresholds:      []float64{0.5, 0.9},
		Width:           0.05,
		BandIntensities: []float64{0.2, 0.6, 1.0},
	}
	mustMaterial(t, e, "mat-b", second)
	a, err := e.Evaluate(shadeRequest("mat-a", "sample-1", 0.4))
	if err != nil {
		t.Fatalf("first Evaluate failed: %v", err)
	}
	b, err := e.Evaluate(shadeRequest("mat-b", "sample-1", 0.4))
	if err != nil {
		t.Fatalf("second Evaluate failed: %v", err)
	}
	if a.Band != 1 || b.Band != 0 {
		t.Fatalf("bands = %d/%d, want 1/0", a.Band, b.Band)
	}
	if math.Abs(a.BaseIntensity-0.5) > 1e-9 || math.Abs(b.BaseIntensity-0.2) > 1e-9 {
		t.Fatalf("base intensities = %v/%v, want 0.5/0.2", a.BaseIntensity, b.BaseIntensity)
	}
}

func TestSetBandTableInvalidatesCachedResults(t *testing.T) {
	e := newToonEvaluator(0)
	mustMaterial(t, e, "mat", standardTable())
	if _, err := e.Evaluate(shadeRequest("mat", "sample-1", 0.4)); err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if _, ok := e.Result("mat", "sample-1"); !ok {
		t.Fatal("result is missing before the table change")
	}
	replacement := impl.BandTable{
		Thresholds:      []float64{0.1, 0.5},
		Width:           0.05,
		BandIntensities: []float64{0.3, 0.6, 0.9},
	}
	if err := e.SetBandTable("mat", replacement); err != nil {
		t.Fatalf("SetBandTable failed: %v", err)
	}
	if _, ok := e.Result("mat", "sample-1"); ok {
		t.Fatal("cached result survived the table change")
	}
	result, err := e.Evaluate(shadeRequest("mat", "sample-1", 0.4))
	if err != nil {
		t.Fatalf("Evaluate after table change failed: %v", err)
	}
	if result.Band != 1 || math.Abs(result.BaseIntensity-0.6) > 1e-9 {
		t.Fatalf("result after table change = %+v, want band 1 at 0.6", result)
	}
	if table, ok := e.Table("mat"); !ok || len(table.Thresholds) != 2 || table.Thresholds[0] != 0.1 {
		t.Fatalf("table = %+v/%v, want the replacement table", table, ok)
	}
}

func TestEvaluateFrameRespectsSampleBudget(t *testing.T) {
	e := newToonEvaluator(2)
	mustMaterial(t, e, "mat", standardTable())
	requests := []impl.ShadeRequest{
		shadeRequest("mat", "sample-1", 0.4),
		shadeRequest("mat", "sample-2", 0.5),
		shadeRequest("mat", "sample-3", 0.7),
		shadeRequest("mat", "sample-4", 0.9),
	}
	report, err := e.EvaluateFrame(requests)
	if err != nil {
		t.Fatalf("EvaluateFrame failed: %v", err)
	}
	if report.Frame != 1 || report.Evaluated != 2 || report.Deferred != 2 {
		t.Fatalf("report = %+v, want two evaluated and two deferred samples", report)
	}
	for _, id := range []string{"sample-1", "sample-2"} {
		if _, ok := e.Result("mat", id); !ok {
			t.Fatalf("evaluated sample %q is missing", id)
		}
	}
	for _, id := range []string{"sample-3", "sample-4"} {
		if _, ok := e.Result("mat", id); ok {
			t.Fatalf("deferred sample %q was evaluated", id)
		}
	}
	second, err := e.EvaluateFrame(requests[2:])
	if err != nil {
		t.Fatalf("second EvaluateFrame failed: %v", err)
	}
	if second.Frame != 2 || second.Evaluated != 2 || second.Deferred != 0 {
		t.Fatalf("second report = %+v, want both pending samples evaluated", second)
	}
	for _, id := range []string{"sample-3", "sample-4"} {
		if _, ok := e.Result("mat", id); !ok {
			t.Fatalf("pending sample %q is still missing", id)
		}
	}
}

func TestSnapshotRestorePreservesMaterialsAndResults(t *testing.T) {
	e := newToonEvaluator(0)
	mustMaterial(t, e, "mat", standardTable())
	if _, err := e.Evaluate(shadeRequest("mat", "sample-1", 0.4)); err != nil {
		t.Fatalf("first Evaluate failed: %v", err)
	}
	second, err := e.Evaluate(shadeRequest("mat", "sample-2", 0.58))
	if err != nil {
		t.Fatalf("second Evaluate failed: %v", err)
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newToonEvaluator(0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	table, ok := restored.Table("mat")
	if !ok || !reflect.DeepEqual(table, standardTable()) {
		t.Fatalf("restored table = %+v/%v, want %+v", table, ok, standardTable())
	}
	cached, ok := restored.Result("mat", "sample-2")
	if !ok || cached != second {
		t.Fatalf("restored result = %+v/%v, want %+v", cached, ok, second)
	}
	stats := restored.Stats()
	if stats.Materials != 1 || stats.CachedResults != 2 {
		t.Fatalf("restored stats = %+v, want one material and two cached results", stats)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	e := newToonEvaluator(0)
	mustMaterial(t, e, "mat", standardTable())
	result, err := e.Evaluate(shadeRequest("mat", "sample-1", 0.4))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if err := e.Restore([]byte("broken-toon-snapshot")); err != impl.ErrBadSnapshot {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if err := e.Restore(nil); err != impl.ErrBadSnapshot {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	cached, ok := e.Result("mat", "sample-1")
	if !ok || cached != result {
		t.Fatalf("result after rejected restore = %+v/%v, want %+v", cached, ok, result)
	}
}

func TestStatsAndReset(t *testing.T) {
	e := newToonEvaluator(0)
	mustMaterial(t, e, "mat", standardTable())
	if _, err := e.Evaluate(shadeRequest("mat", "sample-1", 0.4)); err != nil {
		t.Fatalf("first Evaluate failed: %v", err)
	}
	if _, err := e.Evaluate(shadeRequest("mat", "sample-2", 0.58)); err != nil {
		t.Fatalf("second Evaluate failed: %v", err)
	}
	stats := e.Stats()
	if stats.Materials != 1 || stats.CachedResults != 2 || stats.Evaluations != 2 {
		t.Fatalf("stats = %+v, want one material, two results and two evaluations", stats)
	}
	e.Reset()
	if stats := e.Stats(); stats != (impl.ToonStats{}) {
		t.Fatalf("stats after reset = %+v, want zero", stats)
	}
	if _, ok := e.Result("mat", "sample-1"); ok {
		t.Fatal("result survived reset")
	}
	mustMaterial(t, e, "mat", standardTable())
	result, err := e.Evaluate(shadeRequest("mat", "sample-1", 0.4))
	if err != nil {
		t.Fatalf("Evaluate after reset failed: %v", err)
	}
	if result.Band != 1 {
		t.Fatalf("band after reset = %d, want 1", result.Band)
	}
}

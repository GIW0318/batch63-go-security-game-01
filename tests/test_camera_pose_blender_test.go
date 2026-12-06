package task

import (
	"math"
	"testing"

	impl "gsb/batch63-go-game-render-03"
)

func newBlender(maxFrames int) *impl.CameraPoseBlender {
	return impl.NewCameraPoseBlender(impl.TransitionConfig{
		MaxTransitionFrames: maxFrames,
		MinClipGap:          0.01,
		FallbackAxis:        impl.Vec3{X: 1},
	})
}

func identityQuat() impl.Quat {
	return impl.Quat{W: 1}
}

func poseAt(x, y, z float64, rotation impl.Quat, fov, near, far float64) impl.CameraPose {
	return impl.CameraPose{
		Position:   impl.Vec3{X: x, Y: y, Z: z},
		Rotation:   rotation,
		FOVDegrees: fov,
		Near:       near,
		Far:        far,
	}
}

func mustSetCurrent(t *testing.T, b *impl.CameraPoseBlender, pose impl.CameraPose) {
	t.Helper()
	if err := b.SetCurrent(pose); err != nil {
		t.Fatalf("SetCurrent failed: %v", err)
	}
}

func mustRequest(t *testing.T, b *impl.CameraPoseBlender, target impl.CameraPose, frames int) impl.TransitionReport {
	t.Helper()
	report, err := b.RequestTransition(target, frames)
	if err != nil {
		t.Fatalf("RequestTransition failed: %v", err)
	}
	return report
}

func mustAdvance(t *testing.T, b *impl.CameraPoseBlender) (impl.CameraPose, impl.AdvanceReport) {
	t.Helper()
	pose, report, err := b.Advance()
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	return pose, report
}

func requirePoseNear(t *testing.T, got, want impl.CameraPose) {
	t.Helper()
	if math.Abs(got.Position.X-want.Position.X) > 1e-9 ||
		math.Abs(got.Position.Y-want.Position.Y) > 1e-9 ||
		math.Abs(got.Position.Z-want.Position.Z) > 1e-9 {
		t.Fatalf("position = %+v, want %+v", got.Position, want.Position)
	}
	if math.Abs(got.FOVDegrees-want.FOVDegrees) > 1e-9 {
		t.Fatalf("fov = %v, want %v", got.FOVDegrees, want.FOVDegrees)
	}
	if math.Abs(got.Near-want.Near) > 1e-9 || math.Abs(got.Far-want.Far) > 1e-9 {
		t.Fatalf("clip planes = %v/%v, want %v/%v", got.Near, got.Far, want.Near, want.Far)
	}
	dot := got.Rotation.W*want.Rotation.W + got.Rotation.X*want.Rotation.X +
		got.Rotation.Y*want.Rotation.Y + got.Rotation.Z*want.Rotation.Z
	if math.Abs(math.Abs(dot)-1) > 1e-9 {
		t.Fatalf("rotation dot = %v, want a matching rotation", dot)
	}
}

func TestSetCurrentValidatesPose(t *testing.T) {
	b := newBlender(10)
	good := poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100)
	bad := []struct {
		name string
		pose impl.CameraPose
	}{
		{"NaN position", poseAt(math.NaN(), 0, 0, identityQuat(), 60, 0.1, 100)},
		{"zero rotation", poseAt(0, 0, 0, impl.Quat{}, 60, 0.1, 100)},
		{"zero fov", poseAt(0, 0, 0, identityQuat(), 0, 0.1, 100)},
		{"zero near", poseAt(0, 0, 0, identityQuat(), 60, 0, 100)},
		{"inverted clips", poseAt(0, 0, 0, identityQuat(), 60, 100, 100)},
	}
	for _, tc := range bad {
		if err := b.SetCurrent(tc.pose); err != impl.ErrInvalidPose {
			t.Fatalf("%s error = %v, want ErrInvalidPose", tc.name, err)
		}
	}
	mustSetCurrent(t, b, good)
	if err := b.SetFallbackAxis(impl.Vec3{}); err != impl.ErrInvalidPose {
		t.Fatalf("zero fallback axis error = %v, want ErrInvalidPose", err)
	}
}

func TestCurrentReturnsRegisteredPose(t *testing.T) {
	b := newBlender(10)
	first := poseAt(1, 2, 3, identityQuat(), 60, 0.1, 100)
	mustSetCurrent(t, b, first)
	if got := b.Current(); got != first {
		t.Fatalf("Current = %+v, want %+v", got, first)
	}
	second := poseAt(4, 5, 6, identityQuat(), 75, 0.2, 200)
	mustSetCurrent(t, b, second)
	if got := b.Current(); got != second {
		t.Fatalf("Current after replacement = %+v, want %+v", got, second)
	}
}

func TestQuatHelpersProduceUnitRotation(t *testing.T) {
	if _, err := impl.QuatFromAxisAngle(impl.Vec3{}, 1); err != impl.ErrInvalidPose {
		t.Fatalf("zero axis error = %v, want ErrInvalidPose", err)
	}
	if _, err := impl.QuatFromAxisAngle(impl.Vec3{Z: 1}, math.NaN()); err != impl.ErrInvalidPose {
		t.Fatalf("NaN angle error = %v, want ErrInvalidPose", err)
	}
	q, err := impl.QuatFromAxisAngle(impl.Vec3{Z: 1}, math.Pi/2)
	if err != nil {
		t.Fatalf("QuatFromAxisAngle failed: %v", err)
	}
	if math.Abs(q.W-math.Cos(math.Pi/4)) > 1e-9 || math.Abs(q.Z-math.Sin(math.Pi/4)) > 1e-9 {
		t.Fatalf("quaternion = %+v, want a quarter turn about Z", q)
	}
	norm := q.W*q.W + q.X*q.X + q.Y*q.Y + q.Z*q.Z
	if math.Abs(norm-1) > 1e-9 {
		t.Fatalf("quaternion norm = %v, want 1", norm)
	}
	angle := impl.QuatAngleBetween(identityQuat(), q)
	if math.Abs(angle-math.Pi/2) > 1e-9 {
		t.Fatalf("angle = %v, want %v", angle, math.Pi/2)
	}
}

func TestRequestTransitionValidatesInput(t *testing.T) {
	b := newBlender(10)
	target := poseAt(10, 0, 0, identityQuat(), 90, 0.2, 200)
	if _, err := b.RequestTransition(target, 4); err != impl.ErrNoPose {
		t.Fatalf("request without current pose error = %v, want ErrNoPose", err)
	}
	mustSetCurrent(t, b, poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100))
	if _, err := b.RequestTransition(target, 0); err != impl.ErrInvalidTransition {
		t.Fatalf("zero frames error = %v, want ErrInvalidTransition", err)
	}
	if _, err := b.RequestTransition(target, -3); err != impl.ErrInvalidTransition {
		t.Fatalf("negative frames error = %v, want ErrInvalidTransition", err)
	}
	bad := poseAt(1, 0, 0, identityQuat(), 200, 0.1, 100)
	if _, err := b.RequestTransition(bad, 4); err != impl.ErrInvalidPose {
		t.Fatalf("bad target error = %v, want ErrInvalidPose", err)
	}
	report := mustRequest(t, b, target, 4)
	if report.Total != 4 || report.Clamped {
		t.Fatalf("report = %+v, want four unclamped frames", report)
	}
	if state := b.State(); state != impl.BlendTransitioning {
		t.Fatalf("state = %v, want BlendTransitioning", state)
	}
	if elapsed, total := b.Progress(); elapsed != 0 || total != 4 {
		t.Fatalf("progress = %d/%d, want 0/4", elapsed, total)
	}
}

func TestTransitionCommitsAtEndFrame(t *testing.T) {
	b := newBlender(10)
	start := poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100)
	target := poseAt(10, 0, 0, identityQuat(), 90, 0.2, 200)
	mustSetCurrent(t, b, start)
	mustRequest(t, b, target, 4)
	for frame := 1; frame <= 3; frame++ {
		pose, report := mustAdvance(t, b)
		if report.Committed {
			t.Fatalf("frame %d committed early", frame)
		}
		if report.Frame != frame || report.Total != 4 || report.Remaining != 4-frame {
			t.Fatalf("report at frame %d = %+v", frame, report)
		}
		if pose.Position == target.Position {
			t.Fatalf("frame %d exposed the target position %+v", frame, pose.Position)
		}
	}
	pose, report := mustAdvance(t, b)
	if !report.Committed || report.Frame != 4 || report.Remaining != 0 {
		t.Fatalf("final report = %+v, want a committed fourth frame", report)
	}
	requirePoseNear(t, pose, target)
	requirePoseNear(t, b.Current(), target)
	if state := b.State(); state != impl.BlendIdle {
		t.Fatalf("state after commit = %v, want BlendIdle", state)
	}
	if elapsed, total := b.Progress(); elapsed != 0 || total != 0 {
		t.Fatalf("progress after commit = %d/%d, want 0/0", elapsed, total)
	}
}

func TestPositionAdvancesMonotonically(t *testing.T) {
	b := newBlender(10)
	mustSetCurrent(t, b, poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100))
	mustRequest(t, b, poseAt(10, 0, 0, identityQuat(), 60, 0.1, 100), 5)
	previous := 0.0
	for frame := 1; frame <= 5; frame++ {
		pose, _ := mustAdvance(t, b)
		if pose.Position.X <= previous {
			t.Fatalf("frame %d position x = %v, want greater than %v", frame, pose.Position.X, previous)
		}
		if frame < 5 && pose.Position.X >= 10 {
			t.Fatalf("frame %d position x = %v, want below the target", frame, pose.Position.X)
		}
		previous = pose.Position.X
	}
	if math.Abs(previous-10) > 1e-9 {
		t.Fatalf("final position x = %v, want 10", previous)
	}
}

func TestTransitionIsDeterministic(t *testing.T) {
	first := newBlender(10)
	second := newBlender(10)
	start := poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100)
	target := poseAt(3, 4, 5, identityQuat(), 80, 0.3, 300)
	mustSetCurrent(t, first, start)
	mustSetCurrent(t, second, start)
	mustRequest(t, first, target, 6)
	mustRequest(t, second, target, 6)
	for frame := 1; frame <= 6; frame++ {
		a, _ := mustAdvance(t, first)
		b, _ := mustAdvance(t, second)
		requirePoseNear(t, a, b)
	}
}

func TestTransitionFramesClampToBound(t *testing.T) {
	long := newBlender(10)
	mustSetCurrent(t, long, poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100))
	target := poseAt(10, 0, 0, identityQuat(), 60, 0.1, 100)
	report := mustRequest(t, long, target, 100)
	if report.Total != 10 || !report.Clamped {
		t.Fatalf("report = %+v, want ten clamped frames", report)
	}
	for frame := 1; frame <= 10; frame++ {
		_, advance := mustAdvance(t, long)
		if advance.Total != 10 {
			t.Fatalf("advance report = %+v, want total 10", advance)
		}
	}
	if state := long.State(); state != impl.BlendIdle {
		t.Fatalf("state after clamped transition = %v, want idle", state)
	}
	exact := newBlender(10)
	mustSetCurrent(t, exact, poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100))
	exactReport := mustRequest(t, exact, target, 10)
	if exactReport.Total != 10 || exactReport.Clamped {
		t.Fatalf("exact report = %+v, want an unclamped ten-frame transition", exactReport)
	}
}

func TestProgressReportsElapsedAndTotal(t *testing.T) {
	b := newBlender(10)
	mustSetCurrent(t, b, poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100))
	mustRequest(t, b, poseAt(5, 0, 0, identityQuat(), 60, 0.1, 100), 5)
	for i := 0; i < 2; i++ {
		mustAdvance(t, b)
	}
	if elapsed, total := b.Progress(); elapsed != 2 || total != 5 {
		t.Fatalf("progress = %d/%d, want 2/5", elapsed, total)
	}
	if state := b.State(); state != impl.BlendTransitioning {
		t.Fatalf("state = %v, want BlendTransitioning", state)
	}
	for i := 0; i < 3; i++ {
		mustAdvance(t, b)
	}
	if elapsed, total := b.Progress(); elapsed != 0 || total != 0 {
		t.Fatalf("progress after completion = %d/%d, want 0/0", elapsed, total)
	}
}

func TestFOVAndClipPlanesInterpolate(t *testing.T) {
	b := newBlender(10)
	mustSetCurrent(t, b, poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100))
	mustRequest(t, b, poseAt(0, 0, 0, identityQuat(), 90, 0.2, 200), 2)
	pose, _ := mustAdvance(t, b)
	if math.Abs(pose.FOVDegrees-75) > 1e-9 {
		t.Fatalf("midpoint fov = %v, want 75", pose.FOVDegrees)
	}
	if math.Abs(pose.Near-0.15) > 1e-9 {
		t.Fatalf("midpoint near = %v, want 0.15", pose.Near)
	}
	if math.Abs(pose.Far-150) > 1e-9 {
		t.Fatalf("midpoint far = %v, want 150", pose.Far)
	}
	final, _ := mustAdvance(t, b)
	if math.Abs(final.FOVDegrees-90) > 1e-9 || math.Abs(final.Near-0.2) > 1e-9 || math.Abs(final.Far-200) > 1e-9 {
		t.Fatalf("final pose = %+v, want the target framing", final)
	}
}

func TestRotationTakesShortestArc(t *testing.T) {
	b := newBlender(10)
	start := poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100)
	targetRotation, err := impl.QuatFromAxisAngle(impl.Vec3{Z: 1}, 170*math.Pi/180)
	if err != nil {
		t.Fatalf("QuatFromAxisAngle failed: %v", err)
	}
	target := poseAt(0, 0, 0, targetRotation, 60, 0.1, 100)
	mustSetCurrent(t, b, start)
	mustRequest(t, b, target, 2)
	mid, _ := mustAdvance(t, b)
	fromStart := impl.QuatAngleBetween(identityQuat(), mid.Rotation)
	toTarget := impl.QuatAngleBetween(mid.Rotation, targetRotation)
	if fromStart >= math.Pi/2-1e-6 {
		t.Fatalf("midpoint is %v rad from the start, want a short-arc half step", fromStart)
	}
	if toTarget >= math.Pi/2-1e-6 {
		t.Fatalf("midpoint is %v rad from the target, want a short-arc half step", toTarget)
	}
}

func TestAdvanceWithoutTransitionFails(t *testing.T) {
	b := newBlender(10)
	if _, _, err := b.Advance(); err != impl.ErrNoTransition {
		t.Fatalf("advance while idle error = %v, want ErrNoTransition", err)
	}
	mustSetCurrent(t, b, poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100))
	mustRequest(t, b, poseAt(1, 0, 0, identityQuat(), 60, 0.1, 100), 2)
	mustAdvance(t, b)
	mustAdvance(t, b)
	if _, _, err := b.Advance(); err != impl.ErrNoTransition {
		t.Fatalf("advance after commit error = %v, want ErrNoTransition", err)
	}
}

func TestSnapshotRestoreContinuesTransition(t *testing.T) {
	partial := newBlender(10)
	start := poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100)
	targetRotation, err := impl.QuatFromAxisAngle(impl.Vec3{Y: 1}, 120*math.Pi/180)
	if err != nil {
		t.Fatalf("QuatFromAxisAngle failed: %v", err)
	}
	target := poseAt(9, 0, 0, targetRotation, 90, 0.2, 200)
	mustSetCurrent(t, partial, start)
	mustRequest(t, partial, target, 5)
	for i := 0; i < 2; i++ {
		mustAdvance(t, partial)
	}
	data, err := partial.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBlender(10)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	continuous := newBlender(10)
	mustSetCurrent(t, continuous, start)
	mustRequest(t, continuous, target, 5)
	for i := 0; i < 2; i++ {
		mustAdvance(t, continuous)
	}
	for frame := 3; frame <= 5; frame++ {
		want, _ := mustAdvance(t, continuous)
		got, report := mustAdvance(t, restored)
		requirePoseNear(t, got, want)
		if report.Frame != frame || report.Total != 5 {
			t.Fatalf("restored report = %+v, want frame %d of 5", report, frame)
		}
	}
	requirePoseNear(t, restored.Current(), target)
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	b := newBlender(10)
	pose := poseAt(1, 2, 3, identityQuat(), 60, 0.1, 100)
	mustSetCurrent(t, b, pose)
	if err := b.Restore([]byte("broken-camera-snapshot")); err != impl.ErrBadSnapshot {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); err != impl.ErrBadSnapshot {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := b.Current(); got != pose {
		t.Fatalf("pose after rejected restore = %+v, want %+v", got, pose)
	}
}

func TestStatsAndReset(t *testing.T) {
	b := newBlender(10)
	mustSetCurrent(t, b, poseAt(0, 0, 0, identityQuat(), 60, 0.1, 100))
	mustRequest(t, b, poseAt(2, 0, 0, identityQuat(), 60, 0.1, 100), 3)
	for i := 0; i < 3; i++ {
		mustAdvance(t, b)
	}
	stats := b.Stats()
	if stats.Transitions != 1 || stats.Committed != 1 || stats.Advanced != 3 {
		t.Fatalf("stats = %+v, want one transition, one commit and three advanced frames", stats)
	}
	b.Reset()
	if state := b.State(); state != impl.BlendIdle {
		t.Fatalf("state after reset = %v, want idle", state)
	}
	if got := b.Current(); got != (impl.CameraPose{}) {
		t.Fatalf("pose after reset = %+v, want the zero pose", got)
	}
	if stats := b.Stats(); stats != (impl.BlendStats{}) {
		t.Fatalf("stats after reset = %+v, want zero", stats)
	}
	if _, err := b.RequestTransition(poseAt(1, 0, 0, identityQuat(), 60, 0.1, 100), 3); err != impl.ErrNoPose {
		t.Fatalf("request after reset error = %v, want ErrNoPose", err)
	}
}

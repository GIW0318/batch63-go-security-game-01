package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-other-03"
)

func newSegmentArbiter(cfg impl.SegmentConfig) *impl.LeaderboardSegmentArbiter {
	return impl.NewLeaderboardSegmentArbiter(cfg)
}

func defaultSegmentConfig() impl.SegmentConfig {
	return impl.SegmentConfig{
		MaxEntriesPerSegment: 2,
		MaxSegments:          5,
		SeasonLengthFrames:   100,
	}
}

func mustSubmit(t *testing.T, a *impl.LeaderboardSegmentArbiter, playerID string, score int64, frame int) {
	t.Helper()
	if err := a.Submit(playerID, score, frame); err != nil {
		t.Fatalf("Submit(%q, %d, %d) failed: %v", playerID, score, frame, err)
	}
}

func mustBuildSegments(t *testing.T, a *impl.LeaderboardSegmentArbiter) []impl.SegmentView {
	t.Helper()
	segments, err := a.BuildSegments()
	if err != nil {
		t.Fatalf("BuildSegments() failed: %v", err)
	}
	return segments
}

func TestConfigRejectsNonPositiveLimits(t *testing.T) {
	configs := []impl.SegmentConfig{
		{MaxEntriesPerSegment: 0, MaxSegments: 2, SeasonLengthFrames: 10},
		{MaxEntriesPerSegment: 2, MaxSegments: 0, SeasonLengthFrames: 10},
		{MaxEntriesPerSegment: 2, MaxSegments: 2, SeasonLengthFrames: 0},
	}
	for _, cfg := range configs {
		a := newSegmentArbiter(cfg)
		if err := a.Submit("p1", 10, 0); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("Submit with cfg %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
		if _, err := a.BuildSegments(); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("BuildSegments with cfg %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestSubmitValidatesEntryAndFrameSequence(t *testing.T) {
	a := newSegmentArbiter(defaultSegmentConfig())
	cases := []struct {
		playerID string
		score    int64
		frame    int
	}{
		{"", 10, 0},
		{"p1", -1, 0},
		{"p1", 10, -1},
	}
	for _, c := range cases {
		if err := a.Submit(c.playerID, c.score, c.frame); !errors.Is(err, impl.ErrInvalidEntry) {
			t.Fatalf("Submit(%q, %d, %d) error = %v, want ErrInvalidEntry", c.playerID, c.score, c.frame, err)
		}
	}
	mustSubmit(t, a, "p1", 10, 10)
	if err := a.Submit("p2", 10, 9); !errors.Is(err, impl.ErrFrameSequence) {
		t.Fatalf("regressing frame error = %v, want ErrFrameSequence", err)
	}
	if stats := a.Stats(); stats.Entries != 1 {
		t.Fatalf("entries after rejected submit = %d, want 1", stats.Entries)
	}
}

func TestSubmitKeepsPersonalBest(t *testing.T) {
	a := newSegmentArbiter(defaultSegmentConfig())
	mustSubmit(t, a, "p1", 100, 0)
	if err := a.Submit("p1", 90, 1); !errors.Is(err, impl.ErrScoreNotImproved) {
		t.Fatalf("lower score error = %v, want ErrScoreNotImproved", err)
	}
	row, ok := a.RankOf("p1")
	if !ok || row.Score != 100 || row.Rank != 1 {
		t.Fatalf("row after lower score = %+v/%v, want score 100 rank 1", row, ok)
	}
	mustSubmit(t, a, "p1", 100, 2)
	stats := a.Stats()
	if stats.Submissions != 1 || stats.Revision != 1 || stats.Entries != 1 {
		t.Fatalf("stats after repeated equal score = %+v, want one submission and one revision", stats)
	}
}

func TestRankUsesCompetitionRankingForTies(t *testing.T) {
	a := newSegmentArbiter(defaultSegmentConfig())
	mustSubmit(t, a, "alpha", 100, 0)
	mustSubmit(t, a, "bravo", 100, 0)
	mustSubmit(t, a, "charlie", 50, 0)
	want := map[string]int{"alpha": 1, "bravo": 1, "charlie": 3}
	for playerID, rank := range want {
		row, ok := a.RankOf(playerID)
		if !ok || row.Rank != rank {
			t.Fatalf("RankOf(%q) = %+v/%v, want rank %d", playerID, row, ok, rank)
		}
	}
	top, err := a.Top(3)
	if err != nil {
		t.Fatalf("Top(3) failed: %v", err)
	}
	if len(top) != 3 {
		t.Fatalf("Top(3) returned %d rows, want 3", len(top))
	}
	if top[0].PlayerID != "alpha" || top[1].PlayerID != "bravo" || top[2].PlayerID != "charlie" {
		t.Fatalf("Top(3) sequence = %q, %q, %q", top[0].PlayerID, top[1].PlayerID, top[2].PlayerID)
	}
	if top[0].Rank != 1 || top[1].Rank != 1 || top[2].Rank != 3 {
		t.Fatalf("Top(3) ranks = %d, %d, %d, want 1, 1, 3", top[0].Rank, top[1].Rank, top[2].Rank)
	}
}

func TestTopBreaksTiesByPlayerID(t *testing.T) {
	a := newSegmentArbiter(defaultSegmentConfig())
	mustSubmit(t, a, "zoe", 200, 0)
	mustSubmit(t, a, "amy", 200, 0)
	mustSubmit(t, a, "bob", 100, 0)
	top, err := a.Top(10)
	if err != nil {
		t.Fatalf("Top(10) failed: %v", err)
	}
	if len(top) != 3 {
		t.Fatalf("Top(10) returned %d rows, want 3", len(top))
	}
	if top[0].PlayerID != "amy" || top[1].PlayerID != "zoe" || top[2].PlayerID != "bob" {
		t.Fatalf("Top(10) sequence = %q, %q, %q, want amy, zoe, bob", top[0].PlayerID, top[1].PlayerID, top[2].PlayerID)
	}
	if top[0].Rank != 1 || top[1].Rank != 1 || top[2].Rank != 3 {
		t.Fatalf("Top(10) ranks = %d, %d, %d, want 1, 1, 3", top[0].Rank, top[1].Rank, top[2].Rank)
	}
}

func TestBoardFullEvictsWorstEntry(t *testing.T) {
	a := newSegmentArbiter(impl.SegmentConfig{
		MaxEntriesPerSegment: 1,
		MaxSegments:          2,
		SeasonLengthFrames:   100,
	})
	mustSubmit(t, a, "p1", 100, 0)
	mustSubmit(t, a, "p2", 50, 0)
	mustSubmit(t, a, "p3", 75, 0)
	if _, ok := a.RankOf("p2"); ok {
		t.Fatal("worst entry survived after a better score displaced it")
	}
	row, ok := a.RankOf("p3")
	if !ok || row.Score != 75 || row.Rank != 2 {
		t.Fatalf("displacing row = %+v/%v, want score 75 rank 2", row, ok)
	}
	if err := a.Submit("p4", 10, 0); !errors.Is(err, impl.ErrBoardFull) {
		t.Fatalf("low score on a full board error = %v, want ErrBoardFull", err)
	}
	if stats := a.Stats(); stats.Entries != 2 {
		t.Fatalf("entries after rejected full-board submit = %d, want 2", stats.Entries)
	}
}

func TestBuildSegmentsChunksAndRevisions(t *testing.T) {
	a := newSegmentArbiter(impl.SegmentConfig{
		MaxEntriesPerSegment: 2,
		MaxSegments:          5,
		SeasonLengthFrames:   100,
	})
	players := []string{"a", "b", "c", "d", "e"}
	for i, playerID := range players {
		mustSubmit(t, a, playerID, int64(100-i*10), 0)
	}
	segments := mustBuildSegments(t, a)
	if len(segments) != 3 {
		t.Fatalf("segment count = %d, want 3", len(segments))
	}
	wantSizes := []int{2, 2, 1}
	wantFirst := []int{1, 3, 5}
	wantLast := []int{2, 4, 5}
	revision := a.Stats().Revision
	for i, segment := range segments {
		if segment.SegmentID != i {
			t.Fatalf("segment %d id = %d", i, segment.SegmentID)
		}
		if len(segment.Rows) != wantSizes[i] {
			t.Fatalf("segment %d rows = %d, want %d", i, len(segment.Rows), wantSizes[i])
		}
		if segment.FirstRank != wantFirst[i] || segment.LastRank != wantLast[i] {
			t.Fatalf("segment %d ranks = %d..%d, want %d..%d", i, segment.FirstRank, segment.LastRank, wantFirst[i], wantLast[i])
		}
		if segment.Revision != revision {
			t.Fatalf("segment %d revision = %d, want %d", i, segment.Revision, revision)
		}
	}
	if stats := a.Stats(); stats.Segments != 3 {
		t.Fatalf("built segment count = %d, want 3", stats.Segments)
	}
	again := mustBuildSegments(t, a)
	if !reflect.DeepEqual(segments, again) {
		t.Fatalf("repeated build changed the snapshots")
	}
}

func TestSegmentLocalRanksRestartPerSegment(t *testing.T) {
	a := newSegmentArbiter(impl.SegmentConfig{
		MaxEntriesPerSegment: 2,
		MaxSegments:          5,
		SeasonLengthFrames:   100,
	})
	mustSubmit(t, a, "a", 100, 0)
	mustSubmit(t, a, "b", 90, 0)
	mustSubmit(t, a, "c", 80, 0)
	segments := mustBuildSegments(t, a)
	if len(segments) != 2 {
		t.Fatalf("segment count = %d, want 2", len(segments))
	}
	if segments[0].Rows[0].Rank != 1 || segments[0].Rows[0].LocalRank != 1 {
		t.Fatalf("first row = %+v, want global 1 local 1", segments[0].Rows[0])
	}
	if segments[0].Rows[1].Rank != 2 || segments[0].Rows[1].LocalRank != 2 {
		t.Fatalf("second row = %+v, want global 2 local 2", segments[0].Rows[1])
	}
	if segments[1].Rows[0].Rank != 3 || segments[1].Rows[0].LocalRank != 1 || segments[1].Rows[0].SegmentID != 1 {
		t.Fatalf("last row = %+v, want global 3 local 1 segment 1", segments[1].Rows[0])
	}
	segment, ok := a.Segment(0)
	if !ok || len(segment.Rows) != 2 || segment.Rows[1].LocalRank != 2 {
		t.Fatalf("Segment(0) = %+v/%v, want two rows with local ranks 1 and 2", segment, ok)
	}
	row, ok := a.RankOf("c")
	if !ok || row.Rank != 3 || row.LocalRank != 1 || row.SegmentID != 1 {
		t.Fatalf("RankOf(c) = %+v/%v, want global 3 local 1 segment 1", row, ok)
	}
}

func TestMergeRejectsStaleAndNonAdjacentSegments(t *testing.T) {
	a := newSegmentArbiter(impl.SegmentConfig{
		MaxEntriesPerSegment: 1,
		MaxSegments:          4,
		SeasonLengthFrames:   100,
	})
	mustSubmit(t, a, "a", 100, 0)
	mustSubmit(t, a, "b", 90, 0)
	mustSubmit(t, a, "c", 80, 0)
	segments := mustBuildSegments(t, a)
	if len(segments) != 3 {
		t.Fatalf("segment count = %d, want 3", len(segments))
	}
	if _, err := a.MergeSegments(0, 2); !errors.Is(err, impl.ErrSegmentNotAdjacent) {
		t.Fatalf("non-adjacent merge error = %v, want ErrSegmentNotAdjacent", err)
	}
	if _, err := a.MergeSegments(0, 1); err != nil {
		t.Fatalf("adjacent merge failed: %v", err)
	}
	mustSubmit(t, a, "d", 110, 0)
	if _, err := a.MergeSegments(0, 1); !errors.Is(err, impl.ErrStaleSegment) {
		t.Fatalf("stale merge error = %v, want ErrStaleSegment", err)
	}
	segments = mustBuildSegments(t, a)
	if len(segments) != 4 {
		t.Fatalf("segment count after rebuild = %d, want 4", len(segments))
	}
	if _, err := a.MergeSegments(0, 1); err != nil {
		t.Fatalf("merge after rebuild failed: %v", err)
	}
}

func TestMergeRecomputesBoundaryTieRanks(t *testing.T) {
	a := newSegmentArbiter(impl.SegmentConfig{
		MaxEntriesPerSegment: 2,
		MaxSegments:          4,
		SeasonLengthFrames:   100,
	})
	mustSubmit(t, a, "a", 100, 0)
	mustSubmit(t, a, "b", 90, 0)
	mustSubmit(t, a, "c", 90, 0)
	segments := mustBuildSegments(t, a)
	if len(segments) != 2 {
		t.Fatalf("segment count = %d, want 2", len(segments))
	}
	if !segments[0].EndsInTie {
		t.Fatal("left segment should end inside a tie group")
	}
	if !segments[1].StartsInTie {
		t.Fatal("right segment should start inside a tie group")
	}
	merge, err := a.MergeSegments(0, 1)
	if err != nil {
		t.Fatalf("MergeSegments(0, 1) failed: %v", err)
	}
	if len(merge.Rows) != 3 {
		t.Fatalf("merged rows = %d, want 3", len(merge.Rows))
	}
	wantRanks := []int{1, 2, 2}
	for i, want := range wantRanks {
		if merge.Rows[i].Rank != want {
			t.Fatalf("merged row %d rank = %d, want %d", i, merge.Rows[i].Rank, want)
		}
	}
	if merge.BoundaryTies != 1 {
		t.Fatalf("boundary ties = %d, want 1", merge.BoundaryTies)
	}
	if merge.RankShift != 1 {
		t.Fatalf("rank shift = %d, want 1", merge.RankShift)
	}
	if merge.Revision != segments[0].Revision {
		t.Fatalf("merge revision = %d, want %d", merge.Revision, segments[0].Revision)
	}
}

func TestBeginSeasonRejectsBeforeDueFrame(t *testing.T) {
	a := newSegmentArbiter(impl.SegmentConfig{
		MaxEntriesPerSegment: 2,
		MaxSegments:          4,
		SeasonLengthFrames:   100,
	})
	mustSubmit(t, a, "a", 10, 10)
	if _, err := a.BeginSeason(50); !errors.Is(err, impl.ErrSeasonNotDue) {
		t.Fatalf("early season reset error = %v, want ErrSeasonNotDue", err)
	}
	if a.Season() != 0 {
		t.Fatalf("season after rejected reset = %d, want 0", a.Season())
	}
	if _, ok := a.RankOf("a"); !ok {
		t.Fatal("entry was lost after a rejected season reset")
	}
	if stats := a.Stats(); stats.ArchivedSeasons != 0 || stats.Entries != 1 {
		t.Fatalf("stats after rejected reset = %+v, want one live entry and no archive", stats)
	}
}

func TestBeginSeasonArchivesAndClearsBoard(t *testing.T) {
	a := newSegmentArbiter(impl.SegmentConfig{
		MaxEntriesPerSegment: 2,
		MaxSegments:          4,
		SeasonLengthFrames:   50,
	})
	mustSubmit(t, a, "a", 100, 10)
	mustSubmit(t, a, "b", 90, 20)
	mustBuildSegments(t, a)
	reset, err := a.BeginSeason(50)
	if err != nil {
		t.Fatalf("BeginSeason(50) failed: %v", err)
	}
	if reset.Season != 1 || reset.StartFrame != 50 || reset.ArchivedEntries != 2 || reset.ArchivedSegments != 1 {
		t.Fatalf("reset result = %+v, want season 1 start 50 with two entries and one segment", reset)
	}
	if a.Season() != 1 {
		t.Fatalf("season = %d, want 1", a.Season())
	}
	if _, ok := a.RankOf("a"); ok {
		t.Fatal("entry survived a season reset")
	}
	if len(a.Segments()) != 0 {
		t.Fatalf("segments after reset = %d, want 0", len(a.Segments()))
	}
	archive, ok := a.Archive(0)
	if !ok || archive.StartFrame != 0 || archive.EndFrame != 50 {
		t.Fatalf("Archive(0) = %+v/%v, want frames 0..50", archive, ok)
	}
	if len(archive.Rows) != 2 || archive.Rows[0].PlayerID != "a" || archive.Rows[0].Rank != 1 {
		t.Fatalf("archive rows = %+v, want a at rank 1 followed by b", archive.Rows)
	}
	if len(archive.Segments) != 1 {
		t.Fatalf("archived segments = %d, want 1", len(archive.Segments))
	}
	if stats := a.Stats(); stats.ArchivedSeasons != 1 || stats.ArchivedEntries != 2 || stats.Entries != 0 {
		t.Fatalf("stats after reset = %+v, want one archived season with two entries", stats)
	}
	mustSubmit(t, a, "c", 80, 60)
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	a := newSegmentArbiter(impl.SegmentConfig{
		MaxEntriesPerSegment: 2,
		MaxSegments:          4,
		SeasonLengthFrames:   100,
	})
	mustSubmit(t, a, "a", 100, 0)
	mustSubmit(t, a, "b", 90, 1)
	mustSubmit(t, a, "c", 80, 2)
	mustBuildSegments(t, a)
	if _, err := a.MergeSegments(0, 1); err != nil {
		t.Fatalf("MergeSegments(0, 1) failed: %v", err)
	}
	before := a.Stats()
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newSegmentArbiter(impl.SegmentConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	if restored.Season() != a.Season() {
		t.Fatalf("restored season = %d, want %d", restored.Season(), a.Season())
	}
	row, ok := restored.RankOf("a")
	if !ok || row.Rank != 1 || row.Score != 100 {
		t.Fatalf("restored RankOf(a) = %+v/%v, want score 100 rank 1", row, ok)
	}
	if !reflect.DeepEqual(restored.Segments(), a.Segments()) {
		t.Fatalf("restored segments differ from the source snapshots")
	}
	if _, err := restored.MergeSegments(0, 1); err != nil {
		t.Fatalf("MergeSegments after restore failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshotWithoutChangingState(t *testing.T) {
	a := newSegmentArbiter(impl.SegmentConfig{
		MaxEntriesPerSegment: 2,
		MaxSegments:          4,
		SeasonLengthFrames:   100,
	})
	mustSubmit(t, a, "a", 100, 0)
	mustBuildSegments(t, a)
	before := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore() error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(nil) error = %v, want ErrBadSnapshot", err)
	}
	if a.Stats() != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", a.Stats(), before)
	}
	if _, ok := a.RankOf("a"); !ok {
		t.Fatal("entry was lost after a rejected restore")
	}
	if len(a.Segments()) != 1 {
		t.Fatalf("segments after rejected restore = %d, want 1", len(a.Segments()))
	}
}

func TestConcurrentSubmitsKeepSingleEntryPerPlayer(t *testing.T) {
	a := newSegmentArbiter(impl.SegmentConfig{
		MaxEntriesPerSegment: 5,
		MaxSegments:          10,
		SeasonLengthFrames:   1000,
	})
	const players = 20
	var wg sync.WaitGroup
	errs := make(chan error, players)
	for i := 0; i < players; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- a.Submit(fmt.Sprintf("p%02d", i), 100, 0)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Submit failed: %v", err)
		}
	}
	stats := a.Stats()
	if stats.Entries != players || stats.Submissions != players {
		t.Fatalf("stats after concurrent submits = %+v, want %d entries and submissions", stats, players)
	}
	top, err := a.Top(players)
	if err != nil {
		t.Fatalf("Top(%d) failed: %v", players, err)
	}
	if len(top) != players {
		t.Fatalf("Top(%d) returned %d rows", players, len(top))
	}
	for _, row := range top {
		if row.Rank != 1 {
			t.Fatalf("row %+v rank = %d, want 1 for a full tie", row, row.Rank)
		}
	}
}

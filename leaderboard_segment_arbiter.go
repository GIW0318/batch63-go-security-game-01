package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while submitting scores, building segment snapshots,
// merging adjacent segments and rolling a season over.
var (
	ErrInvalidConfig      = errors.New("invalid segment config")
	ErrInvalidEntry       = errors.New("invalid score entry")
	ErrFrameSequence      = errors.New("frame sequence violated")
	ErrScoreNotImproved   = errors.New("score not improved")
	ErrBoardFull          = errors.New("leaderboard is full")
	ErrInvalidLimit       = errors.New("invalid top limit")
	ErrSegmentNotFound    = errors.New("segment not found")
	ErrSegmentNotAdjacent = errors.New("segments are not adjacent")
	ErrStaleSegment       = errors.New("segment snapshot is stale")
	ErrSeasonNotDue       = errors.New("season reset is not due")
	ErrBadSnapshot        = errors.New("malformed leaderboard snapshot")
)

// SegmentConfig carries the segment size, the segment budget and the season
// length in frames.
type SegmentConfig struct {
	MaxEntriesPerSegment int
	MaxSegments          int
	SeasonLengthFrames   int
}

// ScoreEntry is one player's best score in the current season.
type ScoreEntry struct {
	PlayerID string
	Score    int64
	Frame    int
}

// RankRow is one ranked entry with its global rank and its rank inside the
// segment snapshot it belongs to.
type RankRow struct {
	PlayerID  string
	Score     int64
	Rank      int
	LocalRank int
	SegmentID int
}

// SegmentView is one immutable segment snapshot built from the ranked board.
type SegmentView struct {
	SegmentID   int
	Revision    int
	FirstRank   int
	LastRank    int
	Rows        []RankRow
	StartsInTie bool
	EndsInTie   bool
}

// MergeResult is the ranking recomputed across two adjacent segments.
type MergeResult struct {
	LeftID       int
	RightID      int
	Revision     int
	Rows         []RankRow
	BoundaryTies int
	RankShift    int
}

// SeasonResetResult reports what one season rollover archived.
type SeasonResetResult struct {
	Season           int
	StartFrame       int
	ArchivedEntries  int
	ArchivedSegments int
}

// SeasonArchive is one archived season with its final ranking and segments.
type SeasonArchive struct {
	Season     int
	StartFrame int
	EndFrame   int
	Rows       []RankRow
	Segments   []SegmentView
}

// LeaderboardStats reports the current season and the leaderboard counters.
type LeaderboardStats struct {
	Season          int
	Entries         int
	Segments        int
	Revision        int
	Submissions     int
	Merges          int
	ArchivedSeasons int
	ArchivedEntries int
}

type mergeKey struct {
	left     int
	right    int
	revision int
}

// LeaderboardSegmentArbiter owns the ranked entries, the segment snapshots
// built from them and the archived seasons.
type LeaderboardSegmentArbiter struct {
	cfg              SegmentConfig
	season           int
	seasonStart      int
	lastFrame        int
	revision         int
	submissions      int
	merges           int
	entries          map[string]ScoreEntry
	segments         []SegmentView
	segmentsRevision int
	segmentsBuilt    bool
	mergeCache       map[mergeKey]MergeResult
	archives         []SeasonArchive
	mu               sync.Mutex
}

// NewLeaderboardSegmentArbiter builds an empty leaderboard with the given
// limits.
func NewLeaderboardSegmentArbiter(cfg SegmentConfig) *LeaderboardSegmentArbiter {
	return &LeaderboardSegmentArbiter{
		cfg:        cfg,
		entries:    make(map[string]ScoreEntry),
		mergeCache: make(map[mergeKey]MergeResult),
	}
}

// Config returns the limits the arbiter was built with.
func (a *LeaderboardSegmentArbiter) Config() SegmentConfig {
	return a.cfg
}

// Submit records one player score at the given frame.
func (a *LeaderboardSegmentArbiter) Submit(playerID string, score int64, frame int) error {
	return errNotImplemented
}

// RankOf returns the ranked row of one player.
func (a *LeaderboardSegmentArbiter) RankOf(playerID string) (RankRow, bool) {
	return RankRow{}, false
}

// Top returns the first limit ranked rows.
func (a *LeaderboardSegmentArbiter) Top(limit int) ([]RankRow, error) {
	return nil, errNotImplemented
}

// BuildSegments snapshots the current ranking into contiguous segments.
func (a *LeaderboardSegmentArbiter) BuildSegments() ([]SegmentView, error) {
	return nil, errNotImplemented
}

// Segments returns the most recently built segment snapshots.
func (a *LeaderboardSegmentArbiter) Segments() []SegmentView {
	return nil
}

// Segment returns one segment snapshot by id.
func (a *LeaderboardSegmentArbiter) Segment(segmentID int) (SegmentView, bool) {
	return SegmentView{}, false
}

// MergeSegments recomputes the ranking across two adjacent segments.
func (a *LeaderboardSegmentArbiter) MergeSegments(leftID, rightID int) (MergeResult, error) {
	return MergeResult{}, errNotImplemented
}

// BeginSeason archives the current season and starts a new empty one.
func (a *LeaderboardSegmentArbiter) BeginSeason(frame int) (SeasonResetResult, error) {
	return SeasonResetResult{}, errNotImplemented
}

// Season returns the current season number.
func (a *LeaderboardSegmentArbiter) Season() int {
	return a.season
}

// Archive returns the archived season by number.
func (a *LeaderboardSegmentArbiter) Archive(season int) (SeasonArchive, bool) {
	return SeasonArchive{}, false
}

// Stats returns the current leaderboard counters.
func (a *LeaderboardSegmentArbiter) Stats() LeaderboardStats {
	return LeaderboardStats{}
}

// Snapshot exports the leaderboard state.
func (a *LeaderboardSegmentArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole leaderboard state from a snapshot.
func (a *LeaderboardSegmentArbiter) Restore(data []byte) error {
	return errNotImplemented
}

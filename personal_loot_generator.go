package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while enrolling participants, resolving kills and picking
// up loot.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrUnknownParticipant = errors.New("participant not enrolled")
	ErrKillResolved       = errors.New("kill already resolved")
	ErrEntryBudget        = errors.New("participant entry budget exhausted")
	ErrSharedBudget       = errors.New("shared entry budget exhausted")
	ErrStreamEmpty        = errors.New("loot stream is empty")
	ErrEntryNotFound      = errors.New("loot entry not found")
	ErrAlreadyClaimed     = errors.New("loot entry already claimed")
	ErrNotOwner           = errors.New("participant is not eligible for the loot entry")
	ErrBadSnapshot        = errors.New("malformed loot snapshot")
)

// LootConfig carries the entry budgets, the unclaimed retention window and
// the team sharing switch. Non-positive budgets mean no limit; a non-positive
// RetainFrames means unclaimed personal entries never expire.
type LootConfig struct {
	MaxEntriesPerKill int
	RetainFrames      int
	MaxSharedEntries  int
	TeamShare         bool
}

// LootItem is one generated item stack.
type LootItem struct {
	ItemID   string
	Quantity int
}

// LootEntry is one generated loot result. Personal entries carry an owner;
// shared entries carry an empty owner and are claimable by every participant
// of the kill.
type LootEntry struct {
	EntryID      string
	KillID       string
	Item         LootItem
	OwnerID      string
	Shared       bool
	CreatedFrame int64
	ClaimedBy    string
	ClaimedFrame int64
}

// LootStats reports the generated and picked-up entry counts.
type LootStats struct {
	Entries int
	Claimed int
	Expired int
	Shared  int
	Kills   int
}

// PersonalLootGenerator owns the per-participant loot streams, the shared
// stream and the unclaimed entries of every resolved kill.
type PersonalLootGenerator struct {
	cfg LootConfig
}

// NewPersonalLootGenerator builds an empty generator with the given bounds.
func NewPersonalLootGenerator(cfg LootConfig) *PersonalLootGenerator {
	return &PersonalLootGenerator{cfg: cfg}
}

// Config returns the effective configuration.
func (g *PersonalLootGenerator) Config() LootConfig {
	return g.cfg
}

// SetTeamShare switches the team sharing mode for later kills.
func (g *PersonalLootGenerator) SetTeamShare(on bool) {
	g.cfg.TeamShare = on
}

// TeamShare reports whether team sharing is enabled.
func (g *PersonalLootGenerator) TeamShare() bool {
	return g.cfg.TeamShare
}

// Enroll registers one eligible participant. Re-enrolling is accepted.
func (g *PersonalLootGenerator) Enroll(participantID string) error {
	return errNotImplemented
}

// FeedStream appends items to one participant's personal loot stream.
func (g *PersonalLootGenerator) FeedStream(participantID string, items []LootItem) error {
	return errNotImplemented
}

// FeedSharedStream appends items to the team shared stream.
func (g *PersonalLootGenerator) FeedSharedStream(items []LootItem) error {
	return errNotImplemented
}

// ResolveKill generates the loot of one kill. Personal mode creates one entry
// per participant in participant-id order; shared mode creates one shared
// entry for the whole team.
func (g *PersonalLootGenerator) ResolveKill(killID string, frame int64, participants []string) ([]LootEntry, error) {
	return nil, errNotImplemented
}

// Claim marks one entry as picked up by an eligible participant.
func (g *PersonalLootGenerator) Claim(entryID, participantID string, frame int64) (LootEntry, error) {
	return LootEntry{}, errNotImplemented
}

// Visible returns the unclaimed entries one participant may pick up.
func (g *PersonalLootGenerator) Visible(participantID string) []LootEntry {
	return nil
}

// Entry returns one entry by id, including claimed and expired entries.
func (g *PersonalLootGenerator) Entry(entryID string) (LootEntry, bool) {
	return LootEntry{}, false
}

// AdvanceFrame recycles unclaimed personal entries whose retention window has
// elapsed and returns the recycled count.
func (g *PersonalLootGenerator) AdvanceFrame(frame int64) (int, error) {
	return 0, errNotImplemented
}

// Stats reports generated, claimed, expired and shared entry counts.
func (g *PersonalLootGenerator) Stats() LootStats {
	return LootStats{}
}

// Snapshot exports the streams, entries, resolved kill ids and share switch.
func (g *PersonalLootGenerator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the streams, entries and resolved kills from a snapshot
// raised by Snapshot.
func (g *PersonalLootGenerator) Restore(data []byte) error {
	return errNotImplemented
}

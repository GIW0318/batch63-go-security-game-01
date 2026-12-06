package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

type resolvedKill struct {
	shared       bool
	participants []string
}

// PersonalLootGenerator owns the per-participant loot streams, the shared
// stream and the unclaimed entries of every resolved kill.
type PersonalLootGenerator struct {
	mu  sync.Mutex
	cfg LootConfig

	enrolled        map[string]struct{}
	personalStreams map[string][]LootItem
	sharedStream    []LootItem

	entries    map[string]LootEntry
	entryOrder []string
	expired    map[string]bool

	resolvedKills map[string]resolvedKill
}

const lootSnapshotVersion = 1

type lootSnapshot struct {
	Version         int                    `json:"version"`
	Config          LootConfig             `json:"config"`
	Enrolled        []string               `json:"enrolled"`
	PersonalStreams map[string][]LootItem  `json:"personal_streams"`
	SharedStream    []LootItem             `json:"shared_stream"`
	Entries         []snapshotLootEntry    `json:"entries"`
	ResolvedKills   []snapshotResolvedKill `json:"resolved_kills"`
}

type snapshotLootEntry struct {
	EntryID      string   `json:"entry_id"`
	KillID       string   `json:"kill_id"`
	Item         LootItem `json:"item"`
	OwnerID      string   `json:"owner_id"`
	Shared       bool     `json:"shared"`
	CreatedFrame int64    `json:"created_frame"`
	ClaimedBy    string   `json:"claimed_by"`
	ClaimedFrame int64    `json:"claimed_frame"`
	Expired      bool     `json:"expired"`
}

type snapshotResolvedKill struct {
	KillID       string   `json:"kill_id"`
	Shared       bool     `json:"shared"`
	Participants []string `json:"participants"`
}

// NewPersonalLootGenerator builds an empty generator with the given bounds.
func NewPersonalLootGenerator(cfg LootConfig) *PersonalLootGenerator {
	return &PersonalLootGenerator{
		cfg:             cfg,
		enrolled:        make(map[string]struct{}),
		personalStreams: make(map[string][]LootItem),
		entries:         make(map[string]LootEntry),
		expired:         make(map[string]bool),
		resolvedKills:   make(map[string]resolvedKill),
	}
}

// Config returns the effective configuration.
func (g *PersonalLootGenerator) Config() LootConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetTeamShare switches the team sharing mode for later kills.
func (g *PersonalLootGenerator) SetTeamShare(on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg.TeamShare = on
}

// TeamShare reports whether team sharing is enabled.
func (g *PersonalLootGenerator) TeamShare() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg.TeamShare
}

// Enroll registers one eligible participant. Re-enrolling is accepted.
func (g *PersonalLootGenerator) Enroll(participantID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(participantID) == "" {
		return ErrInvalidRequest
	}
	if _, ok := g.enrolled[participantID]; ok {
		return nil
	}
	g.enrolled[participantID] = struct{}{}
	g.personalStreams[participantID] = nil
	return nil
}

// FeedStream appends items to one participant's personal loot stream.
func (g *PersonalLootGenerator) FeedStream(participantID string, items []LootItem) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.enrolled[participantID]; !ok {
		return ErrUnknownParticipant
	}
	if err := validateItems(items); err != nil {
		return err
	}
	g.personalStreams[participantID] = append(g.personalStreams[participantID], items...)
	return nil
}

// FeedSharedStream appends items to the team shared stream.
func (g *PersonalLootGenerator) FeedSharedStream(items []LootItem) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := validateItems(items); err != nil {
		return err
	}
	g.sharedStream = append(g.sharedStream, items...)
	return nil
}

// ResolveKill generates the loot of one kill. Personal mode creates one entry
// per participant in participant-id order; shared mode creates one shared
// entry for the whole team.
func (g *PersonalLootGenerator) ResolveKill(killID string, frame int64, participants []string) ([]LootEntry, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(killID) == "" {
		return nil, ErrInvalidRequest
	}
	if _, ok := g.resolvedKills[killID]; ok {
		return nil, ErrKillResolved
	}
	if len(participants) == 0 {
		return nil, ErrInvalidRequest
	}

	seen := make(map[string]struct{}, len(participants))
	for _, participantID := range participants {
		if _, ok := seen[participantID]; ok {
			return nil, ErrInvalidRequest
		}
		seen[participantID] = struct{}{}
	}
	for _, participantID := range participants {
		if _, ok := g.enrolled[participantID]; !ok {
			return nil, ErrUnknownParticipant
		}
	}

	orderedParticipants := append([]string(nil), participants...)
	sort.Strings(orderedParticipants)

	// Capture the mode at settlement time. Later switch changes only affect
	// subsequent kills.
	teamShare := g.cfg.TeamShare

	if teamShare {
		if g.cfg.MaxSharedEntries > 0 && g.activeSharedCount() >= g.cfg.MaxSharedEntries {
			return nil, ErrSharedBudget
		}
		if len(g.sharedStream) == 0 {
			return nil, ErrStreamEmpty
		}

		entry := LootEntry{
			EntryID:      killID + "#shared",
			KillID:       killID,
			Item:         g.sharedStream[0],
			Shared:       true,
			CreatedFrame: frame,
		}

		g.sharedStream = g.sharedStream[1:]
		g.resolvedKills[killID] = resolvedKill{
			shared:       true,
			participants: orderedParticipants,
		}
		g.addEntry(entry)
		return []LootEntry{entry}, nil
	}

	if g.cfg.MaxEntriesPerKill > 0 && len(orderedParticipants) > g.cfg.MaxEntriesPerKill {
		return nil, ErrEntryBudget
	}

	// Check every stream before consuming any of them so a failed kill has no
	// side effects.
	for _, participantID := range orderedParticipants {
		if len(g.personalStreams[participantID]) == 0 {
			return nil, ErrStreamEmpty
		}
	}

	generated := make([]LootEntry, 0, len(orderedParticipants))
	for _, participantID := range orderedParticipants {
		generated = append(generated, LootEntry{
			EntryID:      killID + "#p:" + participantID,
			KillID:       killID,
			Item:         g.personalStreams[participantID][0],
			OwnerID:      participantID,
			CreatedFrame: frame,
		})
	}

	// All validation passed; commit the kill and stream consumption together.
	for _, participantID := range orderedParticipants {
		stream := g.personalStreams[participantID]
		g.personalStreams[participantID] = stream[1:]
	}
	g.resolvedKills[killID] = resolvedKill{
		shared:       false,
		participants: orderedParticipants,
	}
	for _, entry := range generated {
		g.addEntry(entry)
	}
	return generated, nil
}

// Claim marks one entry as picked up by an eligible participant.
func (g *PersonalLootGenerator) Claim(entryID, participantID string, frame int64) (LootEntry, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.entries[entryID]
	if !ok {
		return LootEntry{}, ErrEntryNotFound
	}
	if entry.ClaimedBy != "" {
		return LootEntry{}, ErrAlreadyClaimed
	}
	if g.expired[entryID] {
		return LootEntry{}, ErrEntryNotFound
	}
	if _, ok := g.enrolled[participantID]; !ok {
		return LootEntry{}, ErrUnknownParticipant
	}

	if entry.Shared {
		kill, ok := g.resolvedKills[entry.KillID]
		if !ok || !kill.shared || !participantIn(kill.participants, participantID) {
			return LootEntry{}, ErrNotOwner
		}
	} else if entry.OwnerID != participantID {
		return LootEntry{}, ErrNotOwner
	}

	entry.ClaimedBy = participantID
	entry.ClaimedFrame = frame
	g.entries[entryID] = entry
	return entry, nil
}

// Visible returns the unclaimed entries one participant may pick up.
func (g *PersonalLootGenerator) Visible(participantID string) []LootEntry {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.enrolled[participantID]; !ok {
		return nil
	}

	var visible []LootEntry
	for _, entryID := range g.entryOrder {
		entry := g.entries[entryID]
		if entry.ClaimedBy != "" || g.expired[entryID] {
			continue
		}
		if entry.Shared {
			kill, ok := g.resolvedKills[entry.KillID]
			if ok && kill.shared && participantIn(kill.participants, participantID) {
				visible = append(visible, entry)
			}
			continue
		}
		if entry.OwnerID == participantID {
			visible = append(visible, entry)
		}
	}
	return visible
}

// Entry returns one entry by id, including claimed and expired entries.
func (g *PersonalLootGenerator) Entry(entryID string) (LootEntry, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.entries[entryID]
	return entry, ok
}

// AdvanceFrame recycles unclaimed personal entries whose retention window has
// elapsed and returns the recycled count.
func (g *PersonalLootGenerator) AdvanceFrame(frame int64) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if frame < 0 {
		return 0, ErrInvalidRequest
	}
	if g.cfg.RetainFrames <= 0 {
		return 0, nil
	}

	retain := int64(g.cfg.RetainFrames)
	recycled := 0
	for _, entryID := range g.entryOrder {
		entry := g.entries[entryID]
		if entry.Shared || entry.ClaimedBy != "" || g.expired[entryID] {
			continue
		}
		if frame < entry.CreatedFrame || frame-entry.CreatedFrame < retain {
			continue
		}
		g.expired[entryID] = true
		recycled++
	}
	return recycled, nil
}

// Stats reports generated, claimed, expired and shared entry counts.
func (g *PersonalLootGenerator) Stats() LootStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := LootStats{
		Entries: len(g.entries),
		Kills:   len(g.resolvedKills),
	}
	for entryID, entry := range g.entries {
		if entry.ClaimedBy != "" {
			stats.Claimed++
		}
		if g.expired[entryID] {
			stats.Expired++
		}
		if entry.Shared {
			stats.Shared++
		}
	}
	return stats
}

// Snapshot exports the streams, entries, resolved kill ids and share switch.
func (g *PersonalLootGenerator) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snapshot := lootSnapshot{
		Version:         lootSnapshotVersion,
		Config:          g.cfg,
		PersonalStreams: make(map[string][]LootItem, len(g.personalStreams)),
		SharedStream:    append([]LootItem(nil), g.sharedStream...),
		Entries:         make([]snapshotLootEntry, 0, len(g.entryOrder)),
		ResolvedKills:   make([]snapshotResolvedKill, 0, len(g.resolvedKills)),
	}

	for participantID := range g.enrolled {
		snapshot.Enrolled = append(snapshot.Enrolled, participantID)
	}
	sort.Strings(snapshot.Enrolled)

	for participantID, stream := range g.personalStreams {
		snapshot.PersonalStreams[participantID] = append([]LootItem(nil), stream...)
	}

	for _, entryID := range g.entryOrder {
		entry := g.entries[entryID]
		snapshot.Entries = append(snapshot.Entries, snapshotLootEntry{
			EntryID:      entry.EntryID,
			KillID:       entry.KillID,
			Item:         entry.Item,
			OwnerID:      entry.OwnerID,
			Shared:       entry.Shared,
			CreatedFrame: entry.CreatedFrame,
			ClaimedBy:    entry.ClaimedBy,
			ClaimedFrame: entry.ClaimedFrame,
			Expired:      g.expired[entryID],
		})
	}

	killIDs := make([]string, 0, len(g.resolvedKills))
	for killID := range g.resolvedKills {
		killIDs = append(killIDs, killID)
	}
	sort.Strings(killIDs)
	for _, killID := range killIDs {
		kill := g.resolvedKills[killID]
		participants := append([]string(nil), kill.participants...)
		sort.Strings(participants)
		snapshot.ResolvedKills = append(snapshot.ResolvedKills, snapshotResolvedKill{
			KillID:       killID,
			Shared:       kill.shared,
			Participants: participants,
		})
	}

	return json.Marshal(snapshot)
}

// Restore replaces the streams, entries and resolved kills from a snapshot
// raised by Snapshot.
func (g *PersonalLootGenerator) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var snapshot lootSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != lootSnapshotVersion {
		return ErrBadSnapshot
	}

	enrolled := make(map[string]struct{}, len(snapshot.Enrolled))
	for _, participantID := range snapshot.Enrolled {
		if strings.TrimSpace(participantID) == "" {
			return ErrBadSnapshot
		}
		if _, ok := enrolled[participantID]; ok {
			return ErrBadSnapshot
		}
		enrolled[participantID] = struct{}{}
	}

	personalStreams := make(map[string][]LootItem, len(snapshot.PersonalStreams))
	for participantID, stream := range snapshot.PersonalStreams {
		if _, ok := enrolled[participantID]; !ok {
			return ErrBadSnapshot
		}
		if err := validateItems(stream); err != nil {
			return ErrBadSnapshot
		}
		personalStreams[participantID] = append([]LootItem(nil), stream...)
	}
	for participantID := range enrolled {
		if _, ok := personalStreams[participantID]; !ok {
			personalStreams[participantID] = nil
		}
	}
	if err := validateItems(snapshot.SharedStream); err != nil {
		return ErrBadSnapshot
	}

	resolvedKills := make(map[string]resolvedKill, len(snapshot.ResolvedKills))
	entriesByKill := make(map[string]map[string]snapshotLootEntry, len(snapshot.ResolvedKills))
	for _, kill := range snapshot.ResolvedKills {
		if strings.TrimSpace(kill.KillID) == "" {
			return ErrBadSnapshot
		}
		if _, ok := resolvedKills[kill.KillID]; ok {
			return ErrBadSnapshot
		}
		if len(kill.Participants) == 0 {
			return ErrBadSnapshot
		}
		seen := make(map[string]struct{}, len(kill.Participants))
		participants := append([]string(nil), kill.Participants...)
		sort.Strings(participants)
		for _, participantID := range participants {
			if _, ok := enrolled[participantID]; !ok {
				return ErrBadSnapshot
			}
			if _, ok := seen[participantID]; ok {
				return ErrBadSnapshot
			}
			seen[participantID] = struct{}{}
		}
		resolvedKills[kill.KillID] = resolvedKill{
			shared:       kill.Shared,
			participants: participants,
		}
		entriesByKill[kill.KillID] = make(map[string]snapshotLootEntry)
	}

	entries := make(map[string]LootEntry, len(snapshot.Entries))
	expired := make(map[string]bool)
	entryOrder := make([]string, 0, len(snapshot.Entries))
	for _, snapshotEntry := range snapshot.Entries {
		if strings.TrimSpace(snapshotEntry.EntryID) == "" || strings.TrimSpace(snapshotEntry.KillID) == "" {
			return ErrBadSnapshot
		}
		if _, ok := entries[snapshotEntry.EntryID]; ok {
			return ErrBadSnapshot
		}
		if err := validateItems([]LootItem{snapshotEntry.Item}); err != nil {
			return ErrBadSnapshot
		}
		kill, ok := resolvedKills[snapshotEntry.KillID]
		if !ok {
			return ErrBadSnapshot
		}

		entry := LootEntry{
			EntryID:      snapshotEntry.EntryID,
			KillID:       snapshotEntry.KillID,
			Item:         snapshotEntry.Item,
			OwnerID:      snapshotEntry.OwnerID,
			Shared:       snapshotEntry.Shared,
			CreatedFrame: snapshotEntry.CreatedFrame,
			ClaimedBy:    snapshotEntry.ClaimedBy,
			ClaimedFrame: snapshotEntry.ClaimedFrame,
		}

		if entry.Shared {
			if !kill.shared || entry.OwnerID != "" || entry.EntryID != entry.KillID+"#shared" {
				return ErrBadSnapshot
			}
		} else {
			if kill.shared || strings.TrimSpace(entry.OwnerID) == "" || entry.EntryID != entry.KillID+"#p:"+entry.OwnerID {
				return ErrBadSnapshot
			}
			if _, ok := enrolled[entry.OwnerID]; !ok || !participantIn(kill.participants, entry.OwnerID) {
				return ErrBadSnapshot
			}
		}

		if entry.ClaimedBy != "" {
			if _, ok := enrolled[entry.ClaimedBy]; !ok {
				return ErrBadSnapshot
			}
			if entry.Shared {
				if !participantIn(kill.participants, entry.ClaimedBy) {
					return ErrBadSnapshot
				}
			} else if entry.ClaimedBy != entry.OwnerID {
				return ErrBadSnapshot
			}
		} else if entry.ClaimedFrame != 0 {
			return ErrBadSnapshot
		}

		if snapshotEntry.Expired {
			if entry.Shared || entry.ClaimedBy != "" {
				return ErrBadSnapshot
			}
			expired[entry.EntryID] = true
		}

		entries[entry.EntryID] = entry
		entryOrder = append(entryOrder, entry.EntryID)
		entriesByKill[entry.KillID][entry.EntryID] = snapshotEntry
	}

	for killID, kill := range resolvedKills {
		killEntries := entriesByKill[killID]
		if kill.shared {
			entry, ok := entries[killID+"#shared"]
			if !ok || !entry.Shared || len(killEntries) != 1 {
				return ErrBadSnapshot
			}
			continue
		}
		if len(killEntries) != len(kill.participants) {
			return ErrBadSnapshot
		}
		for _, participantID := range kill.participants {
			entryID := killID + "#p:" + participantID
			entry, ok := entries[entryID]
			if !ok || entry.Shared || entry.OwnerID != participantID {
				return ErrBadSnapshot
			}
		}
	}

	g.cfg = snapshot.Config
	g.enrolled = enrolled
	g.personalStreams = personalStreams
	g.sharedStream = append([]LootItem(nil), snapshot.SharedStream...)
	g.entries = entries
	g.entryOrder = entryOrder
	g.expired = expired
	g.resolvedKills = resolvedKills
	return nil
}

func (g *PersonalLootGenerator) addEntry(entry LootEntry) {
	g.entries[entry.EntryID] = entry
	g.entryOrder = append(g.entryOrder, entry.EntryID)
}

func (g *PersonalLootGenerator) activeSharedCount() int {
	count := 0
	for _, entryID := range g.entryOrder {
		entry := g.entries[entryID]
		if entry.Shared && entry.ClaimedBy == "" && !g.expired[entryID] {
			count++
		}
	}
	return count
}

func validateItems(items []LootItem) error {
	for _, item := range items {
		if strings.TrimSpace(item.ItemID) == "" || item.Quantity <= 0 {
			return ErrInvalidRequest
		}
	}
	return nil
}

func participantIn(participants []string, participantID string) bool {
	for _, candidate := range participants {
		if candidate == participantID {
			return true
		}
	}
	return false
}

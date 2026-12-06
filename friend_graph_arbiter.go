package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while requesting, confirming, rejecting and blocking
// friendships.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrSelfRequest     = errors.New("request to self")
	ErrBlocked         = errors.New("player is blocked")
	ErrAlreadyFriends  = errors.New("players are already friends")
	ErrFriendLimit     = errors.New("friend budget exhausted")
	ErrBlockedLimit    = errors.New("blocked list budget exhausted")
	ErrRequestNotFound = errors.New("friend request not found")
	ErrRejectCooldown  = errors.New("rejection cooldown active")
	ErrRequestExists   = errors.New("friend request already pending")
	ErrRequestConflict = errors.New("request id conflict")
	ErrNotBlocked      = errors.New("player is not blocked")
	ErrBadSnapshot     = errors.New("malformed friend snapshot")
)

const (
	snapshotMagic   = "friend-graph-arbiter"
	snapshotVersion = 1
	pairSeparator   = "\x00"
	directionSep    = "\x1f"
)

// FriendConfig carries the friend budget, the blocked list budget and the
// rejection cooldown.
type FriendConfig struct {
	MaxFriends           int
	MaxBlocked           int
	RejectCooldownFrames int
}

// FriendRequest is one pending or settled friendship request.
type FriendRequest struct {
	ReqID string `json:"req_id"`
	From  string `json:"from"`
	To    string `json:"to"`
	Frame int    `json:"frame"`
}

// FriendStats reports players, friendship edges, pending requests and block
// edges.
type FriendStats struct {
	Players int
	Friends int
	Pending int
	Blocked int
}

// FriendGraphArbiter owns the friendship edges, the pending requests, the
// blocked pairs and the rejection cooldowns.
type FriendGraphArbiter struct {
	cfg           FriendConfig
	players       map[string]bool
	friends       map[string]map[string]bool
	pending       map[string]FriendRequest
	pendingIndex  map[string]string
	pendingSeq    map[string]uint64
	nextSeq       uint64
	blocked       map[string]map[string]bool
	cooldowns     map[string]int
	confirmations map[string]FriendRequest
	settled       map[string]FriendRequest
	mu            sync.Mutex
}

// NewFriendGraphArbiter builds an empty graph with the given limits.
func NewFriendGraphArbiter(cfg FriendConfig) *FriendGraphArbiter {
	return &FriendGraphArbiter{
		cfg:           cfg,
		players:       make(map[string]bool),
		friends:       make(map[string]map[string]bool),
		pending:       make(map[string]FriendRequest),
		pendingIndex:  make(map[string]string),
		pendingSeq:    make(map[string]uint64),
		blocked:       make(map[string]map[string]bool),
		cooldowns:     make(map[string]int),
		confirmations: make(map[string]FriendRequest),
		settled:       make(map[string]FriendRequest),
	}
}

// Config returns the limits the graph was built with.
func (a *FriendGraphArbiter) Config() FriendConfig {
	return a.cfg
}

// Request registers one friendship request or merges it with a crossing
// request from the other side.
func (a *FriendGraphArbiter) Request(reqID, from, to string, frame int) error {
	if reqID == "" || from == "" || to == "" || frame < 0 {
		return ErrInvalidRequest
	}
	if from == to {
		return ErrSelfRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if prior, ok := a.settled[reqID]; ok {
		if prior.From == from && prior.To == to && prior.Frame == frame {
			if a.blockedBetween(from, to) {
				return ErrBlocked
			}
			return nil
		}
		return ErrRequestConflict
	}
	if a.blockedBetween(from, to) {
		return ErrBlocked
	}
	if rejectFrame, ok := a.cooldowns[pairKey(from, to)]; ok && a.cfg.RejectCooldownFrames > 0 {
		if frame < rejectFrame+a.cfg.RejectCooldownFrames {
			return ErrRejectCooldown
		}
		delete(a.cooldowns, pairKey(from, to))
	}
	if a.friends[from][to] {
		return ErrAlreadyFriends
	}

	dir := directionKey(from, to)
	if _, ok := a.pendingIndex[dir]; ok {
		return ErrRequestExists
	}

	req := FriendRequest{ReqID: reqID, From: from, To: to, Frame: frame}
	if reverseID, ok := a.pendingIndex[directionKey(to, from)]; ok {
		reverse := a.pending[reverseID]
		if reverse.Frame == frame {
			if !a.canAddFriend(from, to) {
				return ErrFriendLimit
			}
			a.players[from] = true
			a.players[to] = true
			chosen := req
			if reverse.ReqID < req.ReqID {
				chosen = reverse
			}
			a.settled[reqID] = req
			a.confirmations[pairKey(from, to)] = chosen
			a.clearPendingPair(from, to)
			a.addFriendship(from, to)
			delete(a.cooldowns, pairKey(from, to))
			return nil
		}
	}

	a.players[from] = true
	a.players[to] = true
	a.pending[reqID] = req
	a.pendingIndex[dir] = reqID
	a.nextSeq++
	a.pendingSeq[reqID] = a.nextSeq
	a.settled[reqID] = req
	return nil
}

// Accept confirms one pending request and writes the friendship on both
// sides.
func (a *FriendGraphArbiter) Accept(reqID string, frame int) error {
	if reqID == "" || frame < 0 {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	req, ok := a.pending[reqID]
	if !ok {
		return ErrRequestNotFound
	}
	if a.blockedBetween(req.From, req.To) {
		return ErrBlocked
	}
	if a.friends[req.From][req.To] {
		return ErrAlreadyFriends
	}
	if !a.canAddFriend(req.From, req.To) {
		return ErrFriendLimit
	}

	a.players[req.From] = true
	a.players[req.To] = true
	a.addFriendship(req.From, req.To)
	a.clearPendingPair(req.From, req.To)
	a.confirmations[pairKey(req.From, req.To)] = req
	delete(a.cooldowns, pairKey(req.From, req.To))
	return nil
}

// Reject drops one pending request and starts the pair rejection cooldown.
func (a *FriendGraphArbiter) Reject(reqID string, frame int) error {
	if reqID == "" || frame < 0 {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	req, ok := a.pending[reqID]
	if !ok {
		return ErrRequestNotFound
	}
	a.removePending(reqID)
	a.cooldowns[pairKey(req.From, req.To)] = frame
	return nil
}

// Block adds a directed block and removes any friendship between the pair.
func (a *FriendGraphArbiter) Block(from, to string, frame int) error {
	if from == "" || to == "" || frame < 0 || from == to {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.blocked[from][to] {
		if len(a.blocked[from]) >= a.cfg.MaxBlocked {
			return ErrBlockedLimit
		}
		a.players[from] = true
		a.players[to] = true
		if a.blocked[from] == nil {
			a.blocked[from] = make(map[string]bool)
		}
		a.blocked[from][to] = true
	}

	a.removeFriendship(from, to)
	a.clearPendingPair(from, to)
	delete(a.cooldowns, pairKey(from, to))
	return nil
}

// Unblock removes a directed block.
func (a *FriendGraphArbiter) Unblock(from, to string) error {
	if from == "" || to == "" || from == to {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.blocked[from][to] {
		return ErrNotBlocked
	}
	delete(a.blocked[from], to)
	if len(a.blocked[from]) == 0 {
		delete(a.blocked, from)
	}
	a.removeFriendship(from, to)
	a.clearPendingPair(from, to)
	delete(a.cooldowns, pairKey(from, to))
	return nil
}

// IsFriend reports whether two players are friends.
func (a *FriendGraphArbiter) IsFriend(left, right string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.friends[left][right]
}

// Status reports the relationship between two players as none, pending,
// friend or blocked.
func (a *FriendGraphArbiter) Status(left, right string) string {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.blockedBetween(left, right) {
		return "blocked"
	}
	if a.friends[left][right] {
		return "friend"
	}
	if _, ok := a.pendingIndex[directionKey(left, right)]; ok {
		return "pending"
	}
	if _, ok := a.pendingIndex[directionKey(right, left)]; ok {
		return "pending"
	}
	return "none"
}

// PendingOf returns the outgoing pending requests of one player in request
// order.
func (a *FriendGraphArbiter) PendingOf(player string) []FriendRequest {
	a.mu.Lock()
	defer a.mu.Unlock()

	out := make([]FriendRequest, 0)
	for _, req := range a.pending {
		if req.From == player {
			out = append(out, req)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		left, right := out[i], out[j]
		li, lj := a.pendingSeq[left.ReqID], a.pendingSeq[right.ReqID]
		if li != lj {
			return li < lj
		}
		return left.ReqID < right.ReqID
	})
	return out
}

// FriendsOf returns the friends of one player in name order.
func (a *FriendGraphArbiter) FriendsOf(player string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	out := make([]string, 0, len(a.friends[player]))
	for peer := range a.friends[player] {
		out = append(out, peer)
	}
	sort.Strings(out)
	return out
}

// BlockedOf returns the players blocked by one player in name order.
func (a *FriendGraphArbiter) BlockedOf(player string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	out := make([]string, 0, len(a.blocked[player]))
	for peer := range a.blocked[player] {
		out = append(out, peer)
	}
	sort.Strings(out)
	return out
}

// Stats reports players, friendship edges, pending requests and block edges.
func (a *FriendGraphArbiter) Stats() FriendStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := FriendStats{
		Players: len(a.players),
		Pending: len(a.pending),
	}
	for _, peers := range a.friends {
		stats.Friends += len(peers)
	}
	stats.Friends /= 2
	for _, peers := range a.blocked {
		stats.Blocked += len(peers)
	}
	return stats
}

type snapshotCooldown struct {
	Left  string `json:"left"`
	Right string `json:"right"`
	Frame int    `json:"frame"`
}

type snapshotConfirmation struct {
	Left    string        `json:"left"`
	Right   string        `json:"right"`
	Request FriendRequest `json:"request"`
}

type friendSnapshot struct {
	Magic         string                 `json:"magic"`
	Version       int                    `json:"version"`
	Players       []string               `json:"players"`
	Friends       [][2]string            `json:"friends"`
	Pending       []FriendRequest        `json:"pending"`
	PendingSeq    map[string]uint64      `json:"pending_seq"`
	NextSeq       uint64                 `json:"next_seq"`
	Blocked       [][2]string            `json:"blocked"`
	Cooldowns     []snapshotCooldown     `json:"cooldowns"`
	Settled       []FriendRequest        `json:"settled"`
	Confirmations []snapshotConfirmation `json:"confirmations"`
}

// Snapshot exports friendships, pending requests, blocks and cooldowns.
func (a *FriendGraphArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snap := friendSnapshot{
		Magic:         snapshotMagic,
		Version:       snapshotVersion,
		Players:       make([]string, 0, len(a.players)),
		Friends:       make([][2]string, 0),
		Pending:       make([]FriendRequest, 0, len(a.pending)),
		PendingSeq:    make(map[string]uint64, len(a.pendingSeq)),
		NextSeq:       a.nextSeq,
		Blocked:       make([][2]string, 0),
		Cooldowns:     make([]snapshotCooldown, 0, len(a.cooldowns)),
		Settled:       make([]FriendRequest, 0, len(a.settled)),
		Confirmations: make([]snapshotConfirmation, 0, len(a.confirmations)),
	}

	for player := range a.players {
		snap.Players = append(snap.Players, player)
	}
	sort.Strings(snap.Players)

	for left, peers := range a.friends {
		for right := range peers {
			if left < right {
				snap.Friends = append(snap.Friends, [2]string{left, right})
			}
		}
	}
	sort.Slice(snap.Friends, func(i, j int) bool {
		if snap.Friends[i][0] != snap.Friends[j][0] {
			return snap.Friends[i][0] < snap.Friends[j][0]
		}
		return snap.Friends[i][1] < snap.Friends[j][1]
	})

	for reqID, req := range a.pending {
		snap.Pending = append(snap.Pending, req)
		snap.PendingSeq[reqID] = a.pendingSeq[reqID]
	}
	sort.Slice(snap.Pending, func(i, j int) bool {
		li := snap.PendingSeq[snap.Pending[i].ReqID]
		lj := snap.PendingSeq[snap.Pending[j].ReqID]
		if li != lj {
			return li < lj
		}
		return snap.Pending[i].ReqID < snap.Pending[j].ReqID
	})

	for from, peers := range a.blocked {
		for to := range peers {
			snap.Blocked = append(snap.Blocked, [2]string{from, to})
		}
	}
	sort.Slice(snap.Blocked, func(i, j int) bool {
		if snap.Blocked[i][0] != snap.Blocked[j][0] {
			return snap.Blocked[i][0] < snap.Blocked[j][0]
		}
		return snap.Blocked[i][1] < snap.Blocked[j][1]
	})

	for key, frame := range a.cooldowns {
		left, right, ok := splitPairKey(key)
		if !ok {
			continue
		}
		snap.Cooldowns = append(snap.Cooldowns, snapshotCooldown{Left: left, Right: right, Frame: frame})
	}
	sort.Slice(snap.Cooldowns, func(i, j int) bool {
		if snap.Cooldowns[i].Left != snap.Cooldowns[j].Left {
			return snap.Cooldowns[i].Left < snap.Cooldowns[j].Left
		}
		return snap.Cooldowns[i].Right < snap.Cooldowns[j].Right
	})

	for reqID, req := range a.settled {
		if _, pending := a.pending[reqID]; pending {
			continue
		}
		snap.Settled = append(snap.Settled, req)
	}
	sort.Slice(snap.Settled, func(i, j int) bool {
		return snap.Settled[i].ReqID < snap.Settled[j].ReqID
	})

	for key, req := range a.confirmations {
		left, right, ok := splitPairKey(key)
		if !ok {
			continue
		}
		snap.Confirmations = append(snap.Confirmations, snapshotConfirmation{Left: left, Right: right, Request: req})
	}
	sort.Slice(snap.Confirmations, func(i, j int) bool {
		if snap.Confirmations[i].Left != snap.Confirmations[j].Left {
			return snap.Confirmations[i].Left < snap.Confirmations[j].Left
		}
		return snap.Confirmations[i].Right < snap.Confirmations[j].Right
	})

	return json.Marshal(snap)
}

// Restore replaces the whole graph state from a snapshot.
func (a *FriendGraphArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap friendSnapshot
	if err := json.Unmarshal(data, &snap); err != nil || snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	players := make(map[string]bool, len(snap.Players))
	friends := make(map[string]map[string]bool)
	pending := make(map[string]FriendRequest)
	pendingIndex := make(map[string]string)
	pendingSeq := make(map[string]uint64)
	blocked := make(map[string]map[string]bool)
	cooldowns := make(map[string]int)
	settled := make(map[string]FriendRequest)
	confirmations := make(map[string]FriendRequest)
	nextSeq := snap.NextSeq

	for _, player := range snap.Players {
		if player == "" {
			return ErrBadSnapshot
		}
		players[player] = true
	}
	for _, edge := range snap.Friends {
		if !validPair(edge[0], edge[1]) {
			return ErrBadSnapshot
		}
		players[edge[0]] = true
		players[edge[1]] = true
		if friends[edge[0]] == nil {
			friends[edge[0]] = make(map[string]bool)
		}
		if friends[edge[1]] == nil {
			friends[edge[1]] = make(map[string]bool)
		}
		friends[edge[0]][edge[1]] = true
		friends[edge[1]][edge[0]] = true
	}
	for _, req := range snap.Pending {
		if !validRequest(req) {
			return ErrBadSnapshot
		}
		dir := directionKey(req.From, req.To)
		if _, exists := pending[req.ReqID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := pendingIndex[dir]; exists {
			return ErrBadSnapshot
		}
		seq := snap.PendingSeq[req.ReqID]
		if seq > nextSeq {
			nextSeq = seq
		}
		pending[req.ReqID] = req
		pendingIndex[dir] = req.ReqID
		pendingSeq[req.ReqID] = seq
		players[req.From] = true
		players[req.To] = true
		settled[req.ReqID] = req
	}
	if len(pending) > 0 && nextSeq == 0 {
		sort.SliceStable(snap.Pending, func(i, j int) bool {
			return snap.Pending[i].ReqID < snap.Pending[j].ReqID
		})
		for i, req := range snap.Pending {
			pendingSeq[req.ReqID] = uint64(i + 1)
		}
		nextSeq = uint64(len(snap.Pending))
	}
	for _, edge := range snap.Blocked {
		if !validPair(edge[0], edge[1]) {
			return ErrBadSnapshot
		}
		players[edge[0]] = true
		players[edge[1]] = true
		if blocked[edge[0]] == nil {
			blocked[edge[0]] = make(map[string]bool)
		}
		blocked[edge[0]][edge[1]] = true
	}
	for _, cd := range snap.Cooldowns {
		if !validPair(cd.Left, cd.Right) || cd.Frame < 0 {
			return ErrBadSnapshot
		}
		players[cd.Left] = true
		players[cd.Right] = true
		cooldowns[pairKey(cd.Left, cd.Right)] = cd.Frame
	}
	for _, req := range snap.Settled {
		if !validRequest(req) {
			return ErrBadSnapshot
		}
		if prior, exists := settled[req.ReqID]; exists {
			if prior.From != req.From || prior.To != req.To || prior.Frame != req.Frame {
				return ErrBadSnapshot
			}
			continue
		}
		settled[req.ReqID] = req
		players[req.From] = true
		players[req.To] = true
	}
	for _, conf := range snap.Confirmations {
		if !validPair(conf.Left, conf.Right) || !validRequest(conf.Request) {
			return ErrBadSnapshot
		}
		if conf.Request.From != conf.Left || conf.Request.To != conf.Right {
			if conf.Request.From != conf.Right || conf.Request.To != conf.Left {
				return ErrBadSnapshot
			}
		}
		confirmations[pairKey(conf.Left, conf.Right)] = conf.Request
	}

	for left := range friends {
		for right := range friends[left] {
			if !friends[right][left] {
				return ErrBadSnapshot
			}
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.players = players
	a.friends = friends
	a.pending = pending
	a.pendingIndex = pendingIndex
	a.pendingSeq = pendingSeq
	a.nextSeq = nextSeq
	a.blocked = blocked
	a.cooldowns = cooldowns
	a.confirmations = confirmations
	a.settled = settled
	return nil
}

func (a *FriendGraphArbiter) blockedBetween(left, right string) bool {
	return a.blocked[left][right] || a.blocked[right][left]
}

func (a *FriendGraphArbiter) canAddFriend(left, right string) bool {
	if a.friends[left][right] {
		return true
	}
	return len(a.friends[left]) < a.cfg.MaxFriends && len(a.friends[right]) < a.cfg.MaxFriends
}

func (a *FriendGraphArbiter) addFriendship(left, right string) {
	if a.friends[left] == nil {
		a.friends[left] = make(map[string]bool)
	}
	if a.friends[right] == nil {
		a.friends[right] = make(map[string]bool)
	}
	a.friends[left][right] = true
	a.friends[right][left] = true
}

func (a *FriendGraphArbiter) removeFriendship(left, right string) {
	delete(a.friends[left], right)
	delete(a.friends[right], left)
	if len(a.friends[left]) == 0 {
		delete(a.friends, left)
	}
	if len(a.friends[right]) == 0 {
		delete(a.friends, right)
	}
}

func (a *FriendGraphArbiter) removePending(reqID string) {
	req, ok := a.pending[reqID]
	if !ok {
		return
	}
	delete(a.pending, reqID)
	dir := directionKey(req.From, req.To)
	if a.pendingIndex[dir] == reqID {
		delete(a.pendingIndex, dir)
	}
	delete(a.pendingSeq, reqID)
}

func (a *FriendGraphArbiter) clearPendingPair(left, right string) {
	if reqID, ok := a.pendingIndex[directionKey(left, right)]; ok {
		a.removePending(reqID)
	}
	if reqID, ok := a.pendingIndex[directionKey(right, left)]; ok {
		a.removePending(reqID)
	}
}

func directionKey(from, to string) string {
	return from + directionSep + to
}

func pairKey(left, right string) string {
	if left > right {
		left, right = right, left
	}
	return left + pairSeparator + right
}

func splitPairKey(key string) (string, string, bool) {
	for i := 0; i < len(key); i++ {
		if key[i] == pairSeparator[0] {
			left, right := key[:i], key[i+1:]
			if left == "" || right == "" || left == right {
				return "", "", false
			}
			return left, right, true
		}
	}
	return "", "", false
}

func validPair(left, right string) bool {
	return left != "" && right != "" && left != right
}

func validRequest(req FriendRequest) bool {
	return req.ReqID != "" && req.From != "" && req.To != "" && req.From != req.To && req.Frame >= 0
}

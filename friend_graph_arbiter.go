package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// FriendConfig carries the friend budget, the blocked list budget and the
// rejection cooldown.
type FriendConfig struct {
	MaxFriends           int
	MaxBlocked           int
	RejectCooldownFrames int
}

// FriendRequest is one pending or settled friendship request.
type FriendRequest struct {
	ReqID string
	From  string
	To    string
	Frame int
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
	return errNotImplemented
}

// Accept confirms one pending request and writes the friendship on both
// sides.
func (a *FriendGraphArbiter) Accept(reqID string, frame int) error {
	return errNotImplemented
}

// Reject drops one pending request and starts the pair rejection cooldown.
func (a *FriendGraphArbiter) Reject(reqID string, frame int) error {
	return errNotImplemented
}

// Block adds a directed block and removes any friendship between the pair.
func (a *FriendGraphArbiter) Block(from, to string, frame int) error {
	return errNotImplemented
}

// Unblock removes a directed block.
func (a *FriendGraphArbiter) Unblock(from, to string) error {
	return errNotImplemented
}

// IsFriend reports whether two players are friends.
func (a *FriendGraphArbiter) IsFriend(left, right string) bool {
	return false
}

// Status reports the relationship between two players as none, pending,
// friend or blocked.
func (a *FriendGraphArbiter) Status(left, right string) string {
	return ""
}

// PendingOf returns the outgoing pending requests of one player in request
// order.
func (a *FriendGraphArbiter) PendingOf(player string) []FriendRequest {
	return nil
}

// FriendsOf returns the friends of one player in name order.
func (a *FriendGraphArbiter) FriendsOf(player string) []string {
	return nil
}

// BlockedOf returns the players blocked by one player in name order.
func (a *FriendGraphArbiter) BlockedOf(player string) []string {
	return nil
}

// Stats reports players, friendship edges, pending requests and block edges.
func (a *FriendGraphArbiter) Stats() FriendStats {
	return FriendStats{}
}

// Snapshot exports friendships, pending requests, blocks and cooldowns.
func (a *FriendGraphArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole graph state from a snapshot.
func (a *FriendGraphArbiter) Restore(data []byte) error {
	return errNotImplemented
}

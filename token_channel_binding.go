package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while opening channels, issuing bound tokens and verifying
// channel binding headers.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrChannelExists    = errors.New("channel already open")
	ErrChannelNotFound  = errors.New("channel not found")
	ErrTokenExists      = errors.New("token already issued")
	ErrTokenNotFound    = errors.New("token not found")
	ErrTokenRevoked     = errors.New("token revoked")
	ErrBindingRequired  = errors.New("channel binding required")
	ErrUnknownAlgorithm = errors.New("binding algorithm not registered")
	ErrBindingMismatch  = errors.New("channel binding mismatch")
	ErrNotBound         = errors.New("token is not channel bound")
	ErrBadSnapshot      = errors.New("malformed channel binding snapshot")
)

// Binding policies. Any value other than PolicyOptional is treated as
// PolicyRequired.
const (
	PolicyRequired = "required"
	PolicyOptional = "optional"
)

// ChannelBindingConfig carries the binding policy and the registered binding
// algorithms.
type ChannelBindingConfig struct {
	Policy     string
	Algorithms []string
}

// ChannelState is one open channel and its exported key material.
type ChannelState struct {
	ChannelID  string
	Generation int
	Material   string
}

// BindingToken is one issued token together with the channel digest it was
// bound to.
type BindingToken struct {
	TokenID    string
	Subject    string
	ChannelID  string
	Algorithm  string
	Digest     string
	Generation int
	Revoked    bool
}

// BindingStats reports channel, token and presentation counters.
type BindingStats struct {
	Channels      int
	Tokens        int
	Presentations int
	Accepted      int
	Rejected      int
}

// TokenChannelBinding owns open channels, issued tokens and the binding
// policy applied when a token is presented.
type TokenChannelBinding struct {
	cfg ChannelBindingConfig
	mu  sync.Mutex
}

// NewTokenChannelBinding builds an empty binding registry with the given
// policy and algorithm set.
func NewTokenChannelBinding(cfg ChannelBindingConfig) *TokenChannelBinding {
	return &TokenChannelBinding{cfg: cfg}
}

// Config returns the policy and algorithms the registry was built with.
func (b *TokenChannelBinding) Config() ChannelBindingConfig {
	return b.cfg
}

// OpenChannel opens one channel with its exported key material.
func (b *TokenChannelBinding) OpenChannel(channelID, material string) error {
	return errNotImplemented
}

// ReopenChannel replaces the material of an existing channel and advances its
// generation.
func (b *TokenChannelBinding) ReopenChannel(channelID, material string) (int, error) {
	return 0, errNotImplemented
}

// ChannelDigest exports the current digest of one channel under one binding
// algorithm.
func (b *TokenChannelBinding) ChannelDigest(channelID, algorithm string) (string, error) {
	return "", errNotImplemented
}

// IssueToken issues one token bound to the current state of a channel.
func (b *TokenChannelBinding) IssueToken(tokenID, subject, channelID string) (BindingToken, error) {
	return BindingToken{}, errNotImplemented
}

// Present verifies one token presentation and its optional binding header.
func (b *TokenChannelBinding) Present(tokenID, bindingHeader string) (BindingToken, error) {
	return BindingToken{}, errNotImplemented
}

// RevokeToken revokes one token. Revoking an already revoked token succeeds.
func (b *TokenChannelBinding) RevokeToken(tokenID string) error {
	return errNotImplemented
}

// Lookup returns one issued token.
func (b *TokenChannelBinding) Lookup(tokenID string) (BindingToken, bool) {
	return BindingToken{}, false
}

// Stats reports channel, token, presentation, accepted and rejected counts.
func (b *TokenChannelBinding) Stats() BindingStats {
	return BindingStats{}
}

// Snapshot exports channels, tokens and counters.
func (b *TokenChannelBinding) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (b *TokenChannelBinding) Restore(data []byte) error {
	return errNotImplemented
}

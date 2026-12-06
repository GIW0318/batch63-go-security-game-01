package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
)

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
	cfg           ChannelBindingConfig
	mu            sync.Mutex
	channels      map[string]*ChannelState
	tokens        map[string]*BindingToken
	presentations int
	accepted      int
	rejected      int
}

// NewTokenChannelBinding builds an empty binding registry with the given
// policy and algorithm set.
func NewTokenChannelBinding(cfg ChannelBindingConfig) *TokenChannelBinding {
	return &TokenChannelBinding{
		cfg:      cfg,
		channels: make(map[string]*ChannelState),
		tokens:   make(map[string]*BindingToken),
	}
}

// Config returns the policy and algorithms the registry was built with.
func (b *TokenChannelBinding) Config() ChannelBindingConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

func (b *TokenChannelBinding) optional() bool {
	return b.cfg.Policy == PolicyOptional
}

func (b *TokenChannelBinding) algorithmRegistered(algorithm string) bool {
	for _, registered := range b.cfg.Algorithms {
		if registered == algorithm {
			return true
		}
	}
	return false
}

// exportDigest derives the channel binding digest from the channel material,
// its generation and the binding algorithm. It never depends on issue order
// or caller supplied values.
func exportDigest(material string, generation int, algorithm string) string {
	sum := sha256.Sum256([]byte(algorithm + "\x00" + material + "\x00" + strconv.Itoa(generation)))
	return hex.EncodeToString(sum[:])
}

// OpenChannel opens one channel with its exported key material.
func (b *TokenChannelBinding) OpenChannel(channelID, material string) error {
	if strings.TrimSpace(channelID) == "" || strings.TrimSpace(material) == "" {
		return ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.channels[channelID]; exists {
		return ErrChannelExists
	}
	b.channels[channelID] = &ChannelState{ChannelID: channelID, Generation: 1, Material: material}
	return nil
}

// ReopenChannel replaces the material of an existing channel and advances its
// generation.
func (b *TokenChannelBinding) ReopenChannel(channelID, material string) (int, error) {
	if strings.TrimSpace(channelID) == "" || strings.TrimSpace(material) == "" {
		return 0, ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	channel, exists := b.channels[channelID]
	if !exists {
		return 0, ErrChannelNotFound
	}
	channel.Material = material
	channel.Generation++
	return channel.Generation, nil
}

// ChannelDigest exports the current digest of one channel under one binding
// algorithm.
func (b *TokenChannelBinding) ChannelDigest(channelID, algorithm string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	channel, exists := b.channels[channelID]
	if !exists {
		return "", ErrChannelNotFound
	}
	if !b.algorithmRegistered(algorithm) {
		return "", ErrUnknownAlgorithm
	}
	return exportDigest(channel.Material, channel.Generation, algorithm), nil
}

// IssueToken issues one token bound to the current state of a channel.
func (b *TokenChannelBinding) IssueToken(tokenID, subject, channelID string) (BindingToken, error) {
	if strings.TrimSpace(tokenID) == "" || strings.TrimSpace(subject) == "" {
		return BindingToken{}, ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.cfg.Algorithms) == 0 {
		return BindingToken{}, ErrInvalidRequest
	}
	if _, exists := b.tokens[tokenID]; exists {
		return BindingToken{}, ErrTokenExists
	}
	token := &BindingToken{TokenID: tokenID, Subject: subject}
	channel, exists := b.channels[channelID]
	switch {
	case exists:
		token.ChannelID = channelID
		token.Algorithm = b.cfg.Algorithms[0]
		token.Generation = channel.Generation
		token.Digest = exportDigest(channel.Material, channel.Generation, token.Algorithm)
	case b.optional():
		// Unbound token: channel id, digest and generation stay empty.
	default:
		return BindingToken{}, ErrChannelNotFound
	}
	b.tokens[tokenID] = token
	return *token, nil
}

// Present verifies one token presentation and its optional binding header.
func (b *TokenChannelBinding) Present(tokenID, bindingHeader string) (BindingToken, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	reject := func(err error) (BindingToken, error) {
		b.rejected++
		return BindingToken{}, err
	}
	if len(b.cfg.Algorithms) == 0 {
		b.presentations++
		return reject(ErrInvalidRequest)
	}
	token, exists := b.tokens[tokenID]
	if !exists {
		b.presentations++
		return reject(ErrTokenNotFound)
	}
	if token.Revoked {
		return reject(ErrTokenRevoked)
	}
	b.presentations++
	if bindingHeader == "" {
		if b.optional() {
			b.accepted++
			return *token, nil
		}
		return reject(ErrBindingRequired)
	}
	algorithm, digest, ok := strings.Cut(bindingHeader, ":")
	if !ok || algorithm == "" || digest == "" {
		return reject(ErrInvalidRequest)
	}
	if decoded, err := hex.DecodeString(digest); err != nil || len(decoded) == 0 {
		return reject(ErrInvalidRequest)
	}
	if !b.algorithmRegistered(algorithm) {
		return reject(ErrUnknownAlgorithm)
	}
	if token.ChannelID == "" {
		return reject(ErrNotBound)
	}
	if algorithm != token.Algorithm {
		return reject(ErrBindingMismatch)
	}
	channel, exists := b.channels[token.ChannelID]
	if !exists {
		return reject(ErrChannelNotFound)
	}
	// Re-export the digest from the current channel state instead of trusting
	// the caller supplied value or the digest recorded at issue time.
	current := exportDigest(channel.Material, channel.Generation, algorithm)
	if current != digest {
		return reject(ErrBindingMismatch)
	}
	b.accepted++
	return *token, nil
}

// RevokeToken revokes one token. Revoking an already revoked token succeeds.
func (b *TokenChannelBinding) RevokeToken(tokenID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	token, exists := b.tokens[tokenID]
	if !exists {
		return ErrTokenNotFound
	}
	token.Revoked = true
	return nil
}

// Lookup returns one issued token.
func (b *TokenChannelBinding) Lookup(tokenID string) (BindingToken, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	token, exists := b.tokens[tokenID]
	if !exists {
		return BindingToken{}, false
	}
	return *token, true
}

// Stats reports channel, token, presentation, accepted and rejected counts.
func (b *TokenChannelBinding) Stats() BindingStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return BindingStats{
		Channels:      len(b.channels),
		Tokens:        len(b.tokens),
		Presentations: b.presentations,
		Accepted:      b.accepted,
		Rejected:      b.rejected,
	}
}

type bindingSnapshot struct {
	Version       int                  `json:"version"`
	Config        ChannelBindingConfig `json:"config"`
	Channels      []ChannelState       `json:"channels"`
	Tokens        []BindingToken       `json:"tokens"`
	Presentations int                  `json:"presentations"`
	Accepted      int                  `json:"accepted"`
	Rejected      int                  `json:"rejected"`
}

const snapshotVersion = 1

// Snapshot exports channels, tokens and counters.
func (b *TokenChannelBinding) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	snap := bindingSnapshot{
		Version:       snapshotVersion,
		Config:        b.cfg,
		Channels:      make([]ChannelState, 0, len(b.channels)),
		Tokens:        make([]BindingToken, 0, len(b.tokens)),
		Presentations: b.presentations,
		Accepted:      b.accepted,
		Rejected:      b.rejected,
	}
	for _, channel := range b.channels {
		snap.Channels = append(snap.Channels, *channel)
	}
	for _, token := range b.tokens {
		snap.Tokens = append(snap.Tokens, *token)
	}
	return json.Marshal(snap)
}

// Restore replaces the whole registry state from a snapshot.
func (b *TokenChannelBinding) Restore(data []byte) error {
	var snap bindingSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	channels := make(map[string]*ChannelState, len(snap.Channels))
	for _, channel := range snap.Channels {
		channels[channel.ChannelID] = &ChannelState{
			ChannelID:  channel.ChannelID,
			Generation: channel.Generation,
			Material:   channel.Material,
		}
	}
	tokens := make(map[string]*BindingToken, len(snap.Tokens))
	for _, token := range snap.Tokens {
		restored := token
		tokens[token.TokenID] = &restored
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = snap.Config
	b.channels = channels
	b.tokens = tokens
	b.presentations = snap.Presentations
	b.accepted = snap.Accepted
	b.rejected = snap.Rejected
	return nil
}

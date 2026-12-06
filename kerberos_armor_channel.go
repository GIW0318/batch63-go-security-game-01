package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering armor credentials, opening armor channels
// and running pre-authentication inside a channel.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrCredentialExists     = errors.New("armor credential already registered")
	ErrCredentialNotFound   = errors.New("armor credential not found")
	ErrCredentialExpired    = errors.New("armor credential expired")
	ErrEnctypeNotRegistered = errors.New("enctype is not registered")
	ErrEnctypeTooWeak       = errors.New("enctype is weaker than the registered floor")
	ErrChannelConflict      = errors.New("credential already has a channel with another enctype")
	ErrChannelNotFound      = errors.New("armor channel not found")
	ErrChannelClosed        = errors.New("armor channel already closed")
	ErrChannelStale         = errors.New("armor channel generation is stale")
	ErrChannelCompleted     = errors.New("armor channel already completed pre-authentication")
	ErrUnarmoredMessage     = errors.New("pre-authentication message is not armored")
	ErrEnctypeDowngrade     = errors.New("message enctype is weaker than the channel enctype")
	ErrSequenceOutOfOrder   = errors.New("pre-authentication step is out of order")
	ErrStepBudget           = errors.New("pre-authentication step budget exhausted")
	ErrContradictoryMessage = errors.New("message carries both final and continue flags")
	ErrIntegrityFailed      = errors.New("armored message integrity check failed")
	ErrBadSnapshot          = errors.New("malformed armor snapshot")
)

// ArmorConfig carries the ordered enctype list, the floor inside that list,
// the pre-authentication step bound and the channel lifetime.
type ArmorConfig struct {
	AllowedEnctypes []string
	EnctypeFloor    string
	MaxPreAuthSteps int
	ChannelTTL      time.Duration
}

// ArmorCredential is one registered armor credential. Generation starts at one
// and moves forward on every rotation.
type ArmorCredential struct {
	CredentialID string
	ExpiresAt    time.Time
	Generation   int
}

// ArmorChannel is one established armor channel with the derived channel key.
type ArmorChannel struct {
	ChannelID    string
	CredentialID string
	Generation   int
	Enctype      string
	KeyID        string
	OpenedAt     time.Time
	Closed       bool
	Stale        bool
}

// PreAuthMessage is one pre-authentication message. Armored must be true and
// IntegrityOK reports the result of the channel integrity check.
type PreAuthMessage struct {
	Sequence       int
	Enctype        string
	Armored        bool
	NoArmorCapable bool
	IntegrityOK    bool
	Payload        string
	Final          bool
	Continue       bool
}

// PreAuthResult is the outcome of one accepted pre-authentication message.
type PreAuthResult struct {
	ChannelID  string
	Sequence   int
	SessionKey string
	Done       bool
	Steps      int
}

// ArmorStats reports the current channel occupancy.
type ArmorStats struct {
	Credentials int
	Channels    int
	Open        int
	Messages    int
	Rejected    int
	Completed   int
}

type credentialState struct {
	id         string
	expiresAt  time.Time
	generation int
}

type channelLookupKey struct {
	credentialID string
	generation   int
	enctype      string
}

type failureKind string

const (
	failureNone       failureKind = ""
	failureUnarmored  failureKind = "unarmored"
	failureIntegrity  failureKind = "integrity"
	failureStepBudget failureKind = "step-budget"
)

type channelState struct {
	channel    ArmorChannel
	sequence   int
	completed  bool
	sessionKey string
	failure    failureKind
}

// KerberosArmorChannel owns armor credentials, their channels and the
// pre-authentication progress inside each channel.
type KerberosArmorChannel struct {
	cfg ArmorConfig
	now time.Time
	mu  sync.Mutex

	credentials     map[string]*credentialState
	channels        map[string]*channelState
	channelIndex    map[channelLookupKey]string
	generationFloor map[string]int
	messages        int
	rejected        int
	completed       int
}

// NewKerberosArmorChannel builds an empty armor channel manager.
func NewKerberosArmorChannel(cfg ArmorConfig) *KerberosArmorChannel {
	return &KerberosArmorChannel{
		cfg:             cloneConfig(cfg),
		now:             time.Now(),
		credentials:     make(map[string]*credentialState),
		channels:        make(map[string]*channelState),
		channelIndex:    make(map[channelLookupKey]string),
		generationFloor: make(map[string]int),
	}
}

// Config returns the limits the manager was built with.
func (k *KerberosArmorChannel) Config() ArmorConfig {
	return cloneConfig(k.cfg)
}

// SetNow moves the module clock used for credential validity.
func (k *KerberosArmorChannel) SetNow(now time.Time) {
	k.mu.Lock()
	k.now = now
	k.mu.Unlock()
}

// RegisterCredential registers one armor credential. The stored generation
// starts at one.
func (k *KerberosArmorChannel) RegisterCredential(cred ArmorCredential) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if strings.TrimSpace(cred.CredentialID) == "" || cred.ExpiresAt.IsZero() {
		return ErrInvalidRequest
	}
	if _, exists := k.credentials[cred.CredentialID]; exists {
		return ErrCredentialExists
	}
	k.credentials[cred.CredentialID] = &credentialState{
		id:         cred.CredentialID,
		expiresAt:  cred.ExpiresAt,
		generation: 1,
	}
	k.generationFloor[cred.CredentialID] = 1
	return nil
}

// OpenChannel opens, or returns, the armor channel of one credential for the
// given enctype.
func (k *KerberosArmorChannel) OpenChannel(credentialID, enctype string) (ArmorChannel, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if strings.TrimSpace(credentialID) == "" {
		return ArmorChannel{}, ErrInvalidRequest
	}
	cred, ok := k.credentials[credentialID]
	if !ok {
		return ArmorChannel{}, ErrCredentialNotFound
	}
	if !k.now.Before(cred.expiresAt) {
		return ArmorChannel{}, ErrCredentialExpired
	}
	idx, ok := k.enctypeIndex(enctype)
	if !ok {
		return ArmorChannel{}, ErrEnctypeNotRegistered
	}
	if floor, ok := k.enctypeIndex(k.cfg.EnctypeFloor); ok && idx < floor {
		return ArmorChannel{}, ErrEnctypeTooWeak
	}

	lookup := channelLookupKey{
		credentialID: credentialID,
		generation:   cred.generation,
		enctype:      enctype,
	}
	if channelID, ok := k.channelIndex[lookup]; ok {
		if channel := k.channels[channelID]; channel != nil {
			return channel.channel, nil
		}
	}
	for _, channel := range k.channels {
		if channel.channel.CredentialID == credentialID &&
			channel.channel.Generation == cred.generation &&
			channel.channel.Enctype != enctype {
			return ArmorChannel{}, ErrChannelConflict
		}
	}

	keyID := deriveChannelKey(credentialID, cred.generation, enctype)
	channelID := deriveChannelID(credentialID, cred.generation, enctype)
	state := &channelState{
		channel: ArmorChannel{
			ChannelID:    channelID,
			CredentialID: credentialID,
			Generation:   cred.generation,
			Enctype:      enctype,
			KeyID:        keyID,
			OpenedAt:     k.now,
		},
	}
	k.channels[channelID] = state
	k.channelIndex[lookup] = channelID
	return state.channel, nil
}

// PreAuthenticate accepts one armored pre-authentication message.
func (k *KerberosArmorChannel) PreAuthenticate(channelID string, msg PreAuthMessage) (PreAuthResult, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	reject := func(err error) (PreAuthResult, error) {
		k.rejected++
		return PreAuthResult{}, err
	}

	channel, ok := k.channels[channelID]
	if !ok {
		return reject(ErrChannelNotFound)
	}
	if channel.channel.Closed {
		return reject(ErrChannelClosed)
	}
	if channel.channel.Stale {
		return reject(ErrChannelStale)
	}
	cred, ok := k.credentials[channel.channel.CredentialID]
	if !ok {
		channel.channel.Stale = true
		return reject(ErrChannelStale)
	}
	if !k.now.Before(cred.expiresAt) {
		channel.channel.Stale = true
		return reject(ErrChannelStale)
	}
	if channel.channel.Generation != cred.generation {
		channel.channel.Stale = true
		return reject(ErrChannelStale)
	}
	if channel.failure != failureNone {
		return reject(failureError(channel.failure))
	}
	if channel.completed {
		return reject(ErrChannelCompleted)
	}

	if !msg.Armored || msg.NoArmorCapable {
		if msg.NoArmorCapable {
			channel.failure = failureUnarmored
		}
		return reject(ErrUnarmoredMessage)
	}
	if !msg.IntegrityOK {
		channel.failure = failureIntegrity
		return reject(ErrIntegrityFailed)
	}
	if msg.Enctype != channel.channel.Enctype {
		return reject(ErrEnctypeDowngrade)
	}
	expected := channel.sequence + 1
	if expected > k.cfg.MaxPreAuthSteps || msg.Sequence > k.cfg.MaxPreAuthSteps {
		channel.failure = failureStepBudget
		return reject(ErrStepBudget)
	}
	if msg.Sequence != expected {
		return reject(ErrSequenceOutOfOrder)
	}
	if msg.Final && msg.Continue {
		return reject(ErrContradictoryMessage)
	}

	channel.sequence = expected
	k.messages++
	result := PreAuthResult{
		ChannelID: channelID,
		Sequence:  expected,
		Steps:     channel.sequence,
	}
	if msg.Final {
		channel.completed = true
		channel.sessionKey = deriveSessionKey(channel.channel, expected)
		k.completed++
		result.Done = true
		result.SessionKey = channel.sessionKey
	}
	return result, nil
}

// RotateCredential advances the credential generation and makes every channel
// of the previous generation stale.
func (k *KerberosArmorChannel) RotateCredential(credentialID string) (ArmorCredential, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if strings.TrimSpace(credentialID) == "" {
		return ArmorCredential{}, ErrInvalidRequest
	}
	cred, ok := k.credentials[credentialID]
	if !ok {
		return ArmorCredential{}, ErrCredentialNotFound
	}

	cred.generation++
	if cred.generation > k.generationFloor[credentialID] {
		k.generationFloor[credentialID] = cred.generation
	}
	for _, channel := range k.channels {
		if channel.channel.CredentialID == credentialID && channel.channel.Generation < cred.generation {
			channel.channel.Stale = true
		}
	}
	return ArmorCredential{
		CredentialID: credentialID,
		ExpiresAt:    cred.expiresAt,
		Generation:   cred.generation,
	}, nil
}

// ChannelInfo returns one channel by id.
func (k *KerberosArmorChannel) ChannelInfo(channelID string) (ArmorChannel, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()

	channel, ok := k.channels[channelID]
	if !ok {
		return ArmorChannel{}, false
	}
	return channel.channel, true
}

// CloseChannel closes one armor channel.
func (k *KerberosArmorChannel) CloseChannel(channelID string) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	channel, ok := k.channels[channelID]
	if !ok {
		return ErrChannelNotFound
	}
	if channel.channel.Closed {
		return ErrChannelClosed
	}
	channel.channel.Closed = true
	return nil
}

// Stats reports credentials, channels, open channels, accepted messages,
// rejections and completed exchanges.
func (k *KerberosArmorChannel) Stats() ArmorStats {
	k.mu.Lock()
	defer k.mu.Unlock()

	stats := ArmorStats{
		Credentials: len(k.credentials),
		Channels:    len(k.channels),
		Messages:    k.messages,
		Rejected:    k.rejected,
		Completed:   k.completed,
	}
	for _, channel := range k.channels {
		if !channel.channel.Closed && !channel.channel.Stale {
			stats.Open++
		}
	}
	return stats
}

const (
	snapshotFormat  = "kerberos-armor-channel"
	snapshotVersion = 1
)

type snapshotCredential struct {
	CredentialID string    `json:"credential_id"`
	ExpiresAt    time.Time `json:"expires_at"`
	Generation   int       `json:"generation"`
}

type snapshotChannel struct {
	ChannelID    string    `json:"channel_id"`
	CredentialID string    `json:"credential_id"`
	Generation   int       `json:"generation"`
	Enctype      string    `json:"enctype"`
	KeyID        string    `json:"key_id"`
	OpenedAt     time.Time `json:"opened_at"`
	Closed       bool      `json:"closed"`
	Stale        bool      `json:"stale"`
	Sequence     int       `json:"sequence"`
	Completed    bool      `json:"completed"`
	SessionKey   string    `json:"session_key"`
	Failure      string    `json:"failure,omitempty"`
}

type snapshotCounters struct {
	Messages  int `json:"messages"`
	Rejected  int `json:"rejected"`
	Completed int `json:"completed"`
}

type snapshotDocument struct {
	Format      string               `json:"format"`
	Version     int                  `json:"version"`
	Credentials []snapshotCredential `json:"credentials"`
	Channels    []snapshotChannel    `json:"channels"`
	Counters    snapshotCounters     `json:"counters"`
}

// Snapshot exports credentials, channel state and pre-authentication progress.
func (k *KerberosArmorChannel) Snapshot() ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	doc := snapshotDocument{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Counters: snapshotCounters{
			Messages:  k.messages,
			Rejected:  k.rejected,
			Completed: k.completed,
		},
	}
	for _, cred := range k.credentials {
		doc.Credentials = append(doc.Credentials, snapshotCredential{
			CredentialID: cred.id,
			ExpiresAt:    cred.expiresAt,
			Generation:   cred.generation,
		})
	}
	sort.Slice(doc.Credentials, func(i, j int) bool {
		return doc.Credentials[i].CredentialID < doc.Credentials[j].CredentialID
	})

	for _, channel := range k.channels {
		doc.Channels = append(doc.Channels, snapshotChannel{
			ChannelID:    channel.channel.ChannelID,
			CredentialID: channel.channel.CredentialID,
			Generation:   channel.channel.Generation,
			Enctype:      channel.channel.Enctype,
			KeyID:        channel.channel.KeyID,
			OpenedAt:     channel.channel.OpenedAt,
			Closed:       channel.channel.Closed,
			Stale:        channel.channel.Stale,
			Sequence:     channel.sequence,
			Completed:    channel.completed,
			SessionKey:   channel.sessionKey,
			Failure:      string(channel.failure),
		})
	}
	sort.Slice(doc.Channels, func(i, j int) bool {
		return doc.Channels[i].ChannelID < doc.Channels[j].ChannelID
	})

	return json.Marshal(doc)
}

// Restore replaces the whole manager state from a snapshot.
func (k *KerberosArmorChannel) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Format != snapshotFormat || doc.Version != snapshotVersion || doc.Counters.Messages < 0 ||
		doc.Counters.Rejected < 0 || doc.Counters.Completed < 0 {
		return ErrBadSnapshot
	}

	k.mu.Lock()
	defer k.mu.Unlock()

	credentials := make(map[string]*credentialState, len(doc.Credentials))
	floors := make(map[string]int, len(k.generationFloor)+len(doc.Credentials))
	for id, generation := range k.generationFloor {
		floors[id] = generation
	}
	for id, cred := range k.credentials {
		if cred.generation > floors[id] {
			floors[id] = cred.generation
		}
	}
	for _, cred := range doc.Credentials {
		if strings.TrimSpace(cred.CredentialID) == "" || cred.ExpiresAt.IsZero() || cred.Generation < 1 {
			return ErrBadSnapshot
		}
		if _, exists := credentials[cred.CredentialID]; exists {
			return ErrBadSnapshot
		}
		generation := cred.Generation
		if floor := floors[cred.CredentialID]; floor > generation {
			generation = floor
		}
		if generation > floors[cred.CredentialID] {
			floors[cred.CredentialID] = generation
		}
		credentials[cred.CredentialID] = &credentialState{
			id:         cred.CredentialID,
			expiresAt:  cred.ExpiresAt,
			generation: generation,
		}
	}

	channels := make(map[string]*channelState, len(doc.Channels))
	channelIndex := make(map[channelLookupKey]string, len(doc.Channels))
	enctypes := make(map[channelLookupKey]string, len(doc.Channels))
	for _, channel := range doc.Channels {
		if channel.ChannelID == "" || channel.CredentialID == "" ||
			channel.Generation < 1 || channel.Sequence < 0 || channel.Enctype == "" {
			return ErrBadSnapshot
		}
		cred, ok := credentials[channel.CredentialID]
		if !ok || channel.Generation > cred.generation {
			return ErrBadSnapshot
		}
		if _, exists := channels[channel.ChannelID]; exists {
			return ErrBadSnapshot
		}
		expectedKey := deriveChannelKey(channel.CredentialID, channel.Generation, channel.Enctype)
		if channel.KeyID != expectedKey {
			return ErrBadSnapshot
		}
		expectedID := deriveChannelID(channel.CredentialID, channel.Generation, channel.Enctype)
		if channel.ChannelID != expectedID {
			return ErrBadSnapshot
		}
		failure := failureKind(channel.Failure)
		switch failure {
		case failureNone, failureUnarmored, failureIntegrity, failureStepBudget:
		default:
			return ErrBadSnapshot
		}
		if channel.Completed && (channel.Sequence == 0 || failure != failureNone || channel.SessionKey == "") {
			return ErrBadSnapshot
		}
		if channel.OpenedAt.IsZero() {
			return ErrBadSnapshot
		}

		lookup := channelLookupKey{
			credentialID: channel.CredentialID,
			generation:   channel.Generation,
			enctype:      channel.Enctype,
		}
		if previous, exists := enctypes[lookup]; exists && previous != channel.ChannelID {
			return ErrBadSnapshot
		}
		enctypes[lookup] = channel.ChannelID

		stale := channel.Stale || channel.Generation != cred.generation
		channels[channel.ChannelID] = &channelState{
			channel: ArmorChannel{
				ChannelID:    channel.ChannelID,
				CredentialID: channel.CredentialID,
				Generation:   channel.Generation,
				Enctype:      channel.Enctype,
				KeyID:        expectedKey,
				OpenedAt:     channel.OpenedAt,
				Closed:       channel.Closed,
				Stale:        stale,
			},
			sequence:   channel.Sequence,
			completed:  channel.Completed,
			sessionKey: channel.SessionKey,
			failure:    failure,
		}
		channelIndex[lookup] = channel.ChannelID
	}

	k.credentials = credentials
	k.channels = channels
	k.channelIndex = channelIndex
	k.generationFloor = floors
	k.messages = doc.Counters.Messages
	k.rejected = doc.Counters.Rejected
	k.completed = doc.Counters.Completed
	return nil
}

func cloneConfig(cfg ArmorConfig) ArmorConfig {
	clone := cfg
	if cfg.AllowedEnctypes != nil {
		clone.AllowedEnctypes = append([]string(nil), cfg.AllowedEnctypes...)
	}
	return clone
}

func (k *KerberosArmorChannel) enctypeIndex(enctype string) (int, bool) {
	for idx, allowed := range k.cfg.AllowedEnctypes {
		if allowed == enctype {
			return idx, true
		}
	}
	return 0, false
}

func failureError(failure failureKind) error {
	switch failure {
	case failureUnarmored:
		return ErrUnarmoredMessage
	case failureIntegrity:
		return ErrIntegrityFailed
	case failureStepBudget:
		return ErrStepBudget
	default:
		return nil
	}
}

func deriveChannelKey(credentialID string, generation int, enctype string) string {
	return "armor-key-" + deriveDigest("channel-key", credentialID, strconv.Itoa(generation), enctype)
}

func deriveChannelID(credentialID string, generation int, enctype string) string {
	return "armor-channel-" + deriveDigest("channel-id", credentialID, strconv.Itoa(generation), enctype)
}

func deriveSessionKey(channel ArmorChannel, steps int) string {
	return "armor-session-" + deriveDigest(
		"session-key",
		channel.CredentialID,
		strconv.Itoa(channel.Generation),
		channel.Enctype,
		strconv.Itoa(steps),
	)
}

func deriveDigest(domain string, parts ...string) string {
	hash := sha256.New()
	writeHashPart(hash, domain)
	for _, part := range parts {
		writeHashPart(hash, part)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func writeHashPart(hash interface{ Write([]byte) (int, error) }, value string) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(value)))
	_, _ = hash.Write(length[:])
	_, _ = hash.Write([]byte(value))
}

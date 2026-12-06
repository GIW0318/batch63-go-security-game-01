package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors returned while registering sessions, policies and forwarding
// requests.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrSessionExists    = errors.New("session already open")
	ErrSessionNotFound  = errors.New("session not found")
	ErrIdentityMismatch = errors.New("request identity does not own the channel")
	ErrChannelConflict  = errors.New("channel bound to another session or request")
	ErrChannelNotFound  = errors.New("channel not found")
	ErrChannelClosed    = errors.New("channel already closed")
	ErrChannelBudget    = errors.New("channel budget exhausted")
	ErrTargetNotAllowed = errors.New("target not allowed")
	ErrBindNotAllowed   = errors.New("bind address not allowed")
	ErrWildcardBind     = errors.New("wildcard bind address")
	ErrBadSnapshot      = errors.New("malformed forwarding snapshot")
)

// Direction identifies whether a forwarding request is direct or reverse.
type Direction string

const (
	// ForwardDirect is a locally initiated forward toward a remote target.
	ForwardDirect Direction = "direct"
	// ForwardReverse is a remote initiated forward bound on this side.
	ForwardReverse Direction = "reverse"
)

// ForwardPolicy carries the per session bound on active channels. A
// non-positive value means no bound.
type ForwardPolicy struct {
	MaxChannelsPerSession int
}

// ForwardRequest is one forwarding admission item.
type ForwardRequest struct {
	ChannelID      string
	Direction      Direction
	BindAddr       string
	BindPort       int
	Host           string
	Port           int
	SessionID      string
	SourceIdentity string
}

// AdmissionDecision is the outcome recorded for one admitted channel.
type AdmissionDecision struct {
	ChannelID string
	Direction Direction
	Allowed   bool
	Reason    string
}

// ChannelInfo reports one channel owned by one session.
type ChannelInfo struct {
	ChannelID string
	SessionID string
	Identity  string
	Direction Direction
	Host      string
	Port      int
	Closed    bool
}

// ForwardStats reports the current admission occupancy.
type ForwardStats struct {
	Sessions       int
	OpenChannels   int
	ClosedChannels int
	Allowed        int
	Denied         int
}

type targetKey struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type bindKey struct {
	Addr string `json:"addr"`
	Port int    `json:"port"`
}

type channelRecord struct {
	ChannelID string            `json:"channel_id"`
	SessionID string            `json:"session_id"`
	Identity  string            `json:"identity"`
	Direction Direction         `json:"direction"`
	Host      string            `json:"host"`
	Port      int               `json:"port"`
	Closed    bool              `json:"closed"`
	Decision  AdmissionDecision `json:"decision"`
}

type sessionRecord struct {
	SessionID      string `json:"session_id"`
	Identity       string `json:"identity"`
	ActiveChannels int    `json:"active_channels"`
}

type snapshotState struct {
	Policy         ForwardPolicy             `json:"policy"`
	Sessions       map[string]*sessionRecord `json:"sessions"`
	DirectTargets  []targetKey               `json:"direct_targets"`
	ReverseTargets []targetKey               `json:"reverse_targets"`
	BindAddresses  []bindKey                 `json:"bind_addresses"`
	Channels       map[string]*channelRecord `json:"channels"`
	Allowed        int                       `json:"allowed"`
	Denied         int                       `json:"denied"`
}

// SshForwardAdmission owns sessions, target policies, the bind address set
// and the admitted channels.
type SshForwardAdmission struct {
	mu             sync.Mutex
	policy         ForwardPolicy
	sessions       map[string]*sessionRecord
	directTargets  map[targetKey]struct{}
	reverseTargets map[targetKey]struct{}
	bindAddresses  map[bindKey]struct{}
	channels       map[string]*channelRecord
	allowed        int
	denied         int
}

// NewSshForwardAdmission builds an empty admission with the given policy.
func NewSshForwardAdmission(policy ForwardPolicy) *SshForwardAdmission {
	return &SshForwardAdmission{
		policy:         policy,
		sessions:       make(map[string]*sessionRecord),
		directTargets:  make(map[targetKey]struct{}),
		reverseTargets: make(map[targetKey]struct{}),
		bindAddresses:  make(map[bindKey]struct{}),
		channels:       make(map[string]*channelRecord),
	}
}

// Policy returns the policy the admission was built with.
func (s *SshForwardAdmission) Policy() ForwardPolicy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.policy
}

// OpenSession registers one session with its owning identity.
func (s *SshForwardAdmission) OpenSession(sessionID, identity string) error {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(identity) == "" {
		return ErrInvalidRequest
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[sessionID]; ok {
		return ErrSessionExists
	}
	s.sessions[sessionID] = &sessionRecord{
		SessionID: sessionID,
		Identity:  identity,
	}
	return nil
}

// CloseSession closes one session and every active channel it owns.
func (s *SshForwardAdmission) CloseSession(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	for _, channel := range s.channels {
		if channel.SessionID == sessionID && !channel.Closed {
			channel.Closed = true
			session.ActiveChannels--
		}
	}
	delete(s.sessions, sessionID)
	return nil
}

// AllowDirectTarget adds one host and port pair to the direct target
// whitelist.
func (s *SshForwardAdmission) AllowDirectTarget(host string, port int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.directTargets[targetKey{Host: host, Port: port}] = struct{}{}
	return nil
}

// AllowReverseTarget adds one host and port pair to the reverse target
// whitelist.
func (s *SshForwardAdmission) AllowReverseTarget(host string, port int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reverseTargets[targetKey{Host: host, Port: port}] = struct{}{}
	return nil
}

// AllowBindAddress adds one bind address and port pair to the reverse bind
// set.
func (s *SshForwardAdmission) AllowBindAddress(addr string, port int) error {
	switch addr {
	case "", "0.0.0.0", "::", "*":
		return ErrWildcardBind
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bindAddresses[bindKey{Addr: addr, Port: port}] = struct{}{}
	return nil
}

// Admit checks one forwarding request against the matching direction policy.
func (s *SshForwardAdmission) Admit(req ForwardRequest) (AdmissionDecision, error) {
	if strings.TrimSpace(req.ChannelID) == "" ||
		strings.TrimSpace(req.SourceIdentity) == "" ||
		(req.Direction != ForwardDirect && req.Direction != ForwardReverse) {
		return AdmissionDecision{}, ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	session, ok := s.sessions[req.SessionID]
	if !ok {
		return AdmissionDecision{}, ErrSessionNotFound
	}

	if channel, exists := s.channels[req.ChannelID]; exists {
		if channel.SessionID != req.SessionID {
			return AdmissionDecision{}, ErrChannelConflict
		}
		if channel.Closed {
			return AdmissionDecision{}, ErrChannelConflict
		}
		if channel.Identity != req.SourceIdentity {
			return AdmissionDecision{}, ErrIdentityMismatch
		}
		if channel.Direction == req.Direction &&
			channel.Host == req.Host &&
			channel.Port == req.Port {
			return channel.Decision, nil
		}
		return AdmissionDecision{}, ErrChannelConflict
	}

	if session.Identity != req.SourceIdentity {
		return s.deny(req, ErrIdentityMismatch)
	}

	switch req.Direction {
	case ForwardDirect:
		if _, ok := s.directTargets[targetKey{Host: req.Host, Port: req.Port}]; !ok {
			return s.deny(req, ErrTargetNotAllowed)
		}
	case ForwardReverse:
		if _, ok := s.bindAddresses[bindKey{Addr: req.BindAddr, Port: req.BindPort}]; !ok {
			return s.deny(req, ErrBindNotAllowed)
		}
		if _, ok := s.reverseTargets[targetKey{Host: req.Host, Port: req.Port}]; !ok {
			return s.deny(req, ErrTargetNotAllowed)
		}
	}

	if s.policy.MaxChannelsPerSession > 0 &&
		session.ActiveChannels >= s.policy.MaxChannelsPerSession {
		return AdmissionDecision{}, ErrChannelBudget
	}

	decision := AdmissionDecision{
		ChannelID: req.ChannelID,
		Direction: req.Direction,
		Allowed:   true,
	}
	s.channels[req.ChannelID] = &channelRecord{
		ChannelID: req.ChannelID,
		SessionID: req.SessionID,
		Identity:  req.SourceIdentity,
		Direction: req.Direction,
		Host:      req.Host,
		Port:      req.Port,
		Closed:    false,
		Decision:  decision,
	}
	session.ActiveChannels++
	s.allowed++
	return decision, nil
}

func (s *SshForwardAdmission) deny(req ForwardRequest, err error) (AdmissionDecision, error) {
	s.denied++
	return AdmissionDecision{
		ChannelID: req.ChannelID,
		Direction: req.Direction,
		Allowed:   false,
		Reason:    err.Error(),
	}, err
}

// Channel returns the record of one channel, open or closed.
func (s *SshForwardAdmission) Channel(channelID string) (ChannelInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	channel, ok := s.channels[channelID]
	if !ok {
		return ChannelInfo{}, false
	}
	return ChannelInfo{
		ChannelID: channel.ChannelID,
		SessionID: channel.SessionID,
		Identity:  channel.Identity,
		Direction: channel.Direction,
		Host:      channel.Host,
		Port:      channel.Port,
		Closed:    channel.Closed,
	}, true
}

// CloseChannel closes one admitted channel and releases its budget slot.
func (s *SshForwardAdmission) CloseChannel(channelID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	channel, ok := s.channels[channelID]
	if !ok {
		return ErrChannelNotFound
	}
	if channel.Closed {
		return ErrChannelClosed
	}
	channel.Closed = true
	if session, ok := s.sessions[channel.SessionID]; ok {
		session.ActiveChannels--
	}
	return nil
}

// Stats reports sessions, channels, admissions and denials.
func (s *SshForwardAdmission) Stats() ForwardStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := ForwardStats{
		Sessions: len(s.sessions),
		Allowed:  s.allowed,
		Denied:   s.denied,
	}
	for _, channel := range s.channels {
		if channel.Closed {
			stats.ClosedChannels++
		} else {
			stats.OpenChannels++
		}
	}
	return stats
}

// Snapshot exports sessions, policies, bind set and channel records.
func (s *SshForwardAdmission) Snapshot() ([]byte, error) {
	s.mu.Lock()
	state := s.stateLocked()
	s.mu.Unlock()
	return json.Marshal(state)
}

// Restore replaces the whole admission state from a snapshot.
func (s *SshForwardAdmission) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Sessions == nil || state.Channels == nil {
		return ErrBadSnapshot
	}
	directTargets := make(map[targetKey]struct{}, len(state.DirectTargets))
	for _, target := range state.DirectTargets {
		directTargets[target] = struct{}{}
	}
	reverseTargets := make(map[targetKey]struct{}, len(state.ReverseTargets))
	for _, target := range state.ReverseTargets {
		reverseTargets[target] = struct{}{}
	}
	bindAddresses := make(map[bindKey]struct{}, len(state.BindAddresses))
	for _, bind := range state.BindAddresses {
		bindAddresses[bind] = struct{}{}
	}
	for _, channel := range state.Channels {
		if channel == nil || !channel.Closed {
			continue
		}
		if session, ok := state.Sessions[channel.SessionID]; ok {
			session.ActiveChannels--
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.policy = state.Policy
	s.sessions = state.Sessions
	s.directTargets = directTargets
	s.reverseTargets = reverseTargets
	s.bindAddresses = bindAddresses
	s.channels = state.Channels
	s.allowed = state.Allowed
	s.denied = state.Denied
	return nil
}

func (s *SshForwardAdmission) stateLocked() snapshotState {
	sessions := make(map[string]*sessionRecord, len(s.sessions))
	for id, session := range s.sessions {
		copySession := *session
		sessions[id] = &copySession
	}
	channels := make(map[string]*channelRecord, len(s.channels))
	for id, channel := range s.channels {
		copyChannel := *channel
		channels[id] = &copyChannel
	}
	directTargets := make([]targetKey, 0, len(s.directTargets))
	for target := range s.directTargets {
		directTargets = append(directTargets, target)
	}
	reverseTargets := make([]targetKey, 0, len(s.reverseTargets))
	for target := range s.reverseTargets {
		reverseTargets = append(reverseTargets, target)
	}
	bindAddresses := make([]bindKey, 0, len(s.bindAddresses))
	for bind := range s.bindAddresses {
		bindAddresses = append(bindAddresses, bind)
	}
	return snapshotState{
		Policy:         s.policy,
		Sessions:       sessions,
		DirectTargets:  directTargets,
		ReverseTargets: reverseTargets,
		BindAddresses:  bindAddresses,
		Channels:       channels,
		Allowed:        s.allowed,
		Denied:         s.denied,
	}
}

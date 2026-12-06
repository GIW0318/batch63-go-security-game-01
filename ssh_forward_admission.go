package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// SshForwardAdmission owns sessions, target policies, the bind address set
// and the admitted channels.
type SshForwardAdmission struct {
	policy ForwardPolicy
	mu     sync.Mutex
}

// NewSshForwardAdmission builds an empty admission with the given policy.
func NewSshForwardAdmission(policy ForwardPolicy) *SshForwardAdmission {
	return &SshForwardAdmission{policy: policy}
}

// Policy returns the policy the admission was built with.
func (s *SshForwardAdmission) Policy() ForwardPolicy {
	return s.policy
}

// OpenSession registers one session with its owning identity.
func (s *SshForwardAdmission) OpenSession(sessionID, identity string) error {
	return errNotImplemented
}

// CloseSession closes one session and every active channel it owns.
func (s *SshForwardAdmission) CloseSession(sessionID string) error {
	return errNotImplemented
}

// AllowDirectTarget adds one host and port pair to the direct target
// whitelist.
func (s *SshForwardAdmission) AllowDirectTarget(host string, port int) error {
	return errNotImplemented
}

// AllowReverseTarget adds one host and port pair to the reverse target
// whitelist.
func (s *SshForwardAdmission) AllowReverseTarget(host string, port int) error {
	return errNotImplemented
}

// AllowBindAddress adds one bind address and port pair to the reverse bind
// set.
func (s *SshForwardAdmission) AllowBindAddress(addr string, port int) error {
	return errNotImplemented
}

// Admit checks one forwarding request against the matching direction policy.
func (s *SshForwardAdmission) Admit(req ForwardRequest) (AdmissionDecision, error) {
	return AdmissionDecision{}, errNotImplemented
}

// Channel returns the record of one channel, open or closed.
func (s *SshForwardAdmission) Channel(channelID string) (ChannelInfo, bool) {
	return ChannelInfo{}, false
}

// CloseChannel closes one admitted channel and releases its budget slot.
func (s *SshForwardAdmission) CloseChannel(channelID string) error {
	return errNotImplemented
}

// Stats reports sessions, channels, admissions and denials.
func (s *SshForwardAdmission) Stats() ForwardStats {
	return ForwardStats{}
}

// Snapshot exports sessions, policies, bind set and channel records.
func (s *SshForwardAdmission) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole admission state from a snapshot.
func (s *SshForwardAdmission) Restore(data []byte) error {
	return errNotImplemented
}

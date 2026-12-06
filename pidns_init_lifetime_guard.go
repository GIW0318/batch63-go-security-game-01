package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while creating namespaces, joining members and reclaiming
// members.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrNamespaceExists     = errors.New("namespace already exists")
	ErrNamespaceNotFound   = errors.New("namespace not found")
	ErrNamespaceLimit      = errors.New("namespace limit reached")
	ErrNamespaceTerminated = errors.New("namespace terminated")
	ErrStaleGeneration     = errors.New("stale namespace generation")
	ErrRefLimit            = errors.New("join reference limit reached")
	ErrMemberExists        = errors.New("member already exists")
	ErrMemberLimit         = errors.New("member limit reached")
	ErrMemberNotFound      = errors.New("member not found")
	ErrMemberReclaimed     = errors.New("member already reclaimed")
	ErrNotOrphan           = errors.New("member is not an orphan")
	ErrBadSnapshot         = errors.New("malformed snapshot")
)

// NamespaceState is the lifecycle state of one PID namespace.
type NamespaceState int

const (
	NamespaceActive NamespaceState = iota
	NamespaceTerminated
	NamespaceReleased
)

// MemberState is the lifecycle state of one namespace member.
type MemberState int

const (
	MemberActive MemberState = iota
	MemberOrphan
	MemberReclaimed
)

// PidnsConfig carries the per-namespace bounds. Non-positive bounds mean no
// bound.
type PidnsConfig struct {
	MaxMembersPerNamespace int
	MaxNamespaces          int
	MaxGenerationRefs      int
}

// NamespaceRef is one join reference bound to a namespace generation.
type NamespaceRef struct {
	NamespaceID string
	Generation  int
}

// NamespaceInfo reports the namespace record and its member counts.
type NamespaceInfo struct {
	NamespaceID string
	InitPID     int
	Generation  int
	State       NamespaceState
	Members     int
	Orphans     int
	OpenRefs    int
}

// MemberInfo reports one namespace member.
type MemberInfo struct {
	NamespaceID string
	PID         int
	ParentPID   int
	State       MemberState
}

// PidnsStats reports namespace and member occupancy.
type PidnsStats struct {
	Namespaces int
	Active     int
	Terminated int
	Released   int
	Members    int
	Orphans    int
	Refusals   int
}

// PidnsInitLifetimeGuard owns PID namespaces, their initial processes and all
// member records.
type PidnsInitLifetimeGuard struct {
	cfg PidnsConfig
	mu  sync.Mutex
}

// NewPidnsInitLifetimeGuard builds an empty guard with the given bounds.
func NewPidnsInitLifetimeGuard(cfg PidnsConfig) *PidnsInitLifetimeGuard {
	return &PidnsInitLifetimeGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *PidnsInitLifetimeGuard) Config() PidnsConfig {
	return g.cfg
}

// CreateNamespace creates one namespace around its initial process.
func (g *PidnsInitLifetimeGuard) CreateNamespace(namespaceID string, initPID int) (NamespaceRef, error) {
	return NamespaceRef{}, errNotImplemented
}

// IssueJoinRef issues one join reference for the current namespace generation.
func (g *PidnsInitLifetimeGuard) IssueJoinRef(namespaceID string) (NamespaceRef, error) {
	return NamespaceRef{}, errNotImplemented
}

// AdvanceGeneration advances the namespace generation and invalidates all
// outstanding references.
func (g *PidnsInitLifetimeGuard) AdvanceGeneration(namespaceID string) (int, error) {
	return 0, errNotImplemented
}

// JoinNamespace adds one member using a Join reference.
func (g *PidnsInitLifetimeGuard) JoinNamespace(ref NamespaceRef, pid, parentPID int) error {
	return errNotImplemented
}

// ExitProcess records the exit of one namespace member.
func (g *PidnsInitLifetimeGuard) ExitProcess(namespaceID string, pid int) error {
	return errNotImplemented
}

// ReapOrphan reclaims one orphan member.
func (g *PidnsInitLifetimeGuard) ReapOrphan(namespaceID string, pid int) error {
	return errNotImplemented
}

// Namespace reports one namespace record.
func (g *PidnsInitLifetimeGuard) Namespace(namespaceID string) (NamespaceInfo, bool) {
	return NamespaceInfo{}, false
}

// Member reports one member record.
func (g *PidnsInitLifetimeGuard) Member(namespaceID string, pid int) (MemberInfo, bool) {
	return MemberInfo{}, false
}

// Stats reports namespace, member and orphan counters.
func (g *PidnsInitLifetimeGuard) Stats() PidnsStats {
	return PidnsStats{}
}

// Snapshot exports namespaces, generations, references and members.
func (g *PidnsInitLifetimeGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *PidnsInitLifetimeGuard) Restore(data []byte) error {
	return errNotImplemented
}

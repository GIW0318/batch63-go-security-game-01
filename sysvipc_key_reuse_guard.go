package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while allocating keys, resolving generations, attaching
// peers and checking permissions.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrKeySpaceExhausted  = errors.New("key space exhausted")
	ErrKeyInUse           = errors.New("key already in use")
	ErrObjectNotFound     = errors.New("ipc object not found")
	ErrGenerationMismatch = errors.New("generation mismatch")
	ErrObjectDeleted      = errors.New("ipc object marked deleted")
	ErrObjectLimit        = errors.New("object generation limit reached")
	ErrPermissionDenied   = errors.New("permission denied")
	ErrAttachmentLimit    = errors.New("attachment limit reached")
	ErrAttachmentNotFound = errors.New("attachment not found")
	ErrBadSnapshot        = errors.New("malformed sysvipc snapshot")
)

// SysvipcPerm holds the read and write bits of one permission class.
type SysvipcPerm struct {
	Read  bool
	Write bool
}

// SysvipcMode groups the owner, group and other permission classes.
type SysvipcMode struct {
	Owner SysvipcPerm
	Group SysvipcPerm
	Other SysvipcPerm
}

// SysvipcOp names an operation checked against the permission bits.
type SysvipcOp string

// Operations understood by Check and Operate.
const (
	SysvipcOpRead  SysvipcOp = "read"
	SysvipcOpWrite SysvipcOp = "write"
)

// SysvipcConfig carries the key space and object bounds.
type SysvipcConfig struct {
	MaxKeys                 int
	MaxObjectsPerKey        int
	MaxAttachmentsPerObject int
}

// SysvipcObject is one generation of an object allocated on a key.
type SysvipcObject struct {
	Key         int
	Generation  int
	Owner       string
	Group       string
	Mode        SysvipcMode
	Deleted     bool
	Attachments int
}

// SysvipcAttachment is one peer attachment to a concrete object generation.
type SysvipcAttachment struct {
	ID         uint64
	Key        int
	Generation int
	Peer       string
	Group      string
}

// SysvipcStats reports the current guard occupancy.
type SysvipcStats struct {
	Keys        int
	Objects     int
	Deleted     int
	Attachments int
	Released    int
}

// SysvipcKeyReuseGuard owns the key to generation mapping, deletion marks,
// attachment accounting and permission decisions.
type SysvipcKeyReuseGuard struct {
	cfg SysvipcConfig
	mu  sync.Mutex
}

// NewSysvipcKeyReuseGuard builds an empty guard with the given bounds.
func NewSysvipcKeyReuseGuard(cfg SysvipcConfig) *SysvipcKeyReuseGuard {
	return &SysvipcKeyReuseGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *SysvipcKeyReuseGuard) Config() SysvipcConfig {
	return g.cfg
}

// Create allocates the next generation of an object on key.
func (g *SysvipcKeyReuseGuard) Create(key int, ownerID, groupID string, mode SysvipcMode) (SysvipcObject, error) {
	return SysvipcObject{}, errNotImplemented
}

// MarkDeleted marks one object generation as deleted.
func (g *SysvipcKeyReuseGuard) MarkDeleted(key, generation int) error {
	return errNotImplemented
}

// Attach binds a peer to one object generation after a read permission check.
func (g *SysvipcKeyReuseGuard) Attach(key, generation int, peerID, groupID string) (SysvipcAttachment, error) {
	return SysvipcAttachment{}, errNotImplemented
}

// Detach releases an attachment and frees the object when it was deleted.
func (g *SysvipcKeyReuseGuard) Detach(attachmentID uint64) error {
	return errNotImplemented
}

// Operate checks an operation against the permission of an existing
// attachment.
func (g *SysvipcKeyReuseGuard) Operate(attachmentID uint64, op SysvipcOp) error {
	return errNotImplemented
}

// Check checks an operation for a peer without creating an attachment.
func (g *SysvipcKeyReuseGuard) Check(key, generation int, peerID, groupID string, op SysvipcOp) error {
	return errNotImplemented
}

// Chown changes the owner of one object generation.
func (g *SysvipcKeyReuseGuard) Chown(key, generation int, ownerID string) error {
	return errNotImplemented
}

// Lookup returns the current object of a key.
func (g *SysvipcKeyReuseGuard) Lookup(key int) (SysvipcObject, bool) {
	return SysvipcObject{}, false
}

// Generations returns the generation records retained for a key.
func (g *SysvipcKeyReuseGuard) Generations(key int) []int {
	return nil
}

// Attachment returns one attachment record by identifier.
func (g *SysvipcKeyReuseGuard) Attachment(attachmentID uint64) (SysvipcAttachment, bool) {
	return SysvipcAttachment{}, false
}

// Stats reports keys, objects, deleted objects, attachments and releases.
func (g *SysvipcKeyReuseGuard) Stats() SysvipcStats {
	return SysvipcStats{}
}

// Snapshot exports keys, objects, generations, attachments and counters.
func (g *SysvipcKeyReuseGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *SysvipcKeyReuseGuard) Restore(data []byte) error {
	return errNotImplemented
}

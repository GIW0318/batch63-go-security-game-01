package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while discovering devices, detecting conflicts and checking
// mount identities.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrIdentityIncomplete = errors.New("stable identity is incomplete")
	ErrIdentityTooLong    = errors.New("stable identity field too long")
	ErrIdentityChanged    = errors.New("node identity changed")
	ErrNodeNotFound       = errors.New("block node not found")
	ErrNodeLimit          = errors.New("block node limit reached")
	ErrConflictLimit      = errors.New("conflict record limit reached")
	ErrBindingLimit       = errors.New("mount binding limit reached")
	ErrIdentityConflict   = errors.New("stable identity is in conflict")
	ErrBindingNotFound    = errors.New("mount binding not found")
	ErrNodeUnknown        = errors.New("node is not mapped")
	ErrIdentityMismatch   = errors.New("node identity does not match the binding")
	ErrBadSnapshot        = errors.New("malformed block identity snapshot")
)

// DeviceIdentity is the stable identity combination of one block device.
type DeviceIdentity struct {
	Serial    string
	WWN       string
	SizeBytes int64
}

// PinnerConfig carries the node, binding and identity field bounds.
type PinnerConfig struct {
	MaxNodes          int
	MaxBindings       int
	MaxIdentityLength int
	MaxConflicts      int
}

// BlockNode is one discovered node and the identity currently mapped to it.
type BlockNode struct {
	Node     string
	Identity DeviceIdentity
	DeviceID uint64
	Conflict bool
}

// MountBinding is one mount configuration stored by stable identity.
type MountBinding struct {
	ID       uint64
	Identity DeviceIdentity
}

// PinnerStats reports the current pinner occupancy.
type PinnerStats struct {
	Nodes     int
	Conflicts int
	Bindings  int
	Rejected  int
}

// BlockIdentityPinner owns node to identity mappings, conflict marking and
// mount identity checks.
type BlockIdentityPinner struct {
	cfg PinnerConfig
	mu  sync.Mutex
}

// NewBlockIdentityPinner builds an empty pinner with the given bounds.
func NewBlockIdentityPinner(cfg PinnerConfig) *BlockIdentityPinner {
	return &BlockIdentityPinner{cfg: cfg}
}

// Config returns the bounds the pinner was built with.
func (p *BlockIdentityPinner) Config() PinnerConfig {
	return p.cfg
}

// Discover maps one node to the identity read from it.
func (p *BlockIdentityPinner) Discover(node string, identity DeviceIdentity) (BlockNode, error) {
	return BlockNode{}, errNotImplemented
}

// Reidentify replaces the identity mapped to an existing node.
func (p *BlockIdentityPinner) Reidentify(node string, identity DeviceIdentity) (BlockNode, error) {
	return BlockNode{}, errNotImplemented
}

// Remove deletes one node mapping and recalculates conflicts.
func (p *BlockIdentityPinner) Remove(node string) error {
	return errNotImplemented
}

// Bind stores one mount configuration by stable identity.
func (p *BlockIdentityPinner) Bind(identity DeviceIdentity) (MountBinding, error) {
	return MountBinding{}, errNotImplemented
}

// AllowMount checks the current node identity against one binding.
func (p *BlockIdentityPinner) AllowMount(bindingID uint64, node string) error {
	return errNotImplemented
}

// Lookup returns one mapped node.
func (p *BlockIdentityPinner) Lookup(node string) (BlockNode, bool) {
	return BlockNode{}, false
}

// ConflictNodes returns the nodes currently marked as conflicted.
func (p *BlockIdentityPinner) ConflictNodes() []string {
	return nil
}

// Stats reports nodes, conflicts, bindings and rejected mount checks.
func (p *BlockIdentityPinner) Stats() PinnerStats {
	return PinnerStats{}
}

// Snapshot exports node mappings, identities, conflicts and bindings.
func (p *BlockIdentityPinner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole pinner state from a snapshot.
func (p *BlockIdentityPinner) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors returned by the tunnel endpoint admission module.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrEndpointExists   = errors.New("endpoint already registered")
	ErrEndpointUnknown  = errors.New("endpoint not registered")
	ErrEntryBudget      = errors.New("endpoint budget exhausted")
	ErrSourceNotAllowed = errors.New("source address not allowed")
	ErrSourceBudget     = errors.New("source address budget exhausted")
	ErrStaleGeneration  = errors.New("stale endpoint generation")
	ErrBadSnapshot      = errors.New("malformed endpoint snapshot")
)

// VxlanConfig carries the per virtual network and per entry bounds. A
// non-positive value means no bound.
type VxlanConfig struct {
	MaxEntriesPerVNI   int
	MaxSourcesPerEntry int
}

// VxlanEntry is one registered tunnel endpoint under one virtual network
// identifier.
type VxlanEntry struct {
	EndpointAddr string
	VNI          int
	Generation   int
	Sources      int
}

// VxlanPacket is one encapsulated packet offered for admission.
type VxlanPacket struct {
	EndpointAddr string
	VNI          int
	SourceAddr   string
	Generation   int
}

// VxlanDecision is the outcome recorded for one admitted packet.
type VxlanDecision struct {
	EndpointAddr string
	VNI          int
	SourceAddr   string
	Generation   int
	Admitted     bool
}

// VxlanStats reports the current endpoint admission occupancy.
type VxlanStats struct {
	Entries  int
	Sources  int
	Admitted int
	Dropped  int
	Revoked  int
}

// VxlanEndpointAdmission owns the endpoint admission table, the allowed
// source sets and the packet counters.
type VxlanEndpointAdmission struct {
	cfg VxlanConfig
	mu  sync.Mutex
}

// NewVxlanEndpointAdmission builds an empty admission table with the given
// bounds.
func NewVxlanEndpointAdmission(cfg VxlanConfig) *VxlanEndpointAdmission {
	return &VxlanEndpointAdmission{cfg: cfg}
}

// Config returns the bounds the admission table was built with.
func (v *VxlanEndpointAdmission) Config() VxlanConfig {
	return v.cfg
}

// RegisterEndpoint registers one endpoint under one virtual network
// identifier and returns the new entry.
func (v *VxlanEndpointAdmission) RegisterEndpoint(endpointAddr string, vni int) (VxlanEntry, error) {
	return VxlanEntry{}, errNotImplemented
}

// AllowSource adds one inner source address to an existing endpoint entry.
func (v *VxlanEndpointAdmission) AllowSource(endpointAddr string, vni int, sourceAddr string) error {
	return errNotImplemented
}

// RevokeEndpoint advances the entry generation and returns the new value.
func (v *VxlanEndpointAdmission) RevokeEndpoint(endpointAddr string, vni int) (int, error) {
	return 0, errNotImplemented
}

// RemoveEndpoint removes an entry and remembers its last generation.
func (v *VxlanEndpointAdmission) RemoveEndpoint(endpointAddr string, vni int) error {
	return errNotImplemented
}

// LookupEndpoint returns one registered entry.
func (v *VxlanEndpointAdmission) LookupEndpoint(endpointAddr string, vni int) (VxlanEntry, bool) {
	return VxlanEntry{}, false
}

// AdmitPacket checks one encapsulated packet against the admission table.
func (v *VxlanEndpointAdmission) AdmitPacket(pkt VxlanPacket) (VxlanDecision, error) {
	return VxlanDecision{}, errNotImplemented
}

// Stats reports entries, sources, admitted packets, dropped packets and
// revocations.
func (v *VxlanEndpointAdmission) Stats() VxlanStats {
	return VxlanStats{}
}

// Snapshot exports entries, source sets, generations and counters.
func (v *VxlanEndpointAdmission) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole admission table from a snapshot.
func (v *VxlanEndpointAdmission) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors reported while discovering devices, detecting conflicts and checking
// mount identity.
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

const (
	snapshotMagic   = "gsb/batch63-go-safety-sys-05/block-identity-pinner"
	snapshotVersion = 1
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

type snapshotNodeRecord struct {
	Node     string         `json:"node"`
	Identity DeviceIdentity `json:"identity"`
	DeviceID uint64         `json:"device_id"`
	Conflict bool           `json:"conflict"`
}

type snapshotDocument struct {
	Magic          string               `json:"magic"`
	Version        int                  `json:"version"`
	NextDeviceID   uint64               `json:"next_device_id"`
	NextBindingID  uint64               `json:"next_binding_id"`
	RejectedChecks int                  `json:"rejected_checks"`
	Nodes          []snapshotNodeRecord `json:"nodes"`
	ConflictNodes  []string             `json:"conflict_nodes"`
	Bindings       []MountBinding       `json:"bindings"`
}

type restoredPinnerState struct {
	nodes         map[string]*BlockNode
	identityIndex map[DeviceIdentity]map[string]struct{}
	conflicts     map[string]struct{}
	bindings      map[uint64]MountBinding
}

// BlockIdentityPinner owns node to identity mappings, conflict marking and
// mount identity checks.
type BlockIdentityPinner struct {
	cfg PinnerConfig
	mu  sync.Mutex

	nodes         map[string]*BlockNode
	identityIndex map[DeviceIdentity]map[string]struct{}
	conflicts     map[string]struct{}
	bindings      map[uint64]MountBinding

	nextDeviceID   uint64
	nextBindingID  uint64
	rejectedChecks int
}

// NewBlockIdentityPinner builds an empty pinner with the given bounds.
func NewBlockIdentityPinner(cfg PinnerConfig) *BlockIdentityPinner {
	return &BlockIdentityPinner{
		cfg:           cfg,
		nodes:         make(map[string]*BlockNode),
		identityIndex: make(map[DeviceIdentity]map[string]struct{}),
		conflicts:     make(map[string]struct{}),
		bindings:      make(map[uint64]MountBinding),
	}
}

// Config returns the bounds the pinner was built with.
func (p *BlockIdentityPinner) Config() PinnerConfig {
	return p.cfg
}

// Discover maps one node to the identity read from it.
func (p *BlockIdentityPinner) Discover(node string, identity DeviceIdentity) (BlockNode, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateNodeName(node); err != nil {
		return BlockNode{}, err
	}
	if err := validateDeviceIdentity(identity, p.cfg.MaxIdentityLength); err != nil {
		return BlockNode{}, err
	}

	if existing, ok := p.nodes[node]; ok {
		if existing.Identity == identity {
			return *existing, nil
		}
		return BlockNode{}, ErrIdentityChanged
	}

	if len(p.nodes) >= effectiveLimit(p.cfg.MaxNodes) {
		return BlockNode{}, ErrNodeLimit
	}

	candidateIdentities := p.identitySnapshotLocked()
	candidateIdentities[node] = identity
	candidateConflicts := conflictSetForIdentities(candidateIdentities)
	if len(candidateConflicts) > effectiveLimit(p.cfg.MaxConflicts) {
		return BlockNode{}, ErrConflictLimit
	}

	p.nextDeviceID++
	discovered := &BlockNode{
		Node:     node,
		Identity: identity,
		DeviceID: p.nextDeviceID,
	}
	p.nodes[node] = discovered
	p.addIdentityIndexLocked(identity, node)
	p.recalculateConflictsLocked()

	return *discovered, nil
}

// Reidentify replaces the identity mapped to an existing node.
func (p *BlockIdentityPinner) Reidentify(node string, identity DeviceIdentity) (BlockNode, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateDeviceIdentity(identity, p.cfg.MaxIdentityLength); err != nil {
		return BlockNode{}, err
	}

	current, ok := p.nodes[node]
	if !ok {
		return BlockNode{}, ErrNodeNotFound
	}
	if current.Identity == identity {
		return *current, nil
	}

	candidateIdentities := p.identitySnapshotLocked()
	candidateIdentities[node] = identity
	candidateConflicts := conflictSetForIdentities(candidateIdentities)
	if len(candidateConflicts) > effectiveLimit(p.cfg.MaxConflicts) {
		return BlockNode{}, ErrConflictLimit
	}

	previousIdentity := current.Identity
	p.removeIdentityIndexLocked(previousIdentity, node)
	current.Identity = identity
	p.addIdentityIndexLocked(identity, node)
	p.recalculateConflictsLocked()

	return *current, nil
}

// Remove deletes one node mapping and recalculates conflicts.
func (p *BlockIdentityPinner) Remove(node string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	current, ok := p.nodes[node]
	if !ok {
		return ErrNodeNotFound
	}

	delete(p.nodes, node)
	p.removeIdentityIndexLocked(current.Identity, node)
	p.recalculateConflictsLocked()
	return nil
}

// Bind stores one mount configuration by stable identity.
func (p *BlockIdentityPinner) Bind(identity DeviceIdentity) (MountBinding, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateDeviceIdentity(identity, p.cfg.MaxIdentityLength); err != nil {
		return MountBinding{}, err
	}
	if p.identityIsConflictedLocked(identity) {
		return MountBinding{}, ErrIdentityConflict
	}
	if len(p.bindings) >= effectiveLimit(p.cfg.MaxBindings) {
		return MountBinding{}, ErrBindingLimit
	}

	p.nextBindingID++
	binding := MountBinding{
		ID:       p.nextBindingID,
		Identity: identity,
	}
	p.bindings[binding.ID] = binding
	return binding, nil
}

// AllowMount checks the current node identity against one binding.
func (p *BlockIdentityPinner) AllowMount(bindingID uint64, node string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	binding, ok := p.bindings[bindingID]
	if !ok {
		p.rejectedChecks++
		return ErrBindingNotFound
	}

	current, ok := p.nodes[node]
	if !ok {
		p.rejectedChecks++
		return ErrNodeUnknown
	}

	if current.Conflict {
		p.rejectedChecks++
		return ErrIdentityConflict
	}
	if current.Identity != binding.Identity {
		p.rejectedChecks++
		return ErrIdentityMismatch
	}

	return nil
}

// Lookup returns one mapped node.
func (p *BlockIdentityPinner) Lookup(node string) (BlockNode, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	current, ok := p.nodes[node]
	if !ok {
		return BlockNode{}, false
	}
	return *current, true
}

// ConflictNodes returns the nodes currently marked as conflicted.
func (p *BlockIdentityPinner) ConflictNodes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.sortedConflictNodesLocked()
}

// Stats reports nodes, conflicts, bindings and rejected mount checks.
func (p *BlockIdentityPinner) Stats() PinnerStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	return PinnerStats{
		Nodes:     len(p.nodes),
		Conflicts: len(p.conflicts),
		Bindings:  len(p.bindings),
		Rejected:  p.rejectedChecks,
	}
}

// Snapshot exports node mappings, identities, conflicts and bindings.
func (p *BlockIdentityPinner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	document := snapshotDocument{
		Magic:          snapshotMagic,
		Version:        snapshotVersion,
		NextDeviceID:   p.nextDeviceID,
		NextBindingID:  p.nextBindingID,
		RejectedChecks: p.rejectedChecks,
		ConflictNodes:  p.sortedConflictNodesLocked(),
		Nodes:          make([]snapshotNodeRecord, 0, len(p.nodes)),
		Bindings:       make([]MountBinding, 0, len(p.bindings)),
	}

	for nodeName, current := range p.nodes {
		document.Nodes = append(document.Nodes, snapshotNodeRecord{
			Node:     nodeName,
			Identity: current.Identity,
			DeviceID: current.DeviceID,
			Conflict: current.Conflict,
		})
	}
	sort.Slice(document.Nodes, func(i, j int) bool {
		return document.Nodes[i].Node < document.Nodes[j].Node
	})

	for _, binding := range p.bindings {
		document.Bindings = append(document.Bindings, binding)
	}
	sort.Slice(document.Bindings, func(i, j int) bool {
		return document.Bindings[i].ID < document.Bindings[j].ID
	})

	data, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("encode block identity snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole pinner state from a snapshot.
func (p *BlockIdentityPinner) Restore(data []byte) error {
	document, err := decodeSnapshotDocument(data)
	if err != nil {
		return err
	}
	state, err := buildRestoredState(document, p.cfg.MaxIdentityLength)
	if err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.nodes = state.nodes
	p.identityIndex = state.identityIndex
	p.conflicts = state.conflicts
	p.bindings = state.bindings
	p.nextDeviceID = document.NextDeviceID
	p.nextBindingID = document.NextBindingID
	p.rejectedChecks = document.RejectedChecks
	return nil
}

func validateNodeName(node string) error {
	if strings.TrimSpace(node) == "" {
		return ErrInvalidRequest
	}
	return nil
}

func validateDeviceIdentity(identity DeviceIdentity, maxIdentityLength int) error {
	if identity.Serial == "" && identity.WWN == "" {
		return ErrIdentityIncomplete
	}
	if identity.SizeBytes <= 0 {
		return ErrInvalidRequest
	}
	if maxIdentityLength < 0 {
		maxIdentityLength = 0
	}
	if len(identity.Serial) > maxIdentityLength || len(identity.WWN) > maxIdentityLength {
		return ErrIdentityTooLong
	}
	return nil
}

func effectiveLimit(limit int) int {
	if limit < 0 {
		return 0
	}
	return limit
}

func (p *BlockIdentityPinner) identitySnapshotLocked() map[string]DeviceIdentity {
	identities := make(map[string]DeviceIdentity, len(p.nodes)+1)
	for nodeName, current := range p.nodes {
		identities[nodeName] = current.Identity
	}
	return identities
}

func conflictSetForIdentities(identities map[string]DeviceIdentity) map[string]struct{} {
	groups := make(map[DeviceIdentity][]string)
	for nodeName, identity := range identities {
		groups[identity] = append(groups[identity], nodeName)
	}

	conflicts := make(map[string]struct{})
	for _, nodeNames := range groups {
		if len(nodeNames) < 2 {
			continue
		}
		for _, nodeName := range nodeNames {
			conflicts[nodeName] = struct{}{}
		}
	}
	return conflicts
}

func (p *BlockIdentityPinner) addIdentityIndexLocked(identity DeviceIdentity, node string) {
	nodeSet := p.identityIndex[identity]
	if nodeSet == nil {
		nodeSet = make(map[string]struct{})
		p.identityIndex[identity] = nodeSet
	}
	nodeSet[node] = struct{}{}
}

func (p *BlockIdentityPinner) removeIdentityIndexLocked(identity DeviceIdentity, node string) {
	nodeSet := p.identityIndex[identity]
	if nodeSet == nil {
		return
	}
	delete(nodeSet, node)
	if len(nodeSet) == 0 {
		delete(p.identityIndex, identity)
	}
}

func (p *BlockIdentityPinner) identityIsConflictedLocked(identity DeviceIdentity) bool {
	nodeSet := p.identityIndex[identity]
	return len(nodeSet) >= 2
}

func (p *BlockIdentityPinner) recalculateConflictsLocked() {
	p.conflicts = conflictSetForIdentities(p.identitySnapshotLocked())
	for nodeName, current := range p.nodes {
		_, current.Conflict = p.conflicts[nodeName]
	}
}

func (p *BlockIdentityPinner) sortedConflictNodesLocked() []string {
	conflictNodes := make([]string, 0, len(p.conflicts))
	for nodeName := range p.conflicts {
		conflictNodes = append(conflictNodes, nodeName)
	}
	sort.Strings(conflictNodes)
	return conflictNodes
}

func decodeSnapshotDocument(data []byte) (snapshotDocument, error) {
	var document snapshotDocument
	if len(bytes.TrimSpace(data)) == 0 {
		return document, ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return document, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if document.Magic != snapshotMagic || document.Version != snapshotVersion {
		return document, ErrBadSnapshot
	}
	return document, nil
}

func buildRestoredState(document snapshotDocument, maxIdentityLength int) (restoredPinnerState, error) {
	state := restoredPinnerState{
		nodes:         make(map[string]*BlockNode, len(document.Nodes)),
		identityIndex: make(map[DeviceIdentity]map[string]struct{}),
		conflicts:     make(map[string]struct{}),
		bindings:      make(map[uint64]MountBinding, len(document.Bindings)),
	}

	seenNodes := make(map[string]struct{}, len(document.Nodes))
	seenDeviceIDs := make(map[uint64]struct{}, len(document.Nodes))
	var maxDeviceID uint64

	for _, record := range document.Nodes {
		if strings.TrimSpace(record.Node) == "" {
			return state, ErrBadSnapshot
		}
		if _, exists := seenNodes[record.Node]; exists {
			return state, ErrBadSnapshot
		}
		if record.DeviceID == 0 {
			return state, ErrBadSnapshot
		}
		if _, exists := seenDeviceIDs[record.DeviceID]; exists {
			return state, ErrBadSnapshot
		}
		if err := validateDeviceIdentity(record.Identity, maxIdentityLength); err != nil {
			return state, ErrBadSnapshot
		}

		node := &BlockNode{
			Node:     record.Node,
			Identity: record.Identity,
			DeviceID: record.DeviceID,
		}
		state.nodes[record.Node] = node
		seenNodes[record.Node] = struct{}{}
		seenDeviceIDs[record.DeviceID] = struct{}{}
		if record.DeviceID > maxDeviceID {
			maxDeviceID = record.DeviceID
		}

		nodeSet := state.identityIndex[record.Identity]
		if nodeSet == nil {
			nodeSet = make(map[string]struct{})
			state.identityIndex[record.Identity] = nodeSet
		}
		nodeSet[record.Node] = struct{}{}
	}

	seenBindingIDs := make(map[uint64]struct{}, len(document.Bindings))
	var maxBindingID uint64
	for _, binding := range document.Bindings {
		if binding.ID == 0 {
			return state, ErrBadSnapshot
		}
		if _, exists := seenBindingIDs[binding.ID]; exists {
			return state, ErrBadSnapshot
		}
		if err := validateDeviceIdentity(binding.Identity, maxIdentityLength); err != nil {
			return state, ErrBadSnapshot
		}
		state.bindings[binding.ID] = binding
		seenBindingIDs[binding.ID] = struct{}{}
		if binding.ID > maxBindingID {
			maxBindingID = binding.ID
		}
	}

	derivedConflicts := conflictSetForIdentities(identityMapFromNodes(state.nodes))
	listedConflicts := make(map[string]struct{}, len(document.ConflictNodes))
	for _, nodeName := range document.ConflictNodes {
		if strings.TrimSpace(nodeName) == "" {
			return state, ErrBadSnapshot
		}
		listedConflicts[nodeName] = struct{}{}
	}
	if len(listedConflicts) != len(derivedConflicts) {
		return state, ErrBadSnapshot
	}
	for nodeName := range derivedConflicts {
		if _, exists := listedConflicts[nodeName]; !exists {
			return state, ErrBadSnapshot
		}
	}

	for nodeName, current := range state.nodes {
		_, current.Conflict = derivedConflicts[nodeName]
	}
	state.conflicts = derivedConflicts

	if document.NextDeviceID < maxDeviceID || document.NextBindingID < maxBindingID {
		return state, ErrBadSnapshot
	}
	if document.RejectedChecks < 0 {
		return state, ErrBadSnapshot
	}

	return state, nil
}

func identityMapFromNodes(nodes map[string]*BlockNode) map[string]DeviceIdentity {
	identities := make(map[string]DeviceIdentity, len(nodes))
	for nodeName, current := range nodes {
		identities[nodeName] = current.Identity
	}
	return identities
}

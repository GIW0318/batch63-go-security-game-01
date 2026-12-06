package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors reported while registering resource metadata snapshots and while
// checking token issuers and scopes against them.
var (
	ErrInvalidMetadata  = errors.New("invalid resource metadata")
	ErrStaleSnapshot    = errors.New("stale resource metadata snapshot")
	ErrResourceUnknown  = errors.New("resource not registered")
	ErrResourceBudget   = errors.New("resource budget exhausted")
	ErrIssuerNotAllowed = errors.New("issuer not allowed for the resource")
	ErrScopeNotGranted  = errors.New("scope not declared by the resource")
	ErrBadSnapshot      = errors.New("malformed resource metadata snapshot")
)

// SnapshotConfig carries the bound on registered resources. A non-positive
// value means no bound.
type SnapshotConfig struct {
	MaxResources int
}

// ResourceMetadata is one verified metadata document of one protected
// resource.
type ResourceMetadata struct {
	ResourceID           string
	AuthorizationServers []string
	Scopes               []string
	Version              int
}

// TokenClaims carries the claims the caller wants checked against one resource
// snapshot.
type TokenClaims struct {
	Issuer string
	Scopes []string
}

// AuthorizationDecision is the result of one token check.
type AuthorizationDecision struct {
	ResourceID string
	Issuer     string
	Granted    []string
	Accepted   bool
}

// SnapshotStats reports registered resources, accepted snapshots, stale
// rejections, accepted checks and denied checks.
type SnapshotStats struct {
	Resources      int
	Snapshots      int
	StaleRejected  int
	Authorizations int
	Denials        int
}

// ResourceMetadataSnapshot indexes the current metadata snapshot of every
// protected resource by resource identifier.
type ResourceMetadataSnapshot struct {
	cfg SnapshotConfig
	mu  sync.Mutex

	resources      map[string]*resourceRecord
	snapshots      int
	staleRejected  int
	authorizations int
	denials        int
}

type resourceRecord struct {
	metadata      ResourceMetadata
	issuerSet     map[string]struct{}
	declaredScope map[string]struct{}
}

const snapshotFormat = "gsb/batch63-go-safety-auth-19/resource-metadata-snapshot/v1"

type snapshotResource struct {
	ResourceID           string   `json:"resource_id"`
	AuthorizationServers []string `json:"authorization_servers"`
	Scopes               []string `json:"scopes"`
	Version              int      `json:"version"`
}

type snapshotDocument struct {
	Format         string             `json:"format"`
	Resources      []snapshotResource `json:"resources"`
	Snapshots      int                `json:"snapshots"`
	StaleRejected  int                `json:"stale_rejected"`
	Authorizations int                `json:"authorizations"`
	Denials        int                `json:"denials"`
}

// NewResourceMetadataSnapshot builds an empty registry with the given bound.
func NewResourceMetadataSnapshot(cfg SnapshotConfig) *ResourceMetadataSnapshot {
	return &ResourceMetadataSnapshot{cfg: cfg}
}

// Config returns the bound the registry was built with.
func (s *ResourceMetadataSnapshot) Config() SnapshotConfig {
	return s.cfg
}

// RegisterSnapshot validates one metadata document and stores it when its
// version is newer than the stored one.
func (s *ResourceMetadataSnapshot) RegisterSnapshot(meta ResourceMetadata) error {
	if err := validateResourceMetadata(meta); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.resources == nil {
		s.resources = make(map[string]*resourceRecord)
	}
	if stored, ok := s.resources[meta.ResourceID]; ok {
		if meta.Version <= stored.metadata.Version {
			s.staleRejected++
			return ErrStaleSnapshot
		}
		s.resources[meta.ResourceID] = newResourceRecord(meta)
		s.snapshots++
		return nil
	}
	if s.cfg.MaxResources > 0 && len(s.resources) >= s.cfg.MaxResources {
		return ErrResourceBudget
	}
	s.resources[meta.ResourceID] = newResourceRecord(meta)
	s.snapshots++
	return nil
}

// ResourceMetadata returns the stored snapshot of one resource.
func (s *ResourceMetadataSnapshot) ResourceMetadata(resourceID string) (ResourceMetadata, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.resources[resourceID]
	if !ok {
		return ResourceMetadata{}, false
	}
	return cloneMetadata(record.metadata), true
}

// Issuers returns the sorted authorization server set of one resource.
func (s *ResourceMetadataSnapshot) Issuers(resourceID string) ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.resources[resourceID]
	if !ok {
		return nil, false
	}
	return sortedCopy(record.metadata.AuthorizationServers), true
}

// DeclaredScopes returns the sorted scope set of one resource.
func (s *ResourceMetadataSnapshot) DeclaredScopes(resourceID string) ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.resources[resourceID]
	if !ok {
		return nil, false
	}
	return sortedCopy(record.metadata.Scopes), true
}

// Authorize checks one token against the current snapshot of one resource.
func (s *ResourceMetadataSnapshot) Authorize(resourceID string, token TokenClaims) (AuthorizationDecision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	decision := AuthorizationDecision{
		ResourceID: resourceID,
		Issuer:     token.Issuer,
		Granted:    []string{},
	}
	record, ok := s.resources[resourceID]
	if !ok {
		s.denials++
		return decision, ErrResourceUnknown
	}
	if _, ok := record.issuerSet[token.Issuer]; !ok {
		s.denials++
		return decision, ErrIssuerNotAllowed
	}
	for _, scope := range token.Scopes {
		if _, ok := record.declaredScope[scope]; !ok {
			s.denials++
			return decision, ErrScopeNotGranted
		}
	}

	grantedSet := make(map[string]struct{}, len(token.Scopes))
	for _, scope := range token.Scopes {
		grantedSet[scope] = struct{}{}
	}
	granted := make([]string, 0, len(grantedSet))
	for scope := range grantedSet {
		granted = append(granted, scope)
	}
	sort.Strings(granted)

	decision.Accepted = true
	decision.Granted = granted
	s.authorizations++
	return decision, nil
}

// RevokeResource removes the snapshot of one resource.
func (s *ResourceMetadataSnapshot) RevokeResource(resourceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.resources[resourceID]; !ok {
		return ErrResourceUnknown
	}
	delete(s.resources, resourceID)
	return nil
}

// Resources returns the sorted registered resource identifiers.
func (s *ResourceMetadataSnapshot) Resources() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	resourceIDs := make([]string, 0, len(s.resources))
	for resourceID := range s.resources {
		resourceIDs = append(resourceIDs, resourceID)
	}
	sort.Strings(resourceIDs)
	return resourceIDs
}

// Stats reports the registry counters.
func (s *ResourceMetadataSnapshot) Stats() SnapshotStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	return SnapshotStats{
		Resources:      len(s.resources),
		Snapshots:      s.snapshots,
		StaleRejected:  s.staleRejected,
		Authorizations: s.authorizations,
		Denials:        s.denials,
	}
}

// Snapshot exports every registered resource snapshot.
func (s *ResourceMetadataSnapshot) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	resourceIDs := make([]string, 0, len(s.resources))
	for resourceID := range s.resources {
		resourceIDs = append(resourceIDs, resourceID)
	}
	sort.Strings(resourceIDs)

	document := snapshotDocument{
		Format:         snapshotFormat,
		Resources:      make([]snapshotResource, 0, len(resourceIDs)),
		Snapshots:      s.snapshots,
		StaleRejected:  s.staleRejected,
		Authorizations: s.authorizations,
		Denials:        s.denials,
	}
	for _, resourceID := range resourceIDs {
		record := s.resources[resourceID]
		document.Resources = append(document.Resources, snapshotResource{
			ResourceID:           resourceID,
			AuthorizationServers: cloneStrings(record.metadata.AuthorizationServers),
			Scopes:               cloneStrings(record.metadata.Scopes),
			Version:              record.metadata.Version,
		})
	}
	return json.Marshal(document)
}

// Restore replaces the whole registry state from a snapshot.
func (s *ResourceMetadataSnapshot) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var document snapshotDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return ErrBadSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if document.Format != snapshotFormat || document.Resources == nil ||
		document.Snapshots < 0 || document.StaleRejected < 0 ||
		document.Authorizations < 0 || document.Denials < 0 {
		return ErrBadSnapshot
	}

	restored := make(map[string]*resourceRecord, len(document.Resources))
	for _, resource := range document.Resources {
		metadata := ResourceMetadata{
			ResourceID:           resource.ResourceID,
			AuthorizationServers: resource.AuthorizationServers,
			Scopes:               resource.Scopes,
			Version:              resource.Version,
		}
		if err := validateResourceMetadata(metadata); err != nil {
			return ErrBadSnapshot
		}
		if _, exists := restored[metadata.ResourceID]; exists {
			return ErrBadSnapshot
		}
		restored[metadata.ResourceID] = newResourceRecord(metadata)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.resources = restored
	s.snapshots = document.Snapshots
	s.staleRejected = document.StaleRejected
	s.authorizations = document.Authorizations
	s.denials = document.Denials
	return nil
}

func validateResourceMetadata(meta ResourceMetadata) error {
	if meta.ResourceID == "" || meta.Version <= 0 {
		return ErrInvalidMetadata
	}
	issuers := make(map[string]struct{}, len(meta.AuthorizationServers))
	for _, issuer := range meta.AuthorizationServers {
		if issuer == "" {
			return ErrInvalidMetadata
		}
		if _, exists := issuers[issuer]; exists {
			return ErrInvalidMetadata
		}
		issuers[issuer] = struct{}{}
	}
	scopes := make(map[string]struct{}, len(meta.Scopes))
	for _, scope := range meta.Scopes {
		if scope == "" {
			return ErrInvalidMetadata
		}
		if _, exists := scopes[scope]; exists {
			return ErrInvalidMetadata
		}
		scopes[scope] = struct{}{}
	}
	return nil
}

func newResourceRecord(meta ResourceMetadata) *resourceRecord {
	issuerSet := make(map[string]struct{}, len(meta.AuthorizationServers))
	for _, issuer := range meta.AuthorizationServers {
		issuerSet[issuer] = struct{}{}
	}
	declaredScope := make(map[string]struct{}, len(meta.Scopes))
	for _, scope := range meta.Scopes {
		declaredScope[scope] = struct{}{}
	}
	return &resourceRecord{
		metadata:      cloneMetadata(meta),
		issuerSet:     issuerSet,
		declaredScope: declaredScope,
	}
}

func cloneMetadata(meta ResourceMetadata) ResourceMetadata {
	return ResourceMetadata{
		ResourceID:           meta.ResourceID,
		AuthorizationServers: cloneStrings(meta.AuthorizationServers),
		Scopes:               cloneStrings(meta.Scopes),
		Version:              meta.Version,
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	copied := make([]string, len(values))
	copy(copied, values)
	return copied
}

func sortedCopy(values []string) []string {
	copied := cloneStrings(values)
	if copied == nil {
		copied = []string{}
	}
	sort.Strings(copied)
	return copied
}

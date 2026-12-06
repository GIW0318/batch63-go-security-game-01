package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return errNotImplemented
}

// ResourceMetadata returns the stored snapshot of one resource.
func (s *ResourceMetadataSnapshot) ResourceMetadata(resourceID string) (ResourceMetadata, bool) {
	return ResourceMetadata{}, false
}

// Issuers returns the sorted authorization server set of one resource.
func (s *ResourceMetadataSnapshot) Issuers(resourceID string) ([]string, bool) {
	return nil, false
}

// DeclaredScopes returns the sorted scope set of one resource.
func (s *ResourceMetadataSnapshot) DeclaredScopes(resourceID string) ([]string, bool) {
	return nil, false
}

// Authorize checks one token against the current snapshot of one resource.
func (s *ResourceMetadataSnapshot) Authorize(resourceID string, token TokenClaims) (AuthorizationDecision, error) {
	return AuthorizationDecision{}, errNotImplemented
}

// RevokeResource removes the snapshot of one resource.
func (s *ResourceMetadataSnapshot) RevokeResource(resourceID string) error {
	return errNotImplemented
}

// Resources returns the sorted registered resource identifiers.
func (s *ResourceMetadataSnapshot) Resources() []string {
	return nil
}

// Stats reports the registry counters.
func (s *ResourceMetadataSnapshot) Stats() SnapshotStats {
	return SnapshotStats{}
}

// Snapshot exports every registered resource snapshot.
func (s *ResourceMetadataSnapshot) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (s *ResourceMetadataSnapshot) Restore(data []byte) error {
	return errNotImplemented
}

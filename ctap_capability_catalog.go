package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

// Errors reported while cataloguing authenticator capabilities and while
// resolving an algorithm and extension combination.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrAlreadyRegistered    = errors.New("authenticator already registered")
	ErrNotRegistered        = errors.New("authenticator not registered")
	ErrAlgorithmUnavailable = errors.New("no preferred algorithm available")
	ErrExtensionUnsupported = errors.New("required extension unsupported")
	ErrMessageTooLong       = errors.New("message length exceeds limit")
	ErrGenerationMismatch   = errors.New("catalog generation mismatch")
	ErrBadSnapshot          = errors.New("malformed catalog snapshot")
)

// CapabilityConfig carries the global message bound applied on top of each
// authenticator's self-reported bound. A non-positive value means no global
// bound.
type CapabilityConfig struct {
	GlobalMaxMessage int
}

// AuthenticatorCapabilities is one authenticator's self-reported catalog.
// Algorithms may repeat when one algorithm has several encodings; order is
// significant.
type AuthenticatorCapabilities struct {
	Version        string   `json:"version"`
	Algorithms     []int    `json:"algorithms"`
	Extensions     []string `json:"extensions"`
	MaxMessageSize int      `json:"max_message_size"`
}

// SelectionRequest is the server-side preference used to pick a combination.
type SelectionRequest struct {
	PreferredAlgorithms []int
	RequiredExtensions  []string
	MessageLength       int
}

// Selection is the resolved combination bound to one catalog generation.
type Selection struct {
	AuthenticatorID string
	Algorithm       int
	AlgorithmIndex  int
	Extensions      []string
	Generation      int
	MaxMessageSize  int
}

// CatalogStats reports catalog occupancy.
type CatalogStats struct {
	Authenticators   int
	AlgorithmEntries int
	ExtensionEntries int
	MaxGeneration    int
}

// CtapCapabilityCatalog keeps one generation-stamped capability catalog per
// authenticator.
type CtapCapabilityCatalog struct {
	cfg     CapabilityConfig
	mu      sync.RWMutex
	entries map[string]catalogEntry
}

type catalogEntry struct {
	generation   int
	capabilities AuthenticatorCapabilities
}

const (
	snapshotFormat  = "ctap-capability-catalog"
	snapshotVersion = 1
)

type catalogSnapshot struct {
	Format           string                  `json:"format"`
	Version          int                     `json:"version"`
	GlobalMaxMessage int                     `json:"global_max_message"`
	Authenticators   []snapshotAuthenticator `json:"authenticators"`
}

type snapshotAuthenticator struct {
	ID           string                    `json:"id"`
	Generation   int                       `json:"generation"`
	Capabilities AuthenticatorCapabilities `json:"capabilities"`
}

// NewCtapCapabilityCatalog builds an empty catalog with the given global bound.
func NewCtapCapabilityCatalog(cfg CapabilityConfig) *CtapCapabilityCatalog {
	return &CtapCapabilityCatalog{
		cfg:     cfg,
		entries: make(map[string]catalogEntry),
	}
}

// Config returns the global bound the catalog was built with.
func (c *CtapCapabilityCatalog) Config() CapabilityConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg
}

// Register records the first catalog of one authenticator and returns its
// generation.
func (c *CtapCapabilityCatalog) Register(authenticatorID string, caps AuthenticatorCapabilities) (int, error) {
	id := canonicalAuthenticatorID(authenticatorID)
	if id == "" {
		return 0, ErrInvalidRequest
	}
	if err := validateCapabilities(caps); err != nil {
		return 0, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[id]; ok {
		return 0, ErrAlreadyRegistered
	}
	if c.entries == nil {
		c.entries = make(map[string]catalogEntry)
	}
	c.entries[id] = catalogEntry{
		generation:   1,
		capabilities: cloneCapabilities(caps),
	}
	return 1, nil
}

// Rotate replaces the catalog of one authenticator and advances its
// generation.
func (c *CtapCapabilityCatalog) Rotate(authenticatorID string, caps AuthenticatorCapabilities) (int, error) {
	id := canonicalAuthenticatorID(authenticatorID)
	if id == "" {
		return 0, ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[id]
	if !ok {
		return 0, ErrNotRegistered
	}
	if err := validateCapabilities(caps); err != nil {
		return 0, err
	}

	entry.generation++
	entry.capabilities = cloneCapabilities(caps)
	c.entries[id] = entry
	return entry.generation, nil
}

// Generation returns the current catalog generation of one authenticator.
func (c *CtapCapabilityCatalog) Generation(authenticatorID string) (int, error) {
	id := canonicalAuthenticatorID(authenticatorID)
	if id == "" {
		return 0, ErrInvalidRequest
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.entries[id]
	if !ok {
		return 0, ErrNotRegistered
	}
	return entry.generation, nil
}

// Capabilities returns the self-reported catalog of one authenticator.
func (c *CtapCapabilityCatalog) Capabilities(authenticatorID string) (AuthenticatorCapabilities, error) {
	id := canonicalAuthenticatorID(authenticatorID)
	if id == "" {
		return AuthenticatorCapabilities{}, ErrInvalidRequest
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.entries[id]
	if !ok {
		return AuthenticatorCapabilities{}, ErrNotRegistered
	}
	return cloneCapabilities(entry.capabilities), nil
}

// AdvertisesVersion reports whether the catalog advertises one version string.
func (c *CtapCapabilityCatalog) AdvertisesVersion(authenticatorID, version string) (bool, error) {
	id := canonicalAuthenticatorID(authenticatorID)
	if id == "" {
		return false, ErrInvalidRequest
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.entries[id]
	if !ok {
		return false, ErrNotRegistered
	}
	return entry.capabilities.Version == version, nil
}

// Select resolves the first preferred algorithm advertised by the catalog and
// checks the required extensions and the message bound.
func (c *CtapCapabilityCatalog) Select(authenticatorID string, req SelectionRequest) (Selection, error) {
	id := canonicalAuthenticatorID(authenticatorID)
	if id == "" {
		return Selection{}, ErrInvalidRequest
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.entries[id]
	if !ok {
		return Selection{}, ErrNotRegistered
	}
	if len(req.PreferredAlgorithms) == 0 || req.MessageLength <= 0 {
		return Selection{}, ErrInvalidRequest
	}

	firstIndex := make(map[int]int, len(entry.capabilities.Algorithms))
	for index, algorithm := range entry.capabilities.Algorithms {
		if _, seen := firstIndex[algorithm]; !seen {
			firstIndex[algorithm] = index
		}
	}

	algorithm := 0
	algorithmIndex := 0
	available := false
	for _, preferred := range req.PreferredAlgorithms {
		if index, ok := firstIndex[preferred]; ok {
			algorithm = preferred
			algorithmIndex = index
			available = true
			break
		}
	}
	if !available {
		return Selection{}, ErrAlgorithmUnavailable
	}

	advertisedExtensions := make(map[string]struct{}, len(entry.capabilities.Extensions))
	for _, extension := range entry.capabilities.Extensions {
		advertisedExtensions[extension] = struct{}{}
	}
	for _, required := range req.RequiredExtensions {
		if _, ok := advertisedExtensions[required]; !ok {
			return Selection{}, ErrExtensionUnsupported
		}
	}

	maxMessageSize := effectiveMaxMessageSize(entry.capabilities.MaxMessageSize, c.cfg.GlobalMaxMessage)
	if req.MessageLength > maxMessageSize {
		return Selection{}, ErrMessageTooLong
	}

	return Selection{
		AuthenticatorID: id,
		Algorithm:       algorithm,
		AlgorithmIndex:  algorithmIndex,
		Extensions:      cloneStrings(req.RequiredExtensions),
		Generation:      entry.generation,
		MaxMessageSize:  maxMessageSize,
	}, nil
}

// Validate checks that a selection still belongs to the current generation.
func (c *CtapCapabilityCatalog) Validate(selection Selection) error {
	id := canonicalAuthenticatorID(selection.AuthenticatorID)
	if id == "" || selection.Generation <= 0 {
		return ErrInvalidRequest
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.entries[id]
	if !ok {
		return ErrNotRegistered
	}
	if selection.Generation != entry.generation {
		return ErrGenerationMismatch
	}
	return nil
}

// MaxMessageSize returns the effective message bound of one authenticator.
func (c *CtapCapabilityCatalog) MaxMessageSize(authenticatorID string) (int, error) {
	id := canonicalAuthenticatorID(authenticatorID)
	if id == "" {
		return 0, ErrInvalidRequest
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.entries[id]
	if !ok {
		return 0, ErrNotRegistered
	}
	return effectiveMaxMessageSize(entry.capabilities.MaxMessageSize, c.cfg.GlobalMaxMessage), nil
}

// Stats reports authenticators, algorithm entries, extension entries and the
// highest generation.
func (c *CtapCapabilityCatalog) Stats() CatalogStats {
	c.mu.RLock()
	defer c.mu.RUnlock()

	stats := CatalogStats{Authenticators: len(c.entries)}
	for _, entry := range c.entries {
		stats.AlgorithmEntries += len(entry.capabilities.Algorithms)
		stats.ExtensionEntries += len(entry.capabilities.Extensions)
		if entry.generation > stats.MaxGeneration {
			stats.MaxGeneration = entry.generation
		}
	}
	return stats
}

// Snapshot exports catalogs, generations and the global bound.
func (c *CtapCapabilityCatalog) Snapshot() ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	ids := make([]string, 0, len(c.entries))
	for id := range c.entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	snapshot := catalogSnapshot{
		Format:           snapshotFormat,
		Version:          snapshotVersion,
		GlobalMaxMessage: c.cfg.GlobalMaxMessage,
		Authenticators:   make([]snapshotAuthenticator, 0, len(ids)),
	}
	for _, id := range ids {
		entry := c.entries[id]
		snapshot.Authenticators = append(snapshot.Authenticators, snapshotAuthenticator{
			ID:           id,
			Generation:   entry.generation,
			Capabilities: cloneCapabilities(entry.capabilities),
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole catalog from a snapshot.
func (c *CtapCapabilityCatalog) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot catalogSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	entries := make(map[string]catalogEntry, len(snapshot.Authenticators))
	for _, authenticator := range snapshot.Authenticators {
		id := canonicalAuthenticatorID(authenticator.ID)
		if id == "" || authenticator.Generation <= 0 {
			return ErrBadSnapshot
		}
		if err := validateCapabilities(authenticator.Capabilities); err != nil {
			return ErrBadSnapshot
		}
		if _, duplicate := entries[id]; duplicate {
			return ErrBadSnapshot
		}
		entries[id] = catalogEntry{
			generation:   authenticator.Generation,
			capabilities: cloneCapabilities(authenticator.Capabilities),
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = CapabilityConfig{GlobalMaxMessage: snapshot.GlobalMaxMessage}
	c.entries = entries
	return nil
}

func canonicalAuthenticatorID(id string) string {
	return strings.TrimSpace(id)
}

func validateCapabilities(caps AuthenticatorCapabilities) error {
	if strings.TrimSpace(caps.Version) == "" || len(caps.Algorithms) == 0 || caps.MaxMessageSize <= 0 {
		return ErrInvalidRequest
	}
	return nil
}

func effectiveMaxMessageSize(authenticatorMax, globalMax int) int {
	if globalMax > 0 && globalMax < authenticatorMax {
		return globalMax
	}
	return authenticatorMax
}

func cloneCapabilities(caps AuthenticatorCapabilities) AuthenticatorCapabilities {
	return AuthenticatorCapabilities{
		Version:        caps.Version,
		Algorithms:     cloneInts(caps.Algorithms),
		Extensions:     cloneStrings(caps.Extensions),
		MaxMessageSize: caps.MaxMessageSize,
	}
}

func cloneInts(values []int) []int {
	if values == nil {
		return nil
	}
	cloned := make([]int, len(values))
	copy(cloned, values)
	return cloned
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	cfg CapabilityConfig
	mu  sync.Mutex
}

// NewCtapCapabilityCatalog builds an empty catalog with the given global bound.
func NewCtapCapabilityCatalog(cfg CapabilityConfig) *CtapCapabilityCatalog {
	return &CtapCapabilityCatalog{cfg: cfg}
}

// Config returns the global bound the catalog was built with.
func (c *CtapCapabilityCatalog) Config() CapabilityConfig {
	return c.cfg
}

// Register records the first catalog of one authenticator and returns its
// generation.
func (c *CtapCapabilityCatalog) Register(authenticatorID string, caps AuthenticatorCapabilities) (int, error) {
	return 0, errNotImplemented
}

// Rotate replaces the catalog of one authenticator and advances its
// generation.
func (c *CtapCapabilityCatalog) Rotate(authenticatorID string, caps AuthenticatorCapabilities) (int, error) {
	return 0, errNotImplemented
}

// Generation returns the current catalog generation of one authenticator.
func (c *CtapCapabilityCatalog) Generation(authenticatorID string) (int, error) {
	return 0, errNotImplemented
}

// Capabilities returns the self-reported catalog of one authenticator.
func (c *CtapCapabilityCatalog) Capabilities(authenticatorID string) (AuthenticatorCapabilities, error) {
	return AuthenticatorCapabilities{}, errNotImplemented
}

// AdvertisesVersion reports whether the catalog advertises one version string.
func (c *CtapCapabilityCatalog) AdvertisesVersion(authenticatorID, version string) (bool, error) {
	return false, errNotImplemented
}

// Select resolves the first preferred algorithm advertised by the catalog and
// checks the required extensions and the message bound.
func (c *CtapCapabilityCatalog) Select(authenticatorID string, req SelectionRequest) (Selection, error) {
	return Selection{}, errNotImplemented
}

// Validate checks that a selection still belongs to the current generation.
func (c *CtapCapabilityCatalog) Validate(selection Selection) error {
	return errNotImplemented
}

// MaxMessageSize returns the effective message bound of one authenticator.
func (c *CtapCapabilityCatalog) MaxMessageSize(authenticatorID string) (int, error) {
	return 0, errNotImplemented
}

// Stats reports authenticators, algorithm entries, extension entries and the
// highest generation.
func (c *CtapCapabilityCatalog) Stats() CatalogStats {
	return CatalogStats{}
}

// Snapshot exports catalogs, generations and the global bound.
func (c *CtapCapabilityCatalog) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole catalog from a snapshot.
func (c *CtapCapabilityCatalog) Restore(data []byte) error {
	return errNotImplemented
}

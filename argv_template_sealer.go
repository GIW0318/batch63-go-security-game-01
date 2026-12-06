package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while parsing templates, binding argument slots, sealing
// vectors and confirming executable identity.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrTemplateExists      = errors.New("template already loaded")
	ErrTemplateUnknown     = errors.New("template unknown")
	ErrInvalidTemplate     = errors.New("malformed command template")
	ErrShellInterpretation = errors.New("template requires shell interpretation")
	ErrSlotBudget          = errors.New("argument slot budget exhausted")
	ErrArgLength           = errors.New("single argument length budget exhausted")
	ErrVectorLength        = errors.New("argument vector length budget exhausted")
	ErrMissingSlot         = errors.New("declared argument slot has no value")
	ErrUnknownSlot         = errors.New("value supplied for an undeclared slot")
	ErrValueType           = errors.New("value does not match the declared slot type")
	ErrBindingUnknown      = errors.New("binding unknown")
	ErrAlreadySealed       = errors.New("binding already sealed")
	ErrNotSealed           = errors.New("binding is not sealed")
	ErrIdentityUnknown     = errors.New("executable identity is not registered")
	ErrIdentityChanged     = errors.New("executable identity changed after sealing")
	ErrBadSnapshot         = errors.New("malformed argv template snapshot")
)

// SealerConfig carries the bounds on argument slots, single argument length and
// vector length. Non-positive values mean no bound.
type SealerConfig struct {
	MaxSlots        int
	MaxArgLength    int
	MaxVectorLength int
}

// ArgType is the declared type of one argument slot.
type ArgType string

// Argument slot types.
const (
	ArgText   ArgType = "text"
	ArgNumber ArgType = "number"
	ArgPath   ArgType = "path"
	ArgToken  ArgType = "token"
)

// SlotSpec is one declared argument slot.
type SlotSpec struct {
	Name string
	Type ArgType
}

// TemplateInfo is one parsed command template.
type TemplateInfo struct {
	ID      string
	Program string
	Argv    []string
	Slots   []SlotSpec
}

// Binding is one bound argument vector before sealing.
type Binding struct {
	ID         uint64
	TemplateID string
	Program    string
	Argv       []string
	Sealed     bool
}

// SealedVector is one sealed argument vector together with the executable
// identity and argument digest recorded at seal time.
type SealedVector struct {
	BindingID uint64
	Program   string
	Argv      []string
	Digest    string
	Identity  string
	SlotCount int
}

// RunPlan is the executable and argument vector handed to the caller after the
// identity check.
type RunPlan struct {
	Program string
	Argv    []string
	Digest  string
}

// SealerStats reports template, binding, sealing and execution counters.
type SealerStats struct {
	Templates int
	Bindings  int
	Sealed    int
	Executed  uint64
	Rejected  uint64
}

// ArgvTemplateSealer owns parsed templates, bindings, sealed vectors and the
// executable identity registry.
type ArgvTemplateSealer struct {
	cfg SealerConfig
	mu  sync.Mutex
}

// NewArgvTemplateSealer builds an empty sealer with the given bounds.
func NewArgvTemplateSealer(cfg SealerConfig) *ArgvTemplateSealer {
	return &ArgvTemplateSealer{cfg: cfg}
}

// Config returns the bounds the sealer was built with.
func (s *ArgvTemplateSealer) Config() SealerConfig {
	return s.cfg
}

// LoadTemplate parses and registers one command template.
func (s *ArgvTemplateSealer) LoadTemplate(templateID, source string) (TemplateInfo, error) {
	return TemplateInfo{}, errNotImplemented
}

// Template returns one registered template.
func (s *ArgvTemplateSealer) Template(templateID string) (TemplateInfo, bool) {
	return TemplateInfo{}, false
}

// Templates returns the registered templates in ascending identifier order.
func (s *ArgvTemplateSealer) Templates() []TemplateInfo {
	return nil
}

// Bind fills every declared slot of one template and builds an argument vector.
func (s *ArgvTemplateSealer) Bind(templateID string, values map[string]string) (Binding, error) {
	return Binding{}, errNotImplemented
}

// LookupBinding returns one binding by identifier.
func (s *ArgvTemplateSealer) LookupBinding(bindingID uint64) (Binding, bool) {
	return Binding{}, false
}

// Seal records the executable identity and argument digest of one binding.
func (s *ArgvTemplateSealer) Seal(bindingID uint64) (SealedVector, error) {
	return SealedVector{}, errNotImplemented
}

// Verify checks that the executable identity still matches the sealed record.
func (s *ArgvTemplateSealer) Verify(bindingID uint64) error {
	return errNotImplemented
}

// Execute returns the run plan of one sealed binding after the identity check.
func (s *ArgvTemplateSealer) Execute(bindingID uint64) (RunPlan, error) {
	return RunPlan{}, errNotImplemented
}

// SetExecutableIdentity registers or replaces the current identity of one
// executable program.
func (s *ArgvTemplateSealer) SetExecutableIdentity(program, digest string) error {
	return errNotImplemented
}

// Stats reports template, binding, sealing and execution counters.
func (s *ArgvTemplateSealer) Stats() SealerStats {
	return SealerStats{}
}

// Snapshot exports templates, bindings, sealed vectors, identities and
// counters.
func (s *ArgvTemplateSealer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole sealer state from a snapshot.
func (s *ArgvTemplateSealer) Restore(data []byte) error {
	return errNotImplemented
}

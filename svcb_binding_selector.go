package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading and selecting service binding records.
var (
	ErrInvalidRequest     = errors.New("invalid selector request")
	ErrInvalidRecord      = errors.New("invalid service binding record")
	ErrNoRecords          = errors.New("no service binding records")
	ErrNoUsableRecord     = errors.New("no usable service binding record")
	ErrAliasCycle         = errors.New("service binding alias cycle")
	ErrAliasHopLimit      = errors.New("service binding alias hop limit exceeded")
	ErrServiceUnavailable = errors.New("service is unavailable")
	ErrBadSnapshot        = errors.New("malformed selector snapshot")
)

// SelectorConfig carries the parameter keys the selector understands and the
// alias hop limit.
type SelectorConfig struct {
	KnownKeys    []string
	MaxAliasHops int
}

// Param is one ordered connection parameter.
type Param struct {
	Key   string
	Value string
}

// ServiceBinding is one loaded service binding record.
type ServiceBinding struct {
	Priority int
	Target   string
	Params   []Param
	Alias    bool
}

// Selection is the chosen target and its connection parameters.
type Selection struct {
	Priority int
	Target   string
	Params   []Param
	ViaAlias bool
	Hops     int
}

// SelectorStats reports the loaded and selected counts.
type SelectorStats struct {
	Records    int
	Selections int
	AliasSteps int
	Rejected   int
}

// SvcbBindingSelector owns the loaded record sets.
type SvcbBindingSelector struct {
	cfg SelectorConfig
	mu  sync.Mutex
}

// NewSvcbBindingSelector builds an empty selector.
func NewSvcbBindingSelector(cfg SelectorConfig) *SvcbBindingSelector {
	return &SvcbBindingSelector{cfg: cfg}
}

// Config returns the known keys and alias hop limit.
func (s *SvcbBindingSelector) Config() SelectorConfig {
	return s.cfg
}

// Load validates and stores one service name's record set, replacing any
// previous set for the same name.
func (s *SvcbBindingSelector) Load(name string, records []ServiceBinding) error {
	return errNotImplemented
}

// Unload removes one service name's record set.
func (s *SvcbBindingSelector) Unload(name string) error {
	return errNotImplemented
}

// Records returns a copy of one service name's record set.
func (s *SvcbBindingSelector) Records(name string) ([]ServiceBinding, bool) {
	return nil, false
}

// Names returns the loaded service names in sorted order.
func (s *SvcbBindingSelector) Names() []string {
	return nil
}

// Select chooses the target and connection parameters for one service name.
func (s *SvcbBindingSelector) Select(name string) (Selection, error) {
	return Selection{}, errNotImplemented
}

// ResolveAlias follows the alias chain of one service name and returns the
// final target name.
func (s *SvcbBindingSelector) ResolveAlias(name string) (string, error) {
	return "", errNotImplemented
}

// Stats returns the record, selection and rejection counters.
func (s *SvcbBindingSelector) Stats() SelectorStats {
	return SelectorStats{}
}

// Snapshot exports the loaded record sets and counters.
func (s *SvcbBindingSelector) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the selector state from a snapshot.
func (s *SvcbBindingSelector) Restore(data []byte) error {
	return errNotImplemented
}

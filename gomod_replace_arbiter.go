package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while collecting requirements, replacements and exclusions
// and while finalizing the requirement graph.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrVersionMalformed   = errors.New("version is not vMAJOR.MINOR.PATCH")
	ErrReplaceBudget      = errors.New("replacement budget exhausted")
	ErrNodeBudget         = errors.New("graph node budget exhausted")
	ErrPathDepth          = errors.New("replacement path depth exceeded")
	ErrPathEscape         = errors.New("replacement path escapes the workspace")
	ErrStdlibTarget       = errors.New("replacement target is a standard library path")
	ErrTargetNotAllowed   = errors.New("replacement target is not an allowed module")
	ErrBelowSecurityFloor = errors.New("replacement version is below the security floor")
	ErrExcludedVersion    = errors.New("every required version is excluded")
	ErrGraphNotBuilt      = errors.New("requirement graph is not finalized")
	ErrBadSnapshot        = errors.New("malformed replace arbiter snapshot")
)

// ArbiterConfig bounds the directives and the finalized graph.
type ArbiterConfig struct {
	MaxReplacements int
	MaxNodes        int
	MaxPathDepth    int
	AllowedPrefixes []string
}

// ReplaceDirective is one declared replacement in declaration order.
type ReplaceDirective struct {
	Module   string
	Target   string
	Version  string
	Sequence int
}

// ReplaceRecord is one replacement as retained in the history. Only the last
// record of a module is active.
type ReplaceRecord struct {
	Module   string
	Target   string
	Version  string
	Sequence int
	Active   bool
}

// Requirement is one required module version collected from the graph.
type Requirement struct {
	Module  string
	Version string
}

// GraphNode is the finalized selection for one module.
type GraphNode struct {
	Module      string
	Version     string
	Replacement string
	Excluded    bool
}

// GraphResult is one finalized requirement graph.
type GraphResult struct {
	Modules      []string
	Nodes        map[string]GraphNode
	Replacements int
	Excluded     int
}

// ArbiterStats reports collected directives and finalized builds.
type ArbiterStats struct {
	Requirements int
	Replacements int
	Exclusions   int
	Floors       int
	Builds       int
	Rejected     int
}

// GomodReplaceArbiter owns requirements, replacement history, exclusions,
// security floors and the last finalized graph.
type GomodReplaceArbiter struct {
	cfg ArbiterConfig
	mu  sync.Mutex
}

// NewGomodReplaceArbiter builds an empty arbiter with the given bounds.
func NewGomodReplaceArbiter(cfg ArbiterConfig) *GomodReplaceArbiter {
	return &GomodReplaceArbiter{cfg: cfg}
}

// Config returns the bounds the arbiter was built with.
func (a *GomodReplaceArbiter) Config() ArbiterConfig {
	return a.cfg
}

// AddRequirement records one required module version.
func (a *GomodReplaceArbiter) AddRequirement(module, version string) error {
	return errNotImplemented
}

// AddReplacement records one replacement directive.
func (a *GomodReplaceArbiter) AddReplacement(module, target, version string) error {
	return errNotImplemented
}

// AddExclusion records one excluded module version.
func (a *GomodReplaceArbiter) AddExclusion(module, version string) error {
	return errNotImplemented
}

// SetSecurityFloor records the lowest version allowed for one module.
func (a *GomodReplaceArbiter) SetSecurityFloor(module, version string) error {
	return errNotImplemented
}

// Build validates the directives and finalizes the requirement graph.
func (a *GomodReplaceArbiter) Build() (GraphResult, error) {
	return GraphResult{}, errNotImplemented
}

// Lookup returns the finalized node of one module.
func (a *GomodReplaceArbiter) Lookup(module string) (GraphNode, bool) {
	return GraphNode{}, false
}

// ReplacementHistory returns every replacement retained for one module.
func (a *GomodReplaceArbiter) ReplacementHistory(module string) []ReplaceRecord {
	return nil
}

// CompareVersions orders two versions and rejects malformed input.
func (a *GomodReplaceArbiter) CompareVersions(left, right string) (int, error) {
	return 0, errNotImplemented
}

// Stats reports collected directives and build counters.
func (a *GomodReplaceArbiter) Stats() ArbiterStats {
	return ArbiterStats{}
}

// Snapshot exports requirements, replacement history, exclusions, floors and
// the last finalized graph.
func (a *GomodReplaceArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *GomodReplaceArbiter) Restore(data []byte) error {
	return errNotImplemented
}

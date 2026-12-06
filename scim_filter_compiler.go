package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering attribute schemas, compiling filter
// expressions and evaluating compiled filters.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrAttributeExists  = errors.New("attribute already registered with another schema")
	ErrUnknownAttribute = errors.New("unknown filtered attribute")
	ErrNotFilterable    = errors.New("attribute is not filterable")
	ErrNodeBudget       = errors.New("filter node budget exhausted")
	ErrDepthBudget      = errors.New("filter depth budget exhausted")
	ErrSyntax           = errors.New("filter syntax error")
	ErrBadSnapshot      = errors.New("malformed filter compiler snapshot")
)

// AttributeSchema describes one filterable or non-filterable attribute of the
// resource schema.
type AttributeSchema struct {
	Name       string
	Filterable bool
	CaseExact  bool
}

// FilterBudget carries the node and depth bounds of one compiled expression. A
// non-positive value means no bound.
type FilterBudget struct {
	MaxNodes int
	MaxDepth int
}

// FilterConfig carries the budget of the compiler.
type FilterConfig struct {
	Budget FilterBudget
}

// CompiledFilter is the compiled predicate tree of one filter expression.
type CompiledFilter struct {
	Expression string
	Nodes      int
	Depth      int
	Attributes []string
}

// FilterStats reports compile and evaluation counters.
type FilterStats struct {
	Compiled  int
	Rejected  int
	Evaluated int
}

// ScimFilterCompiler compiles SCIM filter expressions against a registered
// attribute schema and evaluates them against resource attributes.
type ScimFilterCompiler struct {
	cfg FilterConfig
	mu  sync.Mutex
}

// NewScimFilterCompiler builds an empty compiler with the given budget.
func NewScimFilterCompiler(cfg FilterConfig) *ScimFilterCompiler {
	return &ScimFilterCompiler{cfg: cfg}
}

// Config returns the budget the compiler was built with.
func (c *ScimFilterCompiler) Config() FilterConfig {
	return c.cfg
}

// RegisterAttribute adds one attribute schema.
func (c *ScimFilterCompiler) RegisterAttribute(schema AttributeSchema) error {
	return errNotImplemented
}

// Schema returns the registered schema of one attribute.
func (c *ScimFilterCompiler) Schema(name string) (AttributeSchema, bool) {
	return AttributeSchema{}, false
}

// Attributes returns the sorted registered attribute names.
func (c *ScimFilterCompiler) Attributes() []string {
	return nil
}

// Compile parses one filter expression, checks it against the schema and the
// budget, and returns the compiled predicate tree.
func (c *ScimFilterCompiler) Compile(expression string) (CompiledFilter, error) {
	return CompiledFilter{}, errNotImplemented
}

// Evaluate evaluates one compiled filter against resource attributes.
func (c *ScimFilterCompiler) Evaluate(filter CompiledFilter, attrs map[string]string) (bool, error) {
	return false, errNotImplemented
}

// Stats reports compiled, rejected and evaluated counters.
func (c *ScimFilterCompiler) Stats() FilterStats {
	return FilterStats{}
}

// Snapshot exports the attribute schema and the counters.
func (c *ScimFilterCompiler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole compiler state from a snapshot.
func (c *ScimFilterCompiler) Restore(data []byte) error {
	return errNotImplemented
}

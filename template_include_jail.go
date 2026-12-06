package task

import (
	"errors"
	"strconv"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering the include roots, the virtual file tree
// and while resolving or expanding template includes.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrRootExists      = errors.New("include root already registered")
	ErrRootNotFound    = errors.New("include root not found")
	ErrRootBudget      = errors.New("include root budget exhausted")
	ErrNodeExists      = errors.New("node already registered")
	ErrNodeNotFound    = errors.New("node not found")
	ErrNotRegular      = errors.New("target is not a regular file")
	ErrPathNotRelative = errors.New("include path is not relative")
	ErrOutsideRoot     = errors.New("target outside include roots")
	ErrSymlinkLoop     = errors.New("symlink hop budget exhausted")
	ErrIncludeCycle    = errors.New("include cycle at file identity")
	ErrIncludeDepth    = errors.New("include depth exceeded")
	ErrIncludeBudget   = errors.New("template include budget exhausted")
	ErrBadSnapshot     = errors.New("malformed include jail snapshot")
)

// IncludeJailConfig bounds the include roots and one expansion. A non-positive
// bound means the corresponding dimension is not bounded.
type IncludeJailConfig struct {
	MaxRoots               int
	MaxDepth               int
	MaxIncludesPerTemplate int
	MaxSymlinkHops         int
}

// FileIdentity is the device and inode pair that survives path rewriting. Two
// literal paths that resolve to the same identity denote the same file.
type FileIdentity struct {
	Device int
	Inode  int
}

// String renders the identity as a stable key.
func (id FileIdentity) String() string {
	return strconv.Itoa(id.Device) + ":" + strconv.Itoa(id.Inode)
}

// ResolvedInclude records one include directive and where it landed.
type ResolvedInclude struct {
	Template string
	Include  string
	Path     string
	Identity FileIdentity
	Root     string
}

// IncludeNode is one expanded template file keyed by its file identity.
type IncludeNode struct {
	Path     string
	Identity FileIdentity
	Root     string
	Depth    int
	Includes []string
}

// IncludeGraph is the result of one expansion. Nodes is keyed by the string
// form of FileIdentity.
type IncludeGraph struct {
	Root      string
	Templates []string
	Nodes     map[string]IncludeNode
	Expanded  int
	Deduped   int
	MaxDepth  int
}

// IncludeJailStats reports the jail occupancy and what expansions observed.
type IncludeJailStats struct {
	Roots     int
	Nodes     int
	Templates int
	Expanded  int
	Deduped   int
	Rejected  int
}

// TemplateIncludeJail owns the include root set, the virtual file tree used to
// model links, and the include graph of the most recent expansion.
type TemplateIncludeJail struct {
	cfg IncludeJailConfig
	mu  sync.Mutex
}

// NewTemplateIncludeJail builds an empty jail with the given bounds.
func NewTemplateIncludeJail(cfg IncludeJailConfig) *TemplateIncludeJail {
	return &TemplateIncludeJail{cfg: cfg}
}

// Config returns the bounds the jail was built with.
func (j *TemplateIncludeJail) Config() IncludeJailConfig {
	return j.cfg
}

// AddRoot registers one include root directory.
func (j *TemplateIncludeJail) AddRoot(rootPath string) error {
	return errNotImplemented
}

// AddDir registers one directory node.
func (j *TemplateIncludeJail) AddDir(path string, device, inode int) error {
	return errNotImplemented
}

// AddFile registers one regular file node with its template body.
func (j *TemplateIncludeJail) AddFile(path string, device, inode int, body string) error {
	return errNotImplemented
}

// AddSymlink registers one symbolic link node.
func (j *TemplateIncludeJail) AddSymlink(path, target string) error {
	return errNotImplemented
}

// Resolve expands the given include directive written inside fromTemplate.
func (j *TemplateIncludeJail) Resolve(includePath, fromTemplate string) (ResolvedInclude, error) {
	return ResolvedInclude{}, errNotImplemented
}

// Expand walks from templatePath through every include directive.
func (j *TemplateIncludeJail) Expand(templatePath string) (IncludeGraph, error) {
	return IncludeGraph{}, errNotImplemented
}

// Node returns the node of the most recent expansion for one identity.
func (j *TemplateIncludeJail) Node(id FileIdentity) (IncludeNode, bool) {
	return IncludeNode{}, false
}

// Stats reports the jail occupancy and expansion counters.
func (j *TemplateIncludeJail) Stats() IncludeJailStats {
	return IncludeJailStats{}
}

// Snapshot exports the roots, the file tree, the counters and the last graph.
func (j *TemplateIncludeJail) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole jail state from a snapshot.
func (j *TemplateIncludeJail) Restore(data []byte) error {
	return errNotImplemented
}

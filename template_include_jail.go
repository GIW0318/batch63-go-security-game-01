package task

import (
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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

const (
	snapshotKind    = "gsb/batch63-go-safety-vuln-04/template-include-jail"
	snapshotVersion = 1
)

type nodeKind string

const (
	nodeDir     nodeKind = "directory"
	nodeFile    nodeKind = "file"
	nodeSymlink nodeKind = "symlink"
)

type treeNode struct {
	Path   string
	Kind   nodeKind
	Device int
	Inode  int
	Body   string
	Target string
}

func (n *treeNode) identity() FileIdentity {
	return FileIdentity{Device: n.Device, Inode: n.Inode}
}

type jailState struct {
	Roots       map[string]struct{}
	Nodes       map[string]*treeNode
	TemplateIDs map[FileIdentity]struct{}
	Stats       IncludeJailStats
	LastGraph   *IncludeGraph
}

func newJailState() jailState {
	return jailState{
		Roots:       make(map[string]struct{}),
		Nodes:       make(map[string]*treeNode),
		TemplateIDs: make(map[FileIdentity]struct{}),
	}
}

// TemplateIncludeJail owns the include root set, the virtual file tree used to
// model links, and the include graph of the most recent expansion.
type TemplateIncludeJail struct {
	cfg   IncludeJailConfig
	mu    sync.Mutex
	state jailState
}

// NewTemplateIncludeJail builds an empty jail with the given bounds.
func NewTemplateIncludeJail(cfg IncludeJailConfig) *TemplateIncludeJail {
	return &TemplateIncludeJail{cfg: cfg, state: newJailState()}
}

// Config returns the bounds the jail was built with.
func (j *TemplateIncludeJail) Config() IncludeJailConfig {
	return j.cfg
}

func canonicalAbsolutePath(value string) (string, bool) {
	if value == "" || !path.IsAbs(value) || path.Clean(value) != value {
		return "", false
	}
	return value, true
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append(make([]string, 0, len(values)), values...)
}

func splitPathComponents(value string) []string {
	parts := strings.Split(value, "/")
	components := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			components = append(components, part)
		}
	}
	return components
}

func pathWithinRoot(targetPath, rootPath string) bool {
	if targetPath == rootPath {
		return true
	}
	if rootPath == "/" {
		return strings.HasPrefix(targetPath, "/")
	}
	return strings.HasPrefix(targetPath, rootPath+"/")
}

func parseFileIdentity(key string) (FileIdentity, error) {
	parts := strings.Split(key, ":")
	if len(parts) != 2 {
		return FileIdentity{}, ErrBadSnapshot
	}
	device, err := strconv.Atoi(parts[0])
	if err != nil {
		return FileIdentity{}, ErrBadSnapshot
	}
	inode, err := strconv.Atoi(parts[1])
	if err != nil {
		return FileIdentity{}, ErrBadSnapshot
	}
	return FileIdentity{Device: device, Inode: inode}, nil
}

func (j *TemplateIncludeJail) registerNodeLocked(node *treeNode) error {
	if _, exists := j.state.Nodes[node.Path]; exists {
		return ErrNodeExists
	}
	if node.Path != "/" {
		parentPath := path.Dir(node.Path)
		parent, exists := j.state.Nodes[parentPath]
		if !exists {
			if parentPath != "/" {
				return ErrNodeNotFound
			}
		} else if parent.Kind != nodeDir {
			return ErrNodeNotFound
		}
	}
	j.state.Nodes[node.Path] = node
	j.state.Stats.Nodes = len(j.state.Nodes)
	return nil
}

// AddRoot registers one include root directory.
func (j *TemplateIncludeJail) AddRoot(rootPath string) error {
	normalized, valid := canonicalAbsolutePath(rootPath)
	if !valid {
		return ErrInvalidRequest
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	node, exists := j.state.Nodes[normalized]
	if !exists {
		return ErrRootNotFound
	}
	if node.Kind != nodeDir {
		return ErrNotRegular
	}
	if _, exists := j.state.Roots[normalized]; exists {
		return ErrRootExists
	}
	if j.cfg.MaxRoots > 0 && len(j.state.Roots) >= j.cfg.MaxRoots {
		return ErrRootBudget
	}

	j.state.Roots[normalized] = struct{}{}
	j.state.Stats.Roots = len(j.state.Roots)
	return nil
}

// AddDir registers one directory node.
func (j *TemplateIncludeJail) AddDir(path string, device, inode int) error {
	normalized, valid := canonicalAbsolutePath(path)
	if !valid {
		return ErrInvalidRequest
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	return j.registerNodeLocked(&treeNode{
		Path:   normalized,
		Kind:   nodeDir,
		Device: device,
		Inode:  inode,
	})
}

// AddFile registers one regular file node with its template body.
func (j *TemplateIncludeJail) AddFile(path string, device, inode int, body string) error {
	normalized, valid := canonicalAbsolutePath(path)
	if !valid {
		return ErrInvalidRequest
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	return j.registerNodeLocked(&treeNode{
		Path:   normalized,
		Kind:   nodeFile,
		Device: device,
		Inode:  inode,
		Body:   body,
	})
}

// AddSymlink registers one symbolic link node.
func (j *TemplateIncludeJail) AddSymlink(path, target string) error {
	normalized, valid := canonicalAbsolutePath(path)
	if !valid {
		return ErrInvalidRequest
	}
	if target == "" {
		return ErrInvalidRequest
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	return j.registerNodeLocked(&treeNode{
		Path:   normalized,
		Kind:   nodeSymlink,
		Target: target,
	})
}

func (j *TemplateIncludeJail) matchRootLocked(targetPath string, identity FileIdentity) (string, bool) {
	bestRoot := ""
	for rootPath := range j.state.Roots {
		rootNode := j.state.Nodes[rootPath]
		if rootNode == nil || rootNode.Kind != nodeDir {
			continue
		}
		if rootNode.Device != identity.Device {
			continue
		}
		if !pathWithinRoot(targetPath, rootPath) {
			continue
		}
		if bestRoot == "" || len(rootPath) > len(bestRoot) {
			bestRoot = rootPath
		}
	}
	return bestRoot, bestRoot != ""
}

func (j *TemplateIncludeJail) walkIncludeLocked(includePath, baseDir string) (string, *treeNode, error) {
	queue := splitPathComponents(includePath)
	currentDir := baseDir
	hops := 0
	visitedLinks := make(map[string]struct{})

	for len(queue) > 0 {
		segment := queue[0]
		queue = queue[1:]

		switch segment {
		case ".":
			continue
		case "..":
			currentDir = path.Dir(currentDir)
			continue
		}

		childPath := path.Join(currentDir, segment)
		node, exists := j.state.Nodes[childPath]
		if !exists {
			return "", nil, ErrNodeNotFound
		}

		if node.Kind == nodeSymlink {
			if _, seen := visitedLinks[childPath]; seen {
				return "", nil, ErrSymlinkLoop
			}
			visitedLinks[childPath] = struct{}{}

			hops++
			if j.cfg.MaxSymlinkHops > 0 && hops > j.cfg.MaxSymlinkHops {
				return "", nil, ErrSymlinkLoop
			}

			targetComponents := splitPathComponents(node.Target)
			if path.IsAbs(node.Target) {
				currentDir = "/"
			} else {
				currentDir = path.Dir(childPath)
			}
			queue = append(targetComponents, queue...)
			continue
		}

		if node.Kind == nodeDir {
			if len(queue) > 0 {
				currentDir = childPath
				continue
			}
			return childPath, node, nil
		}

		if len(queue) > 0 {
			return "", nil, ErrNotRegular
		}
		return childPath, node, nil
	}

	node, exists := j.state.Nodes[currentDir]
	if !exists {
		if currentDir == "/" {
			return "/", &treeNode{Path: "/", Kind: nodeDir}, nil
		}
		return "", nil, ErrNodeNotFound
	}
	return currentDir, node, nil
}

func (j *TemplateIncludeJail) resolveLocked(includePath, fromTemplate string) (ResolvedInclude, error) {
	if includePath == "" {
		return ResolvedInclude{}, ErrInvalidRequest
	}
	if path.IsAbs(includePath) {
		return ResolvedInclude{}, ErrPathNotRelative
	}

	fromNode, exists := j.state.Nodes[fromTemplate]
	if !exists {
		return ResolvedInclude{}, ErrNodeNotFound
	}
	if fromNode.Kind != nodeFile {
		return ResolvedInclude{}, ErrNotRegular
	}

	trailingSlash := strings.HasSuffix(includePath, "/")
	finalPath, finalNode, err := j.walkIncludeLocked(includePath, path.Dir(fromTemplate))
	if err != nil {
		return ResolvedInclude{}, err
	}
	if finalNode.Kind != nodeFile || trailingSlash {
		return ResolvedInclude{}, ErrNotRegular
	}

	identity := finalNode.identity()
	root, allowed := j.matchRootLocked(finalPath, identity)
	if !allowed {
		return ResolvedInclude{}, ErrOutsideRoot
	}

	return ResolvedInclude{
		Template: fromTemplate,
		Include:  includePath,
		Path:     finalPath,
		Identity: identity,
		Root:     root,
	}, nil
}

// Resolve expands the given include directive written inside fromTemplate.
func (j *TemplateIncludeJail) Resolve(includePath, fromTemplate string) (ResolvedInclude, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	resolved, err := j.resolveLocked(includePath, fromTemplate)
	if err != nil {
		j.state.Stats.Rejected++
	}
	return resolved, err
}

var includeDirectiveRE = regexp.MustCompile(`\{\{\s*include\s+"((?:\\.|[^"\\])*)"\s*\}\}`)

func extractIncludes(body string) []string {
	matches := includeDirectiveRE.FindAllStringSubmatch(body, -1)
	includes := make([]string, 0, len(matches))
	for _, match := range matches {
		value, err := strconv.Unquote(`"` + match[1] + `"`)
		if err != nil {
			value = match[1]
		}
		includes = append(includes, value)
	}
	return includes
}

type graphBuilder struct {
	root     string
	nodes    map[string]*IncludeNode
	order    []string
	stack    []FileIdentity
	expanded int
	deduped  int
	maxDepth int
}

func newGraphBuilder(root string) *graphBuilder {
	return &graphBuilder{
		root:  root,
		nodes: make(map[string]*IncludeNode),
	}
}

func (b *graphBuilder) addNode(node IncludeNode) *IncludeNode {
	node.Includes = cloneStrings(node.Includes)
	copy := node
	b.nodes[node.Identity.String()] = &copy
	b.order = append(b.order, node.Identity.String())
	b.expanded++
	if node.Depth > b.maxDepth {
		b.maxDepth = node.Depth
	}
	return &copy
}

func (b *graphBuilder) onStack(identity FileIdentity) bool {
	for _, active := range b.stack {
		if active == identity {
			return true
		}
	}
	return false
}

func (b *graphBuilder) result() IncludeGraph {
	graph := IncludeGraph{
		Root:      b.root,
		Templates: cloneStrings(b.order),
		Nodes:     make(map[string]IncludeNode, len(b.nodes)),
		Expanded:  b.expanded,
		Deduped:   b.deduped,
		MaxDepth:  b.maxDepth,
	}
	for key, node := range b.nodes {
		copied := *node
		copied.Includes = cloneStrings(node.Includes)
		graph.Nodes[key] = copied
	}
	return graph
}

func (j *TemplateIncludeJail) expandNodeLocked(node *treeNode, graphNode *IncludeNode, depth int, builder *graphBuilder) error {
	includes := extractIncludes(node.Body)

	for directiveIndex, directive := range includes {
		if j.cfg.MaxIncludesPerTemplate > 0 && directiveIndex+1 > j.cfg.MaxIncludesPerTemplate {
			j.state.Stats.Rejected++
			return ErrIncludeBudget
		}

		resolved, err := j.resolveLocked(directive, node.Path)
		if err != nil {
			j.state.Stats.Rejected++
			return err
		}

		childIdentity := resolved.Identity
		graphNode.Includes = append(graphNode.Includes, childIdentity.String())

		if builder.onStack(childIdentity) {
			j.state.Stats.Rejected++
			return ErrIncludeCycle
		}
		if _, duplicated := builder.nodes[childIdentity.String()]; duplicated {
			builder.deduped++
			continue
		}

		childDepth := depth + 1
		if j.cfg.MaxDepth > 0 && childDepth > j.cfg.MaxDepth {
			j.state.Stats.Rejected++
			return ErrIncludeDepth
		}

		childNode := j.state.Nodes[resolved.Path]
		if childNode == nil || childNode.Kind != nodeFile {
			j.state.Stats.Rejected++
			return ErrNotRegular
		}

		childGraphNode := IncludeNode{
			Path:     resolved.Path,
			Identity: childIdentity,
			Root:     resolved.Root,
			Depth:    childDepth,
			Includes: []string{},
		}
		childPointer := builder.addNode(childGraphNode)

		builder.stack = append(builder.stack, childIdentity)
		err = j.expandNodeLocked(childNode, childPointer, childDepth, builder)
		builder.stack = builder.stack[:len(builder.stack)-1]
		if err != nil {
			return err
		}
	}

	return nil
}

// Expand walks from templatePath through every include directive.
func (j *TemplateIncludeJail) Expand(templatePath string) (IncludeGraph, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	rootNode, exists := j.state.Nodes[templatePath]
	if !exists {
		return IncludeGraph{}, ErrNodeNotFound
	}
	if rootNode.Kind != nodeFile {
		return IncludeGraph{}, ErrNotRegular
	}

	rootIdentity := rootNode.identity()
	rootRoot, _ := j.matchRootLocked(templatePath, rootIdentity)
	builder := newGraphBuilder(templatePath)
	rootGraphNode := IncludeNode{
		Path:     templatePath,
		Identity: rootIdentity,
		Root:     rootRoot,
		Depth:    0,
		Includes: []string{},
	}
	rootPointer := builder.addNode(rootGraphNode)
	builder.stack = append(builder.stack, rootIdentity)

	if err := j.expandNodeLocked(rootNode, rootPointer, 0, builder); err != nil {
		return IncludeGraph{}, err
	}

	graph := builder.result()
	j.state.Stats.Expanded += graph.Expanded
	j.state.Stats.Deduped += graph.Deduped
	for key := range graph.Nodes {
		identity, err := parseFileIdentity(key)
		if err == nil {
			j.state.TemplateIDs[identity] = struct{}{}
		}
	}
	j.state.Stats.Templates = len(j.state.TemplateIDs)

	lastGraph := graph
	j.state.LastGraph = &lastGraph
	return graph, nil
}

// Node returns the node of the most recent expansion for one identity.
func (j *TemplateIncludeJail) Node(id FileIdentity) (IncludeNode, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if j.state.LastGraph == nil {
		return IncludeNode{}, false
	}
	node, exists := j.state.LastGraph.Nodes[id.String()]
	if !exists {
		return IncludeNode{}, false
	}
	node.Includes = cloneStrings(node.Includes)
	return node, true
}

// Stats reports the jail occupancy and expansion counters.
func (j *TemplateIncludeJail) Stats() IncludeJailStats {
	j.mu.Lock()
	defer j.mu.Unlock()

	stats := j.state.Stats
	stats.Roots = len(j.state.Roots)
	stats.Nodes = len(j.state.Nodes)
	return stats
}

type snapshotNode struct {
	Path   string   `json:"path"`
	Kind   nodeKind `json:"kind"`
	Device int      `json:"device"`
	Inode  int      `json:"inode"`
	Body   string   `json:"body,omitempty"`
	Target string   `json:"target,omitempty"`
}

type snapshotPayload struct {
	Kind        string           `json:"kind"`
	Version     int              `json:"version"`
	Roots       []string         `json:"roots"`
	Nodes       []snapshotNode   `json:"nodes"`
	Stats       IncludeJailStats `json:"stats"`
	TemplateIDs []FileIdentity   `json:"template_ids,omitempty"`
	LastGraph   *IncludeGraph    `json:"last_graph,omitempty"`
}

// Snapshot exports the roots, the file tree, the counters and the last graph.
func (j *TemplateIncludeJail) Snapshot() ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	roots := make([]string, 0, len(j.state.Roots))
	for rootPath := range j.state.Roots {
		roots = append(roots, rootPath)
	}
	sort.Strings(roots)

	paths := make([]string, 0, len(j.state.Nodes))
	for nodePath := range j.state.Nodes {
		paths = append(paths, nodePath)
	}
	sort.Strings(paths)

	nodes := make([]snapshotNode, 0, len(paths))
	for _, nodePath := range paths {
		node := j.state.Nodes[nodePath]
		nodes = append(nodes, snapshotNode{
			Path:   node.Path,
			Kind:   node.Kind,
			Device: node.Device,
			Inode:  node.Inode,
			Body:   node.Body,
			Target: node.Target,
		})
	}

	templateIDs := make([]FileIdentity, 0, len(j.state.TemplateIDs))
	for identity := range j.state.TemplateIDs {
		templateIDs = append(templateIDs, identity)
	}
	sort.Slice(templateIDs, func(i, j int) bool {
		if templateIDs[i].Device != templateIDs[j].Device {
			return templateIDs[i].Device < templateIDs[j].Device
		}
		return templateIDs[i].Inode < templateIDs[j].Inode
	})

	stats := j.state.Stats
	stats.Roots = len(roots)
	stats.Nodes = len(nodes)

	payload := snapshotPayload{
		Kind:        snapshotKind,
		Version:     snapshotVersion,
		Roots:       roots,
		Nodes:       nodes,
		Stats:       stats,
		TemplateIDs: templateIDs,
		LastGraph:   j.state.LastGraph,
	}
	return json.Marshal(payload)
}

func decodeSnapshot(data []byte) (*jailState, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, ErrBadSnapshot
	}
	if payload.Kind != snapshotKind || payload.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if payload.Stats.Roots < 0 || payload.Stats.Nodes < 0 || payload.Stats.Templates < 0 ||
		payload.Stats.Expanded < 0 || payload.Stats.Deduped < 0 || payload.Stats.Rejected < 0 {
		return nil, ErrBadSnapshot
	}

	state := newJailState()
	for _, rootPath := range payload.Roots {
		normalized, valid := canonicalAbsolutePath(rootPath)
		if !valid {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.Roots[normalized]; exists {
			return nil, ErrBadSnapshot
		}
		state.Roots[normalized] = struct{}{}
	}

	for _, snapshotNodeValue := range payload.Nodes {
		normalized, valid := canonicalAbsolutePath(snapshotNodeValue.Path)
		if !valid {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.Nodes[normalized]; exists {
			return nil, ErrBadSnapshot
		}
		switch snapshotNodeValue.Kind {
		case nodeDir, nodeFile, nodeSymlink:
		default:
			return nil, ErrBadSnapshot
		}
		if snapshotNodeValue.Kind == nodeSymlink && snapshotNodeValue.Target == "" {
			return nil, ErrBadSnapshot
		}
		state.Nodes[normalized] = &treeNode{
			Path:   normalized,
			Kind:   snapshotNodeValue.Kind,
			Device: snapshotNodeValue.Device,
			Inode:  snapshotNodeValue.Inode,
			Body:   snapshotNodeValue.Body,
			Target: snapshotNodeValue.Target,
		}
	}

	for nodePath := range state.Nodes {
		if nodePath == "/" {
			continue
		}
		parentPath := path.Dir(nodePath)
		parent, exists := state.Nodes[parentPath]
		if !exists {
			if parentPath != "/" {
				return nil, ErrBadSnapshot
			}
		} else if parent.Kind != nodeDir {
			return nil, ErrBadSnapshot
		}
	}

	for rootPath := range state.Roots {
		rootNode, exists := state.Nodes[rootPath]
		if !exists || rootNode.Kind != nodeDir {
			return nil, ErrBadSnapshot
		}
	}

	for _, identity := range payload.TemplateIDs {
		state.TemplateIDs[identity] = struct{}{}
	}

	if payload.LastGraph != nil {
		graph := payload.LastGraph
		if len(graph.Nodes) == 0 || graph.Expanded != len(graph.Nodes) || graph.Deduped < 0 || graph.MaxDepth < 0 {
			return nil, ErrBadSnapshot
		}

		rootFound := false
		observedMaxDepth := 0
		for key, node := range graph.Nodes {
			identity, err := parseFileIdentity(key)
			if err != nil || identity.String() != key || node.Identity != identity {
				return nil, ErrBadSnapshot
			}
			record, exists := state.Nodes[node.Path]
			if !exists || record.Kind != nodeFile || record.Device != identity.Device || record.Inode != identity.Inode {
				return nil, ErrBadSnapshot
			}
			if node.Depth < 0 {
				return nil, ErrBadSnapshot
			}
			if node.Depth == 0 {
				if rootFound || node.Path != graph.Root {
					return nil, ErrBadSnapshot
				}
				rootFound = true
			}
			if node.Depth > observedMaxDepth {
				observedMaxDepth = node.Depth
			}
			for _, childKey := range node.Includes {
				if _, err := parseFileIdentity(childKey); err != nil {
					return nil, ErrBadSnapshot
				}
				if _, exists := graph.Nodes[childKey]; !exists {
					return nil, ErrBadSnapshot
				}
			}
		}
		if !rootFound || graph.MaxDepth != observedMaxDepth {
			return nil, ErrBadSnapshot
		}

		state.LastGraph = graph
		for key := range graph.Nodes {
			identity, _ := parseFileIdentity(key)
			state.TemplateIDs[identity] = struct{}{}
		}
	}

	state.Stats = payload.Stats
	state.Stats.Roots = len(state.Roots)
	state.Stats.Nodes = len(state.Nodes)
	state.Stats.Templates = len(state.TemplateIDs)
	return &state, nil
}

// Restore replaces the whole jail state from a snapshot.
func (j *TemplateIncludeJail) Restore(data []byte) error {
	nextState, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	j.mu.Lock()
	j.state = *nextState
	j.mu.Unlock()
	return nil
}

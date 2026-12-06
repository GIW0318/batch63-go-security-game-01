package task

import (
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
)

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

	requirements map[string]map[string]struct{}
	replacements map[string][]ReplaceRecord
	exclusions   map[string]map[string]struct{}
	floors       map[string]string

	graph        *GraphResult
	builds       int
	rejected     int
	nextSequence int
}

// NewGomodReplaceArbiter builds an empty arbiter with the given bounds.
func NewGomodReplaceArbiter(cfg ArbiterConfig) *GomodReplaceArbiter {
	return &GomodReplaceArbiter{
		cfg:          cloneConfig(cfg),
		requirements: make(map[string]map[string]struct{}),
		replacements: make(map[string][]ReplaceRecord),
		exclusions:   make(map[string]map[string]struct{}),
		floors:       make(map[string]string),
		nextSequence: 1,
	}
}

// Config returns the bounds the arbiter was built with.
func (a *GomodReplaceArbiter) Config() ArbiterConfig {
	return cloneConfig(a.cfg)
}

// AddRequirement records one required module version.
func (a *GomodReplaceArbiter) AddRequirement(module, version string) error {
	if blank(module) {
		return ErrInvalidRequest
	}
	if _, err := parseVersion(version); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	versions := a.requirements[module]
	if versions == nil {
		versions = make(map[string]struct{})
		a.requirements[module] = versions
	}
	versions[version] = struct{}{}
	return nil
}

// AddReplacement records one replacement directive.
func (a *GomodReplaceArbiter) AddReplacement(module, target, version string) error {
	if err := validateReplacementInput(module, target, version, a.cfg.MaxPathDepth); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.replacementCount() >= a.cfg.MaxReplacements {
		return ErrReplaceBudget
	}

	records := a.replacements[module]
	for i := range records {
		records[i].Active = false
	}
	records = append(records, ReplaceRecord{
		Module:   module,
		Target:   target,
		Version:  version,
		Sequence: a.nextSequence,
		Active:   true,
	})
	a.nextSequence++
	a.replacements[module] = records
	return nil
}

// AddExclusion records one excluded module version.
func (a *GomodReplaceArbiter) AddExclusion(module, version string) error {
	if blank(module) {
		return ErrInvalidRequest
	}
	if _, err := parseVersion(version); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	versions := a.exclusions[module]
	if versions == nil {
		versions = make(map[string]struct{})
		a.exclusions[module] = versions
	}
	versions[version] = struct{}{}
	return nil
}

// SetSecurityFloor records the lowest version allowed for one module.
func (a *GomodReplaceArbiter) SetSecurityFloor(module, version string) error {
	if blank(module) {
		return ErrInvalidRequest
	}
	if _, err := parseVersion(version); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.floors[module] = version
	return nil
}

// Build validates the directives and finalizes the requirement graph.
func (a *GomodReplaceArbiter) Build() (GraphResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if len(a.requirements) > a.cfg.MaxNodes {
		return a.rejectBuild(ErrNodeBudget)
	}

	active, err := a.validateActiveReplacements()
	if err != nil {
		return a.rejectBuild(err)
	}

	modules := sortedKeys(a.requirements)
	built := GraphResult{
		Modules: append([]string(nil), modules...),
		Nodes:   make(map[string]GraphNode, len(modules)),
	}

	for _, module := range modules {
		version, found, excluded := selectHighestVersion(a.requirements[module], a.exclusions[module])
		if !found {
			return a.rejectBuild(ErrExcludedVersion)
		}
		built.Excluded += excluded

		node := GraphNode{
			Module:  module,
			Version: version,
		}
		if record, ok := active[module]; ok {
			kind, classifyErr := classifyTarget(record.Target, a.cfg.MaxPathDepth)
			if classifyErr != nil {
				return a.rejectBuild(classifyErr)
			}
			node.Replacement = record.Target
			if kind == targetModule {
				node.Version = record.Version
			}
			built.Replacements++
		}
		built.Nodes[module] = node
	}

	a.graph = cloneGraph(&built)
	a.builds++
	return *cloneGraph(&built), nil
}

// Lookup returns the finalized node of one module.
func (a *GomodReplaceArbiter) Lookup(module string) (GraphNode, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.graph == nil {
		return GraphNode{}, false
	}
	node, ok := a.graph.Nodes[module]
	return node, ok
}

// ReplacementHistory returns every replacement retained for one module.
func (a *GomodReplaceArbiter) ReplacementHistory(module string) []ReplaceRecord {
	a.mu.Lock()
	defer a.mu.Unlock()

	records := a.replacements[module]
	return append([]ReplaceRecord(nil), records...)
}

// CompareVersions orders two versions and rejects malformed input.
func (a *GomodReplaceArbiter) CompareVersions(left, right string) (int, error) {
	leftParts, err := parseVersion(left)
	if err != nil {
		return 0, err
	}
	rightParts, err := parseVersion(right)
	if err != nil {
		return 0, err
	}
	return compareVersionParts(leftParts, rightParts), nil
}

// Stats reports collected directives and build counters.
func (a *GomodReplaceArbiter) Stats() ArbiterStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := ArbiterStats{
		Replacements: a.replacementCount(),
		Floors:       len(a.floors),
		Builds:       a.builds,
		Rejected:     a.rejected,
	}
	for _, versions := range a.requirements {
		stats.Requirements += len(versions)
	}
	for _, versions := range a.exclusions {
		stats.Exclusions += len(versions)
	}
	return stats
}

// Snapshot exports requirements, replacement history, exclusions, floors and
// the last finalized graph.
func (a *GomodReplaceArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := arbiterSnapshot{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Graph:    cloneGraph(a.graph),
		Builds:   a.builds,
		Rejected: a.rejected,
	}

	for _, module := range sortedKeys(a.requirements) {
		for _, version := range sortedKeys(a.requirements[module]) {
			snapshot.Requirements = append(snapshot.Requirements, Requirement{Module: module, Version: version})
		}
	}
	for _, module := range sortedKeys(a.replacements) {
		snapshot.Replacements = append(snapshot.Replacements, a.replacements[module]...)
	}
	sort.Slice(snapshot.Replacements, func(i, j int) bool {
		return snapshot.Replacements[i].Sequence < snapshot.Replacements[j].Sequence
	})
	for _, module := range sortedKeys(a.exclusions) {
		for _, version := range sortedKeys(a.exclusions[module]) {
			snapshot.Exclusions = append(snapshot.Exclusions, Requirement{Module: module, Version: version})
		}
	}
	for _, module := range sortedKeys(a.floors) {
		snapshot.Floors = append(snapshot.Floors, Requirement{Module: module, Version: a.floors[module]})
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *GomodReplaceArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot arbiterSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Builds < 0 || snapshot.Rejected < 0 {
		return ErrBadSnapshot
	}

	requirements := make(map[string]map[string]struct{})
	for _, requirement := range snapshot.Requirements {
		if blank(requirement.Module) {
			return ErrBadSnapshot
		}
		if _, err := parseVersion(requirement.Version); err != nil {
			return ErrBadSnapshot
		}
		versions := requirements[requirement.Module]
		if versions == nil {
			versions = make(map[string]struct{})
			requirements[requirement.Module] = versions
		}
		versions[requirement.Version] = struct{}{}
	}

	replacements := make(map[string][]ReplaceRecord)
	previousSequence := 0
	for _, record := range snapshot.Replacements {
		if record.Sequence <= 0 || record.Sequence <= previousSequence {
			return ErrBadSnapshot
		}
		if err := validateReplacementInput(record.Module, record.Target, record.Version, a.cfg.MaxPathDepth); err != nil {
			return ErrBadSnapshot
		}
		record.Active = false
		replacements[record.Module] = append(replacements[record.Module], record)
		previousSequence = record.Sequence
	}
	for module, records := range replacements {
		for i := range records {
			records[i].Active = i == len(records)-1
		}
		replacements[module] = records
	}

	exclusions := make(map[string]map[string]struct{})
	for _, exclusion := range snapshot.Exclusions {
		if blank(exclusion.Module) {
			return ErrBadSnapshot
		}
		if _, err := parseVersion(exclusion.Version); err != nil {
			return ErrBadSnapshot
		}
		versions := exclusions[exclusion.Module]
		if versions == nil {
			versions = make(map[string]struct{})
			exclusions[exclusion.Module] = versions
		}
		versions[exclusion.Version] = struct{}{}
	}

	floors := make(map[string]string)
	for _, floor := range snapshot.Floors {
		if blank(floor.Module) {
			return ErrBadSnapshot
		}
		if _, err := parseVersion(floor.Version); err != nil {
			return ErrBadSnapshot
		}
		floors[floor.Module] = floor.Version
	}

	graph, err := validateSnapshotGraph(snapshot.Graph, a.cfg)
	if err != nil {
		return err
	}

	nextSequence := 1
	if previousSequence >= nextSequence {
		nextSequence = previousSequence + 1
	}

	a.mu.Lock()
	a.requirements = requirements
	a.replacements = replacements
	a.exclusions = exclusions
	a.floors = floors
	a.graph = graph
	a.builds = snapshot.Builds
	a.rejected = snapshot.Rejected
	a.nextSequence = nextSequence
	a.mu.Unlock()
	return nil
}

type targetKind int

const (
	targetPath targetKind = iota
	targetModule
	targetStdlib
)

var versionPattern = regexp.MustCompile(`^v([0-9]+)\.([0-9]+)\.([0-9]+)$`)

type versionParts [3]string

func parseVersion(version string) (versionParts, error) {
	match := versionPattern.FindStringSubmatch(version)
	if match == nil {
		return versionParts{}, ErrVersionMalformed
	}
	return versionParts{match[1], match[2], match[3]}, nil
}

func compareVersionParts(left, right versionParts) int {
	for i := range left {
		leftPart := strings.TrimLeft(left[i], "0")
		rightPart := strings.TrimLeft(right[i], "0")
		if leftPart == "" {
			leftPart = "0"
		}
		if rightPart == "" {
			rightPart = "0"
		}
		if len(leftPart) < len(rightPart) {
			return -1
		}
		if len(leftPart) > len(rightPart) {
			return 1
		}
		if leftPart < rightPart {
			return -1
		}
		if leftPart > rightPart {
			return 1
		}
	}
	return 0
}

func validateReplacementInput(module, target, version string, maxPathDepth int) error {
	if blank(module) || blank(target) {
		return ErrInvalidRequest
	}
	if version != "" {
		if _, err := parseVersion(version); err != nil {
			return err
		}
	}

	kind, err := classifyTarget(target, maxPathDepth)
	if err != nil {
		return err
	}
	switch kind {
	case targetPath:
		if version != "" {
			return ErrInvalidRequest
		}
	case targetModule:
		if version == "" {
			return ErrInvalidRequest
		}
	}
	return nil
}

func classifyTarget(target string, maxPathDepth int) (targetKind, error) {
	if strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") {
		cleaned := path.Clean(target)
		cleanedParts := strings.Split(cleaned, "/")
		leadingParents := 0
		for _, part := range cleanedParts {
			if part != ".." {
				break
			}
			leadingParents++
		}
		if leadingParents >= 2 {
			return targetPath, ErrPathEscape
		}

		depth := 0
		for _, part := range strings.Split(target, "/") {
			if part != "" && part != "." {
				depth++
			}
		}
		if depth > maxPathDepth {
			return targetPath, ErrPathDepth
		}
		return targetPath, nil
	}

	firstSegment := target
	if slash := strings.IndexByte(target, '/'); slash >= 0 {
		firstSegment = target[:slash]
	}
	if strings.Contains(firstSegment, ".") {
		return targetModule, nil
	}
	return targetStdlib, nil
}

func (a *GomodReplaceArbiter) validateActiveReplacements() (map[string]ReplaceRecord, error) {
	active := make(map[string]ReplaceRecord, len(a.replacements))
	for _, module := range sortedKeys(a.replacements) {
		records := a.replacements[module]
		if len(records) == 0 {
			continue
		}
		record := records[len(records)-1]
		kind, err := classifyTarget(record.Target, a.cfg.MaxPathDepth)
		if err != nil {
			return nil, err
		}
		switch kind {
		case targetStdlib:
			return nil, ErrStdlibTarget
		case targetPath:
			if record.Version != "" {
				return nil, ErrInvalidRequest
			}
		case targetModule:
			if record.Version == "" {
				return nil, ErrInvalidRequest
			}
			if _, err := parseVersion(record.Version); err != nil {
				return nil, err
			}
			if !allowedTarget(record.Target, a.cfg.AllowedPrefixes) {
				return nil, ErrTargetNotAllowed
			}
			if floor, ok := a.floors[module]; ok {
				floorParts, err := parseVersion(floor)
				if err != nil {
					return nil, ErrVersionMalformed
				}
				replacementParts, err := parseVersion(record.Version)
				if err != nil {
					return nil, ErrVersionMalformed
				}
				if compareVersionParts(replacementParts, floorParts) < 0 {
					return nil, ErrBelowSecurityFloor
				}
			}
		}
		active[module] = record
	}
	return active, nil
}

func selectHighestVersion(versions map[string]struct{}, exclusions map[string]struct{}) (string, bool, int) {
	best := ""
	bestParts := versionParts{}
	found := false
	excluded := 0

	for version := range versions {
		if exclusions != nil {
			if _, rejected := exclusions[version]; rejected {
				excluded++
				continue
			}
		}
		parts, err := parseVersion(version)
		if err != nil {
			continue
		}
		if !found {
			best = version
			bestParts = parts
			found = true
			continue
		}
		order := compareVersionParts(parts, bestParts)
		if order > 0 || (order == 0 && version < best) {
			best = version
			bestParts = parts
		}
	}
	return best, found, excluded
}

func allowedTarget(target string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(target, prefix) {
			return true
		}
	}
	return false
}

func (a *GomodReplaceArbiter) replacementCount() int {
	count := 0
	for _, records := range a.replacements {
		count += len(records)
	}
	return count
}

func (a *GomodReplaceArbiter) rejectBuild(err error) (GraphResult, error) {
	a.rejected++
	return GraphResult{}, err
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func cloneConfig(cfg ArbiterConfig) ArbiterConfig {
	cfg.AllowedPrefixes = append([]string(nil), cfg.AllowedPrefixes...)
	return cfg
}

func cloneGraph(graph *GraphResult) *GraphResult {
	if graph == nil {
		return nil
	}
	cloned := &GraphResult{
		Modules:      append([]string(nil), graph.Modules...),
		Nodes:        make(map[string]GraphNode, len(graph.Nodes)),
		Replacements: graph.Replacements,
		Excluded:     graph.Excluded,
	}
	for module, node := range graph.Nodes {
		cloned.Nodes[module] = node
	}
	return cloned
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

const (
	snapshotMagic   = "gomod-replace-arbiter"
	snapshotVersion = 1
)

type arbiterSnapshot struct {
	Magic        string          `json:"magic"`
	Version      int             `json:"version"`
	Requirements []Requirement   `json:"requirements"`
	Replacements []ReplaceRecord `json:"replacements"`
	Exclusions   []Requirement   `json:"exclusions"`
	Floors       []Requirement   `json:"floors"`
	Graph        *GraphResult    `json:"graph"`
	Builds       int             `json:"builds"`
	Rejected     int             `json:"rejected"`
}

func validateSnapshotGraph(graph *GraphResult, cfg ArbiterConfig) (*GraphResult, error) {
	if graph == nil {
		return nil, nil
	}
	if graph.Replacements < 0 || graph.Excluded < 0 {
		return nil, ErrBadSnapshot
	}
	if graph.Nodes == nil {
		graph.Nodes = make(map[string]GraphNode)
	}

	modules := sortedKeys(graph.Nodes)
	if len(graph.Modules) != len(modules) {
		return nil, ErrBadSnapshot
	}
	for i, module := range modules {
		if graph.Modules[i] != module {
			return nil, ErrBadSnapshot
		}
		node := graph.Nodes[module]
		if node.Module != module {
			return nil, ErrBadSnapshot
		}
		if _, err := parseVersion(node.Version); err != nil {
			return nil, ErrBadSnapshot
		}
		if node.Replacement != "" {
			kind, err := classifyTarget(node.Replacement, cfg.MaxPathDepth)
			if err != nil || kind == targetStdlib {
				return nil, ErrBadSnapshot
			}
		}
	}
	return cloneGraph(graph), nil
}

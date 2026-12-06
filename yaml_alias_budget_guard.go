package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while loading documents, resolving anchor generations and
// expanding aliases under a node budget.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrDocumentExists  = errors.New("document already loaded")
	ErrDocumentUnknown = errors.New("document unknown")
	ErrAliasUndefined  = errors.New("alias refers to an anchor that is not defined before it")
	ErrAliasBudget     = errors.New("per anchor reference budget exhausted")
	ErrExpansionBudget = errors.New("expanded node budget exhausted")
	ErrDepthBudget     = errors.New("expansion depth budget exhausted")
	ErrMergeNotMapping = errors.New("merge key value is not a mapping")
	ErrDuplicateKey    = errors.New("duplicate explicit key in one mapping")
	ErrBadSnapshot     = errors.New("malformed alias budget snapshot")
)

// YamlConfig carries the bounds on expanded nodes, expansion depth and
// references per anchor. Non-positive values mean no bound.
type YamlConfig struct {
	MaxExpandedNodes int
	MaxDepth         int
	MaxAliasRefs     int
}

// NodeKind is the shape of one document node.
type NodeKind string

// Document node shapes.
const (
	KindScalar   NodeKind = "scalar"
	KindMapping  NodeKind = "mapping"
	KindSequence NodeKind = "sequence"
	KindAlias    NodeKind = "alias"
)

// Pair is one mapping entry. Merge marks the merge key entry.
type Pair struct {
	Key   string
	Merge bool
	Value Node
}

// Node is one node of the document graph. Anchor defines an anchor on the
// node, Alias names the anchor an alias node refers to.
type Node struct {
	Kind   NodeKind
	Value  string
	Anchor string
	Alias  string
	Pairs  []Pair
	Items  []Node
}

// AnchorInfo reports one anchor definition generation and reference count.
type AnchorInfo struct {
	Name       string
	Generation int
	Offset     int
	Refs       int
}

// Expanded is the fully expanded document.
type Expanded struct {
	Root      Node
	NodeCount int
	MaxDepth  int
	Anchors   int
	Merges    int
}

// YamlStats reports document, expansion and budget counters.
type YamlStats struct {
	Documents     int
	Anchors       int
	Expanded      uint64
	Rejected      uint64
	ExpandedNodes uint64
}

const snapshotMagic = "gsb-batch63-yaml-alias-budget-guard"

type anchorGeneration struct {
	Name       string
	Generation int
	Offset     int
	Path       string
	Node       Node
	Refs       int
}

type anchorRecord struct {
	Name        string
	Generations []*anchorGeneration
}

type documentState struct {
	ID               string
	Root             Node
	Anchors          map[string]*anchorRecord
	AliasResolutions map[string]*anchorGeneration
	Expanded         *Expanded
}

type guardCounters struct {
	Expanded      uint64
	Rejected      uint64
	ExpandedNodes uint64
}

// YamlAliasBudgetGuard owns loaded documents, anchor generations, expansion
// budgets and merge key scopes.
type YamlAliasBudgetGuard struct {
	cfg      YamlConfig
	mu       sync.Mutex
	docs     map[string]*documentState
	counters guardCounters
}

// NewYamlAliasBudgetGuard builds an empty guard with the given bounds.
func NewYamlAliasBudgetGuard(cfg YamlConfig) *YamlAliasBudgetGuard {
	return &YamlAliasBudgetGuard{
		cfg:  cfg,
		docs: make(map[string]*documentState),
	}
}

// Config returns the bounds the guard was built with.
func (g *YamlAliasBudgetGuard) Config() YamlConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Load validates and registers one document graph.
func (g *YamlAliasBudgetGuard) Load(docID string, root Node) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if docID == "" {
		return ErrInvalidRequest
	}
	if _, exists := g.docs[docID]; exists {
		return ErrDocumentExists
	}
	if err := validateRootShape(root); err != nil {
		return err
	}

	g.docs[docID] = buildDocumentState(docID, root)
	return nil
}

// Drop removes one loaded document.
func (g *YamlAliasBudgetGuard) Drop(docID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.docs[docID]; !ok {
		return ErrDocumentUnknown
	}
	delete(g.docs, docID)
	return nil
}

// Documents returns the loaded document identifiers in ascending order.
func (g *YamlAliasBudgetGuard) Documents() []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	docs := make([]string, 0, len(g.docs))
	for docID := range g.docs {
		docs = append(docs, docID)
	}
	sort.Strings(docs)
	return docs
}

// LookupAnchor returns the anchor definition currently visible in one document.
func (g *YamlAliasBudgetGuard) LookupAnchor(docID, anchor string) (AnchorInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc, ok := g.docs[docID]
	if !ok {
		return AnchorInfo{}, false
	}
	record, ok := doc.Anchors[anchor]
	if !ok || len(record.Generations) == 0 {
		return AnchorInfo{}, false
	}
	current := record.Generations[len(record.Generations)-1]
	return AnchorInfo{
		Name:       current.Name,
		Generation: current.Generation,
		Offset:     current.Offset,
		Refs:       current.Refs,
	}, true
}

// Validate checks alias definition order and merge key targets without
// consuming any expansion budget.
func (g *YamlAliasBudgetGuard) Validate(docID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc, ok := g.docs[docID]
	if !ok {
		return ErrDocumentUnknown
	}
	return validateDocument(doc)
}

// Expand expands anchors, aliases and merge keys under the configured budgets.
func (g *YamlAliasBudgetGuard) Expand(docID string) (Expanded, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc, ok := g.docs[docID]
	if !ok {
		return Expanded{}, ErrDocumentUnknown
	}
	if doc.Expanded != nil {
		return cloneExpanded(doc.Expanded), nil
	}

	if err := validateDocument(doc); err != nil {
		g.counters.Rejected++
		return Expanded{}, err
	}

	tx := &expansionTx{
		cfg:  g.cfg,
		refs: make(map[*anchorGeneration]int),
	}
	root, err := tx.expandNode(doc, doc.Root, "", 0)
	if err != nil {
		g.counters.Rejected++
		return Expanded{}, err
	}

	result := Expanded{
		Root:      root,
		NodeCount: tx.nodeCount,
		MaxDepth:  tx.maxDepth,
		Anchors:   countAnchorDefinitions(doc),
		Merges:    tx.merges,
	}
	for generation, references := range tx.refs {
		generation.Refs += references
	}

	doc.Expanded = &result
	g.counters.Expanded++
	g.counters.ExpandedNodes += uint64(result.NodeCount)
	return cloneExpanded(&result), nil
}

// Reset clears the expansion state of one document.
func (g *YamlAliasBudgetGuard) Reset(docID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc, ok := g.docs[docID]
	if !ok {
		return ErrDocumentUnknown
	}
	doc.Expanded = nil
	for _, record := range doc.Anchors {
		for _, generation := range record.Generations {
			generation.Refs = 0
		}
	}
	return nil
}

// Stats reports document, expansion and budget counters.
func (g *YamlAliasBudgetGuard) Stats() YamlStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := YamlStats{
		Documents:     len(g.docs),
		Expanded:      g.counters.Expanded,
		Rejected:      g.counters.Rejected,
		ExpandedNodes: g.counters.ExpandedNodes,
	}
	for _, doc := range g.docs {
		stats.Anchors += countAnchorDefinitions(doc)
	}
	return stats
}

// Snapshot exports documents, anchor generations, expansion state and counters.
func (g *YamlAliasBudgetGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	docIDs := make([]string, 0, len(g.docs))
	for docID := range g.docs {
		docIDs = append(docIDs, docID)
	}
	sort.Strings(docIDs)

	snapshot := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: 1,
		Config:  g.cfg,
		Counters: snapshotCounters{
			Expanded:      g.counters.Expanded,
			Rejected:      g.counters.Rejected,
			ExpandedNodes: g.counters.ExpandedNodes,
		},
		Documents: make([]snapshotDocument, 0, len(docIDs)),
	}

	for _, docID := range docIDs {
		doc := g.docs[docID]
		documentSnapshot := snapshotDocument{
			ID:   doc.ID,
			Root: cloneNode(doc.Root),
		}

		anchorNames := make([]string, 0, len(doc.Anchors))
		for anchorName := range doc.Anchors {
			anchorNames = append(anchorNames, anchorName)
		}
		sort.Strings(anchorNames)

		for _, anchorName := range anchorNames {
			record := doc.Anchors[anchorName]
			anchorSnapshot := snapshotAnchor{
				Name:        anchorName,
				Generations: make([]snapshotGeneration, 0, len(record.Generations)),
			}
			for _, generation := range record.Generations {
				anchorSnapshot.Generations = append(anchorSnapshot.Generations, snapshotGeneration{
					Generation: generation.Generation,
					Offset:     generation.Offset,
					Path:       generation.Path,
					Node:       cloneNode(generation.Node),
					Refs:       generation.Refs,
				})
			}
			documentSnapshot.Anchors = append(documentSnapshot.Anchors, anchorSnapshot)
		}

		if doc.Expanded != nil {
			expanded := cloneExpanded(doc.Expanded)
			documentSnapshot.Expanded = &expanded
		}
		snapshot.Documents = append(snapshot.Documents, documentSnapshot)
	}

	return json.MarshalIndent(snapshot, "", "  ")
}

// Restore replaces the whole guard state from a snapshot.
func (g *YamlAliasBudgetGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != 1 || snapshot.Documents == nil {
		return ErrBadSnapshot
	}

	documents := make(map[string]*documentState, len(snapshot.Documents))
	for _, documentSnapshot := range snapshot.Documents {
		if documentSnapshot.ID == "" {
			return ErrBadSnapshot
		}
		if _, exists := documents[documentSnapshot.ID]; exists {
			return ErrBadSnapshot
		}
		if err := validateRootShape(documentSnapshot.Root); err != nil {
			return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
		}

		doc := buildDocumentState(documentSnapshot.ID, documentSnapshot.Root)
		if len(documentSnapshot.Anchors) != len(doc.Anchors) {
			return ErrBadSnapshot
		}

		for _, anchorSnapshot := range documentSnapshot.Anchors {
			record := doc.Anchors[anchorSnapshot.Name]
			if record == nil || len(anchorSnapshot.Generations) != len(record.Generations) {
				return ErrBadSnapshot
			}
			for index, generationSnapshot := range anchorSnapshot.Generations {
				generation := record.Generations[index]
				if generationSnapshot.Generation != generation.Generation ||
					generationSnapshot.Offset != generation.Offset ||
					generationSnapshot.Path != generation.Path ||
					generationSnapshot.Refs < 0 {
					return ErrBadSnapshot
				}
				generation.Refs = generationSnapshot.Refs
			}
		}

		if documentSnapshot.Expanded != nil {
			expanded := cloneExpanded(documentSnapshot.Expanded)
			doc.Expanded = &expanded
		}
		documents[doc.ID] = doc
	}

	g.cfg = snapshot.Config
	g.docs = documents
	g.counters = guardCounters{
		Expanded:      snapshot.Counters.Expanded,
		Rejected:      snapshot.Counters.Rejected,
		ExpandedNodes: snapshot.Counters.ExpandedNodes,
	}
	return nil
}

type snapshotEnvelope struct {
	Magic     string             `json:"magic"`
	Version   int                `json:"version"`
	Config    YamlConfig         `json:"config"`
	Counters  snapshotCounters   `json:"counters"`
	Documents []snapshotDocument `json:"documents"`
}

type snapshotCounters struct {
	Expanded      uint64 `json:"expanded"`
	Rejected      uint64 `json:"rejected"`
	ExpandedNodes uint64 `json:"expanded_nodes"`
}

type snapshotDocument struct {
	ID       string           `json:"id"`
	Root     Node             `json:"root"`
	Anchors  []snapshotAnchor `json:"anchors"`
	Expanded *Expanded        `json:"expanded,omitempty"`
}

type snapshotAnchor struct {
	Name        string               `json:"name"`
	Generations []snapshotGeneration `json:"generations"`
}

type snapshotGeneration struct {
	Generation int    `json:"generation"`
	Offset     int    `json:"offset"`
	Path       string `json:"path"`
	Node       Node   `json:"node"`
	Refs       int    `json:"refs"`
}

func validateRootShape(root Node) error {
	switch root.Kind {
	case KindScalar, KindMapping, KindSequence:
	default:
		return ErrInvalidRequest
	}
	return validateNodeShape(root)
}

func validateNodeShape(node Node) error {
	switch node.Kind {
	case KindScalar:
		return nil
	case KindAlias:
		if node.Alias == "" {
			return ErrInvalidRequest
		}
		return nil
	case KindMapping:
		for _, pair := range node.Pairs {
			if pair.Key == "" {
				return ErrInvalidRequest
			}
			if err := validateNodeShape(pair.Value); err != nil {
				return err
			}
		}
		return nil
	case KindSequence:
		for _, item := range node.Items {
			if err := validateNodeShape(item); err != nil {
				return err
			}
		}
		return nil
	default:
		return ErrInvalidRequest
	}
}

func mappingValuePath(parent string, pairIndex int) string {
	return parent + "/p/" + strconv.Itoa(pairIndex) + "/v"
}

func sequenceItemPath(parent string, itemIndex int) string {
	return parent + "/i/" + strconv.Itoa(itemIndex)
}

func buildDocumentState(docID string, root Node) *documentState {
	doc := &documentState{
		ID:               docID,
		Root:             cloneNode(root),
		Anchors:          make(map[string]*anchorRecord),
		AliasResolutions: make(map[string]*anchorGeneration),
	}
	visible := make(map[string]*anchorGeneration)
	offset := 0

	var indexNode func(node Node, path string)
	indexNode = func(node Node, path string) {
		nodeOffset := offset
		offset++

		if node.Anchor != "" {
			record := doc.Anchors[node.Anchor]
			if record == nil {
				record = &anchorRecord{Name: node.Anchor}
				doc.Anchors[node.Anchor] = record
			}
			generation := &anchorGeneration{
				Name:       node.Anchor,
				Generation: len(record.Generations) + 1,
				Offset:     nodeOffset,
				Path:       path,
				Node:       cloneNode(node),
			}
			record.Generations = append(record.Generations, generation)
			visible[node.Anchor] = generation
		}

		switch node.Kind {
		case KindAlias:
			if generation, ok := visible[node.Alias]; ok {
				doc.AliasResolutions[path] = generation
			}
		case KindMapping:
			for index, pair := range node.Pairs {
				indexNode(pair.Value, mappingValuePath(path, index))
			}
		case KindSequence:
			for index, item := range node.Items {
				indexNode(item, sequenceItemPath(path, index))
			}
		}
	}

	indexNode(doc.Root, "")
	return doc
}

func validateDocument(doc *documentState) error {
	return validateNodeSemantics(doc, doc.Root, "")
}

func validateNodeSemantics(doc *documentState, node Node, path string) error {
	switch node.Kind {
	case KindAlias:
		if _, ok := doc.AliasResolutions[path]; !ok {
			return ErrAliasUndefined
		}
		return nil
	case KindMapping:
		explicitKeys := make(map[string]struct{})
		for index, pair := range node.Pairs {
			childPath := mappingValuePath(path, index)
			if !pair.Merge {
				if _, exists := explicitKeys[pair.Key]; exists {
					return ErrDuplicateKey
				}
				explicitKeys[pair.Key] = struct{}{}
			}
			if pair.Merge {
				if err := validateMergeTarget(doc, pair.Value, childPath); err != nil {
					return err
				}
			}
			if err := validateNodeSemantics(doc, pair.Value, childPath); err != nil {
				return err
			}
		}
		return nil
	case KindSequence:
		for index, item := range node.Items {
			if err := validateNodeSemantics(doc, item, sequenceItemPath(path, index)); err != nil {
				return err
			}
		}
		return nil
	default:
		return nil
	}
}

func validateMergeTarget(doc *documentState, value Node, path string) error {
	target := value
	if value.Kind == KindAlias {
		generation, ok := doc.AliasResolutions[path]
		if !ok {
			return ErrAliasUndefined
		}
		target = generation.Node
	}
	if target.Kind != KindMapping {
		return ErrMergeNotMapping
	}
	return nil
}

type expansionTx struct {
	cfg       YamlConfig
	nodeCount int
	maxDepth  int
	merges    int
	refs      map[*anchorGeneration]int
}

func (tx *expansionTx) charge(depth int) error {
	tx.nodeCount++
	if depth > tx.maxDepth {
		tx.maxDepth = depth
	}
	if tx.cfg.MaxExpandedNodes > 0 && tx.nodeCount > tx.cfg.MaxExpandedNodes {
		return ErrExpansionBudget
	}
	if tx.cfg.MaxDepth > 0 && depth > tx.cfg.MaxDepth {
		return ErrDepthBudget
	}
	return nil
}

func (tx *expansionTx) reference(generation *anchorGeneration) error {
	references := tx.refs[generation] + 1
	if tx.cfg.MaxAliasRefs > 0 && references > tx.cfg.MaxAliasRefs {
		return ErrAliasBudget
	}
	tx.refs[generation] = references
	return nil
}

func (tx *expansionTx) expandNode(doc *documentState, node Node, path string, depth int) (Node, error) {
	if node.Kind == KindAlias {
		generation := doc.AliasResolutions[path]
		if generation == nil {
			return Node{}, ErrAliasUndefined
		}
		if err := tx.reference(generation); err != nil {
			return Node{}, err
		}
		return tx.expandNode(doc, generation.Node, generation.Path, depth)
	}

	if err := tx.charge(depth); err != nil {
		return Node{}, err
	}

	switch node.Kind {
	case KindScalar:
		return Node{Kind: KindScalar, Value: node.Value}, nil
	case KindSequence:
		result := Node{Kind: KindSequence}
		if len(node.Items) > 0 {
			result.Items = make([]Node, 0, len(node.Items))
		}
		for index, item := range node.Items {
			expanded, err := tx.expandNode(doc, item, sequenceItemPath(path, index), depth+1)
			if err != nil {
				return Node{}, err
			}
			result.Items = append(result.Items, expanded)
		}
		return result, nil
	case KindMapping:
		return tx.expandMapping(doc, node, path, depth)
	default:
		return Node{}, ErrInvalidRequest
	}
}

func (tx *expansionTx) expandMapping(doc *documentState, node Node, path string, depth int) (Node, error) {
	result := Node{Kind: KindMapping}
	pairs := make([]Pair, 0, len(node.Pairs))
	emittedKeys := make(map[string]struct{})

	for index, pair := range node.Pairs {
		if pair.Merge {
			continue
		}
		if _, exists := emittedKeys[pair.Key]; exists {
			return Node{}, ErrDuplicateKey
		}
		childPath := mappingValuePath(path, index)
		value, err := tx.expandNode(doc, pair.Value, childPath, depth+1)
		if err != nil {
			return Node{}, err
		}
		emittedKeys[pair.Key] = struct{}{}
		pairs = append(pairs, Pair{Key: pair.Key, Value: value})
	}

	for index, pair := range node.Pairs {
		if !pair.Merge {
			continue
		}
		tx.merges++
		source, sourcePath, err := tx.mergeSource(doc, pair, path, index)
		if err != nil {
			return Node{}, err
		}

		for sourceIndex, sourcePair := range source.Pairs {
			if _, exists := emittedKeys[sourcePair.Key]; exists {
				continue
			}
			sourceChildPath := mappingValuePath(sourcePath, sourceIndex)
			value, err := tx.expandNode(doc, sourcePair.Value, sourceChildPath, depth+1)
			if err != nil {
				return Node{}, err
			}
			emittedKeys[sourcePair.Key] = struct{}{}
			pairs = append(pairs, Pair{Key: sourcePair.Key, Value: value})
		}
	}

	result.Pairs = pairs
	return result, nil
}

func (tx *expansionTx) mergeSource(doc *documentState, pair Pair, parentPath string, pairIndex int) (Node, string, error) {
	mergePath := mappingValuePath(parentPath, pairIndex)
	if pair.Value.Kind == KindAlias {
		generation := doc.AliasResolutions[mergePath]
		if generation == nil {
			return Node{}, "", ErrAliasUndefined
		}
		if err := tx.reference(generation); err != nil {
			return Node{}, "", err
		}
		if generation.Node.Kind != KindMapping {
			return Node{}, "", ErrMergeNotMapping
		}
		return generation.Node, generation.Path, nil
	}
	if pair.Value.Kind != KindMapping {
		return Node{}, "", ErrMergeNotMapping
	}
	return pair.Value, mergePath, nil
}

func countAnchorDefinitions(doc *documentState) int {
	count := 0
	for _, record := range doc.Anchors {
		count += len(record.Generations)
	}
	return count
}

func cloneNode(node Node) Node {
	cloned := node
	if node.Pairs != nil {
		cloned.Pairs = make([]Pair, len(node.Pairs))
		for index, pair := range node.Pairs {
			cloned.Pairs[index] = pair
			cloned.Pairs[index].Value = cloneNode(pair.Value)
		}
	}
	if node.Items != nil {
		cloned.Items = make([]Node, len(node.Items))
		for index, item := range node.Items {
			cloned.Items[index] = cloneNode(item)
		}
	}
	return cloned
}

func cloneExpanded(expanded *Expanded) Expanded {
	cloned := *expanded
	cloned.Root = cloneNode(expanded.Root)
	return cloned
}

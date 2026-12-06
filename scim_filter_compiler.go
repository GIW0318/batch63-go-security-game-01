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

	root *predicateNode
}

// FilterStats reports compile and evaluation counters.
type FilterStats struct {
	Compiled  int
	Rejected  int
	Evaluated int
}

type nodeKind uint8

const (
	nodeComparison nodeKind = iota
	nodeNot
	nodeAnd
	nodeOr
)

type predicateNode struct {
	kind nodeKind

	op        string
	attribute string
	value     string
	caseExact bool
	left      *predicateNode
	right     *predicateNode

	nodes int
	depth int
}

// ScimFilterCompiler compiles SCIM filter expressions against a registered
// attribute schema and evaluates them against resource attributes.
type ScimFilterCompiler struct {
	cfg FilterConfig
	mu  sync.Mutex

	attributes map[string]AttributeSchema
	stats      FilterStats
}

// NewScimFilterCompiler builds an empty compiler with the given budget.
func NewScimFilterCompiler(cfg FilterConfig) *ScimFilterCompiler {
	return &ScimFilterCompiler{
		cfg:        cfg,
		attributes: make(map[string]AttributeSchema),
	}
}

// Config returns the budget the compiler was built with.
func (c *ScimFilterCompiler) Config() FilterConfig {
	return c.cfg
}

// RegisterAttribute adds one attribute schema.
func (c *ScimFilterCompiler) RegisterAttribute(schema AttributeSchema) error {
	if strings.TrimSpace(schema.Name) == "" {
		return ErrInvalidRequest
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if existing, ok := c.attributes[schema.Name]; ok {
		if existing == schema {
			return nil
		}
		return ErrAttributeExists
	}
	c.attributes[schema.Name] = schema
	return nil
}

// Schema returns the registered schema of one attribute.
func (c *ScimFilterCompiler) Schema(name string) (AttributeSchema, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return lookupSchema(c.attributes, name)
}

// Attributes returns the sorted registered attribute names.
func (c *ScimFilterCompiler) Attributes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	names := make([]string, 0, len(c.attributes))
	for name := range c.attributes {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Compile parses one filter expression, checks it against the schema and the
// budget, and returns the compiled predicate tree.
func (c *ScimFilterCompiler) Compile(expression string) (CompiledFilter, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	root, err := parseFilter(expression)
	if err != nil {
		c.stats.Rejected++
		return CompiledFilter{}, err
	}

	budget := c.cfg.Budget
	if budget.MaxNodes > 0 && root.nodes > budget.MaxNodes {
		c.stats.Rejected++
		return CompiledFilter{}, ErrNodeBudget
	}
	if budget.MaxDepth > 0 && root.depth > budget.MaxDepth {
		c.stats.Rejected++
		return CompiledFilter{}, ErrDepthBudget
	}

	attributeNames := make(map[string]struct{})
	if err := resolveAttributes(root, c.attributes, attributeNames); err != nil {
		c.stats.Rejected++
		return CompiledFilter{}, err
	}

	attrs := make([]string, 0, len(attributeNames))
	for name := range attributeNames {
		attrs = append(attrs, name)
	}
	sort.Strings(attrs)

	c.stats.Compiled++
	return CompiledFilter{
		Expression: expression,
		Nodes:      root.nodes,
		Depth:      root.depth,
		Attributes: attrs,
		root:       root,
	}, nil
}

// Evaluate evaluates one compiled filter against resource attributes.
func (c *ScimFilterCompiler) Evaluate(filter CompiledFilter, attrs map[string]string) (bool, error) {
	if filter.root == nil || filter.Expression == "" {
		return false, ErrInvalidRequest
	}

	matches, err := evaluateNode(filter.root, attrs)
	if err != nil {
		return false, err
	}

	c.mu.Lock()
	c.stats.Evaluated++
	c.mu.Unlock()
	return matches, nil
}

// Stats reports compiled, rejected and evaluated counters.
func (c *ScimFilterCompiler) Stats() FilterStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

const snapshotVersion = 1

type snapshotPayload struct {
	Version    int               `json:"version"`
	Attributes []AttributeSchema `json:"attributes"`
	Stats      FilterStats       `json:"stats"`
}

type rawSnapshotPayload struct {
	Version    *int               `json:"version"`
	Attributes *[]AttributeSchema `json:"attributes"`
	Stats      *FilterStats       `json:"stats"`
}

// Snapshot exports the attribute schema and the counters.
func (c *ScimFilterCompiler) Snapshot() ([]byte, error) {
	c.mu.Lock()
	attrs := make([]AttributeSchema, 0, len(c.attributes))
	for _, schema := range c.attributes {
		attrs = append(attrs, schema)
	}
	stats := c.stats
	c.mu.Unlock()

	sort.Slice(attrs, func(i, j int) bool {
		return attrs[i].Name < attrs[j].Name
	})

	data, err := json.Marshal(snapshotPayload{
		Version:    snapshotVersion,
		Attributes: attrs,
		Stats:      stats,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole compiler state from a snapshot.
func (c *ScimFilterCompiler) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	payload, ok := decodeSnapshot(data)
	if !ok {
		return ErrBadSnapshot
	}

	attributes := make(map[string]AttributeSchema, len(payload.Attributes))
	for _, schema := range payload.Attributes {
		if strings.TrimSpace(schema.Name) == "" {
			return ErrBadSnapshot
		}
		if _, exists := attributes[schema.Name]; exists {
			return ErrBadSnapshot
		}
		attributes[schema.Name] = schema
	}

	c.mu.Lock()
	c.attributes = attributes
	c.stats = payload.Stats
	c.mu.Unlock()
	return nil
}

func decodeSnapshot(data []byte) (snapshotPayload, bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var raw rawSnapshotPayload
	if err := decoder.Decode(&raw); err != nil {
		return snapshotPayload{}, false
	}
	if raw.Version == nil || *raw.Version != snapshotVersion ||
		raw.Attributes == nil || raw.Stats == nil {
		return snapshotPayload{}, false
	}
	if raw.Stats.Compiled < 0 || raw.Stats.Rejected < 0 || raw.Stats.Evaluated < 0 {
		return snapshotPayload{}, false
	}

	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return snapshotPayload{}, false
	}

	return snapshotPayload{
		Version:    *raw.Version,
		Attributes: *raw.Attributes,
		Stats:      *raw.Stats,
	}, true
}

func lookupSchema(attributes map[string]AttributeSchema, name string) (AttributeSchema, bool) {
	if schema, ok := attributes[name]; ok {
		return schema, true
	}

	var candidates []string
	for registeredName, schema := range attributes {
		if !schema.CaseExact && asciiEqualFold(registeredName, name) {
			candidates = append(candidates, registeredName)
		}
	}
	if len(candidates) == 0 {
		return AttributeSchema{}, false
	}
	sort.Strings(candidates)
	return attributes[candidates[0]], true
}

func resolveAttributes(node *predicateNode, attributes map[string]AttributeSchema, names map[string]struct{}) error {
	if node == nil {
		return ErrSyntax
	}

	switch node.kind {
	case nodeComparison:
		schema, ok := lookupSchema(attributes, node.attribute)
		if !ok {
			return ErrUnknownAttribute
		}
		if !schema.Filterable {
			return ErrNotFilterable
		}
		node.attribute = schema.Name
		node.caseExact = schema.CaseExact
		names[schema.Name] = struct{}{}
		return nil
	case nodeNot:
		return resolveAttributes(node.left, attributes, names)
	case nodeAnd, nodeOr:
		if err := resolveAttributes(node.left, attributes, names); err != nil {
			return err
		}
		return resolveAttributes(node.right, attributes, names)
	default:
		return ErrSyntax
	}
}

func evaluateNode(node *predicateNode, attrs map[string]string) (bool, error) {
	if node == nil {
		return false, ErrInvalidRequest
	}

	switch node.kind {
	case nodeComparison:
		return evaluateComparison(node, attrs), nil
	case nodeNot:
		value, err := evaluateNode(node.left, attrs)
		if err != nil {
			return false, err
		}
		return !value, nil
	case nodeAnd:
		left, err := evaluateNode(node.left, attrs)
		if err != nil {
			return false, err
		}
		if !left {
			return false, nil
		}
		return evaluateNode(node.right, attrs)
	case nodeOr:
		left, err := evaluateNode(node.left, attrs)
		if err != nil {
			return false, err
		}
		if left {
			return true, nil
		}
		return evaluateNode(node.right, attrs)
	default:
		return false, ErrInvalidRequest
	}
}

func evaluateComparison(node *predicateNode, attrs map[string]string) bool {
	resourceValue, ok := lookupResourceValue(attrs, node.attribute, node.caseExact)
	if !ok {
		return false
	}

	switch node.op {
	case "eq":
		if node.caseExact {
			return resourceValue == node.value
		}
		return asciiEqualFold(resourceValue, node.value)
	case "ne":
		if node.caseExact {
			return resourceValue != node.value
		}
		return !asciiEqualFold(resourceValue, node.value)
	case "co":
		if node.caseExact {
			return strings.Contains(resourceValue, node.value)
		}
		return strings.Contains(foldASCII(resourceValue), foldASCII(node.value))
	case "sw":
		if node.caseExact {
			return strings.HasPrefix(resourceValue, node.value)
		}
		return strings.HasPrefix(foldASCII(resourceValue), foldASCII(node.value))
	default:
		return false
	}
}

func lookupResourceValue(attrs map[string]string, name string, caseExact bool) (string, bool) {
	if value, ok := attrs[name]; ok {
		return value, true
	}
	if caseExact {
		return "", false
	}

	bestKey := ""
	bestValue := ""
	found := false
	for key, value := range attrs {
		if !asciiEqualFold(key, name) {
			continue
		}
		if !found || key < bestKey {
			found = true
			bestKey = key
			bestValue = value
		}
	}
	return bestValue, found
}

func asciiEqualFold(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := 0; i < len(left); i++ {
		a, b := left[i], right[i]
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if a != b {
			return false
		}
	}
	return true
}

func foldASCII(value string) string {
	folded := []byte(value)
	changed := false
	for i, ch := range folded {
		if ch >= 'A' && ch <= 'Z' {
			folded[i] = ch + ('a' - 'A')
			changed = true
		}
	}
	if !changed {
		return value
	}
	return string(folded)
}

type tokenKind uint8

const (
	tokenEOF tokenKind = iota
	tokenWord
	tokenString
	tokenLParen
	tokenRParen
)

type token struct {
	kind tokenKind
	text string
}

type lexer struct {
	input         string
	pos           int
	needSeparator bool
}

func parseFilter(expression string) (*predicateNode, error) {
	tokens, err := lexFilter(expression)
	if err != nil {
		return nil, ErrSyntax
	}

	parser := filterParser{tokens: tokens}
	node, err := parser.parseOr()
	if err != nil {
		return nil, ErrSyntax
	}
	if parser.peek().kind != tokenEOF {
		return nil, ErrSyntax
	}
	return node, nil
}

func lexFilter(expression string) ([]token, error) {
	l := lexer{input: expression}
	var tokens []token
	for {
		tok, err := l.next()
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, tok)
		if tok.kind == tokenEOF {
			return tokens, nil
		}
	}
}

func (l *lexer) next() (token, error) {
	skippedSpace := false
	for l.pos < len(l.input) && isFilterSpace(l.input[l.pos]) {
		l.pos++
		skippedSpace = true
	}
	if skippedSpace {
		l.needSeparator = false
	}
	if l.pos >= len(l.input) {
		return token{kind: tokenEOF}, nil
	}

	ch := l.input[l.pos]
	if ch != '(' && ch != ')' && l.needSeparator {
		return token{}, ErrSyntax
	}

	switch ch {
	case '(':
		l.pos++
		l.needSeparator = false
		return token{kind: tokenLParen, text: "("}, nil
	case ')':
		l.pos++
		l.needSeparator = false
		return token{kind: tokenRParen, text: ")"}, nil
	case '"':
		value, err := l.scanString()
		if err != nil {
			return token{}, err
		}
		l.needSeparator = true
		return token{kind: tokenString, text: value}, nil
	default:
		start := l.pos
		for l.pos < len(l.input) {
			current := l.input[l.pos]
			if isFilterSpace(current) || current == '(' || current == ')' || current == '"' {
				break
			}
			l.pos++
		}
		if l.pos == start {
			return token{}, ErrSyntax
		}
		l.needSeparator = true
		return token{kind: tokenWord, text: l.input[start:l.pos]}, nil
	}
}

func (l *lexer) scanString() (string, error) {
	start := l.pos
	l.pos++
	escaped := false
	for l.pos < len(l.input) {
		ch := l.input[l.pos]
		if escaped {
			escaped = false
			l.pos++
			continue
		}
		if ch == '\\' {
			escaped = true
			l.pos++
			continue
		}
		if ch == '"' {
			l.pos++
			raw := l.input[start:l.pos]
			var value string
			if err := json.Unmarshal([]byte(raw), &value); err != nil {
				return "", ErrSyntax
			}
			return value, nil
		}
		l.pos++
	}
	return "", ErrSyntax
}

func isFilterSpace(ch byte) bool {
	switch ch {
	case ' ', '\t', '\n', '\r', '\v', '\f':
		return true
	default:
		return false
	}
}

type filterParser struct {
	tokens []token
	pos    int
}

func (p *filterParser) peek() token {
	if p.pos >= len(p.tokens) {
		return token{kind: tokenEOF}
	}
	return p.tokens[p.pos]
}

func (p *filterParser) take() token {
	tok := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return tok
}

func (p *filterParser) parseOr() (*predicateNode, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokenWord && p.peek().text == "or" {
		p.take()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = makeBinaryNode(nodeOr, left, right)
	}
	return left, nil
}

func (p *filterParser) parseAnd() (*predicateNode, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokenWord && p.peek().text == "and" {
		p.take()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = makeBinaryNode(nodeAnd, left, right)
	}
	return left, nil
}

func (p *filterParser) parseUnary() (*predicateNode, error) {
	if p.peek().kind == tokenWord && p.peek().text == "not" {
		p.take()
		child, err := p.parsePrimary()
		if err != nil {
			return nil, err
		}
		return &predicateNode{
			kind:  nodeNot,
			left:  child,
			nodes: child.nodes + 1,
			depth: child.depth + 1,
		}, nil
	}
	return p.parsePrimary()
}

func (p *filterParser) parsePrimary() (*predicateNode, error) {
	if p.peek().kind == tokenLParen {
		p.take()
		node, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokenRParen {
			return nil, ErrSyntax
		}
		p.take()
		return node, nil
	}
	return p.parseComparison()
}

func (p *filterParser) parseComparison() (*predicateNode, error) {
	attribute := p.take()
	if attribute.kind != tokenWord {
		return nil, ErrSyntax
	}

	operator := p.take()
	if operator.kind != tokenWord || !validOperator(operator.text) {
		return nil, ErrSyntax
	}

	value := p.take()
	if value.kind != tokenString {
		return nil, ErrSyntax
	}

	return &predicateNode{
		kind:      nodeComparison,
		op:        operator.text,
		attribute: attribute.text,
		value:     value.text,
		nodes:     1,
		depth:     1,
	}, nil
}

func makeBinaryNode(kind nodeKind, left, right *predicateNode) *predicateNode {
	depth := left.depth
	if right.depth > depth {
		depth = right.depth
	}
	return &predicateNode{
		kind:  kind,
		left:  left,
		right: right,
		nodes: left.nodes + right.nodes + 1,
		depth: depth + 1,
	}
}

func validOperator(operator string) bool {
	switch operator {
	case "eq", "ne", "co", "sw":
		return true
	default:
		return false
	}
}

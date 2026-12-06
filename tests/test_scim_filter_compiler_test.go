package task

import (
	"errors"
	"testing"

	impl "gsb/batch63-go-safety-auth-20"
)

func newCompiler(maxNodes, maxDepth int) *impl.ScimFilterCompiler {
	return impl.NewScimFilterCompiler(impl.FilterConfig{Budget: impl.FilterBudget{MaxNodes: maxNodes, MaxDepth: maxDepth}})
}

func mustAttr(t *testing.T, c *impl.ScimFilterCompiler, schema impl.AttributeSchema) {
	t.Helper()
	if err := c.RegisterAttribute(schema); err != nil {
		t.Fatalf("RegisterAttribute(%+v) failed: %v", schema, err)
	}
}

func mustCompile(t *testing.T, c *impl.ScimFilterCompiler, expression string) impl.CompiledFilter {
	t.Helper()
	filter, err := c.Compile(expression)
	if err != nil {
		t.Fatalf("Compile(%q) failed: %v", expression, err)
	}
	return filter
}

func equalStringSlice(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestRegisterAttributeValidation(t *testing.T) {
	c := newCompiler(8, 4)
	if err := c.RegisterAttribute(impl.AttributeSchema{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank attribute error = %v, want ErrInvalidRequest", err)
	}
	mustAttr(t, c, impl.AttributeSchema{Name: "userName"})
	if err := c.RegisterAttribute(impl.AttributeSchema{Name: "userName"}); err != nil {
		t.Fatalf("repeated identical schema failed: %v", err)
	}
	if err := c.RegisterAttribute(impl.AttributeSchema{Name: "userName", CaseExact: true}); !errors.Is(err, impl.ErrAttributeExists) {
		t.Fatalf("conflicting schema error = %v, want ErrAttributeExists", err)
	}
	schema, ok := c.Schema("userName")
	if !ok || schema.CaseExact || schema.Filterable {
		t.Fatalf("stored schema = %+v/%v, want the first registration", schema, ok)
	}
}

func TestAttributesSortedAndSchemaLookup(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "userName", Filterable: true})
	mustAttr(t, c, impl.AttributeSchema{Name: "active", Filterable: true})
	mustAttr(t, c, impl.AttributeSchema{Name: "displayName", Filterable: true})
	if got := c.Attributes(); !equalStringSlice(got, []string{"active", "displayName", "userName"}) {
		t.Fatalf("Attributes = %v, want [active displayName userName]", got)
	}
	schema, ok := c.Schema("active")
	if !ok || !schema.Filterable {
		t.Fatalf("Schema(active) = %+v/%v, want a filterable attribute", schema, ok)
	}
	if _, ok := c.Schema("missing"); ok {
		t.Fatal("Schema of an unknown attribute reported a hit")
	}
}

func TestCompileSimplePredicate(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "userName", Filterable: true})
	filter := mustCompile(t, c, `userName eq "alice"`)
	if filter.Expression != `userName eq "alice"` {
		t.Fatalf("expression = %q", filter.Expression)
	}
	if filter.Nodes != 1 || filter.Depth != 1 {
		t.Fatalf("metrics = nodes %d depth %d, want 1/1", filter.Nodes, filter.Depth)
	}
	if !equalStringSlice(filter.Attributes, []string{"userName"}) {
		t.Fatalf("attributes = %v, want [userName]", filter.Attributes)
	}
	if stats := c.Stats(); stats.Compiled != 1 || stats.Rejected != 0 {
		t.Fatalf("stats after one compile = %+v", stats)
	}
}

func TestCompileUnknownAttributeRejected(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "userName", Filterable: true})
	if _, err := c.Compile(`nickName eq "x"`); !errors.Is(err, impl.ErrUnknownAttribute) {
		t.Fatalf("unknown attribute error = %v, want ErrUnknownAttribute", err)
	}
	stats := c.Stats()
	if stats.Compiled != 0 || stats.Rejected != 1 {
		t.Fatalf("stats after unknown attribute = %+v", stats)
	}
}

func TestCompileNonFilterableRejected(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "password"})
	if _, err := c.Compile(`password eq "secret"`); !errors.Is(err, impl.ErrNotFilterable) {
		t.Fatalf("non-filterable attribute error = %v, want ErrNotFilterable", err)
	}
	if stats := c.Stats(); stats.Rejected != 1 || stats.Compiled != 0 {
		t.Fatalf("stats after non-filterable attribute = %+v", stats)
	}
}

func TestCompileSyntaxErrors(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "userName", Filterable: true})
	mustAttr(t, c, impl.AttributeSchema{Name: "active", Filterable: true})
	bad := []string{
		`userName eq alice`,
		`userName xx "alice"`,
		`userName eq "alice" and`,
		`(userName eq "alice"`,
		`userName eq "alice")`,
	}
	for _, expression := range bad {
		if _, err := c.Compile(expression); !errors.Is(err, impl.ErrSyntax) {
			t.Fatalf("Compile(%q) error = %v, want ErrSyntax", expression, err)
		}
	}
	if stats := c.Stats(); stats.Rejected != len(bad) || stats.Compiled != 0 {
		t.Fatalf("stats after syntax errors = %+v", stats)
	}
}

func TestCompileLogicalTreeMetrics(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "userName", Filterable: true})
	mustAttr(t, c, impl.AttributeSchema{Name: "displayName", Filterable: true})
	mustAttr(t, c, impl.AttributeSchema{Name: "active", Filterable: true})
	filter := mustCompile(t, c, `userName eq "a" and (displayName co "b" or not active eq "true")`)
	if filter.Nodes != 6 {
		t.Fatalf("nodes = %d, want 6", filter.Nodes)
	}
	if filter.Depth != 4 {
		t.Fatalf("depth = %d, want 4", filter.Depth)
	}
	if !equalStringSlice(filter.Attributes, []string{"active", "displayName", "userName"}) {
		t.Fatalf("attributes = %v", filter.Attributes)
	}
}

func TestNodeBudgetRejected(t *testing.T) {
	c := newCompiler(3, 0)
	mustAttr(t, c, impl.AttributeSchema{Name: "userName", Filterable: true})
	mustAttr(t, c, impl.AttributeSchema{Name: "displayName", Filterable: true})
	mustCompile(t, c, `userName eq "a" and displayName eq "b"`)
	if _, err := c.Compile(`userName eq "a" or displayName eq "b" and userName eq "c"`); !errors.Is(err, impl.ErrNodeBudget) {
		t.Fatalf("node budget error = %v, want ErrNodeBudget", err)
	}
	stats := c.Stats()
	if stats.Compiled != 1 || stats.Rejected != 1 {
		t.Fatalf("stats at node budget = %+v", stats)
	}
}

func TestDepthBudgetRejected(t *testing.T) {
	c := newCompiler(0, 2)
	mustAttr(t, c, impl.AttributeSchema{Name: "userName", Filterable: true})
	mustAttr(t, c, impl.AttributeSchema{Name: "displayName", Filterable: true})
	mustCompile(t, c, `userName eq "a" and displayName eq "b"`)
	if _, err := c.Compile(`userName eq "a" and (displayName eq "b" or userName eq "c")`); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("depth budget error = %v, want ErrDepthBudget", err)
	}
	if stats := c.Stats(); stats.Rejected != 1 || stats.Compiled != 1 {
		t.Fatalf("stats at depth budget = %+v", stats)
	}
}

func TestEvaluateEqualityCaseSensitivity(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "userName", Filterable: true})
	mustAttr(t, c, impl.AttributeSchema{Name: "code", Filterable: true, CaseExact: true})
	loose := mustCompile(t, c, `userName eq "ALICE"`)
	ok, err := c.Evaluate(loose, map[string]string{"userName": "alice"})
	if err != nil || !ok {
		t.Fatalf("case-insensitive equality = %v/%v, want true", ok, err)
	}
	strict := mustCompile(t, c, `code eq "ALICE"`)
	ok, err = c.Evaluate(strict, map[string]string{"code": "alice"})
	if err != nil || ok {
		t.Fatalf("case-exact equality = %v/%v, want false", ok, err)
	}
	exact := mustCompile(t, c, `code eq "alice"`)
	ok, err = c.Evaluate(exact, map[string]string{"code": "alice"})
	if err != nil || !ok {
		t.Fatalf("matching case-exact equality = %v/%v, want true", ok, err)
	}
}

func TestEvaluateContainsAndPrefix(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "displayName", Filterable: true})
	mustAttr(t, c, impl.AttributeSchema{Name: "code", Filterable: true, CaseExact: true})
	contains := mustCompile(t, c, `displayName co "li"`)
	ok, err := c.Evaluate(contains, map[string]string{"displayName": "Xiao Li"})
	if err != nil || !ok {
		t.Fatalf("case-insensitive contains = %v/%v, want true", ok, err)
	}
	prefix := mustCompile(t, c, `displayName sw "xi"`)
	ok, err = c.Evaluate(prefix, map[string]string{"displayName": "Xiao Li"})
	if err != nil || !ok {
		t.Fatalf("case-insensitive prefix = %v/%v, want true", ok, err)
	}
	strictPrefix := mustCompile(t, c, `code sw "AB"`)
	ok, err = c.Evaluate(strictPrefix, map[string]string{"code": "abc"})
	if err != nil || ok {
		t.Fatalf("case-exact prefix = %v/%v, want false", ok, err)
	}
	matchingPrefix := mustCompile(t, c, `code sw "ab"`)
	ok, err = c.Evaluate(matchingPrefix, map[string]string{"code": "abc"})
	if err != nil || !ok {
		t.Fatalf("matching case-exact prefix = %v/%v, want true", ok, err)
	}
}

func TestEvaluateMissingAttributeIsFalse(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "displayName", Filterable: true})
	equality := mustCompile(t, c, `displayName eq "x"`)
	ok, err := c.Evaluate(equality, map[string]string{})
	if err != nil || ok {
		t.Fatalf("equality on a missing attribute = %v/%v, want false", ok, err)
	}
	negated := mustCompile(t, c, `not displayName eq "x"`)
	ok, err = c.Evaluate(negated, map[string]string{})
	if err != nil || !ok {
		t.Fatalf("negated equality on a missing attribute = %v/%v, want true", ok, err)
	}
	other := mustCompile(t, c, `displayName ne "x"`)
	ok, err = c.Evaluate(other, map[string]string{"other": "x"})
	if err != nil || ok {
		t.Fatalf("inequality on a missing attribute = %v/%v, want false", ok, err)
	}
}

func TestEvaluateLogicalOperators(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "userName", Filterable: true})
	mustAttr(t, c, impl.AttributeSchema{Name: "active", Filterable: true})
	filter := mustCompile(t, c, `userName eq "alice" or (userName eq "bob" and not active eq "false")`)
	cases := []struct {
		name  string
		attrs map[string]string
		want  bool
	}{
		{"alice", map[string]string{"userName": "alice", "active": "true"}, true},
		{"bob active", map[string]string{"userName": "bob", "active": "true"}, true},
		{"bob inactive", map[string]string{"userName": "bob", "active": "false"}, false},
		{"carol", map[string]string{"userName": "carol", "active": "true"}, false},
	}
	for _, tc := range cases {
		ok, err := c.Evaluate(filter, tc.attrs)
		if err != nil || ok != tc.want {
			t.Fatalf("Evaluate(%s) = %v/%v, want %v", tc.name, ok, err, tc.want)
		}
	}
}

func TestStatsAndSnapshotRestore(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "userName", Filterable: true})
	mustAttr(t, c, impl.AttributeSchema{Name: "displayName", Filterable: true})
	first := mustCompile(t, c, `userName eq "alice"`)
	mustCompile(t, c, `displayName sw "Li"`)
	if _, err := c.Compile(`nickName eq "x"`); !errors.Is(err, impl.ErrUnknownAttribute) {
		t.Fatalf("unknown attribute error = %v, want ErrUnknownAttribute", err)
	}
	if _, err := c.Compile(`userName eq`); !errors.Is(err, impl.ErrSyntax) {
		t.Fatalf("syntax error = %v, want ErrSyntax", err)
	}
	if ok, err := c.Evaluate(first, map[string]string{"userName": "alice"}); err != nil || !ok {
		t.Fatalf("Evaluate before snapshot = %v/%v", ok, err)
	}
	want := impl.FilterStats{Compiled: 2, Rejected: 2, Evaluated: 1}
	if stats := c.Stats(); stats != want {
		t.Fatalf("stats = %+v, want %+v", stats, want)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCompiler(8, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != c.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), c.Config())
	}
	if restored.Stats() != want {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), want)
	}
	if got := restored.Attributes(); !equalStringSlice(got, []string{"displayName", "userName"}) {
		t.Fatalf("restored attributes = %v", got)
	}
	schema, ok := restored.Schema("userName")
	if !ok || !schema.Filterable {
		t.Fatalf("restored schema = %+v/%v", schema, ok)
	}
	rebuilt := mustCompile(t, restored, `userName eq "alice"`)
	if ok, err := restored.Evaluate(rebuilt, map[string]string{"userName": "alice"}); err != nil || !ok {
		t.Fatalf("Evaluate after restore = %v/%v", ok, err)
	}
	if _, err := restored.Compile(`nickName eq "x"`); !errors.Is(err, impl.ErrUnknownAttribute) {
		t.Fatalf("unknown attribute after restore error = %v, want ErrUnknownAttribute", err)
	}
	if stats := restored.Stats(); stats.Rejected != 3 {
		t.Fatalf("stats after restore and rejection = %+v, want three rejections", stats)
	}
}

func TestRestoreRejectsMalformedKeepsState(t *testing.T) {
	c := newCompiler(8, 4)
	mustAttr(t, c, impl.AttributeSchema{Name: "userName", Filterable: true})
	filter := mustCompile(t, c, `userName eq "alice"`)
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if stats := c.Stats(); stats.Compiled != 1 || stats.Rejected != 0 {
		t.Fatalf("stats after rejected restore = %+v", stats)
	}
	if ok, err := c.Evaluate(filter, map[string]string{"userName": "alice"}); err != nil || !ok {
		t.Fatalf("Evaluate after rejected restore = %v/%v, want true", ok, err)
	}
}

package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-net-05"
)

func newSelector() *impl.SvcbBindingSelector {
	return impl.NewSvcbBindingSelector(impl.SelectorConfig{
		KnownKeys:    []string{"alpn", "port", "ipv4hint"},
		MaxAliasHops: 4,
	})
}

func selectorParam(key, value string) impl.Param {
	return impl.Param{Key: key, Value: value}
}

func selectorRecord(priority int, target string, alias bool, params ...impl.Param) impl.ServiceBinding {
	return impl.ServiceBinding{Priority: priority, Target: target, Alias: alias, Params: params}
}

func loadRecords(t *testing.T, s *impl.SvcbBindingSelector, name string, records ...impl.ServiceBinding) {
	t.Helper()
	if err := s.Load(name, records); err != nil {
		t.Fatalf("Load(%q) failed: %v", name, err)
	}
}

func selectTarget(t *testing.T, s *impl.SvcbBindingSelector, name string) impl.Selection {
	t.Helper()
	sel, err := s.Select(name)
	if err != nil {
		t.Fatalf("Select(%q) failed: %v", name, err)
	}
	return sel
}

func TestLoadValidatesRequest(t *testing.T) {
	s := newSelector()
	if err := s.Load("", []impl.ServiceBinding{selectorRecord(1, "a", false)}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank name error = %v, want ErrInvalidRequest", err)
	}
	if err := s.Load("svc.example", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty record set error = %v, want ErrInvalidRequest", err)
	}
	if err := s.Load("svc.example", []impl.ServiceBinding{selectorRecord(-1, "a", false)}); !errors.Is(err, impl.ErrInvalidRecord) {
		t.Fatalf("negative priority error = %v, want ErrInvalidRecord", err)
	}
	if err := s.Load("svc.example", []impl.ServiceBinding{selectorRecord(1, "", false)}); !errors.Is(err, impl.ErrInvalidRecord) {
		t.Fatalf("blank target error = %v, want ErrInvalidRecord", err)
	}
	if err := s.Load("svc.example", []impl.ServiceBinding{selectorRecord(1, "a", false, selectorParam("", "x"))}); !errors.Is(err, impl.ErrInvalidRecord) {
		t.Fatalf("blank parameter key error = %v, want ErrInvalidRecord", err)
	}
	if err := s.Load("svc.example", []impl.ServiceBinding{selectorRecord(1, "a", false)}); err != nil {
		t.Fatalf("valid load failed: %v", err)
	}
}

func TestLoadReplacesRecordsAndUnload(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example", selectorRecord(10, "first", false))
	if sel := selectTarget(t, s, "svc.example"); sel.Target != "first" {
		t.Fatalf("first target = %q, want first", sel.Target)
	}
	loadRecords(t, s, "svc.example", selectorRecord(20, "second", false))
	if sel := selectTarget(t, s, "svc.example"); sel.Target != "second" {
		t.Fatalf("reloaded target = %q, want second", sel.Target)
	}
	names := s.Names()
	if len(names) != 1 || names[0] != "svc.example" {
		t.Fatalf("Names = %v, want [svc.example]", names)
	}
	records, ok := s.Records("svc.example")
	if !ok || len(records) != 1 || records[0].Target != "second" {
		t.Fatalf("Records = %+v/%v, want the replacement record", records, ok)
	}
	if err := s.Unload("svc.example"); err != nil {
		t.Fatalf("Unload failed: %v", err)
	}
	if _, err := s.Select("svc.example"); !errors.Is(err, impl.ErrNoRecords) {
		t.Fatalf("select after unload error = %v, want ErrNoRecords", err)
	}
	if err := s.Unload("svc.example"); !errors.Is(err, impl.ErrNoRecords) {
		t.Fatalf("second unload error = %v, want ErrNoRecords", err)
	}
}

func TestSelectPicksLowestPriority(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example",
		selectorRecord(20, "backup", false),
		selectorRecord(10, "primary", false),
	)
	sel := selectTarget(t, s, "svc.example")
	if sel.Target != "primary" || sel.Priority != 10 || sel.ViaAlias || sel.Hops != 0 {
		t.Fatalf("selection = %+v, want the priority 10 target", sel)
	}
}

func TestSelectPrefersRegistrationOrderInGroup(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example",
		selectorRecord(5, "first", false),
		selectorRecord(5, "second", false),
	)
	if sel := selectTarget(t, s, "svc.example"); sel.Target != "first" {
		t.Fatalf("target = %q, want the first registered record", sel.Target)
	}
}

func TestSelectPreservesParameterOrder(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example", selectorRecord(1, "node", false,
		selectorParam("alpn", "h2"),
		selectorParam("port", "8443"),
		selectorParam("ipv4hint", "192.0.2.10"),
	))
	sel := selectTarget(t, s, "svc.example")
	if len(sel.Params) != 3 {
		t.Fatalf("param count = %d, want 3", len(sel.Params))
	}
	want := []impl.Param{
		{Key: "alpn", Value: "h2"},
		{Key: "port", Value: "8443"},
		{Key: "ipv4hint", Value: "192.0.2.10"},
	}
	for i, param := range want {
		if sel.Params[i] != param {
			t.Fatalf("param %d = %+v, want %+v", i, sel.Params[i], param)
		}
	}
}

func TestSelectUnknownNameFails(t *testing.T) {
	s := newSelector()
	if _, err := s.Select("missing.example"); !errors.Is(err, impl.ErrNoRecords) {
		t.Fatalf("unknown select error = %v, want ErrNoRecords", err)
	}
	if _, err := s.ResolveAlias("missing.example"); !errors.Is(err, impl.ErrNoRecords) {
		t.Fatalf("unknown alias error = %v, want ErrNoRecords", err)
	}
}

func TestSelectWithKnownMandatoryKeys(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example", selectorRecord(1, "node", false,
		selectorParam("mandatory", "alpn,port"),
		selectorParam("alpn", "h2"),
		selectorParam("port", "8443"),
	))
	sel := selectTarget(t, s, "svc.example")
	if sel.Target != "node" || sel.Priority != 1 {
		t.Fatalf("selection = %+v, want the node target", sel)
	}
	if len(sel.Params) != 3 {
		t.Fatalf("param count = %d, want all three registered params", len(sel.Params))
	}
}

func TestAliasChainResolvesFinalTarget(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example", selectorRecord(0, "backend.example", true))
	loadRecords(t, s, "backend.example", selectorRecord(1, "node1", false,
		selectorParam("alpn", "h2"),
	))
	sel := selectTarget(t, s, "svc.example")
	if sel.Target != "node1" || !sel.ViaAlias || sel.Hops != 1 || sel.Priority != 1 {
		t.Fatalf("selection = %+v, want node1 after one alias hop", sel)
	}
	target, err := s.ResolveAlias("svc.example")
	if err != nil {
		t.Fatalf("ResolveAlias failed: %v", err)
	}
	if target != "node1" {
		t.Fatalf("ResolveAlias = %q, want node1", target)
	}
}

func TestMultiHopAliasWithinLimit(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "a.example", selectorRecord(0, "b.example", true))
	loadRecords(t, s, "b.example", selectorRecord(0, "c.example", true))
	loadRecords(t, s, "c.example", selectorRecord(2, "node", false,
		selectorParam("port", "8443"),
	))
	sel := selectTarget(t, s, "a.example")
	if sel.Target != "node" || !sel.ViaAlias || sel.Hops != 2 {
		t.Fatalf("selection = %+v, want node after two alias hops", sel)
	}
}

func TestAliasToUnknownTargetFails(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example", selectorRecord(0, "ghost.example", true))
	if _, err := s.Select("svc.example"); !errors.Is(err, impl.ErrNoRecords) {
		t.Fatalf("alias to unknown target error = %v, want ErrNoRecords", err)
	}
}

func TestSelectionReturnsParamCopy(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example", selectorRecord(1, "node", false,
		selectorParam("alpn", "h2"),
	))
	first := selectTarget(t, s, "svc.example")
	first.Params[0].Value = "h3"
	second := selectTarget(t, s, "svc.example")
	if second.Params[0].Value != "h2" {
		t.Fatalf("stored param changed through the returned selection: %q", second.Params[0].Value)
	}
	records, ok := s.Records("svc.example")
	if !ok || len(records) != 1 {
		t.Fatalf("Records = %+v/%v, want one record", records, ok)
	}
	records[0].Params[0].Value = "h3"
	third := selectTarget(t, s, "svc.example")
	if third.Params[0].Value != "h2" {
		t.Fatalf("stored param changed through Records: %q", third.Params[0].Value)
	}
}

func TestStatsCountsSelectionsAndAliasSteps(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example", selectorRecord(1, "node", false))
	loadRecords(t, s, "alias.example", selectorRecord(0, "svc.example", true))
	selectTarget(t, s, "svc.example")
	selectTarget(t, s, "svc.example")
	selectTarget(t, s, "alias.example")
	stats := s.Stats()
	if stats.Records != 2 || stats.Selections != 3 || stats.AliasSteps != 1 {
		t.Fatalf("stats = %+v, want two records, three selections and one alias step", stats)
	}
}

func TestSnapshotRestorePreservesRecords(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example", selectorRecord(1, "node", false,
		selectorParam("alpn", "h2"),
		selectorParam("port", "8443"),
	))
	loadRecords(t, s, "alias.example", selectorRecord(0, "svc.example", true))
	before := selectTarget(t, s, "alias.example")
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newSelector()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().MaxAliasHops != 4 {
		t.Fatalf("restored config = %+v, want the original alias limit", restored.Config())
	}
	after := selectTarget(t, restored, "alias.example")
	if after.Target != before.Target || after.Hops != before.Hops || after.ViaAlias != before.ViaAlias {
		t.Fatalf("restored selection = %+v, want %+v", after, before)
	}
	if len(after.Params) != len(before.Params) || after.Params[1] != before.Params[1] {
		t.Fatalf("restored params = %+v, want %+v", after.Params, before.Params)
	}
}

func TestRestoreRejectsMalformedAndKeepsRecords(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example", selectorRecord(1, "node", false))
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("text restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty object restore error = %v, want ErrBadSnapshot", err)
	}
	if sel := selectTarget(t, s, "svc.example"); sel.Target != "node" {
		t.Fatalf("target after failed restore = %q, want node", sel.Target)
	}
	if names := s.Names(); len(names) != 1 || names[0] != "svc.example" {
		t.Fatalf("Names after failed restore = %v, want [svc.example]", names)
	}
}

func TestConcurrentSelectStable(t *testing.T) {
	s := newSelector()
	loadRecords(t, s, "svc.example",
		selectorRecord(20, "backup", false),
		selectorRecord(10, "primary", false, selectorParam("alpn", "h2")),
	)

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	targets := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sel, err := s.Select("svc.example")
			errs <- err
			targets <- sel.Target
		}()
	}
	wg.Wait()
	close(errs)
	close(targets)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent select error = %v, want nil", err)
		}
	}
	for target := range targets {
		if target != "primary" {
			t.Fatalf("concurrent target = %q, want primary", target)
		}
	}
	if stats := s.Stats(); stats.Selections != workers {
		t.Fatalf("selections = %d, want %d", stats.Selections, workers)
	}
}

package task

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-sys-12"
)

func newArbiter(maxRules, maxPending, maxField int) *impl.DbusNamePolicyArbiter {
	return impl.NewDbusNamePolicyArbiter(impl.ArbiterConfig{
		MaxRules:        maxRules,
		MaxPendingCalls: maxPending,
		MaxFieldLength:  maxField,
	})
}

func arbiterRule(sender, receiver, iface, method, path string, class impl.RuleClass, deny bool) impl.PolicyRule {
	return impl.PolicyRule{
		Sender:    sender,
		Receiver:  receiver,
		Interface: iface,
		Method:    method,
		Path:      path,
		Class:     class,
		Deny:      deny,
	}
}

func addArbiterRule(t *testing.T, a *impl.DbusNamePolicyArbiter, r impl.PolicyRule) int {
	t.Helper()
	index, err := a.AddRule(r)
	if err != nil {
		t.Fatalf("AddRule(%+v) failed: %v", r, err)
	}
	return index
}

func ownName(t *testing.T, a *impl.DbusNamePolicyArbiter, name, owner string) {
	t.Helper()
	if _, err := a.Activate(name, owner); err != nil {
		t.Fatalf("Activate(%q, %q) failed: %v", name, owner, err)
	}
	if _, err := a.ConfirmActivation(name); err != nil {
		t.Fatalf("ConfirmActivation(%q) failed: %v", name, err)
	}
}

func busCall(sender, receiver, iface, method, path string, class impl.RuleClass) impl.CallRequest {
	return impl.CallRequest{
		Sender:    sender,
		Receiver:  receiver,
		Interface: iface,
		Method:    method,
		Path:      path,
		Class:     class,
	}
}

func TestConfigAndRuleValidation(t *testing.T) {
	a := newArbiter(1, 2, 8)
	if cfg := a.Config(); cfg.MaxRules != 1 || cfg.MaxPendingCalls != 2 || cfg.MaxFieldLength != 8 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	if _, err := a.AddRule(arbiterRule("cred-a", "", "com.svc.If", "Ping", "/", impl.ClassCall, false)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("rule without receiver error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.AddRule(arbiterRule("cred-a", "com.svc", "", "", "", impl.RuleClass("bogus"), false)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown rule class error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.AddRule(arbiterRule(strings.Repeat("c", 9), "com.svc", "", "", "", impl.ClassCall, false)); !errors.Is(err, impl.ErrFieldTooLong) {
		t.Fatalf("long sender error = %v, want ErrFieldTooLong", err)
	}
	if index := addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassCall, false)); index != 0 {
		t.Fatalf("first rule index = %d, want 0", index)
	}
	if _, err := a.AddRule(arbiterRule("cred-b", "com.svc", "", "", "", impl.ClassCall, false)); !errors.Is(err, impl.ErrRuleBudget) {
		t.Fatalf("rule budget error = %v, want ErrRuleBudget", err)
	}
	if rules := a.Rules(); len(rules) != 1 {
		t.Fatalf("rules after budget rejection = %d, want 1", len(rules))
	}
}

func TestAddRuleIndexesAndDeduplicates(t *testing.T) {
	a := newArbiter(4, 0, 16)
	first := arbiterRule("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall, false)
	second := arbiterRule("cred-b", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall, true)
	if index := addArbiterRule(t, a, first); index != 0 {
		t.Fatalf("first rule index = %d, want 0", index)
	}
	if index := addArbiterRule(t, a, second); index != 1 {
		t.Fatalf("second rule index = %d, want 1", index)
	}
	if _, err := a.AddRule(first); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("duplicate rule error = %v, want ErrRuleExists", err)
	}
	rules := a.Rules()
	if len(rules) != 2 || !reflect.DeepEqual(rules[0], first) || !reflect.DeepEqual(rules[1], second) {
		t.Fatalf("rules = %+v, want the two registered rules", rules)
	}
	rules[0].Sender = "mutated"
	if again := a.Rules(); again[0].Sender != "cred-a" {
		t.Fatal("Rules exposed the internal rule slice")
	}
}

func TestActivationRulesAreStrict(t *testing.T) {
	a := newArbiter(8, 0, 16)
	if _, err := a.Activate("com.svc", "cred-a"); !errors.Is(err, impl.ErrActivationDenied) {
		t.Fatalf("activation without rules error = %v, want ErrActivationDenied", err)
	}
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassCall, false))
	if _, err := a.Activate("com.svc", "cred-a"); !errors.Is(err, impl.ErrActivationDenied) {
		t.Fatalf("call rule authorized activation: %v", err)
	}
	if _, err := a.AddRule(arbiterRule("", "com.svc", "", "", "", impl.ClassActivation, false)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("wildcard activation sender error = %v, want ErrInvalidRequest", err)
	}
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, true))
	if _, err := a.Activate("com.svc", "cred-a"); !errors.Is(err, impl.ErrActivationDenied) {
		t.Fatalf("deny activation rule error = %v, want ErrActivationDenied", err)
	}
}

func TestActivateConfirmOwnsName(t *testing.T) {
	a := newArbiter(8, 0, 16)
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	activation, err := a.Activate("com.svc", "cred-a")
	if err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	if activation.Name != "com.svc" || activation.Credential != "cred-a" || activation.Generation != 1 {
		t.Fatalf("activation = %+v, want com.svc for cred-a at generation 1", activation)
	}
	record, ok := a.LookupName("com.svc")
	if !ok || record.Phase != impl.PhasePendingActivation || record.Generation != 1 {
		t.Fatalf("LookupName during activation = %+v/%v, want pending activation", record, ok)
	}
	if _, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall)); !errors.Is(err, impl.ErrNameNotOwned) {
		t.Fatalf("call to a pending name error = %v, want ErrNameNotOwned", err)
	}
	owned, err := a.ConfirmActivation("com.svc")
	if err != nil {
		t.Fatalf("ConfirmActivation failed: %v", err)
	}
	if owned.Phase != impl.PhaseOwned || owned.Owner != "cred-a" || owned.Generation != 1 {
		t.Fatalf("ownership = %+v, want cred-a owned at generation 1", owned)
	}
	stats := a.Stats()
	if stats.Names != 1 || stats.OwnedNames != 1 || stats.PendingCalls != 0 {
		t.Fatalf("stats = %+v, want one owned name and no pending call", stats)
	}
}

func TestConfirmActivationRejectsNonPending(t *testing.T) {
	a := newArbiter(8, 0, 16)
	if _, err := a.ConfirmActivation("com.ghost"); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("confirm unknown name error = %v, want ErrNotPending", err)
	}
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	if _, err := a.Activate("com.svc", "cred-a"); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	if _, err := a.Activate("com.svc", "cred-a"); !errors.Is(err, impl.ErrActivationPending) {
		t.Fatalf("second activation error = %v, want ErrActivationPending", err)
	}
	if _, err := a.ConfirmActivation("com.svc"); err != nil {
		t.Fatalf("ConfirmActivation failed: %v", err)
	}
	if _, err := a.ConfirmActivation("com.svc"); !errors.Is(err, impl.ErrNotPending) {
		t.Fatalf("second confirmation error = %v, want ErrNotPending", err)
	}
	if _, err := a.Activate("com.svc", "cred-b"); !errors.Is(err, impl.ErrNameOwned) {
		t.Fatalf("activation of an owned name error = %v, want ErrNameOwned", err)
	}
}

func TestRequestCallRequiresOwnedName(t *testing.T) {
	a := newArbiter(8, 0, 16)
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	if _, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall)); !errors.Is(err, impl.ErrNameNotOwned) {
		t.Fatalf("call to unowned name error = %v, want ErrNameNotOwned", err)
	}
	ownName(t, a, "com.svc", "svc-owner")
	if _, err := a.RequestCall(busCall("", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank sender error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.RequestCall(busCall("cred-a", "com.svc", "", "Ping", "/", impl.ClassCall)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank interface error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "", impl.ClassCall)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank path error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassActivation)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("activation class through RequestCall error = %v, want ErrInvalidRequest", err)
	}
	stats := a.Stats()
	if stats.PendingCalls != 0 || stats.Rejected != 5 {
		t.Fatalf("stats = %+v, want five rejections and no pending call", stats)
	}
}

func TestCallDeniedWhenRulesConflict(t *testing.T) {
	a := newArbiter(8, 0, 16)
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	ownName(t, a, "com.svc", "svc-owner")
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall, false))
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall, true))
	outcome, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall))
	if !errors.Is(err, impl.ErrCallDenied) {
		t.Fatalf("conflicting rule error = %v, want ErrCallDenied", err)
	}
	if outcome.CallID != 0 {
		t.Fatalf("denied call received id %d, want 0", outcome.CallID)
	}
	stats := a.Stats()
	if stats.PendingCalls != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejection and no pending call", stats)
	}
}

func TestCallRequiresMatchingAllowRule(t *testing.T) {
	a := newArbiter(8, 0, 16)
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	ownName(t, a, "com.svc", "svc-owner")
	addArbiterRule(t, a, arbiterRule("cred-b", "com.svc", "", "", "", impl.ClassCall, false))
	if _, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall)); !errors.Is(err, impl.ErrCallDenied) {
		t.Fatalf("call without a matching allow rule error = %v, want ErrCallDenied", err)
	}
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassCall, false))
	outcome, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall))
	if err != nil {
		t.Fatalf("allowed call failed: %v", err)
	}
	if outcome.CallID != 1 || outcome.Name != "com.svc" || outcome.Owner != "svc-owner" || outcome.Generation != 1 {
		t.Fatalf("outcome = %+v, want call 1 against svc-owner generation 1", outcome)
	}
}

func TestEavesdropNeedsOwnClassRule(t *testing.T) {
	a := newArbiter(8, 0, 16)
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	ownName(t, a, "com.svc", "svc-owner")
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassCall, false))
	if _, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassEavesdrop)); !errors.Is(err, impl.ErrCallDenied) {
		t.Fatalf("eavesdrop with only a call rule error = %v, want ErrCallDenied", err)
	}
	if _, err := a.AddRule(arbiterRule("", "com.svc", "", "", "", impl.ClassEavesdrop, false)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("wildcard eavesdrop sender error = %v, want ErrInvalidRequest", err)
	}
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassEavesdrop, false))
	outcome, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassEavesdrop))
	if err != nil {
		t.Fatalf("allowed eavesdrop failed: %v", err)
	}
	if outcome.CallID != 1 {
		t.Fatalf("eavesdrop call id = %d, want 1", outcome.CallID)
	}
}

func TestPendingBudgetAndCallIDs(t *testing.T) {
	a := newArbiter(8, 1, 16)
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	ownName(t, a, "com.svc", "svc-owner")
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassCall, false))
	first, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall))
	if err != nil || first.CallID != 1 {
		t.Fatalf("first call = %+v/%v, want id 1", first, err)
	}
	if _, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall)); !errors.Is(err, impl.ErrPendingBudget) {
		t.Fatalf("second pending call error = %v, want ErrPendingBudget", err)
	}
	delivery, ok := a.DeliverNext()
	if !ok || delivery.CallID != 1 || delivery.Name != "com.svc" || delivery.Owner != "svc-owner" || delivery.Generation != 1 {
		t.Fatalf("delivery = %+v/%v, want call 1 against svc-owner generation 1", delivery, ok)
	}
	second, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall))
	if err != nil || second.CallID != 2 {
		t.Fatalf("call after delivery = %+v/%v, want id 2", second, err)
	}
	stats := a.Stats()
	if stats.PendingCalls != 1 || stats.Delivered != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one pending, one delivered and one rejected", stats)
	}
}

func TestDeliverNextFollowsOrder(t *testing.T) {
	a := newArbiter(8, 0, 16)
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	ownName(t, a, "com.svc", "svc-owner")
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassCall, false))
	var ids []uint64
	for i := 0; i < 3; i++ {
		outcome, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall))
		if err != nil {
			t.Fatalf("call %d failed: %v", i, err)
		}
		ids = append(ids, outcome.CallID)
	}
	if !reflect.DeepEqual(ids, []uint64{1, 2, 3}) {
		t.Fatalf("call ids = %v, want [1 2 3]", ids)
	}
	for _, want := range ids {
		delivery, ok := a.DeliverNext()
		if !ok || delivery.CallID != want {
			t.Fatalf("delivery = %+v/%v, want id %d", delivery, ok, want)
		}
	}
	if _, ok := a.DeliverNext(); ok {
		t.Fatal("DeliverNext produced a delivery on an empty sequence")
	}
	stats := a.Stats()
	if stats.Delivered != 3 || stats.PendingCalls != 0 {
		t.Fatalf("stats = %+v, want three deliveries and no pending call", stats)
	}
}

func TestTransferNameAdvancesGeneration(t *testing.T) {
	a := newArbiter(8, 0, 16)
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	ownName(t, a, "com.svc", "svc-a")
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassCall, false))
	moved, err := a.TransferName("com.svc", "svc-b")
	if err != nil {
		t.Fatalf("TransferName failed: %v", err)
	}
	if moved.Owner != "svc-b" || moved.Generation != 2 || moved.Phase != impl.PhaseOwned {
		t.Fatalf("ownership after transfer = %+v, want svc-b at generation 2", moved)
	}
	if _, err := a.TransferName("com.svc", "svc-b"); !errors.Is(err, impl.ErrSameOwner) {
		t.Fatalf("transfer to the same owner error = %v, want ErrSameOwner", err)
	}
	if _, err := a.TransferName("com.other", "svc-b"); !errors.Is(err, impl.ErrNameNotOwned) {
		t.Fatalf("transfer of an unowned name error = %v, want ErrNameNotOwned", err)
	}
	outcome, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall))
	if err != nil {
		t.Fatalf("call after transfer failed: %v", err)
	}
	if outcome.Owner != "svc-b" || outcome.Generation != 2 {
		t.Fatalf("outcome after transfer = %+v, want svc-b at generation 2", outcome)
	}
	delivery, ok := a.DeliverNext()
	if !ok || delivery.Generation != 2 || delivery.Owner != "svc-b" {
		t.Fatalf("delivery after transfer = %+v/%v, want generation 2", delivery, ok)
	}
}

func TestReleaseNameClearsOwnership(t *testing.T) {
	a := newArbiter(8, 0, 16)
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	ownName(t, a, "com.svc", "svc-owner")
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassCall, false))
	if _, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall)); err != nil {
		t.Fatalf("call before release failed: %v", err)
	}
	invalidated, err := a.ReleaseName("com.svc")
	if err != nil {
		t.Fatalf("ReleaseName failed: %v", err)
	}
	if invalidated != 1 {
		t.Fatalf("invalidated calls = %d, want 1", invalidated)
	}
	record, ok := a.LookupName("com.svc")
	if !ok || record.Phase != impl.PhaseUnowned || record.Generation != 0 {
		t.Fatalf("name after release = %+v/%v, want an unowned record", record, ok)
	}
	if _, ok := a.DeliverNext(); ok {
		t.Fatal("a released name still delivered its pending call")
	}
	stats := a.Stats()
	if stats.Invalidated != 1 || stats.PendingCalls != 0 || stats.OwnedNames != 0 {
		t.Fatalf("stats after release = %+v, want one invalidated call and no owner", stats)
	}
	if _, err := a.ReleaseName("com.svc"); !errors.Is(err, impl.ErrNameNotOwned) {
		t.Fatalf("second release error = %v, want ErrNameNotOwned", err)
	}
}

func TestConcurrentRequestCallsGetUniqueIDs(t *testing.T) {
	a := newArbiter(8, 0, 16)
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassActivation, false))
	ownName(t, a, "com.svc", "svc-owner")
	addArbiterRule(t, a, arbiterRule("cred-a", "com.svc", "", "", "", impl.ClassCall, false))

	const workers = 24
	var wg sync.WaitGroup
	ids := make(chan uint64, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outcome, err := a.RequestCall(busCall("cred-a", "com.svc", "com.svc.If", "Ping", "/", impl.ClassCall))
			if err != nil {
				errs <- err
				return
			}
			ids <- outcome.CallID
		}()
	}
	wg.Wait()
	close(errs)
	close(ids)
	for err := range errs {
		t.Fatalf("concurrent call error = %v, want nil", err)
	}
	seen := make(map[uint64]bool, workers)
	values := make([]int, 0, workers)
	for id := range ids {
		if seen[id] {
			t.Fatalf("call id %d assigned twice", id)
		}
		seen[id] = true
		values = append(values, int(id))
	}
	sort.Ints(values)
	if len(values) != workers || values[0] != 1 || values[workers-1] != workers {
		t.Fatalf("call ids = %v, want 1..%d", values, workers)
	}
	stats := a.Stats()
	if stats.PendingCalls != workers || stats.Delivered != 0 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d pending calls", stats, workers)
	}
}

func TestSnapshotRestorePreservesArbiter(t *testing.T) {
	a := newArbiter(8, 4, 16)
	for _, name := range []string{"com.svc", "com.other", "com.pending"} {
		addArbiterRule(t, a, arbiterRule("cred-a", name, "", "", "", impl.ClassActivation, false))
	}
	for _, name := range []string{"com.other"} {
		addArbiterRule(t, a, arbiterRule("cred-a", name, "", "", "", impl.ClassCall, false))
	}
	ownName(t, a, "com.svc", "svc-owner")
	ownName(t, a, "com.other", "svc-a")
	if _, err := a.TransferName("com.other", "svc-b"); err != nil {
		t.Fatalf("TransferName failed: %v", err)
	}
	first, err := a.RequestCall(busCall("cred-a", "com.other", "com.other.If", "Ping", "/", impl.ClassCall))
	if err != nil || first.CallID != 1 {
		t.Fatalf("first call = %+v/%v, want id 1", first, err)
	}
	if _, err := a.Activate("com.pending", "cred-a"); err != nil {
		t.Fatalf("Activate pending name failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter(1, 1, 4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), a.Config())
	}
	record, ok := restored.LookupName("com.svc")
	if !ok || record.Owner != "svc-owner" || record.Generation != 1 {
		t.Fatalf("restored com.svc = %+v/%v, want svc-owner at generation 1", record, ok)
	}
	if record, ok := restored.LookupName("com.pending"); !ok || record.Phase != impl.PhasePendingActivation {
		t.Fatalf("restored pending name = %+v/%v, want pending activation", record, ok)
	}
	second, err := restored.RequestCall(busCall("cred-a", "com.other", "com.other.If", "Ping", "/", impl.ClassCall))
	if err != nil || second.CallID != 2 {
		t.Fatalf("call after restore = %+v/%v, want id 2", second, err)
	}
	for _, want := range []uint64{1, 2} {
		delivery, ok := restored.DeliverNext()
		if !ok || delivery.CallID != want {
			t.Fatalf("delivery after restore = %+v/%v, want id %d", delivery, ok, want)
		}
	}
	before := a.Stats()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := a.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if after := a.Stats(); after != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", after, before)
	}
	if record, ok := a.LookupName("com.svc"); !ok || record.Owner != "svc-owner" {
		t.Fatalf("name after malformed restore = %+v/%v, want svc-owner", record, ok)
	}
}

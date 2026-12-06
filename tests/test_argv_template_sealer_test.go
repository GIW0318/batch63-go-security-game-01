package task

import (
	"errors"
	"reflect"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-vuln-03"
)

func newSealer(maxSlots, maxArgLength, maxVectorLength int) *impl.ArgvTemplateSealer {
	return impl.NewArgvTemplateSealer(impl.SealerConfig{
		MaxSlots:        maxSlots,
		MaxArgLength:    maxArgLength,
		MaxVectorLength: maxVectorLength,
	})
}

func loadTemplate(t *testing.T, s *impl.ArgvTemplateSealer, templateID, source string) impl.TemplateInfo {
	t.Helper()
	info, err := s.LoadTemplate(templateID, source)
	if err != nil {
		t.Fatalf("LoadTemplate(%q, %q) failed: %v", templateID, source, err)
	}
	return info
}

func bindValues(t *testing.T, s *impl.ArgvTemplateSealer, templateID string, values map[string]string) impl.Binding {
	t.Helper()
	binding, err := s.Bind(templateID, values)
	if err != nil {
		t.Fatalf("Bind(%q, %v) failed: %v", templateID, values, err)
	}
	return binding
}

func sealBinding(t *testing.T, s *impl.ArgvTemplateSealer, bindingID uint64) impl.SealedVector {
	t.Helper()
	sealed, err := s.Seal(bindingID)
	if err != nil {
		t.Fatalf("Seal(%d) failed: %v", bindingID, err)
	}
	return sealed
}

func TestConfigAndLoadValidation(t *testing.T) {
	s := newSealer(8, 32, 128)
	if cfg := s.Config(); cfg.MaxSlots != 8 || cfg.MaxArgLength != 32 || cfg.MaxVectorLength != 128 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	if _, err := s.LoadTemplate("", "/bin/tool {a}"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank template id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.LoadTemplate("t", "   "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank template source error = %v, want ErrInvalidRequest", err)
	}
	info := loadTemplate(t, s, "t", "/bin/tool {a}")
	if info.ID != "t" || info.Program != "/bin/tool" {
		t.Fatalf("template = %+v, want /bin/tool", info)
	}
	if _, err := s.LoadTemplate("t", "/bin/tool {b}"); !errors.Is(err, impl.ErrTemplateExists) {
		t.Fatalf("duplicate template error = %v, want ErrTemplateExists", err)
	}
	if _, ok := s.Template("t"); !ok {
		t.Fatal("Template did not return the loaded template")
	}
	if _, ok := s.Template("missing"); ok {
		t.Fatal("Template reported an unknown template")
	}
	if templates := s.Templates(); len(templates) != 1 {
		t.Fatalf("Templates = %+v, want one template", templates)
	}
}

func TestTemplateParsesSlotsAndTypes(t *testing.T) {
	s := newSealer(8, 64, 256)
	info := loadTemplate(t, s, "conv", "/usr/bin/convert --input {input:path} --size {size:number} {label}")
	if info.Program != "/usr/bin/convert" {
		t.Fatalf("program = %q, want /usr/bin/convert", info.Program)
	}
	wantArgv := []string{"--input", "{input:path}", "--size", "{size:number}", "{label}"}
	if !reflect.DeepEqual(info.Argv, wantArgv) {
		t.Fatalf("argv = %v, want %v", info.Argv, wantArgv)
	}
	wantSlots := []impl.SlotSpec{
		{Name: "input", Type: impl.ArgPath},
		{Name: "size", Type: impl.ArgNumber},
		{Name: "label", Type: impl.ArgText},
	}
	if !reflect.DeepEqual(info.Slots, wantSlots) {
		t.Fatalf("slots = %+v, want %+v", info.Slots, wantSlots)
	}
}

func TestTemplateRejectsShellInterpretation(t *testing.T) {
	s := newSealer(8, 64, 256)
	for _, source := range []string{
		"sh -c {script}",
		"/bin/bash -c {cmd}",
		"/usr/bin/tool a;b {x}",
		"/usr/bin/tool a|b {x}",
		"/usr/bin/tool a&b {x}",
		"/usr/bin/tool $(id) {x}",
	} {
		if _, err := s.LoadTemplate("t", source); !errors.Is(err, impl.ErrShellInterpretation) {
			t.Fatalf("LoadTemplate(%q) error = %v, want ErrShellInterpretation", source, err)
		}
	}
	if templates := s.Templates(); len(templates) != 0 {
		t.Fatalf("templates after rejected sources = %d, want 0", len(templates))
	}
}

func TestTemplateRejectsMalformedSlots(t *testing.T) {
	s := newSealer(8, 64, 256)
	for _, source := range []string{
		"/usr/bin/tool {input",
		"/usr/bin/tool {}",
		"/usr/bin/tool {:number}",
		"/usr/bin/tool pre{x}",
		"/usr/bin/tool {a}-{b}",
		"/usr/bin/tool {a} {a}",
		"/usr/bin/tool {a:bogus}",
		"{a} /bin/tool",
	} {
		if _, err := s.LoadTemplate("t", source); !errors.Is(err, impl.ErrInvalidTemplate) {
			t.Fatalf("LoadTemplate(%q) error = %v, want ErrInvalidTemplate", source, err)
		}
	}
}

func TestTemplateBudgets(t *testing.T) {
	slots := newSealer(1, 64, 256)
	if _, err := slots.LoadTemplate("t", "/bin/tool {a} {b}"); !errors.Is(err, impl.ErrSlotBudget) {
		t.Fatalf("slot budget error = %v, want ErrSlotBudget", err)
	}
	args := newSealer(8, 5, 256)
	if _, err := args.LoadTemplate("t", "/bin/tool {a}"); !errors.Is(err, impl.ErrArgLength) {
		t.Fatalf("argument length error = %v, want ErrArgLength", err)
	}
	vector := newSealer(8, 64, 5)
	if _, err := vector.LoadTemplate("t", "/bin/tool {a}"); !errors.Is(err, impl.ErrVectorLength) {
		t.Fatalf("vector length error = %v, want ErrVectorLength", err)
	}
	if templates := slots.Templates(); len(templates) != 0 {
		t.Fatalf("templates after budget rejections = %d, want 0", len(templates))
	}
}

func TestBindRequiresAllSlots(t *testing.T) {
	s := newSealer(8, 64, 256)
	loadTemplate(t, s, "t", "/bin/tool --mode {mode} {path:path}")
	if _, err := s.Bind("t", map[string]string{"mode": "fast"}); !errors.Is(err, impl.ErrMissingSlot) {
		t.Fatalf("missing slot error = %v, want ErrMissingSlot", err)
	}
	if _, err := s.Bind("t", map[string]string{"mode": "fast", "path": "/tmp/a", "extra": "x"}); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("unknown slot error = %v, want ErrUnknownSlot", err)
	}
	if _, err := s.Bind("missing", nil); !errors.Is(err, impl.ErrTemplateUnknown) {
		t.Fatalf("unknown template error = %v, want ErrTemplateUnknown", err)
	}
	binding := bindValues(t, s, "t", map[string]string{"mode": "fast", "path": "/tmp/a"})
	if binding.ID != 1 || binding.TemplateID != "t" || binding.Program != "/bin/tool" || binding.Sealed {
		t.Fatalf("binding = %+v, want binding 1 of t, program /bin/tool and unsealed", binding)
	}
	want := []string{"--mode", "fast", "/tmp/a"}
	if !reflect.DeepEqual(binding.Argv, want) {
		t.Fatalf("bound argv = %v, want %v", binding.Argv, want)
	}
}

func TestBindValidatesTypes(t *testing.T) {
	s := newSealer(8, 64, 256)
	loadTemplate(t, s, "t", "/bin/tool {n:number} {p:path} {k:token} {x}")
	valid := map[string]string{"n": "12", "p": "tmp/a.txt", "k": "a-b_c.d", "x": "anything"}
	bindValues(t, s, "t", valid)
	for _, bad := range []map[string]string{
		{"n": "12a", "p": "tmp/a.txt", "k": "a-b_c.d", "x": "anything"},
		{"n": "12", "p": "../etc/passwd", "k": "a-b_c.d", "x": "anything"},
		{"n": "12", "p": "/tmp/../etc/passwd", "k": "a-b_c.d", "x": "anything"},
		{"n": "12", "p": "tmp/a.txt", "k": "a b", "x": "anything"},
	} {
		if _, err := s.Bind("t", bad); !errors.Is(err, impl.ErrValueType) {
			t.Fatalf("Bind(%v) error = %v, want ErrValueType", bad, err)
		}
	}
	if stats := s.Stats(); stats.Bindings != 1 {
		t.Fatalf("bindings = %d, want 1", stats.Bindings)
	}
}

func TestBindKeepsSeparatorsLiteral(t *testing.T) {
	s := newSealer(8, 128, 512)
	loadTemplate(t, s, "t", "/bin/echo {payload} tail")
	payload := "a;b|c&d$(id)\nnext"
	binding := bindValues(t, s, "t", map[string]string{"payload": payload})
	if len(binding.Argv) != 2 {
		t.Fatalf("argv length = %d, want 2", len(binding.Argv))
	}
	if binding.Argv[0] != payload {
		t.Fatalf("first argument = %q, want the literal payload", binding.Argv[0])
	}
	if binding.Argv[1] != "tail" {
		t.Fatalf("second argument = %q, want tail", binding.Argv[1])
	}
}

func TestSealRecordsDigestAndIdentity(t *testing.T) {
	s := newSealer(8, 64, 256)
	loadTemplate(t, s, "t", "/bin/tool {mode}")
	if err := s.SetExecutableIdentity("/bin/tool", "sha256:aaaa"); err != nil {
		t.Fatalf("SetExecutableIdentity failed: %v", err)
	}
	if err := s.SetExecutableIdentity(" ", "sha256:aaaa"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank program error = %v, want ErrInvalidRequest", err)
	}
	binding := bindValues(t, s, "t", map[string]string{"mode": "fast"})
	sealed := sealBinding(t, s, binding.ID)
	if sealed.BindingID != 1 || sealed.Program != "/bin/tool" || sealed.Identity != "sha256:aaaa" {
		t.Fatalf("sealed vector = %+v, want binding 1 of /bin/tool with the registered identity", sealed)
	}
	if sealed.SlotCount != 1 {
		t.Fatalf("slot count = %d, want 1", sealed.SlotCount)
	}
	if len(sealed.Digest) != 64 {
		t.Fatalf("digest %q has length %d, want 64", sealed.Digest, len(sealed.Digest))
	}
	if !reflect.DeepEqual(sealed.Argv, binding.Argv) {
		t.Fatalf("sealed argv = %v, want %v", sealed.Argv, binding.Argv)
	}
	if _, err := s.Seal(binding.ID); !errors.Is(err, impl.ErrAlreadySealed) {
		t.Fatalf("second seal error = %v, want ErrAlreadySealed", err)
	}
	if _, err := s.Seal(99); !errors.Is(err, impl.ErrBindingUnknown) {
		t.Fatalf("unknown binding seal error = %v, want ErrBindingUnknown", err)
	}
	if stats := s.Stats(); stats.Sealed != 1 {
		t.Fatalf("sealed count = %d, want 1", stats.Sealed)
	}
}

func TestSealedVectorIsImmutable(t *testing.T) {
	s := newSealer(8, 64, 256)
	loadTemplate(t, s, "t", "/bin/tool {mode}")
	if err := s.SetExecutableIdentity("/bin/tool", "sha256:aaaa"); err != nil {
		t.Fatalf("SetExecutableIdentity failed: %v", err)
	}
	first := bindValues(t, s, "t", map[string]string{"mode": "fast"})
	sealBinding(t, s, first.ID)
	second := bindValues(t, s, "t", map[string]string{"mode": "slow"})
	if second.ID == first.ID {
		t.Fatalf("second binding reused id %d", second.ID)
	}
	stored, ok := s.LookupBinding(first.ID)
	if !ok || !stored.Sealed || !reflect.DeepEqual(stored.Argv, []string{"fast"}) {
		t.Fatalf("first binding = %+v/%v, want sealed argv [fast]", stored, ok)
	}
	pending, ok := s.LookupBinding(second.ID)
	if !ok || pending.Sealed || !reflect.DeepEqual(pending.Argv, []string{"slow"}) {
		t.Fatalf("second binding = %+v/%v, want unsealed argv [slow]", pending, ok)
	}
	sealBinding(t, s, second.ID)
	again, ok := s.LookupBinding(first.ID)
	if !ok || !reflect.DeepEqual(again.Argv, []string{"fast"}) {
		t.Fatalf("first binding after the second seal = %+v/%v, want argv [fast]", again, ok)
	}
	if _, ok := s.LookupBinding(99); ok {
		t.Fatal("LookupBinding reported an unknown binding")
	}
}

func TestVerifyAndExecuteCheckIdentity(t *testing.T) {
	s := newSealer(8, 64, 256)
	loadTemplate(t, s, "t", "/bin/tool {mode}")
	if err := s.SetExecutableIdentity("/bin/tool", "sha256:aaaa"); err != nil {
		t.Fatalf("SetExecutableIdentity failed: %v", err)
	}
	binding := bindValues(t, s, "t", map[string]string{"mode": "fast"})
	sealed := sealBinding(t, s, binding.ID)
	if err := s.Verify(binding.ID); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}
	plan, err := s.Execute(binding.ID)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if plan.Program != "/bin/tool" || !reflect.DeepEqual(plan.Argv, []string{"fast"}) || plan.Digest != sealed.Digest {
		t.Fatalf("run plan = %+v, want /bin/tool with argv [fast] and the sealed digest", plan)
	}
	if err := s.SetExecutableIdentity("/bin/tool", "sha256:bbbb"); err != nil {
		t.Fatalf("identity replacement failed: %v", err)
	}
	if err := s.Verify(binding.ID); !errors.Is(err, impl.ErrIdentityChanged) {
		t.Fatalf("Verify after replacement error = %v, want ErrIdentityChanged", err)
	}
	if _, err := s.Execute(binding.ID); !errors.Is(err, impl.ErrIdentityChanged) {
		t.Fatalf("Execute after replacement error = %v, want ErrIdentityChanged", err)
	}
}

func TestExecuteRequiresSealedBinding(t *testing.T) {
	s := newSealer(8, 64, 256)
	loadTemplate(t, s, "t", "/bin/tool {mode}")
	binding := bindValues(t, s, "t", map[string]string{"mode": "fast"})
	if err := s.Verify(binding.ID); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("Verify unsealed error = %v, want ErrNotSealed", err)
	}
	if _, err := s.Execute(binding.ID); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("Execute unsealed error = %v, want ErrNotSealed", err)
	}
	if err := s.Verify(99); !errors.Is(err, impl.ErrBindingUnknown) {
		t.Fatalf("Verify unknown error = %v, want ErrBindingUnknown", err)
	}
	if _, err := s.Execute(99); !errors.Is(err, impl.ErrBindingUnknown) {
		t.Fatalf("Execute unknown error = %v, want ErrBindingUnknown", err)
	}
	sealBinding(t, s, binding.ID)
	if _, err := s.Execute(binding.ID); !errors.Is(err, impl.ErrIdentityUnknown) {
		t.Fatalf("Execute without an identity error = %v, want ErrIdentityUnknown", err)
	}
	if err := s.SetExecutableIdentity("/bin/tool", "sha256:cccc"); err != nil {
		t.Fatalf("SetExecutableIdentity failed: %v", err)
	}
	if _, err := s.Execute(binding.ID); !errors.Is(err, impl.ErrIdentityChanged) {
		t.Fatalf("Execute after late registration error = %v, want ErrIdentityChanged", err)
	}
}

func TestConcurrentBindGetsUniqueIDs(t *testing.T) {
	s := newSealer(8, 64, 256)
	loadTemplate(t, s, "t", "/bin/tool {a}")
	const workers = 24
	var wg sync.WaitGroup
	ids := make(chan uint64, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			binding, err := s.Bind("t", map[string]string{"a": "x"})
			if err != nil {
				errs <- err
				return
			}
			ids <- binding.ID
		}()
	}
	wg.Wait()
	close(errs)
	close(ids)
	for err := range errs {
		t.Fatalf("concurrent bind error = %v, want nil", err)
	}
	seen := make(map[uint64]bool, workers)
	values := make([]int, 0, workers)
	for id := range ids {
		if seen[id] {
			t.Fatalf("binding id %d assigned twice", id)
		}
		seen[id] = true
		values = append(values, int(id))
	}
	sort.Ints(values)
	if len(values) != workers || values[0] != 1 || values[workers-1] != workers {
		t.Fatalf("binding ids = %v, want 1..%d", values, workers)
	}
	if stats := s.Stats(); stats.Bindings != workers {
		t.Fatalf("bindings = %d, want %d", stats.Bindings, workers)
	}
}

func TestSnapshotRestorePreservesSealer(t *testing.T) {
	s := newSealer(8, 64, 256)
	loadTemplate(t, s, "t", "/bin/tool {mode}")
	if err := s.SetExecutableIdentity("/bin/tool", "sha256:aaaa"); err != nil {
		t.Fatalf("SetExecutableIdentity failed: %v", err)
	}
	first := bindValues(t, s, "t", map[string]string{"mode": "fast"})
	sealed := sealBinding(t, s, first.ID)
	second := bindValues(t, s, "t", map[string]string{"mode": "slow"})
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSealer(1, 1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), s.Config())
	}
	if restored.Stats() != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
	if _, ok := restored.Template("t"); !ok {
		t.Fatal("restored sealer lost the template")
	}
	if err := restored.Verify(first.ID); err != nil {
		t.Fatalf("Verify after restore failed: %v", err)
	}
	plan, err := restored.Execute(first.ID)
	if err != nil {
		t.Fatalf("Execute after restore failed: %v", err)
	}
	if plan.Digest != sealed.Digest || !reflect.DeepEqual(plan.Argv, []string{"fast"}) {
		t.Fatalf("restored run plan = %+v, want the sealed digest and argv [fast]", plan)
	}
	pending, ok := restored.LookupBinding(second.ID)
	if !ok || pending.Sealed {
		t.Fatalf("restored second binding = %+v/%v, want an unsealed binding", pending, ok)
	}
	sealBinding(t, restored, second.ID)
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := newSealer(8, 64, 256)
	loadTemplate(t, s, "t", "/bin/tool {mode}")
	if err := s.SetExecutableIdentity("/bin/tool", "sha256:aaaa"); err != nil {
		t.Fatalf("SetExecutableIdentity failed: %v", err)
	}
	binding := bindValues(t, s, "t", map[string]string{"mode": "fast"})
	sealBinding(t, s, binding.ID)
	before := s.Stats()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := s.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if after := s.Stats(); after != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", after, before)
	}
	if _, ok := s.Template("t"); !ok {
		t.Fatal("template lost after malformed restore")
	}
	if err := s.Verify(binding.ID); err != nil {
		t.Fatalf("Verify after malformed restore failed: %v", err)
	}
}

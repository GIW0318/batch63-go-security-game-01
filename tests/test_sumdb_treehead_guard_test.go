package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-vuln-06"
)

func defaultTreeheadConfig() impl.TreeheadConfig {
	return impl.TreeheadConfig{MaxProofNodes: 16, MaxHeadHistory: 8, MaxProofLength: 4, MaxSigners: 4}
}

func newTreeheadGuard(t *testing.T) *impl.SumdbTreeheadGuard {
	t.Helper()
	g := impl.NewSumdbTreeheadGuard(defaultTreeheadConfig())
	if err := g.AddSigner("peer-a", "key-a"); err != nil {
		t.Fatalf("AddSigner failed: %v", err)
	}
	return g
}

func signedHead(g *impl.SumdbTreeheadGuard, signer, key, root string, size int64) impl.SignedTreehead {
	return impl.SignedTreehead{
		SignerID: signer,
		Size:     size,
		RootHash: root,
		Sig:      g.SignatureFor(signer, key, root, size),
	}
}

func TestAddSignerValidation(t *testing.T) {
	g := impl.NewSumdbTreeheadGuard(impl.TreeheadConfig{MaxProofNodes: 8, MaxHeadHistory: 4, MaxProofLength: 4, MaxSigners: 2})
	if err := g.AddSigner("", "key"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank signer error = %v, want ErrInvalidRequest", err)
	}
	if err := g.AddSigner("peer-a", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key error = %v, want ErrInvalidRequest", err)
	}
	if err := g.AddSigner("peer-a", "key-a"); err != nil {
		t.Fatalf("AddSigner failed: %v", err)
	}
	if err := g.AddSigner("peer-a", "key-b"); !errors.Is(err, impl.ErrSignerExists) {
		t.Fatalf("duplicate signer error = %v, want ErrSignerExists", err)
	}
	if err := g.AddSigner("peer-b", "key-b"); err != nil {
		t.Fatalf("second AddSigner failed: %v", err)
	}
	if err := g.AddSigner("peer-c", "key-c"); !errors.Is(err, impl.ErrSignerBudget) {
		t.Fatalf("signer budget error = %v, want ErrSignerBudget", err)
	}
	if g.SignerCount() != 2 {
		t.Fatalf("signer count = %d, want 2", g.SignerCount())
	}
}

func TestSignatureAndCombineAreDeterministic(t *testing.T) {
	g := newTreeheadGuard(t)
	first := g.SignatureFor("peer-a", "key-a", "root-10", 10)
	if first == "" {
		t.Fatal("SignatureFor returned an empty signature")
	}
	if again := g.SignatureFor("peer-a", "key-a", "root-10", 10); again != first {
		t.Fatalf("signature is not stable: %q vs %q", first, again)
	}
	if other := g.SignatureFor("peer-a", "key-a", "root-10", 11); other == first {
		t.Fatal("signature ignored the tree size")
	}
	left := g.CombineNodes("a", "b")
	if left == "" || left != g.CombineNodes("a", "b") {
		t.Fatalf("CombineNodes is not stable: %q", left)
	}
	if left == g.CombineNodes("b", "a") {
		t.Fatal("CombineNodes ignored node order")
	}
}

func TestAcceptFirstHeadAndIdempotentRepeat(t *testing.T) {
	g := newTreeheadGuard(t)
	head := signedHead(g, "peer-a", "key-a", "root-10", 10)
	record, err := g.AcceptTreehead("example.com/mod", head, nil)
	if err != nil {
		t.Fatalf("first AcceptTreehead failed: %v", err)
	}
	if record.Size != 10 || record.RootHash != "root-10" || record.SignerID != "peer-a" {
		t.Fatalf("record = %+v, want the accepted head", record)
	}
	current, ok := g.CurrentHead()
	if !ok || current != record {
		t.Fatalf("CurrentHead = %+v/%v, want %+v", current, ok, record)
	}
	if _, ok := g.LookupHead(10); !ok {
		t.Fatal("LookupHead missed the accepted size")
	}
	if _, ok := g.LookupHead(9); ok {
		t.Fatal("LookupHead invented a head at size 9")
	}
	again, err := g.AcceptTreehead("example.com/mod", head, nil)
	if err != nil {
		t.Fatalf("repeated AcceptTreehead failed: %v", err)
	}
	if again != record {
		t.Fatalf("repeated record = %+v, want %+v", again, record)
	}
	if stats := g.Stats(); stats.Heads != 1 || stats.ConflictFreezes != 0 {
		t.Fatalf("stats = %+v, want one head and no freeze", stats)
	}
}

func TestAcceptRejectsUnknownSignerAndBadSignature(t *testing.T) {
	g := newTreeheadGuard(t)
	ghost := impl.SignedTreehead{SignerID: "peer-ghost", Size: 10, RootHash: "root-10", Sig: "sig"}
	if _, err := g.AcceptTreehead("example.com/mod", ghost, nil); !errors.Is(err, impl.ErrUnknownSigner) {
		t.Fatalf("unknown signer error = %v, want ErrUnknownSigner", err)
	}
	bad := impl.SignedTreehead{SignerID: "peer-a", Size: 10, RootHash: "root-10", Sig: "deadbeef"}
	if _, err := g.AcceptTreehead("example.com/mod", bad, nil); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("bad signature error = %v, want ErrBadSignature", err)
	}
	if _, ok := g.CurrentHead(); ok {
		t.Fatal("a rejected head became current")
	}
	if stats := g.Stats(); stats.Heads != 0 || stats.Rejections != 2 {
		t.Fatalf("stats = %+v, want zero heads and two rejections", stats)
	}
}

func TestAcceptRejectsTreeSizeRegression(t *testing.T) {
	g := newTreeheadGuard(t)
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", "root-10", 10), nil); err != nil {
		t.Fatalf("first head failed: %v", err)
	}
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", "root-9", 9), nil); !errors.Is(err, impl.ErrTreeSizeRegression) {
		t.Fatalf("regression error = %v, want ErrTreeSizeRegression", err)
	}
	current, ok := g.CurrentHead()
	if !ok || current.Size != 10 || current.RootHash != "root-10" {
		t.Fatalf("current head = %+v/%v, want the size 10 head", current, ok)
	}
	if _, ok := g.LookupHead(9); ok {
		t.Fatal("regressed head was recorded")
	}
}

func TestAcceptDetectsEquivocationAndFreezes(t *testing.T) {
	g := newTreeheadGuard(t)
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", "root-10", 10), nil); err != nil {
		t.Fatalf("first head failed: %v", err)
	}
	conflict := signedHead(g, "peer-a", "key-a", "other-10", 10)
	if _, err := g.AcceptTreehead("example.com/mod", conflict, nil); !errors.Is(err, impl.ErrEquivocation) {
		t.Fatalf("equivocation error = %v, want ErrEquivocation", err)
	}
	if !g.IsFrozen("example.com/mod") {
		t.Fatal("equivocation did not freeze the module path")
	}
	if stats := g.Stats(); stats.ConflictFreezes != 1 || stats.Heads != 1 {
		t.Fatalf("stats = %+v, want one freeze and one head", stats)
	}
	current, ok := g.CurrentHead()
	if !ok || current.RootHash != "root-10" {
		t.Fatalf("current head = %+v/%v, want root-10", current, ok)
	}
	growth := signedHead(g, "peer-a", "key-a", "root-12", 12)
	if _, err := g.AcceptTreehead("example.com/mod", growth, []impl.ProofNode{{Level: 0, Hash: "n"}}); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("frozen accept error = %v, want ErrFrozen", err)
	}
	if g.IsFrozen("example.com/other") {
		t.Fatal("freeze leaked to an unrelated module path")
	}
}

func TestAcceptRejectsProofThatMissesTheRoot(t *testing.T) {
	g := newTreeheadGuard(t)
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", "root-10", 10), nil); err != nil {
		t.Fatalf("first head failed: %v", err)
	}
	head := signedHead(g, "peer-a", "key-a", "root-12", 12)
	if _, err := g.AcceptTreehead("example.com/mod", head, []impl.ProofNode{{Level: 0, Hash: "wrong"}}); !errors.Is(err, impl.ErrProofInvalid) {
		t.Fatalf("invalid proof error = %v, want ErrProofInvalid", err)
	}
	current, ok := g.CurrentHead()
	if !ok || current.Size != 10 {
		t.Fatalf("current head = %+v/%v, want the size 10 head", current, ok)
	}
	if _, ok := g.LookupHead(12); ok {
		t.Fatal("head with an invalid proof was recorded")
	}
	if stats := g.Stats(); stats.CacheNodes != 0 {
		t.Fatalf("cache nodes = %d, want 0 after a rejected proof", stats.CacheNodes)
	}
}

func TestAcceptGrowthWithProofKeepsHistory(t *testing.T) {
	g := newTreeheadGuard(t)
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", "root-10", 10), nil); err != nil {
		t.Fatalf("first head failed: %v", err)
	}
	node := "n-10"
	root12 := g.CombineNodes("root-10", node)
	record, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", root12, 12), []impl.ProofNode{{Level: 0, Hash: node}})
	if err != nil {
		t.Fatalf("growth failed: %v", err)
	}
	if record.Size != 12 || record.RootHash != root12 {
		t.Fatalf("record = %+v, want the grown head", record)
	}
	if _, ok := g.LookupHead(12); !ok {
		t.Fatal("new head is not retained")
	}
	if old, ok := g.LookupHead(10); !ok || old.RootHash != "root-10" {
		t.Fatalf("old head = %+v/%v, want it retained", old, ok)
	}
	if stats := g.Stats(); stats.Heads != 2 || stats.CacheNodes != 1 {
		t.Fatalf("stats = %+v, want two heads and one cached node", stats)
	}
}

func TestProofLengthCap(t *testing.T) {
	g := impl.NewSumdbTreeheadGuard(impl.TreeheadConfig{MaxProofNodes: 8, MaxHeadHistory: 4, MaxProofLength: 2, MaxSigners: 2})
	if err := g.AddSigner("peer-a", "key-a"); err != nil {
		t.Fatalf("AddSigner failed: %v", err)
	}
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", "root-10", 10), nil); err != nil {
		t.Fatalf("first head failed: %v", err)
	}
	proof := []impl.ProofNode{{Level: 0, Hash: "a"}, {Level: 1, Hash: "b"}, {Level: 2, Hash: "c"}}
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", "root-13", 13), proof); !errors.Is(err, impl.ErrProofTooLong) {
		t.Fatalf("long proof error = %v, want ErrProofTooLong", err)
	}
	if current, ok := g.CurrentHead(); !ok || current.Size != 10 {
		t.Fatalf("current head = %+v/%v, want size 10", current, ok)
	}
}

func TestVerifyModuleDetectsConflictingCachedNode(t *testing.T) {
	g := newTreeheadGuard(t)
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", "root-10", 10), nil); err != nil {
		t.Fatalf("first head failed: %v", err)
	}
	node := "n-10"
	root12 := g.CombineNodes("root-10", node)
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", root12, 12), []impl.ProofNode{{Level: 0, Hash: node}}); err != nil {
		t.Fatalf("growth failed: %v", err)
	}
	if err := g.VerifyModule("example.com/mod", "leaf", 12, []impl.ProofNode{{Level: 0, Hash: "other"}}); !errors.Is(err, impl.ErrProofConflict) {
		t.Fatalf("conflicting node error = %v, want ErrProofConflict", err)
	}
	if stats := g.Stats(); stats.Heads != 2 {
		t.Fatalf("heads = %d, want 2", stats.Heads)
	}
}

func TestVerifyModuleSucceedsAndReusesCache(t *testing.T) {
	g := newTreeheadGuard(t)
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", "root-10", 10), nil); err != nil {
		t.Fatalf("first head failed: %v", err)
	}
	node := "n-10"
	root12 := g.CombineNodes("root-10", node)
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", root12, 12), []impl.ProofNode{{Level: 0, Hash: node}}); err != nil {
		t.Fatalf("growth failed: %v", err)
	}
	proof := []impl.ProofNode{{Level: 0, Hash: node}}
	if err := g.VerifyModule("example.com/mod", "root-10", 12, proof); err != nil {
		t.Fatalf("VerifyModule failed: %v", err)
	}
	if stats := g.Stats(); stats.CacheNodes != 1 || stats.CacheHits != 1 {
		t.Fatalf("stats = %+v, want one cached node and one hit", stats)
	}
	if err := g.VerifyModule("example.com/mod", "root-10", 12, proof); err != nil {
		t.Fatalf("second VerifyModule failed: %v", err)
	}
	if stats := g.Stats(); stats.CacheHits != 2 {
		t.Fatalf("cache hits = %d, want 2", stats.CacheHits)
	}
	if err := g.VerifyModule("example.com/mod", "root-10", 99, proof); !errors.Is(err, impl.ErrHeadMissing) {
		t.Fatalf("missing head error = %v, want ErrHeadMissing", err)
	}
}

func TestFreezeUnfreeze(t *testing.T) {
	g := newTreeheadGuard(t)
	if g.IsFrozen("example.com/mod") {
		t.Fatal("module path starts frozen")
	}
	if err := g.Freeze(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank freeze error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Freeze("example.com/mod"); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	if !g.IsFrozen("example.com/mod") {
		t.Fatal("Freeze did not stick")
	}
	if err := g.VerifyModule("example.com/mod", "leaf", 10, nil); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("frozen verify error = %v, want ErrFrozen", err)
	}
	if err := g.Unfreeze("example.com/mod"); err != nil {
		t.Fatalf("Unfreeze failed: %v", err)
	}
	if g.IsFrozen("example.com/mod") {
		t.Fatal("Unfreeze did not clear the mark")
	}
	if err := g.Unfreeze("example.com/mod"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second Unfreeze error = %v, want ErrNotFrozen", err)
	}
}

func TestConcurrentAcceptSameGrowthIsIdempotent(t *testing.T) {
	g := newTreeheadGuard(t)
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", "root-10", 10), nil); err != nil {
		t.Fatalf("first head failed: %v", err)
	}
	node := "n-10"
	root12 := g.CombineNodes("root-10", node)
	head := signedHead(g, "peer-a", "key-a", root12, 12)
	proof := []impl.ProofNode{{Level: 0, Hash: node}}
	const workers = 16
	var wg sync.WaitGroup
	records := make(chan impl.TreeheadRecord, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			record, err := g.AcceptTreehead("example.com/mod", head, proof)
			errs <- err
			records <- record
		}()
	}
	wg.Wait()
	close(errs)
	close(records)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent accept error = %v, want nil", err)
		}
	}
	for record := range records {
		if record.Size != 12 || record.RootHash != root12 {
			t.Fatalf("record = %+v, want the grown head", record)
		}
	}
	if stats := g.Stats(); stats.Heads != 2 {
		t.Fatalf("heads = %d, want 2", stats.Heads)
	}
}

func TestAcceptValidatesRequestFields(t *testing.T) {
	g := newTreeheadGuard(t)
	head := signedHead(g, "peer-a", "key-a", "root-10", 10)
	if _, err := g.AcceptTreehead("", head, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank module path error = %v, want ErrInvalidRequest", err)
	}
	zero := head
	zero.Size = 0
	if _, err := g.AcceptTreehead("example.com/mod", zero, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero size error = %v, want ErrInvalidRequest", err)
	}
	emptyRoot := head
	emptyRoot.RootHash = ""
	if _, err := g.AcceptTreehead("example.com/mod", emptyRoot, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty root error = %v, want ErrInvalidRequest", err)
	}
	if err := g.VerifyModule("", "leaf", 10, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank verify path error = %v, want ErrInvalidRequest", err)
	}
	if stats := g.Stats(); stats.Heads != 0 {
		t.Fatalf("heads = %d, want 0", stats.Heads)
	}
}

func TestSnapshotRestoreAndBadSnapshot(t *testing.T) {
	g := newTreeheadGuard(t)
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", "root-10", 10), nil); err != nil {
		t.Fatalf("first head failed: %v", err)
	}
	node := "n-10"
	root12 := g.CombineNodes("root-10", node)
	if _, err := g.AcceptTreehead("example.com/mod", signedHead(g, "peer-a", "key-a", root12, 12), []impl.ProofNode{{Level: 0, Hash: node}}); err != nil {
		t.Fatalf("growth failed: %v", err)
	}
	if err := g.Freeze("example.com/frozen"); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want a payload", len(data), err)
	}
	restored := impl.NewSumdbTreeheadGuard(defaultTreeheadConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.SignerCount() != 1 {
		t.Fatalf("restored signers = %d, want 1", restored.SignerCount())
	}
	current, ok := restored.CurrentHead()
	if !ok || current.Size != 12 || current.RootHash != root12 {
		t.Fatalf("restored head = %+v/%v, want the grown head", current, ok)
	}
	if _, ok := restored.LookupHead(10); !ok {
		t.Fatal("restored history lost the size 10 head")
	}
	if !restored.IsFrozen("example.com/frozen") {
		t.Fatal("restored guard lost the frozen mark")
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if err := restored.Restore([]byte("garbage")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if current, ok := restored.CurrentHead(); !ok || current.Size != 12 {
		t.Fatalf("state after bad restore = %+v/%v", current, ok)
	}
}

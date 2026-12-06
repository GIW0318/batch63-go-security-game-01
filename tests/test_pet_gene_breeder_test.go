package task

import (
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch63-go-game-dev-20"
)

func newBreeder(breeds int, threshold float64, gestations int, gestFrames, baseCooldown, extendedCooldown uint64) *impl.PetGeneBreeder {
	return impl.NewPetGeneBreeder(impl.GeneConfig{
		MaxBreedsPerPet:  breeds,
		KinshipThreshold: threshold,
		MaxGestations:    gestations,
		GestationFrames:  gestFrames,
		BaseCooldown:     baseCooldown,
		ExtendedCooldown: extendedCooldown,
	})
}

func locusPair(locus, first, second string) impl.LocusPair {
	return impl.LocusPair{Locus: locus, Alleles: [2]string{first, second}}
}

func mustRegisterPet(t *testing.T, b *impl.PetGeneBreeder, petID string, loci ...impl.LocusPair) {
	t.Helper()
	if err := b.RegisterPet(petID, loci); err != nil {
		t.Fatalf("RegisterPet(%q) failed: %v", petID, err)
	}
}

func mustPair(t *testing.T, b *impl.PetGeneBreeder, requestID, firstID, secondID string) impl.Gestation {
	t.Helper()
	gestation, err := b.Pair(requestID, firstID, secondID)
	if err != nil {
		t.Fatalf("Pair(%q) failed: %v", requestID, err)
	}
	return gestation
}

func mustDeliver(t *testing.T, b *impl.PetGeneBreeder, requestID string) impl.Birth {
	t.Helper()
	birth, err := b.Deliver(requestID)
	if err != nil {
		t.Fatalf("Deliver(%q) failed: %v", requestID, err)
	}
	return birth
}

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9
}

func TestGeneConfigFallsBackToSingleLimits(t *testing.T) {
	b := impl.NewPetGeneBreeder(impl.GeneConfig{KinshipThreshold: -2})
	cfg := b.Config()
	if cfg.MaxBreedsPerPet != 1 || cfg.MaxGestations != 1 || cfg.KinshipThreshold != 0 {
		t.Fatalf("zero config = %+v, want counts 1 and threshold 0", cfg)
	}
	b = newBreeder(4, 0.3, 6, 5, 10, 20)
	cfg = b.Config()
	want := impl.GeneConfig{MaxBreedsPerPet: 4, KinshipThreshold: 0.3, MaxGestations: 6, GestationFrames: 5, BaseCooldown: 10, ExtendedCooldown: 20}
	if cfg != want {
		t.Fatalf("explicit config = %+v, want %+v", cfg, want)
	}
}

func TestRegisterPetValidatesIdentityAndGenes(t *testing.T) {
	b := newBreeder(3, 0.3, 3, 0, 0, 0)
	if err := b.RegisterPet(" ", []impl.LocusPair{locusPair("coat", "A", "a")}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank pet error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	if err := b.RegisterPet("p1", []impl.LocusPair{locusPair("coat", "A", "a")}); !errors.Is(err, impl.ErrPetExists) {
		t.Fatalf("duplicate pet error = %v, want ErrPetExists", err)
	}
	if err := b.RegisterPet("p2", nil); !errors.Is(err, impl.ErrInvalidGenes) {
		t.Fatalf("empty genes error = %v, want ErrInvalidGenes", err)
	}
	if err := b.RegisterPet("p2", []impl.LocusPair{locusPair("coat", "AA", "a")}); !errors.Is(err, impl.ErrInvalidGenes) {
		t.Fatalf("long allele error = %v, want ErrInvalidGenes", err)
	}
	if err := b.RegisterPet("p2", []impl.LocusPair{locusPair("coat", "A", "b")}); !errors.Is(err, impl.ErrInvalidGenes) {
		t.Fatalf("mixed letter error = %v, want ErrInvalidGenes", err)
	}
	if err := b.RegisterPet("p2", []impl.LocusPair{locusPair("coat", "A", "a"), locusPair("coat", "a", "a")}); !errors.Is(err, impl.ErrInvalidGenes) {
		t.Fatalf("duplicate locus error = %v, want ErrInvalidGenes", err)
	}
	if err := b.RegisterPet("p2", []impl.LocusPair{locusPair(" ", "A", "a")}); !errors.Is(err, impl.ErrInvalidGenes) {
		t.Fatalf("blank locus error = %v, want ErrInvalidGenes", err)
	}
	if stats := b.Stats(); stats.Pets != 1 {
		t.Fatalf("pets = %d, want 1", stats.Pets)
	}
}

func TestPhenotypeFollowsDominantAlleles(t *testing.T) {
	b := newBreeder(3, 0.3, 3, 0, 0, 0)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"), locusPair("tail", "r", "R"))
	mustRegisterPet(t, b, "p2", locusPair("coat", "a", "a"))
	got, err := b.Phenotype("p1")
	if err != nil {
		t.Fatalf("Phenotype(p1) failed: %v", err)
	}
	want := map[string]string{"coat": "A", "tail": "R"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("phenotype = %v, want %v", got, want)
	}
	got, err = b.Phenotype("p2")
	if err != nil {
		t.Fatalf("Phenotype(p2) failed: %v", err)
	}
	if !reflect.DeepEqual(got, map[string]string{"coat": "a"}) {
		t.Fatalf("recessive phenotype = %v, want coat a", got)
	}
	if _, err := b.Phenotype("ghost"); !errors.Is(err, impl.ErrPetNotFound) {
		t.Fatalf("missing phenotype error = %v, want ErrPetNotFound", err)
	}
}

func TestPetInfoStartsEmpty(t *testing.T) {
	b := newBreeder(3, 0.3, 3, 0, 0, 0)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	info, ok := b.Pet("p1")
	if !ok {
		t.Fatal("Pet(p1) reported a missing pet")
	}
	if info.PetID != "p1" || info.Breeds != 0 || info.CooldownUntil != 0 || info.Degraded || len(info.Parents) != 0 {
		t.Fatalf("pet info = %+v, want a fresh founder", info)
	}
	if !reflect.DeepEqual(info.Loci, map[string][2]string{"coat": {"A", "a"}}) {
		t.Fatalf("loci = %v, want the registered pair", info.Loci)
	}
	if !reflect.DeepEqual(info.Phenotype, map[string]string{"coat": "A"}) {
		t.Fatalf("phenotype = %v, want coat A", info.Phenotype)
	}
	if _, ok := b.Pet("ghost"); ok {
		t.Fatal("Pet(ghost) reported a pet")
	}
}

func TestKinshipFollowsCommonAncestorDepth(t *testing.T) {
	b := newBreeder(5, 0.3, 5, 0, 0, 0)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p2", locusPair("coat", "A", "a"))
	if value, err := b.Kinship("p1", "p2"); err != nil || !almostEqual(value, 0) {
		t.Fatalf("founder kinship = %v/%v, want 0", value, err)
	}
	mustPair(t, b, "r1", "p1", "p2")
	first := mustDeliver(t, b, "r1")
	if value, err := b.Kinship("p1", first.PetID); err != nil || !almostEqual(value, 0.5) {
		t.Fatalf("parent-child kinship = %v/%v, want 0.5", value, err)
	}
	if value, err := b.Kinship(first.PetID, first.PetID); err != nil || !almostEqual(value, 1) {
		t.Fatalf("self kinship = %v/%v, want 1", value, err)
	}
	mustPair(t, b, "r2", "p1", "p2")
	second := mustDeliver(t, b, "r2")
	if value, err := b.Kinship(first.PetID, second.PetID); err != nil || !almostEqual(value, 0.25) {
		t.Fatalf("sibling kinship = %v/%v, want 0.25", value, err)
	}
	if _, err := b.Kinship("p1", "ghost"); !errors.Is(err, impl.ErrPetNotFound) {
		t.Fatalf("missing kinship error = %v, want ErrPetNotFound", err)
	}
}

func TestCanPairChecksIdentityCooldownAndBudget(t *testing.T) {
	b := newBreeder(1, 0.3, 5, 0, 5, 5)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p2", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p3", locusPair("coat", "A", "a"))
	if err := b.CanPair("p1", "p1"); !errors.Is(err, impl.ErrSamePet) {
		t.Fatalf("self pair error = %v, want ErrSamePet", err)
	}
	if err := b.CanPair("p1", "ghost"); !errors.Is(err, impl.ErrPetNotFound) {
		t.Fatalf("missing pair error = %v, want ErrPetNotFound", err)
	}
	mustPair(t, b, "r1", "p1", "p2")
	mustDeliver(t, b, "r1")
	if err := b.CanPair("p1", "p3"); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("cooldown pair error = %v, want ErrCooldown", err)
	}
	b.SetFrame(5)
	if err := b.CanPair("p1", "p3"); !errors.Is(err, impl.ErrBreedBudget) {
		t.Fatalf("exhausted pair error = %v, want ErrBreedBudget", err)
	}
	if err := b.CanPair("p3", "p2"); !errors.Is(err, impl.ErrBreedBudget) {
		t.Fatalf("exhausted second parent error = %v, want ErrBreedBudget", err)
	}
}

func TestRepeatedPairRequestCreatesOneGestation(t *testing.T) {
	b := newBreeder(5, 0.3, 5, 1, 0, 0)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p2", locusPair("coat", "A", "a"))

	const workers = 24
	var wg sync.WaitGroup
	gestations := make(chan impl.Gestation, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gestation, err := b.Pair("r1", "p1", "p2")
			gestations <- gestation
			errs <- err
		}()
	}
	wg.Wait()
	close(gestations)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Pair error = %v, want nil", err)
		}
	}
	for gestation := range gestations {
		if gestation.RequestID != "r1" || gestation.DueFrame != 1 {
			t.Fatalf("gestation = %+v, want request r1 due at frame 1", gestation)
		}
	}
	info, _ := b.Pet("p1")
	if info.Breeds != 1 {
		t.Fatalf("parent breed count = %d, want 1", info.Breeds)
	}
	stats := b.Stats()
	if stats.Breeds != 1 || stats.Gestations != 1 {
		t.Fatalf("stats after repeated pair = %+v, want one pairing and one gestation", stats)
	}
}

func TestPairDoesNotChargeWhenEitherParentIsExhausted(t *testing.T) {
	b := newBreeder(1, 0.3, 5, 0, 0, 0)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p2", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p3", locusPair("coat", "A", "a"))
	mustPair(t, b, "r1", "p1", "p2")
	mustDeliver(t, b, "r1")
	if _, err := b.Pair("r2", "p1", "p3"); !errors.Is(err, impl.ErrBreedBudget) {
		t.Fatalf("exhausted pair error = %v, want ErrBreedBudget", err)
	}
	info, _ := b.Pet("p3")
	if info.Breeds != 0 {
		t.Fatalf("spared parent breed count = %d, want 0", info.Breeds)
	}
	if stats := b.Stats(); stats.Gestations != 0 || stats.Breeds != 1 {
		t.Fatalf("stats after rejected pair = %+v, want no new gestation", stats)
	}
}

func TestGestationBudgetCapsPendingPairings(t *testing.T) {
	b := newBreeder(5, 0.3, 1, 3, 0, 0)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p2", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p3", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p4", locusPair("coat", "A", "a"))
	mustPair(t, b, "r1", "p1", "p2")
	if _, err := b.Pair("r2", "p3", "p4"); !errors.Is(err, impl.ErrGestationBudget) {
		t.Fatalf("gestation overflow error = %v, want ErrGestationBudget", err)
	}
	info, _ := b.Pet("p3")
	if info.Breeds != 0 {
		t.Fatalf("rejected parent breed count = %d, want 0", info.Breeds)
	}
	if stats := b.Stats(); stats.Gestations != 1 {
		t.Fatalf("gestations = %d, want 1", stats.Gestations)
	}
}

func TestDeliverWaitsForBirthFrame(t *testing.T) {
	b := newBreeder(5, 0.3, 5, 2, 0, 0)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p2", locusPair("coat", "A", "a"))
	if _, err := b.Deliver("r0"); !errors.Is(err, impl.ErrRequestUnknown) {
		t.Fatalf("unknown request error = %v, want ErrRequestUnknown", err)
	}
	mustPair(t, b, "r1", "p1", "p2")
	if _, err := b.Deliver("r1"); !errors.Is(err, impl.ErrNotDue) {
		t.Fatalf("early delivery error = %v, want ErrNotDue", err)
	}
	b.SetFrame(1)
	if _, err := b.Deliver("r1"); !errors.Is(err, impl.ErrNotDue) {
		t.Fatalf("delivery one frame early error = %v, want ErrNotDue", err)
	}
	b.SetFrame(2)
	birth := mustDeliver(t, b, "r1")
	if birth.BirthFrame != 2 || birth.PetID == "" {
		t.Fatalf("birth = %+v, want a child born at frame 2", birth)
	}
	if _, ok := b.Pet(birth.PetID); !ok {
		t.Fatalf("child %q was not registered", birth.PetID)
	}
	if stats := b.Stats(); stats.Births != 1 || stats.Gestations != 0 {
		t.Fatalf("stats after birth = %+v, want one birth and no pending gestation", stats)
	}
}

func TestDeliverIsIdempotentPerRequest(t *testing.T) {
	b := newBreeder(5, 0.3, 5, 0, 0, 0)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p2", locusPair("coat", "a", "a"))
	mustPair(t, b, "r1", "p1", "p2")
	first := mustDeliver(t, b, "r1")
	second := mustDeliver(t, b, "r1")
	if second.PetID != first.PetID {
		t.Fatalf("second delivery pet = %q, want %q", second.PetID, first.PetID)
	}
	mustPair(t, b, "r1", "p1", "p2")
	stats := b.Stats()
	if stats.Births != 1 || stats.Pets != 3 || stats.Breeds != 1 {
		t.Fatalf("stats after repeated delivery = %+v, want one birth, three pets and one pairing", stats)
	}
}

func TestChildTakesOneAlleleFromEachParent(t *testing.T) {
	b := newBreeder(5, 0.3, 5, 0, 3, 7)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "A"))
	mustRegisterPet(t, b, "p2", locusPair("coat", "a", "a"))
	mustPair(t, b, "r1", "p1", "p2")
	birth := mustDeliver(t, b, "r1")
	alleles := birth.Loci["coat"]
	if len(alleles) != 2 {
		t.Fatalf("child alleles = %v, want two alleles", alleles)
	}
	hasDominant, hasRecessive := false, false
	for _, allele := range alleles {
		switch allele {
		case "A":
			hasDominant = true
		case "a":
			hasRecessive = true
		default:
			t.Fatalf("unexpected child allele %q", allele)
		}
	}
	if !hasDominant || !hasRecessive {
		t.Fatalf("child alleles = %v, want one allele from each parent", alleles)
	}
	if birth.Phenotype["coat"] != "A" {
		t.Fatalf("child phenotype = %v, want coat A", birth.Phenotype)
	}
	if birth.Degraded || birth.CooldownUntil != 3 {
		t.Fatalf("birth = %+v, want no degradation and the base cooldown", birth)
	}
}

func TestCloseKinshipAddsDegradationAndLongerCooldown(t *testing.T) {
	b := newBreeder(5, 0.3, 5, 0, 2, 7)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p2", locusPair("coat", "a", "a"))
	mustPair(t, b, "r1", "p1", "p2")
	first := mustDeliver(t, b, "r1")
	b.SetFrame(2)
	mustPair(t, b, "r2", first.PetID, "p1")
	birth := mustDeliver(t, b, "r2")
	if !birth.Degraded {
		t.Fatalf("birth = %+v, want the degradation mark", birth)
	}
	if birth.CooldownUntil != 9 {
		t.Fatalf("cooldown until = %d, want 9 (birth frame 2 plus the extended cooldown)", birth.CooldownUntil)
	}
	info, ok := b.Pet(birth.PetID)
	if !ok || !info.Degraded {
		t.Fatalf("child info = %+v/%v, want a degraded child", info, ok)
	}
	if stats := b.Stats(); stats.DegradedBirths != 1 || stats.Births != 2 {
		t.Fatalf("stats = %+v, want two births with one degraded", stats)
	}
}

func TestSnapshotRestoreKeepsPendingGestation(t *testing.T) {
	b := newBreeder(5, 0.3, 5, 3, 4, 8)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	mustRegisterPet(t, b, "p2", locusPair("coat", "A", "a"))
	mustPair(t, b, "r1", "p1", "p2")
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBreeder(5, 0.3, 5, 3, 4, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	gestation, ok := restored.Gestation("r1")
	if !ok || gestation.DueFrame != 3 {
		t.Fatalf("restored gestation = %+v/%v, want request r1 due at frame 3", gestation, ok)
	}
	b.SetFrame(3)
	restored.SetFrame(3)
	original := mustDeliver(t, b, "r1")
	copied := mustDeliver(t, restored, "r1")
	if !reflect.DeepEqual(copied, original) {
		t.Fatalf("restored birth = %+v, want %+v", copied, original)
	}
	if restored.Stats() != b.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), b.Stats())
	}
	if _, ok := restored.Pet(copied.PetID); !ok {
		t.Fatalf("restored child %q is missing", copied.PetID)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newBreeder(5, 0.3, 5, 3, 4, 8)
	mustRegisterPet(t, b, "p1", locusPair("coat", "A", "a"))
	b.SetFrame(7)
	before := b.Stats()
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore([]byte("not-a-breeder-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if b.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", b.Stats(), before)
	}
	if _, ok := b.Pet("p1"); !ok {
		t.Fatal("Pet(p1) disappeared after a rejected restore")
	}
}

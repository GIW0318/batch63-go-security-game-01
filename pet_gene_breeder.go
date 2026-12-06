package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering pets and while pairing them.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrPetExists       = errors.New("pet already registered")
	ErrPetNotFound     = errors.New("pet not found")
	ErrInvalidGenes    = errors.New("invalid gene pair")
	ErrBreedBudget     = errors.New("breeding budget exhausted")
	ErrCooldown        = errors.New("pet still cooling down")
	ErrGestationBudget = errors.New("gestation budget exhausted")
	ErrNotDue          = errors.New("gestation not due")
	ErrRequestUnknown  = errors.New("breeding request unknown")
	ErrSamePet         = errors.New("cannot pair a pet with itself")
	ErrBadSnapshot     = errors.New("malformed breeder snapshot")
)

// GeneConfig carries the breeding limits and the logical frame durations.
// Non-positive counts fall back to one; a negative kinship threshold falls
// back to zero.
type GeneConfig struct {
	MaxBreedsPerPet  int
	KinshipThreshold float64
	MaxGestations    int
	GestationFrames  uint64
	BaseCooldown     uint64
	ExtendedCooldown uint64
}

// LocusPair is the ordered allele pair of one gene locus.
type LocusPair struct {
	Locus   string
	Alleles [2]string
}

// PetInfo describes one registered pet.
type PetInfo struct {
	PetID         string
	Loci          map[string][2]string
	Phenotype     map[string]string
	Breeds        int
	CooldownUntil uint64
	Degraded      bool
	Parents       []string
}

// Gestation records one pairing waiting for its birth frame.
type Gestation struct {
	RequestID string
	FirstID   string
	SecondID  string
	DueFrame  uint64
}

// Birth describes the offspring produced by one breeding request.
type Birth struct {
	RequestID     string
	PetID         string
	Loci          map[string][2]string
	Phenotype     map[string]string
	Degraded      bool
	BirthFrame    uint64
	CooldownUntil uint64
}

// BreedStats reports the breeder occupancy and the cumulative counters.
type BreedStats struct {
	Pets           int
	Breeds         int
	Gestations     int
	Births         int
	DegradedBirths int
}

// PetGeneBreeder owns the registered pets, the pending gestations and the
// delivered births.
type PetGeneBreeder struct {
	cfg   GeneConfig
	frame uint64
	mu    sync.Mutex
}

// NewPetGeneBreeder builds an empty breeder with the given limits.
func NewPetGeneBreeder(cfg GeneConfig) *PetGeneBreeder {
	return &PetGeneBreeder{cfg: cfg}
}

// Config returns the limits the breeder was built with.
func (b *PetGeneBreeder) Config() GeneConfig {
	return b.cfg
}

// SetFrame moves the logical frame used for gestation and cooldown decisions.
func (b *PetGeneBreeder) SetFrame(frame uint64) {
	b.frame = frame
}

// RegisterPet registers one pet with its ordered allele pairs.
func (b *PetGeneBreeder) RegisterPet(petID string, loci []LocusPair) error {
	return errNotImplemented
}

// Phenotype returns the expressed allele of every locus of one pet.
func (b *PetGeneBreeder) Phenotype(petID string) (map[string]string, error) {
	return nil, errNotImplemented
}

// Pet returns a copy of the stored pet information.
func (b *PetGeneBreeder) Pet(petID string) (PetInfo, bool) {
	return PetInfo{}, false
}

// Kinship returns the ancestry coefficient of two pets.
func (b *PetGeneBreeder) Kinship(firstID, secondID string) (float64, error) {
	return 0, errNotImplemented
}

// CanPair reports whether two pets may be paired at the current frame.
func (b *PetGeneBreeder) CanPair(firstID, secondID string) error {
	return errNotImplemented
}

// Pair starts one gestation for the request.
func (b *PetGeneBreeder) Pair(requestID, firstID, secondID string) (Gestation, error) {
	return Gestation{}, errNotImplemented
}

// Deliver produces the offspring of one gestation once its frame has arrived.
func (b *PetGeneBreeder) Deliver(requestID string) (Birth, error) {
	return Birth{}, errNotImplemented
}

// Gestation returns the stored gestation of one request.
func (b *PetGeneBreeder) Gestation(requestID string) (Gestation, bool) {
	return Gestation{}, false
}

// Stats reports the breeder counters.
func (b *PetGeneBreeder) Stats() BreedStats {
	return BreedStats{}
}

// Snapshot exports pets, gestations, births and counters.
func (b *PetGeneBreeder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole breeder state from a snapshot.
func (b *PetGeneBreeder) Restore(data []byte) error {
	return errNotImplemented
}

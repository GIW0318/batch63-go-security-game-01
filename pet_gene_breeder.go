package task

import (
	"encoding/json"
	"errors"
	"hash/fnv"
	"math"
	"sort"
	"strings"
	"sync"
)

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

const snapshotMagic = "gsb-batch63-go-game-dev-20-pet-gene-breeder-snapshot-v1"

// PetGeneBreeder owns the registered pets, the pending gestations and the
// delivered births.
type PetGeneBreeder struct {
	cfg      GeneConfig
	frame    uint64
	mu       sync.Mutex
	pets     map[string]*PetInfo
	requests map[string]Gestation
	births   map[string]Birth
}

// NewPetGeneBreeder builds an empty breeder with the given limits.
func NewPetGeneBreeder(cfg GeneConfig) *PetGeneBreeder {
	return &PetGeneBreeder{
		cfg:      normalizeConfig(cfg),
		pets:     make(map[string]*PetInfo),
		requests: make(map[string]Gestation),
		births:   make(map[string]Birth),
	}
}

func normalizeConfig(cfg GeneConfig) GeneConfig {
	if cfg.MaxBreedsPerPet <= 0 {
		cfg.MaxBreedsPerPet = 1
	}
	if cfg.MaxGestations <= 0 {
		cfg.MaxGestations = 1
	}
	if cfg.KinshipThreshold < 0 {
		cfg.KinshipThreshold = 0
	}
	return cfg
}

// Config returns the limits the breeder was built with.
func (b *PetGeneBreeder) Config() GeneConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetFrame moves the logical frame used for gestation and cooldown decisions.
func (b *PetGeneBreeder) SetFrame(frame uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.frame = frame
}

// RegisterPet registers one pet with its ordered allele pairs.
func (b *PetGeneBreeder) RegisterPet(petID string, loci []LocusPair) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(petID) == "" {
		return ErrInvalidRequest
	}
	if _, exists := b.pets[petID]; exists {
		return ErrPetExists
	}
	locusMap, phenotypeMap, err := buildLocusMaps(loci)
	if err != nil {
		return err
	}
	b.pets[petID] = &PetInfo{
		PetID:     petID,
		Loci:      locusMap,
		Phenotype: phenotypeMap,
		Parents:   []string{},
	}
	return nil
}

// Phenotype returns the expressed allele of every locus of one pet.
func (b *PetGeneBreeder) Phenotype(petID string) (map[string]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	pet, ok := b.pets[petID]
	if !ok {
		return nil, ErrPetNotFound
	}
	return cloneStringMap(pet.Phenotype), nil
}

// Pet returns a copy of the stored pet information.
func (b *PetGeneBreeder) Pet(petID string) (PetInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	pet, ok := b.pets[petID]
	if !ok {
		return PetInfo{}, false
	}
	return clonePetInfo(pet), true
}

// Kinship returns the ancestry coefficient of two pets.
func (b *PetGeneBreeder) Kinship(firstID, secondID string) (float64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.pets[firstID]; !ok {
		return 0, ErrPetNotFound
	}
	if _, ok := b.pets[secondID]; !ok {
		return 0, ErrPetNotFound
	}
	return b.kinshipLocked(firstID, secondID), nil
}

// CanPair reports whether two pets may be paired at the current frame.
func (b *PetGeneBreeder) CanPair(firstID, secondID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.checkPairLocked(firstID, secondID)
}

// Pair starts one gestation for the request.
func (b *PetGeneBreeder) Pair(requestID, firstID, secondID string) (Gestation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(requestID) == "" {
		return Gestation{}, ErrInvalidRequest
	}
	if gestation, ok := b.requests[requestID]; ok {
		return gestation, nil
	}
	if err := b.checkPairLocked(firstID, secondID); err != nil {
		return Gestation{}, err
	}

	gestation := Gestation{
		RequestID: requestID,
		FirstID:   firstID,
		SecondID:  secondID,
		DueFrame:  b.frame + b.cfg.GestationFrames,
	}
	b.requests[requestID] = gestation
	b.pets[firstID].Breeds++
	b.pets[secondID].Breeds++
	return gestation, nil
}

// Deliver produces the offspring of one gestation once its frame has arrived.
func (b *PetGeneBreeder) Deliver(requestID string) (Birth, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(requestID) == "" {
		return Birth{}, ErrRequestUnknown
	}
	if birth, ok := b.births[requestID]; ok {
		return birth, nil
	}
	gestation, ok := b.requests[requestID]
	if !ok {
		return Birth{}, ErrRequestUnknown
	}
	if b.frame < gestation.DueFrame {
		return Birth{}, ErrNotDue
	}

	first := b.pets[gestation.FirstID]
	second := b.pets[gestation.SecondID]
	degraded := b.kinshipLocked(gestation.FirstID, gestation.SecondID) > b.cfg.KinshipThreshold

	cooldownFrames := b.cfg.BaseCooldown
	if degraded {
		cooldownFrames = b.cfg.ExtendedCooldown
	}
	birthFrame := b.frame
	cooldownUntil := birthFrame + cooldownFrames
	childID := offspringPetID(requestID)
	childLoci := inheritLoci(requestID, first, second)
	childPhenotype := phenotypeMapForLoci(childLoci)

	birth := Birth{
		RequestID:     requestID,
		PetID:         childID,
		Loci:          childLoci,
		Phenotype:     childPhenotype,
		Degraded:      degraded,
		BirthFrame:    birthFrame,
		CooldownUntil: cooldownUntil,
	}

	b.pets[childID] = &PetInfo{
		PetID:         childID,
		Loci:          childLoci,
		Phenotype:     childPhenotype,
		CooldownUntil: cooldownUntil,
		Degraded:      degraded,
		Parents:       []string{gestation.FirstID, gestation.SecondID},
	}
	b.pets[gestation.FirstID].CooldownUntil = cooldownUntil
	b.pets[gestation.SecondID].CooldownUntil = cooldownUntil
	b.births[requestID] = birth
	return birth, nil
}

// Gestation returns the stored gestation of one request.
func (b *PetGeneBreeder) Gestation(requestID string) (Gestation, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	gestation, ok := b.requests[requestID]
	return gestation, ok
}

// Stats reports the breeder counters.
func (b *PetGeneBreeder) Stats() BreedStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	degradedBirths := 0
	for _, birth := range b.births {
		if birth.Degraded {
			degradedBirths++
		}
	}
	return BreedStats{
		Pets:           len(b.pets),
		Breeds:         len(b.requests),
		Gestations:     len(b.requests) - len(b.births),
		Births:         len(b.births),
		DegradedBirths: degradedBirths,
	}
}

// Snapshot exports pets, parent relations, breeding counts, cooldowns,
// degradation marks, gestations and delivered births.
func (b *PetGeneBreeder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snapshot := snapshotData{
		Magic: snapshotMagic,
		Frame: b.frame,
		Cfg:   b.cfg,
	}
	for _, petID := range sortedMapKeys(b.pets) {
		snapshot.Pets = append(snapshot.Pets, clonePetInfo(b.pets[petID]))
	}
	for _, requestID := range sortedMapKeys(b.requests) {
		snapshot.Requests = append(snapshot.Requests, b.requests[requestID])
	}
	for _, requestID := range sortedMapKeys(b.births) {
		snapshot.Births = append(snapshot.Births, b.births[requestID])
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole breeder state from a snapshot. A malformed
// snapshot is rejected without touching the current state.
func (b *PetGeneBreeder) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic {
		return ErrBadSnapshot
	}

	pets := make(map[string]*PetInfo, len(snapshot.Pets))
	for _, info := range snapshot.Pets {
		if strings.TrimSpace(info.PetID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := pets[info.PetID]; exists {
			return ErrBadSnapshot
		}
		loci, phenotype, err := buildLocusMapsFromStored(info.Loci)
		if err != nil {
			return ErrBadSnapshot
		}
		info.Loci = loci
		info.Phenotype = phenotype
		if info.Parents == nil {
			info.Parents = []string{}
		}
		petCopy := info
		pets[info.PetID] = &petCopy
	}

	requests := make(map[string]Gestation, len(snapshot.Requests))
	for _, gestation := range snapshot.Requests {
		if strings.TrimSpace(gestation.RequestID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := requests[gestation.RequestID]; exists {
			return ErrBadSnapshot
		}
		if _, ok := pets[gestation.FirstID]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := pets[gestation.SecondID]; !ok {
			return ErrBadSnapshot
		}
		requests[gestation.RequestID] = gestation
	}

	births := make(map[string]Birth, len(snapshot.Births))
	for _, birth := range snapshot.Births {
		if strings.TrimSpace(birth.RequestID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := births[birth.RequestID]; exists {
			return ErrBadSnapshot
		}
		gestation, ok := requests[birth.RequestID]
		if !ok {
			return ErrBadSnapshot
		}
		child, ok := pets[birth.PetID]
		if !ok {
			return ErrBadSnapshot
		}
		if birth.PetID != offspringPetID(birth.RequestID) {
			return ErrBadSnapshot
		}
		if len(child.Parents) != 2 ||
			child.Parents[0] != gestation.FirstID ||
			child.Parents[1] != gestation.SecondID {
			return ErrBadSnapshot
		}
		births[birth.RequestID] = birth
	}

	b.cfg = normalizeConfig(snapshot.Cfg)
	b.frame = snapshot.Frame
	b.pets = pets
	b.requests = requests
	b.births = births
	return nil
}

type snapshotData struct {
	Magic    string      `json:"magic"`
	Frame    uint64      `json:"frame"`
	Cfg      GeneConfig  `json:"cfg"`
	Pets     []PetInfo   `json:"pets"`
	Requests []Gestation `json:"requests"`
	Births   []Birth     `json:"births"`
}

// checkPairLocked applies the fail-closed pairing gates in the order used by
// CanPair and Pair. The caller holds b.mu.
func (b *PetGeneBreeder) checkPairLocked(firstID, secondID string) error {
	first, firstExists := b.pets[firstID]
	second, secondExists := b.pets[secondID]
	if !firstExists || !secondExists {
		return ErrPetNotFound
	}
	if firstID == secondID {
		return ErrSamePet
	}
	if b.frame < first.CooldownUntil || b.frame < second.CooldownUntil {
		return ErrCooldown
	}
	if first.Breeds >= b.cfg.MaxBreedsPerPet || second.Breeds >= b.cfg.MaxBreedsPerPet {
		return ErrBreedBudget
	}
	pendingGestations := len(b.requests) - len(b.births)
	if pendingGestations >= b.cfg.MaxGestations {
		return ErrGestationBudget
	}
	return nil
}

// kinshipLocked computes the coefficient from the nearest common ancestor
// depth sum. The caller holds b.mu.
func (b *PetGeneBreeder) kinshipLocked(firstID, secondID string) float64 {
	if firstID == secondID {
		return 1
	}
	depth := nearestCommonAncestorDepth(b.pets, firstID, secondID)
	if depth < 0 {
		return 0
	}
	return math.Pow(0.5, float64(depth))
}

func nearestCommonAncestorDepth(pets map[string]*PetInfo, firstID, secondID string) int {
	firstDistances := ancestorDistances(pets, firstID)
	secondDistances := ancestorDistances(pets, secondID)
	bestDepth := -1
	for ancestor, firstDepth := range firstDistances {
		secondDepth, hasCommon := secondDistances[ancestor]
		if !hasCommon {
			continue
		}
		total := firstDepth + secondDepth
		if bestDepth < 0 || total < bestDepth {
			bestDepth = total
		}
	}
	return bestDepth
}

func ancestorDistances(pets map[string]*PetInfo, rootID string) map[string]int {
	distances := map[string]int{rootID: 0}
	queue := []string{rootID}
	for len(queue) > 0 {
		currentID := queue[0]
		queue = queue[1:]
		pet := pets[currentID]
		if pet == nil {
			continue
		}
		for _, parentID := range pet.Parents {
			if parentID == "" {
				continue
			}
			if _, seen := distances[parentID]; seen {
				continue
			}
			distances[parentID] = distances[currentID] + 1
			queue = append(queue, parentID)
		}
	}
	return distances
}

func buildLocusMaps(input []LocusPair) (map[string][2]string, map[string]string, error) {
	if len(input) == 0 {
		return nil, nil, ErrInvalidGenes
	}
	loci := make(map[string][2]string, len(input))
	phenotype := make(map[string]string, len(input))
	for _, locus := range input {
		name := locus.Locus
		if strings.TrimSpace(name) == "" {
			return nil, nil, ErrInvalidGenes
		}
		if _, duplicated := loci[name]; duplicated {
			return nil, nil, ErrInvalidGenes
		}
		pair := locus.Alleles
		if !isSingleLetterAllele(pair[0]) || !isSingleLetterAllele(pair[1]) {
			return nil, nil, ErrInvalidGenes
		}
		if toUpperASCII(pair[0]) != toUpperASCII(pair[1]) {
			return nil, nil, ErrInvalidGenes
		}
		loci[name] = pair
		phenotype[name] = expressedAllele(pair)
	}
	return loci, phenotype, nil
}

func buildLocusMapsFromStored(stored map[string][2]string) (map[string][2]string, map[string]string, error) {
	if len(stored) == 0 {
		return nil, nil, ErrInvalidGenes
	}
	loci := make(map[string][2]string, len(stored))
	phenotype := make(map[string]string, len(stored))
	for name, pair := range stored {
		if strings.TrimSpace(name) == "" {
			return nil, nil, ErrInvalidGenes
		}
		if !isSingleLetterAllele(pair[0]) || !isSingleLetterAllele(pair[1]) {
			return nil, nil, ErrInvalidGenes
		}
		if toUpperASCII(pair[0]) != toUpperASCII(pair[1]) {
			return nil, nil, ErrInvalidGenes
		}
		loci[name] = pair
		phenotype[name] = expressedAllele(pair)
	}
	return loci, phenotype, nil
}

func isSingleLetterAllele(allele string) bool {
	return len(allele) == 1 && isASCIILetterByte(allele[0])
}

func isASCIILetterByte(value byte) bool {
	return (value >= 'A' && value <= 'Z') || (value >= 'a' && value <= 'z')
}

func toUpperASCII(allele string) string {
	value := allele[0]
	if value >= 'a' && value <= 'z' {
		return string(value - 'a' + 'A')
	}
	return allele
}

func expressedAllele(pair [2]string) string {
	for _, allele := range pair {
		if allele[0] >= 'A' && allele[0] <= 'Z' {
			return allele
		}
	}
	return pair[0]
}

func phenotypeMapForLoci(loci map[string][2]string) map[string]string {
	phenotype := make(map[string]string, len(loci))
	for name, pair := range loci {
		phenotype[name] = expressedAllele(pair)
	}
	return phenotype
}

func offspringPetID(requestID string) string {
	return "child-" + requestID
}

// inheritLoci draws one allele from each parent at every shared locus. The
// selector bits are derived from a hash of the request id and locus name
// together with the parent side, so the same request and parents always
// reproduce the same combination, including when both parents carry the
// exact same allele pair.
func inheritLoci(requestID string, first, second *PetInfo) map[string][2]string {
	childLoci := make(map[string][2]string)
	for locusName, firstPair := range first.Loci {
		secondPair, shared := second.Loci[locusName]
		if !shared {
			continue
		}
		firstIndex := deriveSelector(requestID, locusName, 0)
		secondIndex := deriveSelector(requestID, locusName, 1)
		childLoci[locusName] = [2]string{firstPair[firstIndex], secondPair[secondIndex]}
	}
	return childLoci
}

func deriveSelector(requestID, locusName string, side byte) int {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(requestID))
	_, _ = hash.Write([]byte{0x1f})
	_, _ = hash.Write([]byte(locusName))
	_, _ = hash.Write([]byte{0x1f, side})
	return int(hash.Sum64() & 1)
}

func clonePetInfo(pet *PetInfo) PetInfo {
	return PetInfo{
		PetID:         pet.PetID,
		Loci:          cloneLocusMap(pet.Loci),
		Phenotype:     cloneStringMap(pet.Phenotype),
		Breeds:        pet.Breeds,
		CooldownUntil: pet.CooldownUntil,
		Degraded:      pet.Degraded,
		Parents:       append([]string(nil), pet.Parents...),
	}
}

func cloneLocusMap(source map[string][2]string) map[string][2]string {
	result := make(map[string][2]string, len(source))
	for name, pair := range source {
		result[name] = pair
	}
	return result
}

func cloneStringMap(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func sortedMapKeys[V any](source map[string]V) []string {
	keys := make([]string, 0, len(source))
	for key := range source {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

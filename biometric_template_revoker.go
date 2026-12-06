package task

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Errors reported while enrolling, revoking and matching templates.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrSubjectNotFound  = errors.New("subject not found")
	ErrTemplateNotFound = errors.New("template not found")
	ErrTemplateRevoked  = errors.New("template generation revoked")
	ErrCrossApplication = errors.New("cross application match rejected")
	ErrParamMismatch    = errors.New("transform parameter mismatch")
	ErrTemplateLimit    = errors.New("subject template limit reached")
	ErrBadSnapshot      = errors.New("malformed biometric snapshot")
)

// BiometricConfig carries the bounds applied to one guard. A non-positive
// bound means that the corresponding dimension is unlimited.
type BiometricConfig struct {
	MaxTemplatesPerSubject int
	MaxParamLength         int
	MaxCandidates          int
	AcceptThreshold        int
}

// BiometricTemplate holds one projected template. The raw feature vector is
// never stored; Vector is the projection result and keeps the enrolled feature
// dimension, and ParamID identifies the transform parameters of one application
// and generation. State is "active" or "revoked".
type BiometricTemplate struct {
	TemplateID  string
	SubjectID   string
	Application string
	ParamID     string
	Generation  int
	State       string
	Vector      []int
}

// MatchRequest asks to compare one probe against one template. Probe is a raw
// feature vector that is projected with the template parameters before the
// comparison.
type MatchRequest struct {
	Application string
	TemplateID  string
	ParamID     string
	Probe       []int
}

// MatchResult reports one comparison. Similarity is a basis-point score in
// the range 0 to 10000; IntervalLow and IntervalHigh bound the reported
// similarity. Reason is "ok" or "below-threshold".
type MatchResult struct {
	Accepted     bool
	Similarity   int
	IntervalLow  int
	IntervalHigh int
	Reason       string
	TemplateID   string
}

// SubjectStatus reports one subject inside one application. Generation is the
// current template generation of that subject.
type SubjectStatus struct {
	SubjectID        string
	Application      string
	Generation       int
	ActiveTemplates  int
	RevokedTemplates int
}

// BiometricStats is the cumulative accounting kept by the guard.
type BiometricStats struct {
	Subjects  int
	Templates int
	Active    int
	Revoked   int
	Matches   int
	Accepted  int
	Rejected  int
}

const (
	stateActive  = "active"
	stateRevoked = "revoked"

	snapshotVersion = 1

	basisPointsFull = 10000
	// intervalMarginBP is the conservative half-width of the reported score
	// interval, in basis points. Acceptance is decided on IntervalLow.
	intervalMarginBP = 250
	// proximityTolerance is the projected-domain coordinate distance over
	// which one position decays from full to zero closeness.
	proximityTolerance = 1000
)

// subjectKey identifies one subject inside one access application.
type subjectKey struct {
	subjectID   string
	application string
}

// transformParameters is the per-subject, per-application, per-generation
// transform. The template only references ParamID; the parameter vectors live
// in the generation registry so probes can be projected for comparison.
type transformParameters struct {
	ParamID string `json:"param_id"`
	Seed    int64  `json:"seed"`
	Mul     []int  `json:"mul"`
	Add     []int  `json:"add"`
}

// subjectRecord keeps the current generation and every generation's transform
// parameters for one (subject, application) pair.
type subjectRecord struct {
	SubjectID   string                       `json:"subject_id"`
	Application string                       `json:"application"`
	Generation  int                          `json:"generation"`
	Params      map[int]*transformParameters `json:"params"`
}

// snapshotFile is the durable wire format of the whole guard.
type snapshotFile struct {
	Version   int                  `json:"version"`
	Config    BiometricConfig      `json:"config"`
	Stats     BiometricStats       `json:"stats"`
	Subjects  []snapshotSubject    `json:"subjects"`
	Templates []BiometricTemplate  `json:"templates"`
	Params    []snapshotParamEntry `json:"params"`
}

type snapshotSubject struct {
	SubjectID   string `json:"subject_id"`
	Application string `json:"application"`
	Generation  int    `json:"generation"`
}

type snapshotParamEntry struct {
	SubjectID   string               `json:"subject_id"`
	Application string               `json:"application"`
	Generation  int                  `json:"generation"`
	Parameters  *transformParameters `json:"parameters"`
}

// BiometricTemplateRevoker projects each enrolled feature vector with
// per-subject, per-application and per-generation transform parameters and
// stores only the projection result and the parameter identifier. Revoking a
// subject advances its generation and immediately invalidates every template
// of the previous generation; re-enrolment uses new parameters. Templates from
// different applications cannot be compared. All state transitions happen
// under one mutex so enrolment visibility and generation registration are
// atomic.
type BiometricTemplateRevoker struct {
	cfg       BiometricConfig
	mu        sync.Mutex
	stats     BiometricStats
	templates map[string]*BiometricTemplate
	subjects  map[subjectKey]*subjectRecord
}

// NewBiometricTemplateRevoker builds an empty guard with the given bounds.
func NewBiometricTemplateRevoker(cfg BiometricConfig) *BiometricTemplateRevoker {
	return &BiometricTemplateRevoker{
		cfg:       cfg,
		templates: make(map[string]*BiometricTemplate),
		subjects:  make(map[subjectKey]*subjectRecord),
	}
}

// Config returns the bounds the guard was built with.
func (g *BiometricTemplateRevoker) Config() BiometricConfig {
	return g.cfg
}

// Enroll projects one feature vector and registers one active template in the
// subject's current generation. The first generation of one subject inside
// one application is 1. The template write and the generation/parameter
// registration commit in a single critical section.
func (g *BiometricTemplateRevoker) Enroll(subjectID, application string, feature []int) (BiometricTemplate, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(subjectID) || isBlank(application) {
		return BiometricTemplate{}, fmt.Errorf("%w: subject id and application must be non-empty", ErrInvalidRequest)
	}
	if len(feature) == 0 {
		return BiometricTemplate{}, fmt.Errorf("%w: feature vector must be non-empty", ErrInvalidRequest)
	}
	if g.cfg.MaxParamLength > 0 && len(feature) > g.cfg.MaxParamLength {
		return BiometricTemplate{}, fmt.Errorf("%w: feature dimension %d exceeds MaxParamLength %d", ErrInvalidRequest, len(feature), g.cfg.MaxParamLength)
	}

	key := subjectKey{subjectID: subjectID, application: application}
	record, exists := g.subjects[key]
	if !exists {
		// Create the subject record and its generation-1 parameters together
		// with the first template so no template can ever be visible without a
		// registered generation.
		record = &subjectRecord{
			SubjectID:   subjectID,
			Application: application,
			Generation:  1,
			Params:      make(map[int]*transformParameters),
		}
		record.Params[1] = g.mintParameters(len(feature))
		g.subjects[key] = record
		g.stats.Subjects++
	}

	generation := record.Generation
	parameters := record.Params[generation]
	if parameters == nil {
		parameters = g.mintParameters(len(feature))
		record.Params[generation] = parameters
	}

	active := g.countActiveLocked(subjectID, application)
	if g.cfg.MaxTemplatesPerSubject > 0 && active >= g.cfg.MaxTemplatesPerSubject {
		// The limit is hit before any template is written; the freshly created
		// subject record only exists for a brand-new subject, which cannot
		// reach this branch because active is zero.
		return BiometricTemplate{}, fmt.Errorf("%w: subject %q in application %q already holds %d active templates (limit %d)", ErrTemplateLimit, subjectID, application, active, g.cfg.MaxTemplatesPerSubject)
	}

	projected := projectFeature(feature, parameters)
	template := &BiometricTemplate{
		TemplateID:  g.uniqueTemplateID(),
		SubjectID:   subjectID,
		Application: application,
		ParamID:     parameters.ParamID,
		Generation:  generation,
		State:       stateActive,
		Vector:      projected,
	}
	g.templates[template.TemplateID] = template
	g.stats.Templates++
	g.stats.Active++

	return cloneTemplate(template), nil
}

// Revoke advances the template generation of one subject and invalidates every
// active template of the previous generation. It returns the new generation,
// one more than the invalidated one. Old templates are flipped to revoked
// before the new generation and its parameters are registered.
func (g *BiometricTemplateRevoker) Revoke(subjectID, application string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(subjectID) || isBlank(application) {
		return 0, fmt.Errorf("%w: subject id and application must be non-empty", ErrInvalidRequest)
	}
	key := subjectKey{subjectID: subjectID, application: application}
	record, exists := g.subjects[key]
	if !exists {
		return 0, fmt.Errorf("%w: subject %q in application %q has no enrolment", ErrSubjectNotFound, subjectID, application)
	}

	// Step 1: invalidate every currently active template (all of them belong
	// to the generation being retired) before advancing the generation.
	for _, template := range g.templates {
		if template.SubjectID != subjectID || template.Application != application {
			continue
		}
		if template.State == stateActive {
			template.State = stateRevoked
			g.stats.Active--
			g.stats.Revoked++
		}
	}

	// Step 2: open the next generation with fresh transform parameters.
	newGeneration := record.Generation + 1
	parameterDimension := g.cfg.MaxParamLength
	if parameterDimension <= 0 {
		parameterDimension = 0
	}
	record.Generation = newGeneration
	record.Params[newGeneration] = g.mintParameters(parameterDimension)

	return newGeneration, nil
}

// Template returns one template by identifier. The returned value is a copy so
// callers cannot mutate the stored projection.
func (g *BiometricTemplateRevoker) Template(templateID string) (BiometricTemplate, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	template, ok := g.templates[templateID]
	if !ok {
		return BiometricTemplate{}, false
	}
	return cloneTemplate(template), true
}

// Subject reports the current generation and template counts of one subject
// inside one application.
func (g *BiometricTemplateRevoker) Subject(subjectID, application string) (SubjectStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(subjectID) || isBlank(application) {
		return SubjectStatus{}, fmt.Errorf("%w: subject id and application must be non-empty", ErrInvalidRequest)
	}
	key := subjectKey{subjectID: subjectID, application: application}
	record, ok := g.subjects[key]
	if !ok {
		return SubjectStatus{}, fmt.Errorf("%w: subject %q in application %q has no enrolment", ErrSubjectNotFound, subjectID, application)
	}

	status := SubjectStatus{
		SubjectID:   subjectID,
		Application: application,
		Generation:  record.Generation,
	}
	for _, template := range g.templates {
		if template.SubjectID != subjectID || template.Application != application {
			continue
		}
		switch template.State {
		case stateActive:
			status.ActiveTemplates++
		case stateRevoked:
			status.RevokedTemplates++
		}
	}
	return status, nil
}

// Match compares one probe against one template in the projected domain. Every
// validation failure returns a zero MatchResult and a wrapped sentinel error.
func (g *BiometricTemplateRevoker) Match(req MatchRequest) (MatchResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(req.Application) {
		return MatchResult{}, fmt.Errorf("%w: application must be non-empty", ErrInvalidRequest)
	}
	template, ok := g.templates[req.TemplateID]
	if !ok {
		return MatchResult{}, fmt.Errorf("%w: template id %q", ErrTemplateNotFound, req.TemplateID)
	}
	if template.Application != req.Application {
		return MatchResult{}, fmt.Errorf("%w: template %q belongs to application %q but request targets %q", ErrCrossApplication, template.TemplateID, template.Application, req.Application)
	}
	if req.ParamID != template.ParamID {
		return MatchResult{}, fmt.Errorf("%w: request parameter id %q does not match template parameter id %q", ErrParamMismatch, req.ParamID, template.ParamID)
	}
	if len(req.Probe) != len(template.Vector) {
		return MatchResult{}, fmt.Errorf("%w: probe dimension %d does not match template dimension %d", ErrInvalidRequest, len(req.Probe), len(template.Vector))
	}
	if template.State == stateRevoked {
		return MatchResult{}, fmt.Errorf("%w: template %q belongs to retired generation %d", ErrTemplateRevoked, template.TemplateID, template.Generation)
	}

	parameters, err := g.parametersForLocked(template)
	if err != nil {
		return MatchResult{}, err
	}

	probeProjection := projectFeature(req.Probe, parameters)
	result := scoreProjection(template, probeProjection, g.cfg.AcceptThreshold)

	g.stats.Matches++
	if result.Accepted {
		g.stats.Accepted++
	} else {
		g.stats.Rejected++
	}
	return result, nil
}

// MatchSubject compares one probe against every active template of one subject
// inside one application and returns the best result. Different generations
// and applications are never mixed: active templates all belong to the
// subject's current generation and application. The number of compared
// candidates is bounded by MaxCandidates; an over-budget candidate set fails
// closed.
func (g *BiometricTemplateRevoker) MatchSubject(subjectID, application string, probe []int) (MatchResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if isBlank(subjectID) || isBlank(application) {
		return MatchResult{}, fmt.Errorf("%w: subject id and application must be non-empty", ErrInvalidRequest)
	}
	key := subjectKey{subjectID: subjectID, application: application}
	record, ok := g.subjects[key]
	if !ok {
		return MatchResult{}, fmt.Errorf("%w: subject %q in application %q has no enrolment", ErrSubjectNotFound, subjectID, application)
	}
	if len(probe) == 0 {
		return MatchResult{}, fmt.Errorf("%w: probe vector must be non-empty", ErrInvalidRequest)
	}

	candidates := make([]*BiometricTemplate, 0)
	for _, template := range g.templates {
		if template.SubjectID == subjectID && template.Application == application && template.State == stateActive {
			candidates = append(candidates, template)
		}
	}
	if len(candidates) == 0 {
		return MatchResult{}, fmt.Errorf("%w: subject %q in application %q has no active template", ErrTemplateNotFound, subjectID, application)
	}
	if g.cfg.MaxCandidates > 0 && len(candidates) > g.cfg.MaxCandidates {
		return MatchResult{}, fmt.Errorf("%w: %d active candidates exceed MaxCandidates %d", ErrTemplateLimit, len(candidates), g.cfg.MaxCandidates)
	}

	var best MatchResult
	haveBest := false
	for _, template := range candidates {
		// Probes and projections must share a coordinate dimension; templates
		// of other dimensions are not comparable with this probe.
		if len(probe) != len(template.Vector) {
			continue
		}
		parameters := record.Params[template.Generation]
		if parameters == nil || parameters.ParamID != template.ParamID {
			continue
		}
		probeProjection := projectFeature(probe, parameters)
		result := scoreProjection(template, probeProjection, g.cfg.AcceptThreshold)
		if !haveBest || betterResult(result, best) {
			best = result
			haveBest = true
		}
	}
	if !haveBest {
		return MatchResult{}, fmt.Errorf("%w: probe dimension %d matches no active template", ErrInvalidRequest, len(probe))
	}

	g.stats.Matches++
	if best.Accepted {
		g.stats.Accepted++
	} else {
		g.stats.Rejected++
	}
	return best, nil
}

// Stats returns the cumulative accounting.
func (g *BiometricTemplateRevoker) Stats() BiometricStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Snapshot exports the configuration, accounting, generations, transform
// parameters and every template as one self-contained JSON payload.
func (g *BiometricTemplateRevoker) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := snapshotFile{
		Version:   snapshotVersion,
		Config:    g.cfg,
		Stats:     g.stats,
		Subjects:  make([]snapshotSubject, 0, len(g.subjects)),
		Templates: make([]BiometricTemplate, 0, len(g.templates)),
		Params:    make([]snapshotParamEntry, 0),
	}

	for key, record := range g.subjects {
		snapshot.Subjects = append(snapshot.Subjects, snapshotSubject{
			SubjectID:   key.subjectID,
			Application: key.application,
			Generation:  record.Generation,
		})
		for generation, parameters := range record.Params {
			snapshot.Params = append(snapshot.Params, snapshotParamEntry{
				SubjectID:   key.subjectID,
				Application: key.application,
				Generation:  generation,
				Parameters:  parameters,
			})
		}
	}
	for _, template := range g.templates {
		snapshot.Templates = append(snapshot.Templates, cloneTemplate(template))
	}

	data, err := json.Marshal(&snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore validates a snapshot completely and then atomically replaces the
// guard state. Any malformed or inconsistent payload returns ErrBadSnapshot
// and leaves the current state untouched.
func (g *BiometricTemplateRevoker) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: invalid JSON payload: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, snapshot.Version)
	}
	if snapshot.Stats.Subjects < 0 || snapshot.Stats.Templates < 0 || snapshot.Stats.Active < 0 ||
		snapshot.Stats.Revoked < 0 || snapshot.Stats.Matches < 0 || snapshot.Stats.Accepted < 0 ||
		snapshot.Stats.Rejected < 0 {
		return fmt.Errorf("%w: negative accounting counters", ErrBadSnapshot)
	}

	subjects := make(map[subjectKey]*subjectRecord, len(snapshot.Subjects))
	for _, entry := range snapshot.Subjects {
		if isBlank(entry.SubjectID) || isBlank(entry.Application) || entry.Generation < 1 {
			return fmt.Errorf("%w: subject entry has invalid identity or generation", ErrBadSnapshot)
		}
		key := subjectKey{subjectID: entry.SubjectID, application: entry.Application}
		if _, duplicated := subjects[key]; duplicated {
			return fmt.Errorf("%w: duplicated subject %q/%q", ErrBadSnapshot, entry.SubjectID, entry.Application)
		}
		subjects[key] = &subjectRecord{
			SubjectID:   entry.SubjectID,
			Application: entry.Application,
			Generation:  entry.Generation,
			Params:      make(map[int]*transformParameters),
		}
	}

	for _, entry := range snapshot.Params {
		if isBlank(entry.SubjectID) || isBlank(entry.Application) || entry.Generation < 1 || entry.Parameters == nil {
			return fmt.Errorf("%w: parameter entry is incomplete", ErrBadSnapshot)
		}
		if entry.Parameters.ParamID == "" {
			return fmt.Errorf("%w: parameter entry is missing its identifier", ErrBadSnapshot)
		}
		record, ok := subjects[subjectKey{subjectID: entry.SubjectID, application: entry.Application}]
		if !ok {
			return fmt.Errorf("%w: parameter entry references unknown subject %q/%q", ErrBadSnapshot, entry.SubjectID, entry.Application)
		}
		if _, duplicated := record.Params[entry.Generation]; duplicated {
			return fmt.Errorf("%w: duplicated parameters for generation %d", ErrBadSnapshot, entry.Generation)
		}
		record.Params[entry.Generation] = entry.Parameters
	}

	templates := make(map[string]*BiometricTemplate, len(snapshot.Templates))
	for index := range snapshot.Templates {
		template := snapshot.Templates[index]
		if template.TemplateID == "" || isBlank(template.SubjectID) || isBlank(template.Application) || template.ParamID == "" {
			return fmt.Errorf("%w: template entry is missing identity fields", ErrBadSnapshot)
		}
		if _, duplicated := templates[template.TemplateID]; duplicated {
			return fmt.Errorf("%w: duplicated template id %q", ErrBadSnapshot, template.TemplateID)
		}
		record, ok := subjects[subjectKey{subjectID: template.SubjectID, application: template.Application}]
		if !ok {
			return fmt.Errorf("%w: template %q references unknown subject", ErrBadSnapshot, template.TemplateID)
		}
		if template.Generation < 1 || template.Generation > record.Generation {
			return fmt.Errorf("%w: template %q generation %d is outside the subject generation %d", ErrBadSnapshot, template.TemplateID, template.Generation, record.Generation)
		}
		parameters := record.Params[template.Generation]
		if parameters == nil || parameters.ParamID != template.ParamID {
			return fmt.Errorf("%w: template %q references missing parameter id %q", ErrBadSnapshot, template.TemplateID, template.ParamID)
		}
		if template.State != stateActive && template.State != stateRevoked {
			return fmt.Errorf("%w: template %q has invalid state %q", ErrBadSnapshot, template.TemplateID, template.State)
		}
		if len(template.Vector) == 0 {
			return fmt.Errorf("%w: template %q has an empty projection", ErrBadSnapshot, template.TemplateID)
		}
		if template.State == stateActive && template.Generation != record.Generation {
			return fmt.Errorf("%w: active template %q belongs to a retired generation", ErrBadSnapshot, template.TemplateID)
		}

		copied := template
		copied.Vector = append([]int(nil), template.Vector...)
		templates[template.TemplateID] = &copied
	}

	// All checks passed: commit the replacement in one step.
	g.cfg = snapshot.Config
	g.stats = snapshot.Stats
	g.subjects = subjects
	g.templates = templates
	return nil
}

// countActiveLocked counts active templates for one subject/application. The
// caller must hold g.mu.
func (g *BiometricTemplateRevoker) countActiveLocked(subjectID, application string) int {
	count := 0
	for _, template := range g.templates {
		if template.SubjectID == subjectID && template.Application == application && template.State == stateActive {
			count++
		}
	}
	return count
}

// parametersForLocked resolves the transform parameters of a stored template.
func (g *BiometricTemplateRevoker) parametersForLocked(template *BiometricTemplate) (*transformParameters, error) {
	record, ok := g.subjects[subjectKey{subjectID: template.SubjectID, application: template.Application}]
	if !ok {
		return nil, fmt.Errorf("%w: generation registry missing for template %q", ErrTemplateNotFound, template.TemplateID)
	}
	parameters := record.Params[template.Generation]
	if parameters == nil || parameters.ParamID != template.ParamID {
		return nil, fmt.Errorf("%w: transform parameters for template %q are unavailable", ErrParamMismatch, template.TemplateID)
	}
	return parameters, nil
}

// uniqueTemplateID mints a globally unique template identifier.
func (g *BiometricTemplateRevoker) uniqueTemplateID() string {
	for {
		id := "tpl-" + randomHex(8)
		if _, exists := g.templates[id]; !exists {
			return id
		}
	}
}

// mintParameters creates fresh transform parameters for one generation. The
// materialized coefficient vector has the requested dimension (capped by the
// caller's bound); indices beyond it are derived deterministically from the
// random seed.
func (g *BiometricTemplateRevoker) mintParameters(dimension int) *transformParameters {
	var seedBytes [8]byte
	if _, err := rand.Read(seedBytes[:]); err != nil {
		seedBytes = [8]byte{}
	}
	seed := int64(binary.LittleEndian.Uint64(seedBytes[:]) & 0x7fffffffffffffff)

	parameters := &transformParameters{
		ParamID: "param-" + randomHex(8),
		Seed:    seed,
		Mul:     make([]int, dimension),
		Add:     make([]int, dimension),
	}
	for index := 0; index < dimension; index++ {
		multiplier, offset := coefficientAt(seed, index)
		parameters.Mul[index] = multiplier
		parameters.Add[index] = offset
	}
	return parameters
}

// coeffAt returns the position-wise affine transform coefficients.
func (p *transformParameters) coeffAt(index int) (int, int) {
	if index < len(p.Mul) {
		return p.Mul[index], p.Add[index]
	}
	return coefficientAt(p.Seed, index)
}

// coefficientAt derives stable per-position coefficients from a generation seed.
func coefficientAt(seed int64, index int) (int, int) {
	hash := splitMix64(uint64(seed) + uint64(index)*0x9e3779b97f4a7c15 + 0x517cc1b727220a95)
	multiplier := 1 + int(hash%4)       // 1..4, always positive
	offset := int((hash>>32)%201) - 100 // -100..100
	return multiplier, offset
}

func splitMix64(value uint64) uint64 {
	value += 0x9e3779b97f4a7c15
	z := value
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// projectFeature applies the per-generation affine transform position by
// position. The raw feature is never retained by the caller.
func projectFeature(feature []int, parameters *transformParameters) []int {
	projected := make([]int, len(feature))
	for index, value := range feature {
		multiplier, offset := parameters.coeffAt(index)
		projected[index] = value*multiplier + offset
	}
	return projected
}

// scoreProjection compares a stored projection with a freshly projected probe.
// Each coordinate contributes a linear closeness ratio in basis points; the
// average is the point similarity and a fixed conservative band forms the
// interval. Acceptance is decided by IntervalLow against the threshold.
func scoreProjection(template *BiometricTemplate, probeVector []int, threshold int) MatchResult {
	dimension := len(template.Vector)
	var closenessSum int64
	for index := 0; index < dimension; index++ {
		distance := absInt(template.Vector[index] - probeVector[index])
		position := int64(basisPointsFull) - (int64(basisPointsFull)*int64(distance))/proximityTolerance
		if position < 0 {
			position = 0
		} else if position > basisPointsFull {
			position = basisPointsFull
		}
		closenessSum += position
	}

	similarity := int(closenessSum / int64(dimension))
	if similarity < 0 {
		similarity = 0
	}
	if similarity > basisPointsFull {
		similarity = basisPointsFull
	}

	intervalLow := similarity - intervalMarginBP
	if intervalLow < 0 {
		intervalLow = 0
	}
	intervalHigh := similarity + intervalMarginBP
	if intervalHigh > basisPointsFull {
		intervalHigh = basisPointsFull
	}

	accepted := intervalLow >= threshold
	reason := "below-threshold"
	if accepted {
		reason = "ok"
	}

	return MatchResult{
		Accepted:     accepted,
		Similarity:   similarity,
		IntervalLow:  intervalLow,
		IntervalHigh: intervalHigh,
		Reason:       reason,
		TemplateID:   template.TemplateID,
	}
}

// betterResult selects the stronger subject-level candidate result.
func betterResult(candidate, current MatchResult) bool {
	if candidate.Similarity != current.Similarity {
		return candidate.Similarity > current.Similarity
	}
	if candidate.IntervalLow != current.IntervalLow {
		return candidate.IntervalLow > current.IntervalLow
	}
	return candidate.TemplateID < current.TemplateID
}

func cloneTemplate(template *BiometricTemplate) BiometricTemplate {
	copied := *template
	if template.Vector != nil {
		copied.Vector = append(make([]int, 0, len(template.Vector)), template.Vector...)
	}
	return copied
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func randomHex(byteCount int) string {
	buffer := make([]byte, byteCount)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%016x", uint64(time.Now().UnixNano()))
	}
	return hex.EncodeToString(buffer)
}

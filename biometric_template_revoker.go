package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// BiometricTemplateRevoker projects each enrolled feature vector with
// per-subject, per-application and per-generation transform parameters and
// stores only the projection result and the parameter identifier. Matching
// happens in the projected domain and never restores the raw feature. Revoking
// a subject advances its generation and immediately invalidates every template
// of the previous generation; re-enrolment uses new parameters. Templates from
// different applications cannot be compared.
type BiometricTemplateRevoker struct {
	cfg   BiometricConfig
	mu    sync.Mutex
	stats BiometricStats
}

// NewBiometricTemplateRevoker builds an empty guard with the given bounds.
func NewBiometricTemplateRevoker(cfg BiometricConfig) *BiometricTemplateRevoker {
	return &BiometricTemplateRevoker{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *BiometricTemplateRevoker) Config() BiometricConfig {
	return g.cfg
}

// Enroll projects one feature vector and registers one active template. The
// first generation of one subject inside one application is 1.
func (g *BiometricTemplateRevoker) Enroll(subjectID, application string, feature []int) (BiometricTemplate, error) {
	return BiometricTemplate{}, errNotImplemented
}

// Revoke advances the template generation of one subject and invalidates every
// template of the previous generation. It returns the new generation, one more
// than the invalidated one.
func (g *BiometricTemplateRevoker) Revoke(subjectID, application string) (int, error) {
	return 0, errNotImplemented
}

// Template returns one template by identifier.
func (g *BiometricTemplateRevoker) Template(templateID string) (BiometricTemplate, bool) {
	return BiometricTemplate{}, false
}

// Subject reports the current generation and template counts of one subject.
func (g *BiometricTemplateRevoker) Subject(subjectID, application string) (SubjectStatus, error) {
	return SubjectStatus{}, errNotImplemented
}

// Match compares one probe against one template in the projected domain.
func (g *BiometricTemplateRevoker) Match(req MatchRequest) (MatchResult, error) {
	return MatchResult{}, errNotImplemented
}

// MatchSubject compares one probe against the active templates of one subject
// and returns the best result.
func (g *BiometricTemplateRevoker) MatchSubject(subjectID, application string, probe []int) (MatchResult, error) {
	return MatchResult{}, errNotImplemented
}

// Stats returns the cumulative accounting.
func (g *BiometricTemplateRevoker) Stats() BiometricStats {
	return BiometricStats{}
}

// Snapshot exports the bounds, generations, templates and accounting.
func (g *BiometricTemplateRevoker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the bounds, generations, templates and accounting from a
// snapshot.
func (g *BiometricTemplateRevoker) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch63-go-safety-other-03"
)

func newBioGuard(cfg impl.BiometricConfig) *impl.BiometricTemplateRevoker {
	return impl.NewBiometricTemplateRevoker(cfg)
}

func enrollTemplate(t *testing.T, g *impl.BiometricTemplateRevoker, subjectID, application string, feature []int) impl.BiometricTemplate {
	t.Helper()
	template, err := g.Enroll(subjectID, application, feature)
	if err != nil {
		t.Fatalf("Enroll(%q, %q) failed: %v", subjectID, application, err)
	}
	return template
}

func mustTemplate(t *testing.T, g *impl.BiometricTemplateRevoker, templateID string) impl.BiometricTemplate {
	t.Helper()
	template, ok := g.Template(templateID)
	if !ok {
		t.Fatalf("Template(%q) not found", templateID)
	}
	return template
}

func mustSubject(t *testing.T, g *impl.BiometricTemplateRevoker, subjectID, application string) impl.SubjectStatus {
	t.Helper()
	status, err := g.Subject(subjectID, application)
	if err != nil {
		t.Fatalf("Subject(%q, %q) failed: %v", subjectID, application, err)
	}
	return status
}

func TestEnrollCreatesActiveTemplate(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 3, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{10, 20, 30, 40}
	template := enrollTemplate(t, g, "subject-1", "app-a", feature)
	if template.State != "active" || template.Generation != 1 {
		t.Fatalf("template = %+v, want an active generation 1 template", template)
	}
	if template.TemplateID == "" || template.ParamID == "" || template.SubjectID != "subject-1" || template.Application != "app-a" {
		t.Fatalf("template identity = %+v, want identifiers and ownership fields", template)
	}
	if len(template.Vector) != len(feature) {
		t.Fatalf("vector length = %d, want %d", len(template.Vector), len(feature))
	}
	got := mustTemplate(t, g, template.TemplateID)
	if got.TemplateID != template.TemplateID || got.State != "active" {
		t.Fatalf("Template = %+v, want the enrolled template", got)
	}
	status := mustSubject(t, g, "subject-1", "app-a")
	if status.Generation != 1 || status.ActiveTemplates != 1 || status.RevokedTemplates != 0 {
		t.Fatalf("status = %+v, want one active template in generation 1", status)
	}
	stats := g.Stats()
	if stats.Subjects != 1 || stats.Templates != 1 || stats.Active != 1 {
		t.Fatalf("stats = %+v, want one active template", stats)
	}
}

func TestEnrollValidatesInput(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 3, MaxParamLength: 3, MaxCandidates: 4, AcceptThreshold: 8000})
	if _, err := g.Enroll(" ", "app-a", []int{1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Enroll("subject-1", " ", []int{1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank application error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Enroll("subject-1", "app-a", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty feature error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Enroll("subject-1", "app-a", []int{1, 2, 3, 4}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("oversize feature error = %v, want ErrInvalidRequest", err)
	}
	if stats := g.Stats(); stats.Templates != 0 {
		t.Fatalf("templates = %d, want none created by rejected enrolments", stats.Templates)
	}
}

func TestEnrollSharesParamWithinGeneration(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 3, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{1, 2, 3}
	first := enrollTemplate(t, g, "subject-1", "app-a", feature)
	second := enrollTemplate(t, g, "subject-1", "app-a", feature)
	if first.ParamID != second.ParamID {
		t.Fatalf("param ids = %q/%q, want the same parameters inside one generation", first.ParamID, second.ParamID)
	}
	if first.TemplateID == second.TemplateID {
		t.Fatalf("both enrolments share template id %q", first.TemplateID)
	}
	status := mustSubject(t, g, "subject-1", "app-a")
	if status.ActiveTemplates != 2 {
		t.Fatalf("active templates = %d, want 2", status.ActiveTemplates)
	}
}

func TestEnrollLimitPerSubject(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 2, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{1, 2, 3}
	enrollTemplate(t, g, "subject-1", "app-a", feature)
	enrollTemplate(t, g, "subject-1", "app-a", feature)
	if _, err := g.Enroll("subject-1", "app-a", feature); !errors.Is(err, impl.ErrTemplateLimit) {
		t.Fatalf("third enrolment error = %v, want ErrTemplateLimit", err)
	}
	stats := g.Stats()
	if stats.Templates != 2 || stats.Active != 2 {
		t.Fatalf("stats = %+v, want two active templates", stats)
	}
}

func TestEnrollDifferentApplicationsDifferentParams(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 3, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{1, 2, 3}
	first := enrollTemplate(t, g, "subject-1", "app-a", feature)
	second := enrollTemplate(t, g, "subject-1", "app-b", feature)
	if first.ParamID == second.ParamID {
		t.Fatalf("two applications share param id %q", first.ParamID)
	}
	if first.Generation != 1 || second.Generation != 1 {
		t.Fatalf("generations = %d/%d, want 1 in both applications", first.Generation, second.Generation)
	}
	if got := mustSubject(t, g, "subject-1", "app-b"); got.ActiveTemplates != 1 {
		t.Fatalf("app-b status = %+v, want one active template", got)
	}
}

func TestRevokeInvalidatesCurrentGeneration(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 2, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{1, 2, 3}
	first := enrollTemplate(t, g, "subject-1", "app-a", feature)
	second := enrollTemplate(t, g, "subject-1", "app-a", feature)
	generation, err := g.Revoke("subject-1", "app-a")
	if err != nil || generation != 2 {
		t.Fatalf("Revoke = %d/%v, want generation 2", generation, err)
	}
	for _, id := range []string{first.TemplateID, second.TemplateID} {
		if template := mustTemplate(t, g, id); template.State != "revoked" {
			t.Fatalf("template %q state = %q, want revoked", id, template.State)
		}
	}
	status := mustSubject(t, g, "subject-1", "app-a")
	if status.Generation != 2 || status.ActiveTemplates != 0 || status.RevokedTemplates != 2 {
		t.Fatalf("status = %+v, want generation 2 with two revoked templates", status)
	}
	third := enrollTemplate(t, g, "subject-1", "app-a", feature)
	if third.Generation != 2 || third.State != "active" {
		t.Fatalf("third template = %+v, want an active generation 2 template", third)
	}
	enrollTemplate(t, g, "subject-1", "app-a", feature)
	if _, err := g.Enroll("subject-1", "app-a", feature); !errors.Is(err, impl.ErrTemplateLimit) {
		t.Fatalf("third active enrolment error = %v, want ErrTemplateLimit", err)
	}
	status = mustSubject(t, g, "subject-1", "app-a")
	if status.ActiveTemplates != 2 || status.RevokedTemplates != 2 {
		t.Fatalf("status = %+v, want two active and two revoked templates", status)
	}
}

func TestRevokeUnknownSubjectAndBlank(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 2, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	if _, err := g.Revoke(" ", "app-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Revoke("subject-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank application error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Revoke("subject-1", "app-a"); !errors.Is(err, impl.ErrSubjectNotFound) {
		t.Fatalf("unknown subject error = %v, want ErrSubjectNotFound", err)
	}
}

func TestMatchIdenticalFeatureAccepted(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 3, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{3, 1, 4, 1, 5}
	template := enrollTemplate(t, g, "subject-1", "app-a", feature)
	result, err := g.Match(impl.MatchRequest{
		Application: "app-a",
		TemplateID:  template.TemplateID,
		ParamID:     template.ParamID,
		Probe:       feature,
	})
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if !result.Accepted || result.Similarity < 9000 {
		t.Fatalf("result = %+v, want an accepted high-similarity match", result)
	}
	if result.IntervalLow > result.Similarity || result.IntervalHigh < result.Similarity {
		t.Fatalf("interval = [%d,%d], want it to contain %d", result.IntervalLow, result.IntervalHigh, result.Similarity)
	}
	if result.TemplateID != template.TemplateID || result.Reason != "ok" {
		t.Fatalf("result = %+v, want the template id and ok reason", result)
	}
	stats := g.Stats()
	if stats.Matches != 1 || stats.Accepted != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one accepted match", stats)
	}
}

func TestMatchDifferentFeatureRejected(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 3, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{3, 1, 4}
	template := enrollTemplate(t, g, "subject-1", "app-a", feature)
	result, err := g.Match(impl.MatchRequest{
		Application: "app-a",
		TemplateID:  template.TemplateID,
		ParamID:     template.ParamID,
		Probe:       []int{-100000, -100000, -100000},
	})
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if result.Accepted || result.Similarity > 1000 || result.IntervalHigh >= 8000 {
		t.Fatalf("result = %+v, want a rejected low-similarity match", result)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one rejected match", stats)
	}
}

func TestMatchRevokedTemplateRejected(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 3, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{3, 1, 4}
	template := enrollTemplate(t, g, "subject-1", "app-a", feature)
	if _, err := g.Revoke("subject-1", "app-a"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	result, err := g.Match(impl.MatchRequest{
		Application: "app-a",
		TemplateID:  template.TemplateID,
		ParamID:     template.ParamID,
		Probe:       feature,
	})
	if !errors.Is(err, impl.ErrTemplateRevoked) {
		t.Fatalf("Match error = %v, want ErrTemplateRevoked", err)
	}
	if result.Similarity != 0 || result.Accepted {
		t.Fatalf("result = %+v, want no similarity for a revoked template", result)
	}
}

func TestMatchCrossApplicationRejected(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 3, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{3, 1, 4}
	first := enrollTemplate(t, g, "subject-1", "app-a", feature)
	enrollTemplate(t, g, "subject-1", "app-b", feature)
	result, err := g.Match(impl.MatchRequest{
		Application: "app-b",
		TemplateID:  first.TemplateID,
		ParamID:     first.ParamID,
		Probe:       feature,
	})
	if !errors.Is(err, impl.ErrCrossApplication) {
		t.Fatalf("Match error = %v, want ErrCrossApplication", err)
	}
	if result.Similarity != 0 || result.Accepted {
		t.Fatalf("result = %+v, want no similarity across applications", result)
	}
}

func TestMatchParamMismatchRejected(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 3, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{3, 1, 4}
	first := enrollTemplate(t, g, "subject-1", "app-a", feature)
	second := enrollTemplate(t, g, "subject-1", "app-b", feature)
	result, err := g.Match(impl.MatchRequest{
		Application: "app-a",
		TemplateID:  first.TemplateID,
		ParamID:     second.ParamID,
		Probe:       feature,
	})
	if !errors.Is(err, impl.ErrParamMismatch) {
		t.Fatalf("Match error = %v, want ErrParamMismatch", err)
	}
	if result.Similarity != 0 {
		t.Fatalf("similarity = %d, want none for a parameter mismatch", result.Similarity)
	}
}

func TestMatchValidatesProbeAndTemplate(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 3, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{3, 1, 4}
	template := enrollTemplate(t, g, "subject-1", "app-a", feature)
	if _, err := g.Match(impl.MatchRequest{Application: " ", TemplateID: template.TemplateID, ParamID: template.ParamID, Probe: feature}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank application error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Match(impl.MatchRequest{Application: "app-a", TemplateID: "missing", ParamID: template.ParamID, Probe: feature}); !errors.Is(err, impl.ErrTemplateNotFound) {
		t.Fatalf("unknown template error = %v, want ErrTemplateNotFound", err)
	}
	if _, err := g.Match(impl.MatchRequest{Application: "app-a", TemplateID: template.TemplateID, ParamID: template.ParamID, Probe: []int{1}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("short probe error = %v, want ErrInvalidRequest", err)
	}
}

func TestConcurrentEnrollRespectsLimit(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 2, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{3, 1, 4}
	const workers = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	enrolled := 0
	limited := 0
	other := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Enroll("subject-1", "app-a", feature)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				enrolled++
			case errors.Is(err, impl.ErrTemplateLimit):
				limited++
			default:
				other++
			}
		}()
	}
	wg.Wait()
	if enrolled != 2 {
		t.Fatalf("successful enrolments = %d, want the limit of 2", enrolled)
	}
	if other != 0 {
		t.Fatalf("unexpected enrolment failures = %d, want none", other)
	}
	if limited != workers-2 {
		t.Fatalf("limit rejections = %d, want %d", limited, workers-2)
	}
	stats := g.Stats()
	if stats.Templates != 2 || stats.Active != 2 {
		t.Fatalf("stats = %+v, want two active templates", stats)
	}
}

func TestSnapshotRestorePreservesRevocation(t *testing.T) {
	g := newBioGuard(impl.BiometricConfig{MaxTemplatesPerSubject: 3, MaxParamLength: 6, MaxCandidates: 4, AcceptThreshold: 8000})
	feature := []int{3, 1, 4}
	first := enrollTemplate(t, g, "subject-1", "app-a", feature)
	second := enrollTemplate(t, g, "subject-1", "app-a", feature)
	if _, err := g.Revoke("subject-1", "app-a"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	third := enrollTemplate(t, g, "subject-1", "app-a", feature)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewBiometricTemplateRevoker(impl.BiometricConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	for _, id := range []string{first.TemplateID, second.TemplateID} {
		if template := mustTemplate(t, restored, id); template.State != "revoked" {
			t.Fatalf("restored template %q state = %q, want revoked", id, template.State)
		}
	}
	if template := mustTemplate(t, restored, third.TemplateID); template.State != "active" {
		t.Fatalf("restored active template = %+v, want active", template)
	}
	status := mustSubject(t, restored, "subject-1", "app-a")
	if status.Generation != 2 || status.ActiveTemplates != 1 || status.RevokedTemplates != 2 {
		t.Fatalf("restored status = %+v, want generation 2 with one active and two revoked", status)
	}
	if _, err := restored.Match(impl.MatchRequest{Application: "app-a", TemplateID: first.TemplateID, ParamID: first.ParamID, Probe: feature}); !errors.Is(err, impl.ErrTemplateRevoked) {
		t.Fatalf("revoked match error = %v, want ErrTemplateRevoked", err)
	}
	next := enrollTemplate(t, restored, "subject-1", "app-a", feature)
	if next.Generation != 2 {
		t.Fatalf("new template generation = %d, want the restored generation 2", next.Generation)
	}
	before := mustSubject(t, restored, "subject-1", "app-a")
	if err := restored.Restore([]byte("broken-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad Restore error = %v, want ErrBadSnapshot", err)
	}
	if after := mustSubject(t, restored, "subject-1", "app-a"); after != before {
		t.Fatalf("status after bad restore = %+v, want %+v", after, before)
	}
}

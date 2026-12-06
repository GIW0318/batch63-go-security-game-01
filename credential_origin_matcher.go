package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering credential entries and while matching
// request origins.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrEntryExists       = errors.New("credential entry already registered")
	ErrEntryNotFound     = errors.New("credential entry not found")
	ErrAppBindingMissing = errors.New("app binding missing")
	ErrBadSnapshot       = errors.New("malformed origin matcher snapshot")
)

// MatcherConfig carries the candidate cap. A non-positive value means no cap.
type MatcherConfig struct {
	MaxCandidates int
}

// Origin is one credential source: scheme, host, port and path.
type Origin struct {
	Scheme string
	Host   string
	Port   int
	Path   string
}

// CredentialEntry is one stored credential together with the origin it
// applies to and an optional associated app identifier.
type CredentialEntry struct {
	EntryID  string
	Origin   Origin
	Username string
	AppID    string
}

// AutofillCandidate is one credential entry eligible for one request origin.
type AutofillCandidate struct {
	EntryID  string
	Username string
	AppBound bool
}

// MatchDecision is the autofill decision for one request origin.
type MatchDecision struct {
	Filled     bool
	Selected   AutofillCandidate
	Candidates []AutofillCandidate
	Truncated  bool
}

// MatcherStats reports entry, declaration and match counters.
type MatcherStats struct {
	Entries     int
	AppBindings int
	AppOrigins  int
	Matches     int
	Misses      int
}

// CredentialOriginMatcher owns credential entries, their origins and the
// site-side and app-side declarations used for autofill.
type CredentialOriginMatcher struct {
	cfg MatcherConfig
	mu  sync.Mutex
}

// NewCredentialOriginMatcher builds an empty matcher with the given cap.
func NewCredentialOriginMatcher(cfg MatcherConfig) *CredentialOriginMatcher {
	return &CredentialOriginMatcher{cfg: cfg}
}

// Config returns the candidate cap the matcher was built with.
func (m *CredentialOriginMatcher) Config() MatcherConfig {
	return m.cfg
}

// NormalizeOrigin canonicalizes one origin: lowercase scheme and host,
// default port, single leading slash and no trailing slash in the path.
func (m *CredentialOriginMatcher) NormalizeOrigin(origin Origin) (Origin, error) {
	return Origin{}, errNotImplemented
}

// RegisterEntry stores one credential entry with its normalized origin.
func (m *CredentialOriginMatcher) RegisterEntry(entry CredentialEntry) error {
	return errNotImplemented
}

// RemoveEntry removes one credential entry and its site-side app declaration.
func (m *CredentialOriginMatcher) RemoveEntry(entryID string) error {
	return errNotImplemented
}

// BindEntryApp records the site-side declaration that an app may use one
// entry.
func (m *CredentialOriginMatcher) BindEntryApp(entryID, appID string) error {
	return errNotImplemented
}

// DeclareAppOrigin records the app-side declaration of the origin an app
// serves.
func (m *CredentialOriginMatcher) DeclareAppOrigin(appID string, origin Origin) error {
	return errNotImplemented
}

// Match decides whether autofill may fill one credential for a request
// origin, optionally presented by an associated app.
func (m *CredentialOriginMatcher) Match(request Origin, appID string) (MatchDecision, error) {
	return MatchDecision{}, errNotImplemented
}

// Stats reports entry, declaration, match and miss counters.
func (m *CredentialOriginMatcher) Stats() MatcherStats {
	return MatcherStats{}
}

// Snapshot exports entries, both declaration sides and the counters.
func (m *CredentialOriginMatcher) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole matcher state from a snapshot.
func (m *CredentialOriginMatcher) Restore(data []byte) error {
	return errNotImplemented
}

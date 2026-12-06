package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while registering credential entries and while matching
// request origins.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrEntryExists       = errors.New("credential entry already registered")
	ErrEntryNotFound     = errors.New("credential entry not found")
	ErrAppBindingMissing = errors.New("app binding missing")
	ErrBadSnapshot       = errors.New("malformed origin matcher snapshot")
)

const (
	snapshotFormat  = "credential-origin-matcher"
	snapshotVersion = 1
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

type siteBinding struct {
	EntryID string `json:"entryId"`
	AppID   string `json:"appId"`
}

type appOriginRecord struct {
	AppID  string `json:"appId"`
	Origin Origin `json:"origin"`
}

type matcherSnapshot struct {
	Format       string            `json:"format"`
	Version      int               `json:"version"`
	Config       MatcherConfig     `json:"config"`
	Entries      []CredentialEntry `json:"entries"`
	SiteBindings []siteBinding     `json:"siteBindings"`
	AppOrigins   []appOriginRecord `json:"appOrigins"`
	Matches      int               `json:"matches"`
	Misses       int               `json:"misses"`
}

// CredentialOriginMatcher owns credential entries, their origins and the
// site-side and app-side declarations used for autofill.
type CredentialOriginMatcher struct {
	cfg MatcherConfig
	mu  sync.Mutex

	entries    map[string]CredentialEntry
	siteApps   map[string]map[string]struct{}
	appOrigins map[string]Origin
	byOrigin   map[string][]string
	byDomain   map[string][]string
	matches    int
	misses     int
}

// NewCredentialOriginMatcher builds an empty matcher with the given cap.
func NewCredentialOriginMatcher(cfg MatcherConfig) *CredentialOriginMatcher {
	return &CredentialOriginMatcher{
		cfg:        cfg,
		entries:    make(map[string]CredentialEntry),
		siteApps:   make(map[string]map[string]struct{}),
		appOrigins: make(map[string]Origin),
		byOrigin:   make(map[string][]string),
		byDomain:   make(map[string][]string),
	}
}

// Config returns the candidate cap the matcher was built with.
func (m *CredentialOriginMatcher) Config() MatcherConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// NormalizeOrigin canonicalizes one origin: lowercase scheme and host,
// default port, single leading slash and no trailing slash in the path.
func (m *CredentialOriginMatcher) NormalizeOrigin(origin Origin) (Origin, error) {
	return normalizeOrigin(origin)
}

// RegisterEntry stores one credential entry with its normalized origin.
func (m *CredentialOriginMatcher) RegisterEntry(entry CredentialEntry) error {
	if strings.TrimSpace(entry.EntryID) == "" || strings.TrimSpace(entry.Username) == "" {
		return ErrInvalidRequest
	}
	if entry.AppID != "" && strings.TrimSpace(entry.AppID) == "" {
		return ErrInvalidRequest
	}
	normalized, err := normalizeOrigin(entry.Origin)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.entries[entry.EntryID]; exists {
		return ErrEntryExists
	}
	entry.Origin = normalized
	m.entries[entry.EntryID] = entry
	if entry.AppID != "" {
		m.addSiteBinding(entry.EntryID, entry.AppID)
	}
	m.rebuildIndexes()
	return nil
}

// RemoveEntry removes one credential entry and its site-side app declaration.
func (m *CredentialOriginMatcher) RemoveEntry(entryID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.entries[entryID]; !exists {
		return ErrEntryNotFound
	}
	delete(m.entries, entryID)
	delete(m.siteApps, entryID)
	m.rebuildIndexes()
	return nil
}

// BindEntryApp records the site-side declaration that an app may use one
// entry.
func (m *CredentialOriginMatcher) BindEntryApp(entryID, appID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.entries[entryID]; !exists {
		return ErrEntryNotFound
	}
	if strings.TrimSpace(appID) == "" {
		return ErrInvalidRequest
	}
	m.addSiteBinding(entryID, appID)
	return nil
}

// DeclareAppOrigin records the app-side declaration of the origin an app
// serves.
func (m *CredentialOriginMatcher) DeclareAppOrigin(appID string, origin Origin) error {
	if strings.TrimSpace(appID) == "" {
		return ErrInvalidRequest
	}
	normalized, err := normalizeOrigin(origin)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.appOrigins[appID] = normalized
	return nil
}

// Match decides whether autofill may fill one credential for a request
// origin, optionally presented by an associated app.
func (m *CredentialOriginMatcher) Match(request Origin, appID string) (MatchDecision, error) {
	normalized, err := normalizeOrigin(request)
	if err != nil {
		return MatchDecision{}, err
	}
	if appID != "" && strings.TrimSpace(appID) == "" {
		return MatchDecision{}, ErrInvalidRequest
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	domain := registrableDomain(normalized.Host)
	requestOriginKey := originKey(normalized)
	candidates := make([]rankedCandidate, 0)

	domainEntries := make(map[string]struct{}, len(m.byDomain[domain]))
	for _, entryID := range m.byDomain[domain] {
		domainEntries[entryID] = struct{}{}
	}

	for _, entryID := range m.byOrigin[requestOriginKey] {
		if _, inDomain := domainEntries[entryID]; !inDomain {
			continue
		}
		entry, exists := m.entries[entryID]
		if !exists {
			continue
		}
		if !pathPrefixMatches(entry.Origin.Path, normalized.Path) {
			continue
		}

		appBound := len(m.siteApps[entryID]) > 0
		if appID == "" {
			if appBound {
				continue
			}
		} else {
			if !appBound {
				continue
			}
			if _, bound := m.siteApps[entryID][appID]; !bound {
				continue
			}
			declared, declaredExists := m.appOrigins[appID]
			if !declaredExists || !sameWebOrigin(entry.Origin, declared) {
				continue
			}
		}

		candidates = append(candidates, rankedCandidate{
			candidate: AutofillCandidate{
				EntryID:  entry.EntryID,
				Username: entry.Username,
				AppBound: appBound,
			},
			path: entry.Origin.Path,
		})
	}

	if len(candidates) == 0 {
		m.misses++
		return MatchDecision{}, nil
	}

	m.matches++
	sort.Slice(candidates, func(i, j int) bool {
		left, right := candidates[i], candidates[j]
		leftDepth := pathDepth(left.path)
		rightDepth := pathDepth(right.path)
		if leftDepth != rightDepth {
			return leftDepth > rightDepth
		}
		if len(left.path) != len(right.path) {
			return len(left.path) > len(right.path)
		}
		if left.path != right.path {
			return left.path < right.path
		}
		return left.candidate.EntryID < right.candidate.EntryID
	})

	limit := m.cfg.MaxCandidates
	truncated := limit > 0 && len(candidates) > limit
	if truncated {
		candidates = candidates[:limit]
	}

	decision := MatchDecision{
		Filled:     true,
		Candidates: make([]AutofillCandidate, 0, len(candidates)),
		Truncated:  truncated,
	}
	for _, ranked := range candidates {
		decision.Candidates = append(decision.Candidates, ranked.candidate)
	}
	decision.Selected = decision.Candidates[0]
	return decision, nil
}

// Stats reports entry, declaration, match and miss counters.
func (m *CredentialOriginMatcher) Stats() MatcherStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	bindings := 0
	for _, apps := range m.siteApps {
		bindings += len(apps)
	}
	return MatcherStats{
		Entries:     len(m.entries),
		AppBindings: bindings,
		AppOrigins:  len(m.appOrigins),
		Matches:     m.matches,
		Misses:      m.misses,
	}
}

// Snapshot exports entries, both declaration sides and the counters.
func (m *CredentialOriginMatcher) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := matcherSnapshot{
		Format:       snapshotFormat,
		Version:      snapshotVersion,
		Config:       m.cfg,
		Entries:      make([]CredentialEntry, 0, len(m.entries)),
		SiteBindings: make([]siteBinding, 0),
		AppOrigins:   make([]appOriginRecord, 0, len(m.appOrigins)),
		Matches:      m.matches,
		Misses:       m.misses,
	}

	for _, entry := range m.entries {
		snapshot.Entries = append(snapshot.Entries, entry)
	}
	sort.Slice(snapshot.Entries, func(i, j int) bool {
		return snapshot.Entries[i].EntryID < snapshot.Entries[j].EntryID
	})

	for entryID, apps := range m.siteApps {
		for appID := range apps {
			snapshot.SiteBindings = append(snapshot.SiteBindings, siteBinding{EntryID: entryID, AppID: appID})
		}
	}
	sort.Slice(snapshot.SiteBindings, func(i, j int) bool {
		if snapshot.SiteBindings[i].EntryID != snapshot.SiteBindings[j].EntryID {
			return snapshot.SiteBindings[i].EntryID < snapshot.SiteBindings[j].EntryID
		}
		return snapshot.SiteBindings[i].AppID < snapshot.SiteBindings[j].AppID
	})

	for appID, origin := range m.appOrigins {
		snapshot.AppOrigins = append(snapshot.AppOrigins, appOriginRecord{AppID: appID, Origin: origin})
	}
	sort.Slice(snapshot.AppOrigins, func(i, j int) bool {
		return snapshot.AppOrigins[i].AppID < snapshot.AppOrigins[j].AppID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole matcher state from a snapshot.
func (m *CredentialOriginMatcher) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot matcherSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion || snapshot.Matches < 0 || snapshot.Misses < 0 {
		return ErrBadSnapshot
	}

	entries := make(map[string]CredentialEntry, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		if strings.TrimSpace(entry.EntryID) == "" || strings.TrimSpace(entry.Username) == "" {
			return ErrBadSnapshot
		}
		if entry.AppID != "" && strings.TrimSpace(entry.AppID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := entries[entry.EntryID]; duplicate {
			return ErrBadSnapshot
		}
		normalized, err := normalizeOrigin(entry.Origin)
		if err != nil {
			return ErrBadSnapshot
		}
		entry.Origin = normalized
		entries[entry.EntryID] = entry
	}

	siteApps := make(map[string]map[string]struct{})
	appOrigins := make(map[string]Origin, len(snapshot.AppOrigins))
	for _, binding := range snapshot.SiteBindings {
		if strings.TrimSpace(binding.EntryID) == "" || strings.TrimSpace(binding.AppID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := entries[binding.EntryID]; !exists {
			return ErrBadSnapshot
		}
		addSiteBinding(siteApps, binding.EntryID, binding.AppID)
	}
	for _, entry := range entries {
		if entry.AppID != "" {
			addSiteBinding(siteApps, entry.EntryID, entry.AppID)
		}
	}
	for _, record := range snapshot.AppOrigins {
		if strings.TrimSpace(record.AppID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := appOrigins[record.AppID]; duplicate {
			return ErrBadSnapshot
		}
		normalized, err := normalizeOrigin(record.Origin)
		if err != nil {
			return ErrBadSnapshot
		}
		appOrigins[record.AppID] = normalized
	}

	byOrigin, byDomain := buildIndexes(entries)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = snapshot.Config
	m.entries = entries
	m.siteApps = siteApps
	m.appOrigins = appOrigins
	m.byOrigin = byOrigin
	m.byDomain = byDomain
	m.matches = snapshot.Matches
	m.misses = snapshot.Misses
	return nil
}

type rankedCandidate struct {
	candidate AutofillCandidate
	path      string
}

func normalizeOrigin(origin Origin) (Origin, error) {
	scheme := strings.ToLower(origin.Scheme)
	if scheme != "http" && scheme != "https" {
		return Origin{}, ErrInvalidRequest
	}

	host := strings.ToLower(origin.Host)
	host = strings.TrimRight(host, ".")
	if strings.TrimSpace(host) == "" {
		return Origin{}, ErrInvalidRequest
	}

	port := origin.Port
	if port == 0 {
		if scheme == "http" {
			port = 80
		} else {
			port = 443
		}
	}
	if port < 1 || port > 65535 {
		return Origin{}, ErrInvalidRequest
	}

	path := origin.Path
	if path == "" {
		path = "/"
	} else {
		if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
			return Origin{}, ErrInvalidRequest
		}
		path = strings.TrimRight(path, "/")
		if path == "" {
			path = "/"
		}
	}

	return Origin{Scheme: scheme, Host: host, Port: port, Path: path}, nil
}

func originKey(origin Origin) string {
	return origin.Scheme + "\x00" + origin.Host + "\x00" + strconv.Itoa(origin.Port)
}

func registrableDomain(host string) string {
	labels := strings.Split(host, ".")
	if len(labels) <= 2 {
		return host
	}
	return strings.Join(labels[len(labels)-2:], ".")
}

func pathPrefixMatches(entryPath, requestPath string) bool {
	if entryPath == "/" {
		return requestPath == "/"
	}
	return requestPath == entryPath || strings.HasPrefix(requestPath, entryPath+"/")
}

func pathDepth(path string) int {
	if path == "/" {
		return 0
	}
	return strings.Count(path, "/")
}

func sameWebOrigin(left, right Origin) bool {
	return left.Scheme == right.Scheme && left.Host == right.Host && left.Port == right.Port
}

func (m *CredentialOriginMatcher) addSiteBinding(entryID, appID string) {
	addSiteBinding(m.siteApps, entryID, appID)
}

func addSiteBinding(bindings map[string]map[string]struct{}, entryID, appID string) {
	apps := bindings[entryID]
	if apps == nil {
		apps = make(map[string]struct{})
		bindings[entryID] = apps
	}
	apps[appID] = struct{}{}
}

func (m *CredentialOriginMatcher) rebuildIndexes() {
	m.byOrigin, m.byDomain = buildIndexes(m.entries)
}

func buildIndexes(entries map[string]CredentialEntry) (map[string][]string, map[string][]string) {
	byOrigin := make(map[string][]string)
	byDomain := make(map[string][]string)
	for entryID, entry := range entries {
		originKeyValue := originKey(entry.Origin)
		byOrigin[originKeyValue] = append(byOrigin[originKeyValue], entryID)
		domainKey := registrableDomain(entry.Origin.Host)
		byDomain[domainKey] = append(byDomain[domainKey], entryID)
	}
	for key := range byOrigin {
		sort.Strings(byOrigin[key])
	}
	for key := range byDomain {
		sort.Strings(byDomain[key])
	}
	return byOrigin, byDomain
}

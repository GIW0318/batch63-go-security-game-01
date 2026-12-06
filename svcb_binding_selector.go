package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

const selectorSnapshotVersion = 1

// Errors reported while loading and selecting service binding records.
var (
	ErrInvalidRequest     = errors.New("invalid selector request")
	ErrInvalidRecord      = errors.New("invalid service binding record")
	ErrNoRecords          = errors.New("no service binding records")
	ErrNoUsableRecord     = errors.New("no usable service binding record")
	ErrAliasCycle         = errors.New("service binding alias cycle")
	ErrAliasHopLimit      = errors.New("service binding alias hop limit exceeded")
	ErrServiceUnavailable = errors.New("service is unavailable")
	ErrBadSnapshot        = errors.New("malformed selector snapshot")
)

// SelectorConfig carries the parameter keys the selector understands and the
// alias hop limit.
type SelectorConfig struct {
	KnownKeys    []string
	MaxAliasHops int
}

// Param is one ordered connection parameter.
type Param struct {
	Key   string
	Value string
}

// ServiceBinding is one loaded service binding record.
type ServiceBinding struct {
	Priority int
	Target   string
	Params   []Param
	Alias    bool
}

// Selection is the chosen target and its connection parameters.
type Selection struct {
	Priority int
	Target   string
	Params   []Param
	ViaAlias bool
	Hops     int
}

// SelectorStats reports the loaded and selected counts.
type SelectorStats struct {
	Records    int
	Selections int
	AliasSteps int
	Rejected   int
}

// SvcbBindingSelector owns the loaded record sets.
type SvcbBindingSelector struct {
	cfg       SelectorConfig
	knownKeys map[string]struct{}

	mu      sync.Mutex
	records map[string][]ServiceBinding
	stats   SelectorStats
}

// NewSvcbBindingSelector builds an empty selector.
func NewSvcbBindingSelector(cfg SelectorConfig) *SvcbBindingSelector {
	cfg.KnownKeys = cloneStrings(cfg.KnownKeys)
	knownKeys := make(map[string]struct{}, len(cfg.KnownKeys))
	for _, key := range cfg.KnownKeys {
		knownKeys[key] = struct{}{}
	}
	return &SvcbBindingSelector{
		cfg:       cfg,
		knownKeys: knownKeys,
		records:   make(map[string][]ServiceBinding),
	}
}

// Config returns the known keys and alias hop limit.
func (s *SvcbBindingSelector) Config() SelectorConfig {
	cfg := s.cfg
	cfg.KnownKeys = cloneStrings(cfg.KnownKeys)
	return cfg
}

// Load validates and stores one service name's record set, replacing any
// previous set for the same name.
func (s *SvcbBindingSelector) Load(name string, records []ServiceBinding) error {
	if strings.TrimSpace(name) == "" || len(records) == 0 {
		return ErrInvalidRequest
	}
	for i := range records {
		if !validRecord(records[i]) {
			return ErrInvalidRecord
		}
	}

	stored := cloneRecordSet(records)
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.records == nil {
		s.records = make(map[string][]ServiceBinding)
	}
	if previous, ok := s.records[name]; ok {
		s.stats.Records -= len(previous)
	}
	s.records[name] = stored
	s.stats.Records += len(stored)
	return nil
}

// Unload removes one service name's record set.
func (s *SvcbBindingSelector) Unload(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	records, ok := s.records[name]
	if !ok {
		return ErrNoRecords
	}
	delete(s.records, name)
	s.stats.Records -= len(records)
	return nil
}

// Records returns a copy of one service name's record set.
func (s *SvcbBindingSelector) Records(name string) ([]ServiceBinding, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	records, ok := s.records[name]
	if !ok {
		return nil, false
	}
	return cloneRecordSet(records), true
}

// Names returns the loaded service names in sorted order.
func (s *SvcbBindingSelector) Names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	names := make([]string, 0, len(s.records))
	for name := range s.records {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Select chooses the target and connection parameters for one service name.
func (s *SvcbBindingSelector) Select(name string) (Selection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	selection, err := s.resolveLocked(name)
	if err != nil {
		return Selection{}, err
	}
	s.stats.Selections++
	return selection, nil
}

// ResolveAlias follows the alias chain of one service name and returns the
// final target name.
func (s *SvcbBindingSelector) ResolveAlias(name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	selection, err := s.resolveLocked(name)
	if err != nil {
		return "", err
	}
	return selection.Target, nil
}

// Stats returns the record, selection and rejection counters.
func (s *SvcbBindingSelector) Stats() SelectorStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// Snapshot exports the loaded record sets and counters.
func (s *SvcbBindingSelector) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := selectorSnapshot{
		Version: selectorSnapshotVersion,
		Records: make(map[string][]ServiceBinding, len(s.records)),
		Stats:   s.stats,
	}
	for name, records := range s.records {
		state.Records[name] = cloneRecordSet(records)
	}
	return json.Marshal(state)
}

// Restore replaces the selector state from a snapshot.
func (s *SvcbBindingSelector) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var state selectorSnapshot
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Version != selectorSnapshotVersion || state.Records == nil {
		return ErrBadSnapshot
	}
	if state.Stats.Records < 0 || state.Stats.Selections < 0 || state.Stats.AliasSteps < 0 || state.Stats.Rejected < 0 {
		return ErrBadSnapshot
	}

	records := make(map[string][]ServiceBinding, len(state.Records))
	total := 0
	for name, recordSet := range state.Records {
		if strings.TrimSpace(name) == "" || len(recordSet) == 0 {
			return ErrBadSnapshot
		}
		for i := range recordSet {
			if !validRecord(recordSet[i]) {
				return ErrBadSnapshot
			}
		}
		records[name] = cloneRecordSet(recordSet)
		total += len(recordSet)
	}
	if state.Stats.Records != total {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = records
	s.stats = state.Stats
	return nil
}

type selectorSnapshot struct {
	Version int                         `json:"version"`
	Records map[string][]ServiceBinding `json:"records"`
	Stats   SelectorStats               `json:"stats"`
}

func validRecord(record ServiceBinding) bool {
	if record.Priority < 0 || strings.TrimSpace(record.Target) == "" {
		return false
	}
	for _, param := range record.Params {
		if strings.TrimSpace(param.Key) == "" {
			return false
		}
	}
	return true
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	result := make([]string, len(values))
	copy(result, values)
	return result
}

func cloneParams(params []Param) []Param {
	if params == nil {
		return nil
	}
	result := make([]Param, len(params))
	copy(result, params)
	return result
}

func cloneRecord(record ServiceBinding) ServiceBinding {
	record.Params = cloneParams(record.Params)
	return record
}

func cloneRecordSet(records []ServiceBinding) []ServiceBinding {
	if records == nil {
		return nil
	}
	result := make([]ServiceBinding, len(records))
	for i := range records {
		result[i] = cloneRecord(records[i])
	}
	return result
}

func (s *SvcbBindingSelector) resolveLocked(name string) (Selection, error) {
	current := name
	hops := 0
	visited := map[string]struct{}{name: {}}

	for {
		records, ok := s.records[current]
		if !ok {
			return Selection{}, ErrNoRecords
		}
		record, err := s.chooseRecordLocked(records)
		if err != nil {
			return Selection{}, err
		}
		if !record.Alias {
			return Selection{
				Priority: record.Priority,
				Target:   record.Target,
				Params:   cloneParams(record.Params),
				ViaAlias: hops > 0,
				Hops:     hops,
			}, nil
		}

		target := record.Target
		if _, seen := visited[target]; seen {
			return Selection{}, ErrAliasCycle
		}
		if hops >= s.cfg.MaxAliasHops {
			return Selection{}, ErrAliasHopLimit
		}
		hops++
		s.stats.AliasSteps++
		visited[target] = struct{}{}
		current = target
	}
}

func (s *SvcbBindingSelector) chooseRecordLocked(records []ServiceBinding) (ServiceBinding, error) {
	groups := make(map[int][]ServiceBinding)
	priorities := make([]int, 0)
	for _, record := range records {
		if _, ok := groups[record.Priority]; !ok {
			priorities = append(priorities, record.Priority)
		}
		groups[record.Priority] = append(groups[record.Priority], record)
	}
	sort.Ints(priorities)

	for _, priority := range priorities {
		for _, record := range groups[priority] {
			if !s.recordUsableLocked(record) {
				s.stats.Rejected++
				continue
			}
			if isRootTarget(record.Target) {
				return ServiceBinding{}, ErrServiceUnavailable
			}
			return record, nil
		}
	}
	return ServiceBinding{}, ErrNoUsableRecord
}

func (s *SvcbBindingSelector) recordUsableLocked(record ServiceBinding) bool {
	if record.Alias && len(record.Params) != 0 {
		return false
	}

	seen := make(map[string]struct{}, len(record.Params))
	for _, param := range record.Params {
		if _, duplicate := seen[param.Key]; duplicate {
			return false
		}
		seen[param.Key] = struct{}{}
	}

	for _, param := range record.Params {
		if param.Key != "mandatory" {
			continue
		}
		for _, key := range strings.Split(param.Value, ",") {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			if _, known := s.knownKeys[key]; !known {
				return false
			}
		}
	}
	return true
}

func isRootTarget(target string) bool {
	return target == "."
}

package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

// Errors reported while binding external accounts, releasing bindings and
// merging game progress.
var (
	ErrInvalidConfig       = errors.New("invalid link config")
	ErrInvalidRequest      = errors.New("invalid request")
	ErrRequestConflict     = errors.New("request id conflict")
	ErrExternalTaken       = errors.New("external account already bound")
	ErrChannelTaken        = errors.New("channel already bound")
	ErrSubjectChannelLimit = errors.New("channel budget exhausted")
	ErrCooldown            = errors.New("binding cooldown active")
	ErrBindingNotFound     = errors.New("binding not found")
	ErrNotBound            = errors.New("subject not bound")
	ErrAlreadyMerged       = errors.New("subject already merged")
	ErrBadSnapshot         = errors.New("malformed link snapshot")
)

const (
	snapshotFormat  = "cross_platform_link_arbiter"
	snapshotVersion = 1
)

// LinkConfig carries the per-subject channel budget and the unbind cooldown.
type LinkConfig struct {
	MaxChannelsPerSubject int
	CooldownFrames        int
}

func (cfg LinkConfig) valid() bool {
	return cfg.MaxChannelsPerSubject > 0 && cfg.CooldownFrames >= 0
}

// Binding is one external account bound to one game subject on one channel.
type Binding struct {
	SubjectID  string
	Channel    string
	ExternalID string
	BoundFrame int
}

// BindIntent is one pending binding request.
type BindIntent struct {
	ReqID      string
	SubjectID  string
	Channel    string
	ExternalID string
}

// LinkOutcome is the settlement result of one pending binding request.
type LinkOutcome struct {
	ReqID    string
	Binding  Binding
	Accepted bool
	Err      error
}

// MergeResult is the merged progress of a target and a source subject.
type MergeResult struct {
	TargetID string
	SourceID string
	Fields   map[string]string
	Carried  []string
}

// LinkStats reports bindings, pending requests and merged subjects.
type LinkStats struct {
	Subjects  int
	Bindings  int
	Pending   int
	Cooldowns int
	Merged    int
	Channels  int
}

// UnbindRecord preserves the original unbind operation and its deadline.
type UnbindRecord struct {
	ReqID      string
	SubjectID  string
	Channel    string
	ExternalID string
	Frame      int
	Deadline   int
}

// linkSnapshot is the versioned representation of the arbiter state.
type linkSnapshot struct {
	Format     string                       `json:"format"`
	Version    int                          `json:"version"`
	Config     LinkConfig                   `json:"config"`
	Bindings   map[string]Binding           `json:"bindings"`
	BySubject  map[string]map[string]string `json:"by_subject"`
	Cooldowns  map[string]int               `json:"cooldowns"`
	Pending    map[string]BindIntent        `json:"pending"`
	BindReqs   map[string]BindIntent        `json:"bind_requests"`
	UnbindReqs map[string]UnbindRecord      `json:"unbind_requests"`
	Progress   map[string]map[string]string `json:"progress"`
	Merged     map[string]bool              `json:"merged_subjects"`
	Merges     map[string]MergeResult       `json:"merge_records"`
}

// CrossPlatformLinkArbiter owns the binding table, the unbind cooldowns and
// the merged progress records.
type CrossPlatformLinkArbiter struct {
	cfg        LinkConfig
	bindings   map[string]Binding
	bySubject  map[string]map[string]string
	cooldowns  map[string]int
	pending    map[string]BindIntent
	bindReqs   map[string]BindIntent
	unbindReqs map[string]UnbindRecord
	progress   map[string]map[string]string
	merged     map[string]bool
	merges     map[string]MergeResult
	mu         sync.Mutex
}

// NewCrossPlatformLinkArbiter builds an empty arbiter with the given limits.
func NewCrossPlatformLinkArbiter(cfg LinkConfig) *CrossPlatformLinkArbiter {
	return &CrossPlatformLinkArbiter{
		cfg:        cfg,
		bindings:   make(map[string]Binding),
		bySubject:  make(map[string]map[string]string),
		cooldowns:  make(map[string]int),
		pending:    make(map[string]BindIntent),
		bindReqs:   make(map[string]BindIntent),
		unbindReqs: make(map[string]UnbindRecord),
		progress:   make(map[string]map[string]string),
		merged:     make(map[string]bool),
		merges:     make(map[string]MergeResult),
	}
}

// Config returns the limits the arbiter was built with.
func (a *CrossPlatformLinkArbiter) Config() LinkConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SubmitBind records one binding request to be settled by SettleFrame.
func (a *CrossPlatformLinkArbiter) SubmitBind(reqID, subjectID, channel, externalID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.cfg.valid() {
		return ErrInvalidConfig
	}
	if reqID == "" || subjectID == "" || channel == "" || externalID == "" {
		return ErrInvalidRequest
	}

	intent := BindIntent{
		ReqID:      reqID,
		SubjectID:  subjectID,
		Channel:    channel,
		ExternalID: externalID,
	}
	if previous, exists := a.bindReqs[reqID]; exists {
		if previous == intent {
			return nil
		}
		return ErrRequestConflict
	}

	a.bindReqs[reqID] = intent
	a.pending[reqID] = intent
	return nil
}

// SettleFrame settles every pending binding request in request-number order.
func (a *CrossPlatformLinkArbiter) SettleFrame(frame int) ([]LinkOutcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.cfg.valid() {
		return nil, ErrInvalidConfig
	}

	requestIDs := make([]string, 0, len(a.pending))
	for reqID := range a.pending {
		requestIDs = append(requestIDs, reqID)
	}
	sort.Strings(requestIDs)

	outcomes := make([]LinkOutcome, 0, len(requestIDs))
	for _, reqID := range requestIDs {
		intent := a.pending[reqID]
		outcomes = append(outcomes, a.settleBindLocked(intent, frame))
		delete(a.pending, reqID)
	}
	return outcomes, nil
}

func (a *CrossPlatformLinkArbiter) settleBindLocked(intent BindIntent, frame int) LinkOutcome {
	outcome := LinkOutcome{ReqID: intent.ReqID}

	if deadline, cooling := a.cooldowns[intent.ExternalID]; cooling && deadline > frame {
		outcome.Err = ErrCooldown
		return outcome
	}

	if _, taken := a.bindings[intent.ExternalID]; taken {
		outcome.Err = ErrExternalTaken
		return outcome
	}

	channels := a.bySubject[intent.SubjectID]
	if channels == nil {
		channels = make(map[string]string)
		a.bySubject[intent.SubjectID] = channels
	}

	if _, exists := channels[intent.Channel]; exists {
		outcome.Err = ErrChannelTaken
		return outcome
	}
	if len(channels) >= a.cfg.MaxChannelsPerSubject {
		outcome.Err = ErrSubjectChannelLimit
		return outcome
	}

	binding := Binding{
		SubjectID:  intent.SubjectID,
		Channel:    intent.Channel,
		ExternalID: intent.ExternalID,
		BoundFrame: frame,
	}

	a.bindings[intent.ExternalID] = binding
	channels[intent.Channel] = intent.ExternalID
	delete(a.cooldowns, intent.ExternalID)

	outcome.Binding = binding
	outcome.Accepted = true
	return outcome
}

// Unbind releases one bound channel and starts the external account cooldown.
func (a *CrossPlatformLinkArbiter) Unbind(reqID, subjectID, channel string, frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if reqID == "" || subjectID == "" || channel == "" {
		return ErrInvalidRequest
	}
	if !a.cfg.valid() {
		return ErrInvalidConfig
	}
	if _, processed := a.unbindReqs[reqID]; processed {
		return nil
	}

	externalID, exists := a.bySubject[subjectID][channel]
	if !exists {
		return ErrBindingNotFound
	}
	binding, exists := a.bindings[externalID]
	if !exists || binding.SubjectID != subjectID || binding.Channel != channel {
		return ErrBindingNotFound
	}

	deadline := frame + a.cfg.CooldownFrames

	delete(a.bindings, binding.ExternalID)
	delete(a.bySubject[subjectID], channel)
	if len(a.bySubject[subjectID]) == 0 {
		delete(a.bySubject, subjectID)
	}
	a.cooldowns[binding.ExternalID] = deadline
	a.unbindReqs[reqID] = UnbindRecord{
		ReqID:      reqID,
		SubjectID:  subjectID,
		Channel:    channel,
		ExternalID: binding.ExternalID,
		Frame:      frame,
		Deadline:   deadline,
	}
	return nil
}

// Resolve returns the binding of one external account on one channel.
func (a *CrossPlatformLinkArbiter) Resolve(channel, externalID string) (Binding, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	binding, ok := a.bindings[externalID]
	if !ok || binding.Channel != channel {
		return Binding{}, false
	}
	return binding, true
}

// SubjectLinks returns all bindings of one subject in channel order.
func (a *CrossPlatformLinkArbiter) SubjectLinks(subjectID string) []Binding {
	a.mu.Lock()
	defer a.mu.Unlock()

	channels := a.bySubject[subjectID]
	links := make([]Binding, 0, len(channels))
	for _, externalID := range channels {
		binding, ok := a.bindings[externalID]
		if ok {
			links = append(links, binding)
		}
	}
	sort.Slice(links, func(i, j int) bool {
		return links[i].Channel < links[j].Channel
	})
	return links
}

// CooldownRemaining reports how many frames still block one external account.
func (a *CrossPlatformLinkArbiter) CooldownRemaining(externalID string, frame int) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	deadline, ok := a.cooldowns[externalID]
	if !ok {
		return 0
	}
	remaining := deadline - frame
	if remaining <= 0 {
		return 0
	}
	return remaining
}

// SetProgress replaces the progress fields of one subject.
func (a *CrossPlatformLinkArbiter) SetProgress(subjectID string, fields map[string]string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if subjectID == "" {
		return ErrInvalidRequest
	}

	copied := make(map[string]string, len(fields))
	for key, value := range fields {
		copied[key] = value
	}
	a.progress[subjectID] = copied
	return nil
}

// ProgressOf returns a copy of the stored progress fields of one subject.
func (a *CrossPlatformLinkArbiter) ProgressOf(subjectID string) (map[string]string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	fields, ok := a.progress[subjectID]
	if !ok {
		return nil, false
	}
	return cloneStringMap(fields), true
}

// MergeProgress merges a source subject into a target subject once.
func (a *CrossPlatformLinkArbiter) MergeProgress(reqID, targetSubjectID, sourceSubjectID string) (MergeResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if reqID == "" || targetSubjectID == "" || sourceSubjectID == "" {
		return MergeResult{}, ErrInvalidRequest
	}
	if previous, exists := a.merges[reqID]; exists {
		return cloneMergeResult(previous), nil
	}

	if len(a.bySubject[targetSubjectID]) == 0 || len(a.bySubject[sourceSubjectID]) == 0 {
		return MergeResult{}, ErrNotBound
	}
	if a.merged[targetSubjectID] || a.merged[sourceSubjectID] {
		return MergeResult{}, ErrAlreadyMerged
	}

	targetFields := a.progress[targetSubjectID]
	sourceFields := a.progress[sourceSubjectID]
	mergedFields := make(map[string]string, len(targetFields)+len(sourceFields))
	for key, value := range targetFields {
		mergedFields[key] = value
	}

	carried := make([]string, 0)
	for key, value := range sourceFields {
		if _, exists := mergedFields[key]; exists {
			continue
		}
		mergedFields[key] = value
		carried = append(carried, key)
	}
	sort.Strings(carried)

	result := MergeResult{
		TargetID: targetSubjectID,
		SourceID: sourceSubjectID,
		Fields:   mergedFields,
		Carried:  carried,
	}

	a.progress[targetSubjectID] = cloneStringMap(mergedFields)
	a.merged[targetSubjectID] = true
	a.merged[sourceSubjectID] = true
	a.merges[reqID] = cloneMergeResult(result)

	return cloneMergeResult(result), nil
}

// Stats reports bindings, pending requests and merged subjects.
func (a *CrossPlatformLinkArbiter) Stats() LinkStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	channels := make(map[string]struct{})
	for _, binding := range a.bindings {
		channels[binding.Channel] = struct{}{}
	}

	return LinkStats{
		Subjects:  len(a.bySubject),
		Bindings:  len(a.bindings),
		Pending:   len(a.pending),
		Cooldowns: len(a.cooldowns),
		Merged:    len(a.merged),
		Channels:  len(channels),
	}
}

// Snapshot exports bindings, cooldowns, progress and merge records.
func (a *CrossPlatformLinkArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snapshot := linkSnapshot{
		Format:     snapshotFormat,
		Version:    snapshotVersion,
		Config:     a.cfg,
		Bindings:   cloneBindingMap(a.bindings),
		BySubject:  cloneSubjectChannels(a.bySubject),
		Cooldowns:  cloneIntMap(a.cooldowns),
		Pending:    cloneIntentMap(a.pending),
		BindReqs:   cloneIntentMap(a.bindReqs),
		UnbindReqs: cloneUnbindMap(a.unbindReqs),
		Progress:   cloneProgressMap(a.progress),
		Merged:     cloneBoolMap(a.merged),
		Merges:     cloneMergeMap(a.merges),
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal cross-platform link snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *CrossPlatformLinkArbiter) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var snapshot linkSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return fmt.Errorf("%w: decode snapshot: %v", ErrBadSnapshot, err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: trailing snapshot data", ErrBadSnapshot)
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion || !snapshot.Config.valid() {
		return ErrBadSnapshot
	}
	if err := validateLinkSnapshot(snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	restored := linkSnapshot{
		Format:     snapshot.Format,
		Version:    snapshot.Version,
		Config:     snapshot.Config,
		Bindings:   cloneBindingMap(snapshot.Bindings),
		BySubject:  cloneSubjectChannels(snapshot.BySubject),
		Cooldowns:  cloneIntMap(snapshot.Cooldowns),
		Pending:    cloneIntentMap(snapshot.Pending),
		BindReqs:   cloneIntentMap(snapshot.BindReqs),
		UnbindReqs: cloneUnbindMap(snapshot.UnbindReqs),
		Progress:   cloneProgressMap(snapshot.Progress),
		Merged:     cloneBoolMap(snapshot.Merged),
		Merges:     cloneMergeMap(snapshot.Merges),
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = restored.Config
	a.bindings = restored.Bindings
	a.bySubject = restored.BySubject
	a.cooldowns = restored.Cooldowns
	a.pending = restored.Pending
	a.bindReqs = restored.BindReqs
	a.unbindReqs = restored.UnbindReqs
	a.progress = restored.Progress
	a.merged = restored.Merged
	a.merges = restored.Merges
	return nil
}

func validateLinkSnapshot(snapshot linkSnapshot) error {
	for externalID, binding := range snapshot.Bindings {
		if externalID == "" || binding.SubjectID == "" || binding.Channel == "" || binding.ExternalID == "" {
			return errors.New("empty binding identity")
		}
		if externalID != binding.ExternalID {
			return errors.New("binding map key does not match external id")
		}
	}

	referenced := make(map[string]struct{})
	for subjectID, channels := range snapshot.BySubject {
		if subjectID == "" {
			return errors.New("empty subject id")
		}
		for channel, externalID := range channels {
			if channel == "" || externalID == "" {
				return errors.New("empty subject channel reference")
			}
			binding, ok := snapshot.Bindings[externalID]
			if !ok {
				return errors.New("subject channel references missing binding")
			}
			if binding.SubjectID != subjectID || binding.Channel != channel {
				return errors.New("subject channel reference mismatch")
			}
			referenced[externalID] = struct{}{}
		}
	}
	if len(referenced) != len(snapshot.Bindings) {
		return errors.New("binding table and subject index disagree")
	}

	for externalID := range snapshot.Cooldowns {
		if externalID == "" {
			return errors.New("empty cooldown external id")
		}
	}

	for reqID, intent := range snapshot.BindReqs {
		if reqID == "" || intent.ReqID != reqID || intent.SubjectID == "" || intent.Channel == "" || intent.ExternalID == "" {
			return errors.New("invalid bind request record")
		}
	}
	for reqID, intent := range snapshot.Pending {
		if reqID == "" || intent.ReqID != reqID {
			return errors.New("invalid pending request key")
		}
		previous, ok := snapshot.BindReqs[reqID]
		if !ok || previous != intent {
			return errors.New("pending request missing request registry")
		}
	}

	for reqID, record := range snapshot.UnbindReqs {
		if reqID == "" || record.ReqID != reqID || record.SubjectID == "" || record.Channel == "" || record.ExternalID == "" {
			return errors.New("invalid unbind request record")
		}
	}

	for subjectID, fields := range snapshot.Progress {
		if subjectID == "" || fields == nil {
			return errors.New("invalid progress record")
		}
		for key := range fields {
			if key == "" {
				return errors.New("empty progress field")
			}
		}
	}

	for subjectID, merged := range snapshot.Merged {
		if subjectID == "" || !merged {
			return errors.New("invalid merged subject marker")
		}
	}
	for reqID, result := range snapshot.Merges {
		if reqID == "" || result.TargetID == "" || result.SourceID == "" || result.Fields == nil {
			return errors.New("invalid merge record")
		}
		if !snapshot.Merged[result.TargetID] || !snapshot.Merged[result.SourceID] {
			return errors.New("merge record missing merged markers")
		}
	}
	return nil
}

func cloneStringMap(source map[string]string) map[string]string {
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func cloneIntMap(source map[string]int) map[string]int {
	cloned := make(map[string]int, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func cloneBoolMap(source map[string]bool) map[string]bool {
	cloned := make(map[string]bool, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func cloneBindingMap(source map[string]Binding) map[string]Binding {
	cloned := make(map[string]Binding, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func cloneSubjectChannels(source map[string]map[string]string) map[string]map[string]string {
	cloned := make(map[string]map[string]string, len(source))
	for subjectID, channels := range source {
		cloned[subjectID] = cloneStringMap(channels)
	}
	return cloned
}

func cloneIntentMap(source map[string]BindIntent) map[string]BindIntent {
	cloned := make(map[string]BindIntent, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func cloneUnbindMap(source map[string]UnbindRecord) map[string]UnbindRecord {
	cloned := make(map[string]UnbindRecord, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

func cloneProgressMap(source map[string]map[string]string) map[string]map[string]string {
	cloned := make(map[string]map[string]string, len(source))
	for subjectID, fields := range source {
		cloned[subjectID] = cloneStringMap(fields)
	}
	return cloned
}

func cloneMergeResult(result MergeResult) MergeResult {
	cloned := result
	cloned.Fields = cloneStringMap(result.Fields)
	if result.Carried == nil {
		cloned.Carried = nil
	} else {
		cloned.Carried = append(make([]string, 0, len(result.Carried)), result.Carried...)
	}
	return cloned
}

func cloneMergeMap(source map[string]MergeResult) map[string]MergeResult {
	cloned := make(map[string]MergeResult, len(source))
	for key, result := range source {
		cloned[key] = cloneMergeResult(result)
	}
	return cloned
}

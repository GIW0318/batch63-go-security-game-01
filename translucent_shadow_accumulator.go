package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering lights, receivers and occluders.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrDuplicateLight    = errors.New("light already registered")
	ErrDuplicateReceiver = errors.New("receiver already registered")
	ErrLightNotFound     = errors.New("light not found")
	ErrReceiverNotFound  = errors.New("receiver not found")
	ErrBadSnapshot       = errors.New("malformed shadow snapshot")
)

// RGB is one per-channel transmission ratio.
type RGB struct {
	R float64
	G float64
	B float64
}

// ShadowConfig bounds the occluders one receiver may accept per frame. A
// non-positive bound means unlimited.
type ShadowConfig struct {
	MaxOccludersPerReceiver int
}

// Occluder is one translucent or opaque sheet submitted for one receiver and
// one light.
type Occluder struct {
	ID           string
	ReceiverID   string
	LightID      string
	Transmission RGB
	Distance     float64
	Opaque       bool
}

// Transmission is the accumulated per-channel transmission of one receiver
// and one light.
type Transmission struct {
	ReceiverID string
	LightID    string
	RGB        RGB
	Occluders  int
	Frame      int
}

// FlushReport describes one flush pass.
type FlushReport struct {
	Frame     int
	Receivers int
	Applied   int
	Dropped   int
}

// ShadowStats reports registered objects and flush counters.
type ShadowStats struct {
	Lights    int
	Receivers int
	Results   int
	Pending   int
	Flushes   int
}

type resultKey struct {
	receiverID string
	lightID    string
}

type shadowSnapshot struct {
	Magic     string         `json:"magic"`
	Version   int            `json:"version"`
	Frame     int            `json:"frame"`
	Flushes   int            `json:"flushes"`
	Lights    []string       `json:"lights"`
	Receivers []string       `json:"receivers"`
	Pending   []Occluder     `json:"pending"`
	Results   []Transmission `json:"results"`
}

const (
	shadowSnapshotMagic   = "gsb-translucent-shadow-accumulator"
	shadowSnapshotVersion = 1
)

// TranslucentShadowAccumulator owns the light table, the receiver table, the
// per-frame submissions and the accumulated transmissions.
type TranslucentShadowAccumulator struct {
	cfg ShadowConfig
	mu  sync.Mutex

	lights     map[string]struct{}
	receivers  map[string]struct{}
	pending    map[string]Occluder
	results    map[resultKey]Transmission
	frame      int
	flushCount int
}

// NewTranslucentShadowAccumulator builds an empty accumulator with the given
// bounds.
func NewTranslucentShadowAccumulator(cfg ShadowConfig) *TranslucentShadowAccumulator {
	a := &TranslucentShadowAccumulator{cfg: cfg}
	a.resetLocked()
	return a
}

// Config returns the bounds the accumulator was created with.
func (a *TranslucentShadowAccumulator) Config() ShadowConfig {
	return a.cfg
}

// RegisterLight adds one light.
func (a *TranslucentShadowAccumulator) RegisterLight(lightID string) error {
	if !validID(lightID) {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.lights[lightID]; exists {
		return ErrDuplicateLight
	}
	a.lights[lightID] = struct{}{}
	return nil
}

// RegisterReceiver adds one receiver.
func (a *TranslucentShadowAccumulator) RegisterReceiver(receiverID string) error {
	if !validID(receiverID) {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.receivers[receiverID]; exists {
		return ErrDuplicateReceiver
	}
	a.receivers[receiverID] = struct{}{}
	return nil
}

// Submit queues one occluder for the current frame.
func (a *TranslucentShadowAccumulator) Submit(occ Occluder) error {
	if !validID(occ.ID) {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.receivers[occ.ReceiverID]; !exists {
		return ErrReceiverNotFound
	}
	if _, exists := a.lights[occ.LightID]; !exists {
		return ErrLightNotFound
	}
	if !validDistance(occ.Distance) || !validRGB(occ.Transmission) {
		return ErrInvalidRequest
	}

	// Occluder identifiers are unique for the submitted frame. Keeping the
	// first submission makes duplicate submissions inert and means they do not
	// consume an additional budget slot.
	if _, exists := a.pending[occ.ID]; exists {
		return nil
	}
	a.pending[occ.ID] = occ
	return nil
}

// Flush accumulates queued occluders and freezes the per-light transmissions.
func (a *TranslucentShadowAccumulator) Flush() (FlushReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	report := FlushReport{
		Frame:     a.frame,
		Receivers: len(a.receivers),
	}
	results := make(map[resultKey]Transmission)
	opaqueReached := make(map[resultKey]bool)
	lightIDs := a.sortedLightsLocked()

	for receiverID := range a.receivers {
		for _, lightID := range lightIDs {
			results[resultKey{receiverID: receiverID, lightID: lightID}] = Transmission{
				ReceiverID: receiverID,
				LightID:    lightID,
				RGB:        RGB{R: 1, G: 1, B: 1},
				Frame:      a.frame,
			}
		}
	}

	for _, receiverID := range a.sortedReceiversLocked() {
		occluders := make([]Occluder, 0)
		for _, occ := range a.pending {
			if occ.ReceiverID == receiverID {
				occluders = append(occluders, occ)
			}
		}
		sortOccluders(occluders)

		limit := a.cfg.MaxOccludersPerReceiver
		if limit > 0 && len(occluders) > limit {
			report.Dropped += len(occluders) - limit
			occluders = occluders[:limit]
		}

		for _, occ := range occluders {
			report.Applied++
			key := resultKey{receiverID: receiverID, lightID: occ.LightID}
			if opaqueReached[key] {
				continue
			}

			transmission := results[key]
			if occ.Opaque {
				transmission.RGB = RGB{}
				opaqueReached[key] = true
			} else {
				transmission.RGB.R *= occ.Transmission.R
				transmission.RGB.G *= occ.Transmission.G
				transmission.RGB.B *= occ.Transmission.B
			}
			transmission.Occluders++
			results[key] = transmission
		}
	}

	a.results = results
	a.flushCount++
	return report, nil
}

// Result returns the frozen transmission of one receiver and one light.
func (a *TranslucentShadowAccumulator) Result(receiverID, lightID string) (Transmission, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.receivers[receiverID]; !exists {
		return Transmission{}, false
	}
	if _, exists := a.lights[lightID]; !exists {
		return Transmission{}, false
	}
	result, exists := a.results[resultKey{receiverID: receiverID, lightID: lightID}]
	return result, exists
}

// Results returns every frozen transmission of one receiver ordered by light
// identifier.
func (a *TranslucentShadowAccumulator) Results(receiverID string) []Transmission {
	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.receivers[receiverID]; !exists {
		return nil
	}
	lightIDs := a.sortedLightsLocked()
	results := make([]Transmission, 0, len(lightIDs))
	for _, lightID := range lightIDs {
		if result, exists := a.results[resultKey{receiverID: receiverID, lightID: lightID}]; exists {
			results = append(results, result)
		}
	}
	return results
}

// BeginFrame clears the queued occluders and advances the frame number.
func (a *TranslucentShadowAccumulator) BeginFrame() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pending = make(map[string]Occluder)
	a.frame++
}

// Stats reports registered objects, results and queue counters.
func (a *TranslucentShadowAccumulator) Stats() ShadowStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ShadowStats{
		Lights:    len(a.lights),
		Receivers: len(a.receivers),
		Results:   len(a.results),
		Pending:   len(a.pending),
		Flushes:   a.flushCount,
	}
}

// Snapshot exports lights, receivers, queued occluders, frozen results and the
// frame number.
func (a *TranslucentShadowAccumulator) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	lights := a.sortedLightsLocked()
	receivers := a.sortedReceiversLocked()

	pending := make([]Occluder, 0, len(a.pending))
	for _, occ := range a.pending {
		pending = append(pending, occ)
	}
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].ReceiverID != pending[j].ReceiverID {
			return pending[i].ReceiverID < pending[j].ReceiverID
		}
		return pending[i].ID < pending[j].ID
	})

	results := make([]Transmission, 0, len(a.results))
	for _, result := range a.results {
		results = append(results, result)
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].ReceiverID != results[j].ReceiverID {
			return results[i].ReceiverID < results[j].ReceiverID
		}
		return results[i].LightID < results[j].LightID
	})

	return json.Marshal(shadowSnapshot{
		Magic:     shadowSnapshotMagic,
		Version:   shadowSnapshotVersion,
		Frame:     a.frame,
		Flushes:   a.flushCount,
		Lights:    lights,
		Receivers: receivers,
		Pending:   pending,
		Results:   results,
	})
}

// Restore replaces the accumulator state from a snapshot.
func (a *TranslucentShadowAccumulator) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap shadowSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != shadowSnapshotMagic || snap.Version != shadowSnapshotVersion {
		return ErrBadSnapshot
	}
	if snap.Frame < 0 || snap.Flushes < 0 {
		return ErrBadSnapshot
	}

	lights := make(map[string]struct{}, len(snap.Lights))
	for _, lightID := range snap.Lights {
		if !validID(lightID) {
			return ErrBadSnapshot
		}
		if _, exists := lights[lightID]; exists {
			return ErrBadSnapshot
		}
		lights[lightID] = struct{}{}
	}

	receivers := make(map[string]struct{}, len(snap.Receivers))
	for _, receiverID := range snap.Receivers {
		if !validID(receiverID) {
			return ErrBadSnapshot
		}
		if _, exists := receivers[receiverID]; exists {
			return ErrBadSnapshot
		}
		receivers[receiverID] = struct{}{}
	}

	pending := make(map[string]Occluder, len(snap.Pending))
	for _, occ := range snap.Pending {
		if !validID(occ.ID) || !validDistance(occ.Distance) || !validRGB(occ.Transmission) {
			return ErrBadSnapshot
		}
		if _, exists := receivers[occ.ReceiverID]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := lights[occ.LightID]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := pending[occ.ID]; exists {
			return ErrBadSnapshot
		}
		pending[occ.ID] = occ
	}

	results := make(map[resultKey]Transmission, len(snap.Results))
	for _, result := range snap.Results {
		if _, exists := receivers[result.ReceiverID]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := lights[result.LightID]; !exists {
			return ErrBadSnapshot
		}
		if !validRGB(result.RGB) || result.Occluders < 0 || result.Frame < 0 || result.Frame > snap.Frame {
			return ErrBadSnapshot
		}
		key := resultKey{receiverID: result.ReceiverID, lightID: result.LightID}
		if _, exists := results[key]; exists {
			return ErrBadSnapshot
		}
		results[key] = result
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.lights = lights
	a.receivers = receivers
	a.pending = pending
	a.results = results
	a.frame = snap.Frame
	a.flushCount = snap.Flushes
	return nil
}

// Reset drops every registered object and result.
func (a *TranslucentShadowAccumulator) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.resetLocked()
}

func (a *TranslucentShadowAccumulator) resetLocked() {
	a.lights = make(map[string]struct{})
	a.receivers = make(map[string]struct{})
	a.pending = make(map[string]Occluder)
	a.results = make(map[resultKey]Transmission)
	a.frame = 0
	a.flushCount = 0
}

func (a *TranslucentShadowAccumulator) sortedLightsLocked() []string {
	ids := make([]string, 0, len(a.lights))
	for id := range a.lights {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (a *TranslucentShadowAccumulator) sortedReceiversLocked() []string {
	ids := make([]string, 0, len(a.receivers))
	for id := range a.receivers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func validID(id string) bool {
	return strings.TrimSpace(id) != ""
}

func validDistance(distance float64) bool {
	return !math.IsNaN(distance) && !math.IsInf(distance, 0) && distance >= 0
}

func validRGB(rgb RGB) bool {
	return validChannel(rgb.R) && validChannel(rgb.G) && validChannel(rgb.B)
}

func validChannel(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

func sortOccluders(occluders []Occluder) {
	sort.Slice(occluders, func(i, j int) bool {
		if occluders[i].Distance != occluders[j].Distance {
			return occluders[i].Distance < occluders[j].Distance
		}
		return occluders[i].ID < occluders[j].ID
	})
}

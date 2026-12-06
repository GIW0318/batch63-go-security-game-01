package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// TranslucentShadowAccumulator owns the light table, the receiver table, the
// per-frame submissions and the accumulated transmissions.
type TranslucentShadowAccumulator struct {
	cfg ShadowConfig
	mu  sync.Mutex
}

// NewTranslucentShadowAccumulator builds an empty accumulator with the given
// bounds.
func NewTranslucentShadowAccumulator(cfg ShadowConfig) *TranslucentShadowAccumulator {
	return &TranslucentShadowAccumulator{cfg: cfg}
}

// Config returns the bounds the accumulator was created with.
func (a *TranslucentShadowAccumulator) Config() ShadowConfig {
	return a.cfg
}

// RegisterLight adds one light.
func (a *TranslucentShadowAccumulator) RegisterLight(lightID string) error {
	return errNotImplemented
}

// RegisterReceiver adds one receiver.
func (a *TranslucentShadowAccumulator) RegisterReceiver(receiverID string) error {
	return errNotImplemented
}

// Submit queues one occluder for the current frame.
func (a *TranslucentShadowAccumulator) Submit(occ Occluder) error {
	return errNotImplemented
}

// Flush accumulates queued occluders and freezes the per-light transmissions.
func (a *TranslucentShadowAccumulator) Flush() (FlushReport, error) {
	return FlushReport{}, errNotImplemented
}

// Result returns the frozen transmission of one receiver and one light.
func (a *TranslucentShadowAccumulator) Result(receiverID, lightID string) (Transmission, bool) {
	return Transmission{}, false
}

// Results returns every frozen transmission of one receiver ordered by light
// identifier.
func (a *TranslucentShadowAccumulator) Results(receiverID string) []Transmission {
	return nil
}

// BeginFrame clears the queued occluders and advances the frame number.
func (a *TranslucentShadowAccumulator) BeginFrame() {
}

// Stats reports registered objects, results and queue counters.
func (a *TranslucentShadowAccumulator) Stats() ShadowStats {
	return ShadowStats{}
}

// Snapshot exports lights, receivers, queued occluders, frozen results and the
// frame number.
func (a *TranslucentShadowAccumulator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the accumulator state from a snapshot.
func (a *TranslucentShadowAccumulator) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops every registered object and result.
func (a *TranslucentShadowAccumulator) Reset() {
}

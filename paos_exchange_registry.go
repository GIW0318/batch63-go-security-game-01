package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"
)

// Errors reported while registering requesters and while driving one PAOS
// exchange through its reverse SOAP stages.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrRequesterExists   = errors.New("requester already registered with other addresses")
	ErrRequesterNotFound = errors.New("requester not found")
	ErrAddressMismatch   = errors.New("consumer address does not match the registered address")
	ErrExchangeExists    = errors.New("exchange already exists")
	ErrExchangeNotFound  = errors.New("exchange not found")
	ErrExchangeBudget    = errors.New("exchange budget exhausted")
	ErrConsumerExists    = errors.New("exchange already has a receipt consumer")
	ErrConsumerNotFound  = errors.New("receipt consumer not bound to the exchange")
	ErrExchangeStage     = errors.New("operation not allowed in the current exchange stage")
	ErrBadSnapshot       = errors.New("malformed PAOS exchange snapshot")
)

// Exchange stages reported by LookupExchange.
const (
	StageNegotiated    = "negotiated"
	StageConsumerBound = "consumer-bound"
	StageSOAPSent      = "soap-sent"
	StageCompleted     = "completed"
)

// PaosConfig carries the bound on active exchanges. A non-positive value means
// no bound.
type PaosConfig struct {
	MaxExchanges int
}

// PaosHeader is the parsed PAOS header of one request.
type PaosHeader struct {
	RequesterID          string
	AssertionConsumerURL string
	ReceiptConsumerURL   string
}

// PaosRegistration is the address registration of one requester.
type PaosRegistration struct {
	RequesterID          string
	AssertionConsumerURL string
	ReceiptConsumerURL   string
}

// PaosExchange is one negotiated reverse SOAP exchange.
type PaosExchange struct {
	ExchangeID           string
	RequesterID          string
	AssertionConsumerURL string
	ReceiptConsumerURL   string
	Stage                string
	ConsumerID           string
}

// Consumption records one receipt consumed by one consumer.
type Consumption struct {
	ExchangeID    string
	ConsumerID    string
	ReceiptDigest string
	ConsumedAt    time.Time
}

// PaosStats reports requester, exchange and rejection counters.
type PaosStats struct {
	Requesters int
	Exchanges  int
	Active     int
	Completed  int
	Rejected   int
}

const (
	paosSnapshotFormat  = "gsb/batch63-go-safety-auth-18/paos-exchange-registry"
	paosSnapshotVersion = 1
)

// exchangeState is the internal mutable record of one exchange. The public
// PaosExchange value is a point-in-time copy of its observable fields.
type exchangeState struct {
	exchange    PaosExchange
	consumption *Consumption
}

// paosSnapshot is the versioned, self-describing full registry state exported
// by Snapshot and consumed by Restore.
type paosSnapshot struct {
	Format     string                 `json:"format"`
	Version    int                    `json:"version"`
	Rejected   int                    `json:"rejected"`
	Requesters []PaosRegistration     `json:"requesters"`
	Exchanges  []paosSnapshotExchange `json:"exchanges"`
}

type paosSnapshotExchange struct {
	Exchange    PaosExchange `json:"exchange"`
	Consumption *Consumption `json:"consumption,omitempty"`
}

// PaosExchangeRegistry owns requester address registrations and the reverse
// SOAP exchanges negotiated with them.
type PaosExchangeRegistry struct {
	cfg PaosConfig
	now time.Time

	mu         sync.Mutex
	requesters map[string]PaosRegistration
	exchanges  map[string]*exchangeState
	rejected   int
}

// NewPaosExchangeRegistry builds an empty registry with the given bound.
func NewPaosExchangeRegistry(cfg PaosConfig) *PaosExchangeRegistry {
	return &PaosExchangeRegistry{
		cfg:        cfg,
		requesters: make(map[string]PaosRegistration),
		exchanges:  make(map[string]*exchangeState),
	}
}

// Config returns the bound the registry was built with.
func (r *PaosExchangeRegistry) Config() PaosConfig {
	return r.cfg
}

// SetNow moves the module clock used for consumption timestamps.
func (r *PaosExchangeRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	r.now = now
	r.mu.Unlock()
}

// currentTimeLocked returns the module clock; callers must hold r.mu. A
// registry that never had SetNow called falls back to the wall clock.
func (r *PaosExchangeRegistry) currentTimeLocked() time.Time {
	if !r.now.IsZero() {
		return r.now
	}
	return time.Now().UTC()
}

// ensureMapsLocked lazily initializes the maps for zero-value registries.
func (r *PaosExchangeRegistry) ensureMapsLocked() {
	if r.requesters == nil {
		r.requesters = make(map[string]PaosRegistration)
	}
	if r.exchanges == nil {
		r.exchanges = make(map[string]*exchangeState)
	}
}

// RegisterRequester records the assertion consumer address and the receipt
// consumer address of one requester. A repeated registration of the exact same
// triple is idempotent; a later registration with any different address is
// rejected and the first registration is retained.
func (r *PaosExchangeRegistry) RegisterRequester(reg PaosRegistration) error {
	if reg.RequesterID == "" || reg.AssertionConsumerURL == "" || reg.ReceiptConsumerURL == "" {
		return ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMapsLocked()

	if existing, ok := r.requesters[reg.RequesterID]; ok {
		if existing == reg {
			return nil
		}
		return ErrRequesterExists
	}
	r.requesters[reg.RequesterID] = reg
	return nil
}

// BeginExchange creates one exchange after checking the PAOS header addresses
// against the registered addresses character for character. Both the
// assertion consumer address and the receipt consumer address are checked
// independently; a missing PAOS header never falls back to a browser flow.
func (r *PaosExchangeRegistry) BeginExchange(exchangeID string, header PaosHeader) (PaosExchange, error) {
	if exchangeID == "" || header.RequesterID == "" {
		return PaosExchange{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMapsLocked()

	registration, ok := r.requesters[header.RequesterID]
	if !ok {
		return PaosExchange{}, ErrRequesterNotFound
	}
	if _, exists := r.exchanges[exchangeID]; exists {
		return PaosExchange{}, ErrExchangeExists
	}
	if header.AssertionConsumerURL != registration.AssertionConsumerURL ||
		header.ReceiptConsumerURL != registration.ReceiptConsumerURL {
		r.rejected++
		return PaosExchange{}, ErrAddressMismatch
	}
	if r.cfg.MaxExchanges > 0 {
		active := 0
		for _, state := range r.exchanges {
			if state.exchange.Stage != StageCompleted {
				active++
			}
		}
		if active >= r.cfg.MaxExchanges {
			return PaosExchange{}, ErrExchangeBudget
		}
	}

	exchange := PaosExchange{
		ExchangeID:           exchangeID,
		RequesterID:          header.RequesterID,
		AssertionConsumerURL: registration.AssertionConsumerURL,
		ReceiptConsumerURL:   registration.ReceiptConsumerURL,
		Stage:                StageNegotiated,
	}
	r.exchanges[exchangeID] = &exchangeState{exchange: exchange}
	return exchange, nil
}

// BindConsumer binds the single receipt consumer of one exchange. The receipt
// URL must match the exchange's recorded receipt address exactly, and only one
// consumer may be bound; concurrent callers are serialized so exactly one
// succeeds and every loser sees ErrConsumerExists.
func (r *PaosExchangeRegistry) BindConsumer(exchangeID, consumerID, receiptURL string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.exchanges[exchangeID]
	if !ok {
		return ErrExchangeNotFound
	}
	if consumerID == "" || receiptURL == "" {
		return ErrInvalidRequest
	}
	if receiptURL != state.exchange.ReceiptConsumerURL {
		r.rejected++
		return ErrAddressMismatch
	}
	if state.exchange.ConsumerID != "" {
		r.rejected++
		return ErrConsumerExists
	}

	state.exchange.ConsumerID = consumerID
	state.exchange.Stage = StageConsumerBound
	return nil
}

// Dispatch marks the exchange as having sent the reverse SOAP request. It is
// only valid in the consumer-bound stage.
func (r *PaosExchangeRegistry) Dispatch(exchangeID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.exchanges[exchangeID]
	if !ok {
		return ErrExchangeNotFound
	}
	if state.exchange.Stage != StageConsumerBound {
		r.rejected++
		return ErrExchangeStage
	}
	state.exchange.Stage = StageSOAPSent
	return nil
}

// ConsumeReceipt consumes one receipt for the bound consumer and completes the
// exchange. Receipts arriving after completion are rejected by the stage guard
// and can never be consumed a second time.
func (r *PaosExchangeRegistry) ConsumeReceipt(exchangeID, consumerID string, receipt []byte) (Consumption, error) {
	if len(receipt) == 0 {
		return Consumption{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.exchanges[exchangeID]
	if !ok {
		return Consumption{}, ErrExchangeNotFound
	}
	if state.exchange.Stage != StageSOAPSent {
		r.rejected++
		return Consumption{}, ErrExchangeStage
	}
	if consumerID != state.exchange.ConsumerID {
		return Consumption{}, ErrConsumerNotFound
	}

	digest := sha256.Sum256(receipt)
	consumption := Consumption{
		ExchangeID:    exchangeID,
		ConsumerID:    consumerID,
		ReceiptDigest: hex.EncodeToString(digest[:]),
		ConsumedAt:    r.currentTimeLocked(),
	}
	state.consumption = &consumption
	state.exchange.Stage = StageCompleted
	return consumption, nil
}

// LookupExchange returns the current state of one exchange.
func (r *PaosExchangeRegistry) LookupExchange(exchangeID string) (PaosExchange, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.exchanges[exchangeID]
	if !ok {
		return PaosExchange{}, false
	}
	return state.exchange, true
}

// Stats reports requesters, exchanges, active and completed exchanges and
// rejected operations.
func (r *PaosExchangeRegistry) Stats() PaosStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := PaosStats{
		Requesters: len(r.requesters),
		Exchanges:  len(r.exchanges),
		Rejected:   r.rejected,
	}
	for _, state := range r.exchanges {
		if state.exchange.Stage == StageCompleted {
			stats.Completed++
		} else {
			stats.Active++
		}
	}
	return stats
}

// Snapshot exports requesters, counters, exchange stages, bound consumers and
// consumption records as a versioned JSON payload.
func (r *PaosExchangeRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := paosSnapshot{
		Format:     paosSnapshotFormat,
		Version:    paosSnapshotVersion,
		Rejected:   r.rejected,
		Requesters: make([]PaosRegistration, 0, len(r.requesters)),
		Exchanges:  make([]paosSnapshotExchange, 0, len(r.exchanges)),
	}

	requesterIDs := make([]string, 0, len(r.requesters))
	for requesterID := range r.requesters {
		requesterIDs = append(requesterIDs, requesterID)
	}
	sort.Strings(requesterIDs)
	for _, requesterID := range requesterIDs {
		snapshot.Requesters = append(snapshot.Requesters, r.requesters[requesterID])
	}

	exchangeIDs := make([]string, 0, len(r.exchanges))
	for exchangeID := range r.exchanges {
		exchangeIDs = append(exchangeIDs, exchangeID)
	}
	sort.Strings(exchangeIDs)
	for _, exchangeID := range exchangeIDs {
		state := r.exchanges[exchangeID]
		item := paosSnapshotExchange{Exchange: state.exchange}
		if state.consumption != nil {
			consumption := *state.consumption
			item.Consumption = &consumption
		}
		snapshot.Exchanges = append(snapshot.Exchanges, item)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole registry state from a snapshot. Any empty or
// unrecognizable payload is rejected with ErrBadSnapshot and the existing
// state is left untouched.
func (r *PaosExchangeRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot paosSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != paosSnapshotFormat || snapshot.Version != paosSnapshotVersion {
		return ErrBadSnapshot
	}
	if err := validatePaosSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	requesters := make(map[string]PaosRegistration, len(snapshot.Requesters))
	for _, registration := range snapshot.Requesters {
		requesters[registration.RequesterID] = registration
	}

	exchanges := make(map[string]*exchangeState, len(snapshot.Exchanges))
	for index := range snapshot.Exchanges {
		item := snapshot.Exchanges[index]
		state := &exchangeState{exchange: item.Exchange}
		if item.Consumption != nil {
			consumption := *item.Consumption
			state.consumption = &consumption
		}
		exchanges[state.exchange.ExchangeID] = state
	}

	r.mu.Lock()
	r.requesters = requesters
	r.exchanges = exchanges
	r.rejected = snapshot.Rejected
	r.mu.Unlock()
	return nil
}

// validatePaosSnapshot checks structural and cross-record consistency before
// any live state is replaced, so a bad snapshot never mutates the registry.
func validatePaosSnapshot(snapshot *paosSnapshot) error {
	if snapshot.Rejected < 0 {
		return errors.New("negative rejected counter")
	}

	requesterRegs := make(map[string]PaosRegistration, len(snapshot.Requesters))
	for _, registration := range snapshot.Requesters {
		if registration.RequesterID == "" ||
			registration.AssertionConsumerURL == "" ||
			registration.ReceiptConsumerURL == "" {
			return errors.New("snapshot contains an incomplete requester registration")
		}
		if _, duplicate := requesterRegs[registration.RequesterID]; duplicate {
			return errors.New("snapshot contains a duplicate requester")
		}
		requesterRegs[registration.RequesterID] = registration
	}

	exchangeIDs := make(map[string]struct{}, len(snapshot.Exchanges))
	for _, item := range snapshot.Exchanges {
		exchange := item.Exchange
		if exchange.ExchangeID == "" || exchange.RequesterID == "" {
			return errors.New("snapshot contains an incomplete exchange")
		}
		if _, duplicate := exchangeIDs[exchange.ExchangeID]; duplicate {
			return errors.New("snapshot contains a duplicate exchange")
		}
		exchangeIDs[exchange.ExchangeID] = struct{}{}

		registration, ok := requesterRegs[exchange.RequesterID]
		if !ok {
			return errors.New("snapshot exchange references an unknown requester")
		}
		if exchange.AssertionConsumerURL != registration.AssertionConsumerURL ||
			exchange.ReceiptConsumerURL != registration.ReceiptConsumerURL {
			return errors.New("snapshot exchange addresses do not match its registration")
		}

		switch exchange.Stage {
		case StageNegotiated:
			if exchange.ConsumerID != "" || item.Consumption != nil {
				return errors.New("negotiated exchange must not carry a consumer or consumption")
			}
		case StageConsumerBound, StageSOAPSent:
			if exchange.ConsumerID == "" || item.Consumption != nil {
				return errors.New("exchange past negotiation must carry its bound consumer")
			}
		case StageCompleted:
			if exchange.ConsumerID == "" || item.Consumption == nil {
				return errors.New("completed exchange must carry its consumer and consumption record")
			}
			consumption := item.Consumption
			if consumption.ExchangeID != exchange.ExchangeID ||
				consumption.ConsumerID != exchange.ConsumerID ||
				consumption.ReceiptDigest == "" ||
				consumption.ConsumedAt.IsZero() {
				return errors.New("snapshot consumption record is inconsistent")
			}
		default:
			return errors.New("snapshot contains an unknown exchange stage")
		}
	}
	return nil
}

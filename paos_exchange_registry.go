package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// PaosExchangeRegistry owns requester address registrations and the reverse
// SOAP exchanges negotiated with them.
type PaosExchangeRegistry struct {
	cfg PaosConfig
	now time.Time
	mu  sync.Mutex
}

// NewPaosExchangeRegistry builds an empty registry with the given bound.
func NewPaosExchangeRegistry(cfg PaosConfig) *PaosExchangeRegistry {
	return &PaosExchangeRegistry{cfg: cfg}
}

// Config returns the bound the registry was built with.
func (r *PaosExchangeRegistry) Config() PaosConfig {
	return r.cfg
}

// SetNow moves the module clock used for consumption timestamps.
func (r *PaosExchangeRegistry) SetNow(now time.Time) {
	r.now = now
}

// RegisterRequester records the assertion consumer address and the receipt
// consumer address of one requester.
func (r *PaosExchangeRegistry) RegisterRequester(reg PaosRegistration) error {
	return errNotImplemented
}

// BeginExchange creates one exchange after checking the PAOS header addresses
// against the registered addresses.
func (r *PaosExchangeRegistry) BeginExchange(exchangeID string, header PaosHeader) (PaosExchange, error) {
	return PaosExchange{}, errNotImplemented
}

// BindConsumer binds the single receipt consumer of one exchange.
func (r *PaosExchangeRegistry) BindConsumer(exchangeID, consumerID, receiptURL string) error {
	return errNotImplemented
}

// Dispatch marks the exchange as having sent the reverse SOAP request.
func (r *PaosExchangeRegistry) Dispatch(exchangeID string) error {
	return errNotImplemented
}

// ConsumeReceipt consumes one receipt for the bound consumer and completes the
// exchange.
func (r *PaosExchangeRegistry) ConsumeReceipt(exchangeID, consumerID string, receipt []byte) (Consumption, error) {
	return Consumption{}, errNotImplemented
}

// LookupExchange returns the current state of one exchange.
func (r *PaosExchangeRegistry) LookupExchange(exchangeID string) (PaosExchange, bool) {
	return PaosExchange{}, false
}

// Stats reports requesters, exchanges, active and completed exchanges and
// rejected operations.
func (r *PaosExchangeRegistry) Stats() PaosStats {
	return PaosStats{}
}

// Snapshot exports requesters, exchanges and consumption records.
func (r *PaosExchangeRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *PaosExchangeRegistry) Restore(data []byte) error {
	return errNotImplemented
}

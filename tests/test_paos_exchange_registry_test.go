package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch63-go-safety-auth-18"
)

var paosNow = time.Date(2026, 8, 21, 14, 30, 0, 0, time.UTC)

const (
	paosAssertionURL = "https://sp.example/acs"
	paosReceiptURL   = "https://sp.example/receipt"
)

func newPaos(maxExchanges int) *impl.PaosExchangeRegistry {
	r := impl.NewPaosExchangeRegistry(impl.PaosConfig{MaxExchanges: maxExchanges})
	r.SetNow(paosNow)
	return r
}

func paosRegistration() impl.PaosRegistration {
	return impl.PaosRegistration{
		RequesterID:          "sp-1",
		AssertionConsumerURL: paosAssertionURL,
		ReceiptConsumerURL:   paosReceiptURL,
	}
}

func paosHeader() impl.PaosHeader {
	return impl.PaosHeader{
		RequesterID:          "sp-1",
		AssertionConsumerURL: paosAssertionURL,
		ReceiptConsumerURL:   paosReceiptURL,
	}
}

func mustRegister(t *testing.T, r *impl.PaosExchangeRegistry, reg impl.PaosRegistration) {
	t.Helper()
	if err := r.RegisterRequester(reg); err != nil {
		t.Fatalf("RegisterRequester(%+v) failed: %v", reg, err)
	}
}

func mustBeginExchange(t *testing.T, r *impl.PaosExchangeRegistry, exchangeID string) impl.PaosExchange {
	t.Helper()
	exchange, err := r.BeginExchange(exchangeID, paosHeader())
	if err != nil {
		t.Fatalf("BeginExchange(%q) failed: %v", exchangeID, err)
	}
	return exchange
}

func mustBindConsumer(t *testing.T, r *impl.PaosExchangeRegistry, exchangeID, consumerID string) {
	t.Helper()
	if err := r.BindConsumer(exchangeID, consumerID, paosReceiptURL); err != nil {
		t.Fatalf("BindConsumer(%q, %q) failed: %v", exchangeID, consumerID, err)
	}
}

func TestRegisterRequesterValidatesAddresses(t *testing.T) {
	r := newPaos(4)
	if err := r.RegisterRequester(impl.PaosRegistration{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty registration error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RegisterRequester(impl.PaosRegistration{RequesterID: "sp-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("registration without addresses error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RegisterRequester(impl.PaosRegistration{RequesterID: "sp-1", AssertionConsumerURL: paosAssertionURL}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("registration without receipt address error = %v, want ErrInvalidRequest", err)
	}
	mustRegister(t, r, paosRegistration())
	if err := r.RegisterRequester(paosRegistration()); err != nil {
		t.Fatalf("repeated identical registration failed: %v", err)
	}
	if stats := r.Stats(); stats.Requesters != 1 {
		t.Fatalf("stats = %+v, want one requester", stats)
	}
}

func TestRegisterRequesterRejectsChangedAddresses(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	changed := paosRegistration()
	changed.ReceiptConsumerURL = "https://sp.example/receipt-b"
	if err := r.RegisterRequester(changed); !errors.Is(err, impl.ErrRequesterExists) {
		t.Fatalf("changed registration error = %v, want ErrRequesterExists", err)
	}
	exchange := mustBeginExchange(t, r, "e1")
	if exchange.ReceiptConsumerURL != paosReceiptURL {
		t.Fatalf("exchange receipt address = %q, want the first registration", exchange.ReceiptConsumerURL)
	}
	movedHeader := paosHeader()
	movedHeader.ReceiptConsumerURL = changed.ReceiptConsumerURL
	if _, err := r.BeginExchange("e2", movedHeader); !errors.Is(err, impl.ErrAddressMismatch) {
		t.Fatalf("changed header error = %v, want ErrAddressMismatch", err)
	}
}

func TestBeginExchangeValidatesInput(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	if _, err := r.BeginExchange("", paosHeader()); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank exchange id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.BeginExchange("e1", impl.PaosHeader{AssertionConsumerURL: paosAssertionURL, ReceiptConsumerURL: paosReceiptURL}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing requester id error = %v, want ErrInvalidRequest", err)
	}
	unknown := paosHeader()
	unknown.RequesterID = "sp-unknown"
	if _, err := r.BeginExchange("e1", unknown); !errors.Is(err, impl.ErrRequesterNotFound) {
		t.Fatalf("unknown requester error = %v, want ErrRequesterNotFound", err)
	}
	mustBeginExchange(t, r, "e1")
	if _, err := r.BeginExchange("e1", paosHeader()); !errors.Is(err, impl.ErrExchangeExists) {
		t.Fatalf("duplicate exchange error = %v, want ErrExchangeExists", err)
	}
}

func TestBeginExchangeRequiresExactAddresses(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	badAssertion := paosHeader()
	badAssertion.AssertionConsumerURL = paosAssertionURL + "/"
	if _, err := r.BeginExchange("e1", badAssertion); !errors.Is(err, impl.ErrAddressMismatch) {
		t.Fatalf("tampered assertion address error = %v, want ErrAddressMismatch", err)
	}
	badReceipt := paosHeader()
	badReceipt.ReceiptConsumerURL = paosReceiptURL + "?x=1"
	if _, err := r.BeginExchange("e1", badReceipt); !errors.Is(err, impl.ErrAddressMismatch) {
		t.Fatalf("tampered receipt address error = %v, want ErrAddressMismatch", err)
	}
	if stats := r.Stats(); stats.Exchanges != 0 || stats.Active != 0 {
		t.Fatalf("stats after rejected exchanges = %+v, want no exchange", stats)
	}
	mustBeginExchange(t, r, "e1")
}

func TestExchangeStartsNegotiated(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	exchange := mustBeginExchange(t, r, "e1")
	if exchange.Stage != impl.StageNegotiated || exchange.ConsumerID != "" {
		t.Fatalf("new exchange = %+v, want the negotiated stage without a consumer", exchange)
	}
	if exchange.RequesterID != "sp-1" || exchange.AssertionConsumerURL != paosAssertionURL || exchange.ReceiptConsumerURL != paosReceiptURL {
		t.Fatalf("exchange identity = %+v", exchange)
	}
	info, ok := r.LookupExchange("e1")
	if !ok || info.Stage != impl.StageNegotiated {
		t.Fatalf("LookupExchange = %+v/%v, want the negotiated stage", info, ok)
	}
	stats := r.Stats()
	if stats.Exchanges != 1 || stats.Active != 1 || stats.Completed != 0 {
		t.Fatalf("stats = %+v, want one active exchange", stats)
	}
}

func TestExchangeBudgetCapsActiveExchanges(t *testing.T) {
	r := newPaos(1)
	mustRegister(t, r, paosRegistration())
	mustBeginExchange(t, r, "e1")
	if _, err := r.BeginExchange("e2", paosHeader()); !errors.Is(err, impl.ErrExchangeBudget) {
		t.Fatalf("second exchange error = %v, want ErrExchangeBudget", err)
	}
	mustBindConsumer(t, r, "e1", "c1")
	if err := r.Dispatch("e1"); err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if _, err := r.ConsumeReceipt("e1", "c1", []byte("receipt-bytes")); err != nil {
		t.Fatalf("ConsumeReceipt failed: %v", err)
	}
	mustBeginExchange(t, r, "e2")
	stats := r.Stats()
	if stats.Exchanges != 2 || stats.Active != 1 || stats.Completed != 1 {
		t.Fatalf("stats after freeing the budget = %+v", stats)
	}
}

func TestBindConsumerRequiresMatchingAddress(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	mustBeginExchange(t, r, "e1")
	if err := r.BindConsumer("missing", "c1", paosReceiptURL); !errors.Is(err, impl.ErrExchangeNotFound) {
		t.Fatalf("bind on unknown exchange error = %v, want ErrExchangeNotFound", err)
	}
	if err := r.BindConsumer("e1", "", paosReceiptURL); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank consumer error = %v, want ErrInvalidRequest", err)
	}
	if err := r.BindConsumer("e1", "c1", paosReceiptURL+"/other"); !errors.Is(err, impl.ErrAddressMismatch) {
		t.Fatalf("tampered bind address error = %v, want ErrAddressMismatch", err)
	}
	mustBindConsumer(t, r, "e1", "c1")
	info, ok := r.LookupExchange("e1")
	if !ok || info.Stage != impl.StageConsumerBound || info.ConsumerID != "c1" {
		t.Fatalf("exchange after bind = %+v/%v", info, ok)
	}
}

func TestSecondConsumerRejected(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	mustBeginExchange(t, r, "e1")
	mustBindConsumer(t, r, "e1", "c1")
	if err := r.BindConsumer("e1", "c2", paosReceiptURL); !errors.Is(err, impl.ErrConsumerExists) {
		t.Fatalf("second consumer error = %v, want ErrConsumerExists", err)
	}
	info, ok := r.LookupExchange("e1")
	if !ok || info.ConsumerID != "c1" {
		t.Fatalf("exchange after rejected second consumer = %+v/%v, want c1", info, ok)
	}
	if stats := r.Stats(); stats.Rejected != 1 || stats.Active != 1 {
		t.Fatalf("stats after second consumer = %+v", stats)
	}
}

func TestDispatchRequiresBoundConsumer(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	mustBeginExchange(t, r, "e1")
	if err := r.Dispatch("e1"); !errors.Is(err, impl.ErrExchangeStage) {
		t.Fatalf("dispatch before bind error = %v, want ErrExchangeStage", err)
	}
	mustBindConsumer(t, r, "e1", "c1")
	if err := r.Dispatch("e1"); err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if info, ok := r.LookupExchange("e1"); !ok || info.Stage != impl.StageSOAPSent {
		t.Fatalf("exchange after dispatch = %+v/%v", info, ok)
	}
	if err := r.Dispatch("e1"); !errors.Is(err, impl.ErrExchangeStage) {
		t.Fatalf("repeated dispatch error = %v, want ErrExchangeStage", err)
	}
}

func TestConsumeReceiptCompletesExchange(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	mustBeginExchange(t, r, "e1")
	mustBindConsumer(t, r, "e1", "c1")
	if err := r.Dispatch("e1"); err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	consumption, err := r.ConsumeReceipt("e1", "c1", []byte("receipt-bytes"))
	if err != nil {
		t.Fatalf("ConsumeReceipt failed: %v", err)
	}
	if consumption.ExchangeID != "e1" || consumption.ConsumerID != "c1" {
		t.Fatalf("consumption identity = %+v", consumption)
	}
	if consumption.ReceiptDigest == "" {
		t.Fatal("consumption has no receipt digest")
	}
	if !consumption.ConsumedAt.Equal(paosNow) {
		t.Fatalf("consumed at = %v, want %v", consumption.ConsumedAt, paosNow)
	}
	info, ok := r.LookupExchange("e1")
	if !ok || info.Stage != impl.StageCompleted {
		t.Fatalf("exchange after consumption = %+v/%v, want completed", info, ok)
	}
	stats := r.Stats()
	if stats.Active != 0 || stats.Completed != 1 {
		t.Fatalf("stats after consumption = %+v", stats)
	}
}

func TestConsumeReceiptRequiresBoundConsumer(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	mustBeginExchange(t, r, "e1")
	mustBindConsumer(t, r, "e1", "c1")
	if err := r.Dispatch("e1"); err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if _, err := r.ConsumeReceipt("e1", "c2", []byte("receipt-bytes")); !errors.Is(err, impl.ErrConsumerNotFound) {
		t.Fatalf("wrong consumer error = %v, want ErrConsumerNotFound", err)
	}
	if info, ok := r.LookupExchange("e1"); !ok || info.Stage != impl.StageSOAPSent {
		t.Fatalf("exchange after rejected consumption = %+v/%v, want soap-sent", info, ok)
	}
	if _, err := r.ConsumeReceipt("e1", "c1", []byte("receipt-bytes")); err != nil {
		t.Fatalf("ConsumeReceipt by the bound consumer failed: %v", err)
	}
}

func TestStatsTracksRejections(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	bad := paosHeader()
	bad.ReceiptConsumerURL = paosReceiptURL + "/x"
	if _, err := r.BeginExchange("e0", bad); !errors.Is(err, impl.ErrAddressMismatch) {
		t.Fatalf("address mismatch error = %v, want ErrAddressMismatch", err)
	}
	mustBeginExchange(t, r, "e1")
	mustBeginExchange(t, r, "e2")
	mustBindConsumer(t, r, "e1", "c1")
	if err := r.BindConsumer("e1", "c2", paosReceiptURL); !errors.Is(err, impl.ErrConsumerExists) {
		t.Fatalf("second consumer error = %v, want ErrConsumerExists", err)
	}
	if err := r.Dispatch("e2"); !errors.Is(err, impl.ErrExchangeStage) {
		t.Fatalf("early dispatch error = %v, want ErrExchangeStage", err)
	}
	want := impl.PaosStats{Requesters: 1, Exchanges: 2, Active: 2, Completed: 0, Rejected: 3}
	if stats := r.Stats(); stats != want {
		t.Fatalf("stats = %+v, want %+v", stats, want)
	}
}

func TestSnapshotRestorePreservesExchanges(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	mustBeginExchange(t, r, "e1")
	mustBindConsumer(t, r, "e1", "c1")
	if err := r.Dispatch("e1"); err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if _, err := r.ConsumeReceipt("e1", "c1", []byte("receipt-bytes")); err != nil {
		t.Fatalf("ConsumeReceipt failed: %v", err)
	}
	mustBeginExchange(t, r, "e2")
	mustBindConsumer(t, r, "e2", "c2")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPaos(4)
	restored.SetNow(paosNow.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	if restored.Stats() != r.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), r.Stats())
	}
	first, ok := restored.LookupExchange("e1")
	if !ok || first.Stage != impl.StageCompleted || first.ConsumerID != "c1" {
		t.Fatalf("restored completed exchange = %+v/%v", first, ok)
	}
	second, ok := restored.LookupExchange("e2")
	if !ok || second.Stage != impl.StageConsumerBound || second.ConsumerID != "c2" {
		t.Fatalf("restored bound exchange = %+v/%v", second, ok)
	}
	if err := restored.Dispatch("e1"); !errors.Is(err, impl.ErrExchangeStage) {
		t.Fatalf("dispatch on a completed exchange error = %v, want ErrExchangeStage", err)
	}
	if err := restored.Dispatch("e2"); err != nil {
		t.Fatalf("Dispatch after restore failed: %v", err)
	}
	if _, err := restored.ConsumeReceipt("e2", "c2", []byte("receipt-bytes-2")); err != nil {
		t.Fatalf("ConsumeReceipt after restore failed: %v", err)
	}
	stats := restored.Stats()
	if stats.Completed != 2 || stats.Active != 0 {
		t.Fatalf("stats after completing the restored exchange = %+v", stats)
	}
}

func TestRestoreRejectsMalformedKeepsState(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	mustBeginExchange(t, r, "e1")
	if err := r.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if info, ok := r.LookupExchange("e1"); !ok || info.Stage != impl.StageNegotiated {
		t.Fatalf("exchange after rejected restore = %+v/%v", info, ok)
	}
	mustBindConsumer(t, r, "e1", "c1")
}

func TestConcurrentBindConsumerSingleWinner(t *testing.T) {
	r := newPaos(4)
	mustRegister(t, r, paosRegistration())
	mustBeginExchange(t, r, "e1")

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- r.BindConsumer("e1", fmt.Sprintf("c%d", i), paosReceiptURL)
		}(i)
	}
	wg.Wait()
	close(errs)
	bound := 0
	conflicted := 0
	for err := range errs {
		switch {
		case err == nil:
			bound++
		case errors.Is(err, impl.ErrConsumerExists):
			conflicted++
		default:
			t.Fatalf("unexpected bind error = %v", err)
		}
	}
	if bound != 1 || conflicted != workers-1 {
		t.Fatalf("concurrent bind results: %d bound, %d conflicted", bound, conflicted)
	}
	info, ok := r.LookupExchange("e1")
	if !ok || info.ConsumerID == "" || info.Stage != impl.StageConsumerBound {
		t.Fatalf("exchange after concurrent bind = %+v/%v", info, ok)
	}
	if stats := r.Stats(); stats.Rejected != workers-1 {
		t.Fatalf("stats after concurrent bind = %+v, want %d rejections", stats, workers-1)
	}
}

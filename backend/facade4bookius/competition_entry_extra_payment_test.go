package facade4bookius

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/bookius/backend/models4bookius"
	bookiusdto "github.com/sneat-co/sneat-ext-contracts/bookius/dto4bookius"
)

var errRefund = errors.New("refund timeout")

// refundLedger is a payment provider: a repeated attempt is one refund, and an
// attempt may not be reused for another payment.
type refundLedger struct {
	t *testing.T
	competitionEntryTestPayments
	failing  map[string]bool   // Payments whose refunds fail.
	attempts map[string]string // Payment refunded by each attempt.
	calls    []string
	onRefund func()
}

func (l *refundLedger) RefundCompetitionEntry(_ context.Context, attemptID, ref string) error {
	l.calls = append(l.calls, attemptID+" "+ref)
	if l.onRefund != nil {
		l.onRefund()
	}
	if l.failing[ref] {
		return fmt.Errorf("%s: %w", ref, errRefund)
	}
	if paid, ok := l.attempts[attemptID]; ok && paid != ref {
		l.t.Errorf("attempt %s was for %s, now for %s", attemptID, paid, ref)
	}
	for attempt, paid := range l.attempts {
		if paid == ref && attempt != attemptID {
			l.t.Errorf("%s refunded twice: by %s and %s", ref, attempt, attemptID)
		}
	}
	l.attempts[attemptID] = ref
	return nil
}

// extraWorld is a competition world whose entry was paid for with pi_1, unless
// it is unpaid.
type extraWorld struct {
	*competitionWorld
	t      *testing.T
	ledger *refundLedger
	paid   bookiusdto.SettlementNotification
}

func unpaidWorld(t *testing.T) *extraWorld {
	t.Helper()
	w := &extraWorld{competitionWorld: newCompetitionWorld(t, 2500, false), t: t}
	w.ledger = &refundLedger{t: t, failing: map[string]bool{}, attempts: map[string]string{}}
	w.paid = w.competitionWorld.paid(t)
	w.competitionEntry.Payments = w.ledger
	return w
}

func paidWorld(t *testing.T) *extraWorld {
	t.Helper()
	w := unpaidWorld(t)
	w.settle(w.paid, nil)
	return w
}

// extra is the news of another payment, for a stale checkout.
func (w *extraWorld) extra(ref string) bookiusdto.SettlementNotification {
	note := w.paid
	note.SettlementID, note.SettlementReference, note.RefundReference = bookiusdto.SettlementID("paid:"+ref), "cs_"+ref, ref
	return note
}

func (w *extraWorld) settle(note bookiusdto.SettlementNotification, want error) bookiusdto.CompetitionEntryReservation {
	w.t.Helper()
	r, err := w.RecordCompetitionEntrySettlement(ctx, note)
	if !errors.Is(err, want) {
		w.t.Fatalf("settlement %s: error = %v, want %v", note.SettlementID, err, want)
	}
	return r
}

func (w *extraWorld) retry(want error) {
	w.t.Helper()
	if err := w.RetryCompetitionEntryActions(ctx, w.entry.ID); !errors.Is(err, want) {
		w.t.Fatalf("retry: error = %v, want %v", err, want)
	}
}

func (w *extraWorld) cancel(want error) {
	w.t.Helper()
	if err := ran(w.CancelCompetitionEntryReservation(ctx, cancelCommand(w.entry.ID))); !errors.Is(err, want) {
		w.t.Fatalf("cancel: error = %v, want %v", err, want)
	}
}

func (w *extraWorld) change(apply func(*models4bookius.CompetitionEntryReservationDbo)) {
	w.t.Helper()
	changeReservation(w.t, w.Facade, w.entry.ID, apply)
}

// refunded checks which attempts have refunded which payments.
func (w *extraWorld) refunded(want map[string]string) {
	w.t.Helper()
	if !reflect.DeepEqual(w.ledger.attempts, want) {
		w.t.Fatalf("refunded %v, want %v", w.ledger.attempts, want)
	}
}

// state checks the reservation, payment and refund delivery states.
func (w *extraWorld) state(want string) {
	w.t.Helper()
	r := w.stored(w.t).Reservation
	if got := fmt.Sprintf("%s %s %s", r.State, r.PaymentState, r.RefundDelivery); got != want {
		w.t.Fatalf("state = %q, want %q", got, want)
	}
}

const (
	confirmedPaid = "confirmed paid none"
	extra2        = "settlement:paid:pi_2"
	extra3        = "settlement:paid:pi_3"
	cancel1       = "cancel:cancel-1"
)

func TestExtraPaymentThenCancellationRefundsBoth(t *testing.T) {
	w := paidWorld(t)
	w.settle(w.extra("pi_2"), nil)
	w.state(confirmedPaid)
	if got := w.stored(t).RefundReference; got != "pi_1" {
		t.Fatalf("the entry's payment became %q", got)
	}
	// The provider reports the refund of the extra payment, without saying so.
	w.settle(refundNote(w.paid, "re_2", 2500, w.now), nil)
	w.state(confirmedPaid)

	w.cancel(nil)
	w.refunded(map[string]string{extra2: "pi_2", cancel1: "pi_1"})
	w.state("cancelled refunded delivered")
}

func TestExtraPaymentRefundFailsThenCancellation(t *testing.T) {
	w := paidWorld(t)
	w.ledger.failing["pi_2"] = true
	w.settle(w.extra("pi_2"), errRefund)
	w.state(confirmedPaid)
	w.ledger.failing["pi_1"] = true
	w.cancel(errRefund)
	w.state("cancelled refund_pending failed")

	delete(w.ledger.failing, "pi_1")
	w.retry(errRefund) // For pi_2: it does not keep pi_1 from being refunded.
	w.refunded(map[string]string{cancel1: "pi_1"})
	w.state("cancelled refunded delivered")
	if got := w.stored(t).RefundLastError; got != "pi_2: refund timeout" {
		t.Fatalf("last error = %q", got)
	}

	clear(w.ledger.failing)
	w.retry(nil)
	w.refunded(map[string]string{cancel1: "pi_1", extra2: "pi_2"})
	if d := w.stored(t); d.RefundLastError != "" || !d.SettlementReceipts["paid:pi_2"].Completed {
		t.Fatalf("reservation = %+v", d)
	}
}

func TestTwoFailedExtraRefundsAreBothRetried(t *testing.T) {
	for name, world := range map[string]func(*testing.T) *extraWorld{"paid entry": paidWorld, "unpaid entry": unpaidWorld} {
		t.Run(name, func(t *testing.T) {
			states := [3]string{confirmedPaid, confirmedPaid, confirmedPaid}
			w := world(t)
			if name == "unpaid entry" {
				states = [3]string{"checkout-ready refund_pending failed", "checkout-ready refund_pending failed", "checkout-ready refunded delivered"}
			}
			w.ledger.failing["pi_2"], w.ledger.failing["pi_3"] = true, true
			w.settle(w.extra("pi_2"), errRefund)
			w.settle(w.extra("pi_3"), errRefund)
			w.state(states[0])

			w.ledger.calls = nil
			err := w.RetryCompetitionEntryActions(ctx, w.entry.ID)
			if err == nil || !strings.Contains(err.Error(), "pi_2: refund timeout") || !strings.Contains(err.Error(), "pi_3: refund timeout") {
				t.Fatalf("error = %v, want both failures", err)
			}
			if want := []string{extra2 + " pi_2", extra3 + " pi_3"}; !reflect.DeepEqual(w.ledger.calls, want) {
				t.Fatalf("attempted %v, want %v", w.ledger.calls, want)
			}

			delete(w.ledger.failing, "pi_3")
			w.retry(errRefund)
			w.refunded(map[string]string{extra3: "pi_3"})
			w.state(states[1])
			clear(w.ledger.failing)
			w.retry(nil)
			w.refunded(map[string]string{extra2: "pi_2", extra3: "pi_3"})
			w.state(states[2])

			calls := len(w.ledger.calls)
			w.retry(nil)
			if len(w.ledger.calls) != calls {
				t.Fatalf("refunded again: %v", w.ledger.calls[calls:])
			}
		})
	}
}

func TestRepeatedNewsOfAnExtraPayment(t *testing.T) {
	w := paidWorld(t)
	note := w.extra("pi_2")
	want := w.settle(note, nil)
	again := note
	again.SettlementID = "completed:pi_2" // The same payment, by another event.
	for _, repeated := range []bookiusdto.SettlementNotification{note, again, again} {
		if got := w.settle(repeated, nil); got.PaymentState != want.PaymentState || got.RefundDelivery != want.RefundDelivery || got.State != want.State {
			t.Fatalf("%s: %+v, want %+v", repeated.SettlementID, got, want)
		}
	}
	// So is the payment that confirmed the entry, whatever checkout is named.
	own := w.paid
	own.SettlementID, own.SettlementReference = "completed:pi_1", "ch_1"
	w.settle(own, nil)
	if want := []string{extra2 + " pi_2"}; !reflect.DeepEqual(w.ledger.calls, want) {
		t.Fatalf("refund calls = %v, want %v", w.ledger.calls, want)
	}
}

// The provider refunded the money, but the outcome could not be stored.
func TestCrashAfterAnExtraRefund(t *testing.T) {
	for name, repeat := range map[string]func(*extraWorld){
		"notification delivered again": func(w *extraWorld) { w.settle(w.extra("pi_2"), nil) },
		"retried":                      func(w *extraWorld) { w.retry(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			w := paidWorld(t)
			clean := w.db
			w.ledger.onRefund = func() {
				w.db = stepDB{DB: clean, before: func(string) error { return errInjected }}
			}
			w.settle(w.extra("pi_2"), errInjected)
			w.db, w.ledger.onRefund = clean, nil
			w.refunded(map[string]string{extra2: "pi_2"})
			if w.stored(t).SettlementReceipts["paid:pi_2"].Completed {
				t.Fatal("the outcome was stored")
			}
			repeat(w)
			if want := []string{extra2 + " pi_2", extra2 + " pi_2"}; !reflect.DeepEqual(w.ledger.calls, want) {
				t.Fatalf("calls = %v, want the same attempt twice", w.ledger.calls)
			}
			if !w.stored(t).SettlementReceipts["paid:pi_2"].Completed {
				t.Fatal("the refund is still outstanding")
			}
			w.state(confirmedPaid)
		})
	}
}

// Of two simultaneous requests the one that fails last must not undo success.
func TestConcurrentExtraRefunds(t *testing.T) {
	w := unpaidWorld(t)
	w.ledger.failing["pi_2"] = true
	w.ledger.onRefund = func() {
		w.ledger.onRefund = nil
		clear(w.ledger.failing)
		w.retry(nil)
		w.ledger.failing["pi_2"] = true
	}
	w.settle(w.extra("pi_2"), errRefund)
	w.state("checkout-ready refunded delivered")
	w.retry(nil)
}

// An extra payment before the right one leaves the entry payable, and the entry
// then refunds its own payment only when cancelled.
func TestPaymentAfterAnExtraOne(t *testing.T) {
	w := unpaidWorld(t)
	w.ledger.failing["pi_2"] = true
	w.settle(w.extra("pi_2"), errRefund)
	w.settle(w.paid, nil)
	w.state(confirmedPaid)
	clear(w.ledger.failing)
	w.retry(nil)
	w.refunded(map[string]string{extra2: "pi_2"})
	w.state(confirmedPaid)
	w.cancel(nil)
	w.refunded(map[string]string{extra2: "pi_2", cancel1: "pi_1"})
}

func TestExtraPaymentForAFreeEntry(t *testing.T) {
	w := &extraWorld{competitionWorld: newCompetitionWorld(t, 0, false), t: t}
	w.ledger = &refundLedger{t: t, failing: map[string]bool{}, attempts: map[string]string{}}
	w.competitionEntry.Payments = w.ledger
	w.paid = w.competitionWorld.paid(t)
	w.settle(w.extra("pi_2"), nil)
	w.refunded(map[string]string{extra2: "pi_2"})
	w.state("confirmed free none")
}

// legacy rewrites the reservation as it was stored before receipts had their own
// refund reference: the latest extra payment took over the reservation's.
func (w *extraWorld) legacy(delivery bookiusdto.CompetitionEntryDeliveryState, refs ...string) {
	w.t.Helper()
	w.change(func(d *models4bookius.CompetitionEntryReservationDbo) {
		d.Reservation.PaymentState, d.Reservation.RefundDelivery = bookiusdto.CompetitionEntryPaymentRefundPending, delivery
		if delivery == bookiusdto.CompetitionEntryDeliveryDelivered {
			d.Reservation.PaymentState = bookiusdto.CompetitionEntryPaymentRefunded
		}
		if d.SettlementReceipts == nil {
			d.SettlementReceipts = map[string]models4bookius.CompetitionEntrySettlementReceiptDbo{}
		}
		for _, ref := range refs {
			note := w.extra(ref)
			d.RefundReference = ref
			d.SettlementReceipts[string(note.SettlementID)] = models4bookius.CompetitionEntrySettlementReceiptDbo{Fingerprint: competitionEntrySettlementFingerprint(note)}
		}
	})
}

func TestStoredExtraRefundsWithoutTheirReferenceAreFinished(t *testing.T) {
	const pending, failed = bookiusdto.CompetitionEntryDeliveryPending, bookiusdto.CompetitionEntryDeliveryFailed
	worlds := map[string]func(*testing.T) *extraWorld{"confirmed": paidWorld, "checkout-ready": unpaidWorld}
	finish := map[string]func(*extraWorld){
		"retry":        func(w *extraWorld) { w.retry(nil) },
		"notification": func(w *extraWorld) { w.settle(w.extra("pi_2"), nil) },
	}
	for state, world := range worlds {
		for how, run := range finish {
			for _, delivery := range []bookiusdto.CompetitionEntryDeliveryState{pending, failed} {
				t.Run(fmt.Sprint(state, " ", delivery, " ", how), func(t *testing.T) {
					w := world(t)
					w.legacy(delivery, "pi_2")
					w.ledger.failing["pi_2"] = true
					w.retry(errRefund)
					w.state(state + " refund_pending failed")
					clear(w.ledger.failing)
					run(w)
					w.refunded(map[string]string{extra2: "pi_2"})
					w.state(state + " refunded delivered")

					// A later extra payment is refunded like any other.
					w.settle(w.extra("pi_3"), nil)
					w.refunded(map[string]string{extra2: "pi_2", extra3: "pi_3"})
					w.state(state + " refunded delivered")
				})
			}
		}
	}
}

// Of two stored extra refunds only the later reference is known, but not whose it
// is. The notifications tell; until then the refunds are reported, not guessed.
func TestTwoStoredExtraRefundsWithoutTheirReferences(t *testing.T) {
	for _, order := range [][2]string{{"pi_2", "pi_3"}, {"pi_3", "pi_2"}} {
		t.Run(order[0]+" first", func(t *testing.T) {
			w := paidWorld(t)
			w.legacy(bookiusdto.CompetitionEntryDeliveryFailed, "pi_2", "pi_3")
			err := w.RetryCompetitionEntryActions(ctx, w.entry.ID)
			if err == nil || strings.Count(err.Error(), msgCompetitionEntryRefundUnknown) != 2 || len(w.ledger.calls) != 0 {
				t.Fatalf("error = %v after %v, want two unknown references", err, w.ledger.calls)
			}
			for _, ref := range order {
				w.state("confirmed refund_pending failed")
				w.settle(w.extra(ref), nil)
			}
			w.refunded(map[string]string{extra2: "pi_2", extra3: "pi_3"})
			w.state("confirmed refunded delivered")
			w.retry(nil)
		})
	}
	t.Run("one told, one retried", func(t *testing.T) {
		w := paidWorld(t)
		w.legacy(bookiusdto.CompetitionEntryDeliveryFailed, "pi_2", "pi_3")
		w.settle(w.extra("pi_2"), nil)
		w.retry(nil) // The one left is the one the reservation refers to.
		w.refunded(map[string]string{extra2: "pi_2", extra3: "pi_3"})
	})
}

// A stored receipt may be incomplete although the reservation's refund has been
// delivered. That payment is not refunded again; another one is.
func TestStoredDeliveredRefundIsNotRepeated(t *testing.T) {
	w := paidWorld(t)
	w.legacy(bookiusdto.CompetitionEntryDeliveryDelivered, "pi_2", "pi_3")
	w.retry(nil)
	w.settle(w.extra("pi_4"), nil)
	w.retry(nil)
	w.settle(w.extra("pi_3"), nil)
	w.refunded(map[string]string{"settlement:paid:pi_4": "pi_4"})
	w.settle(w.extra("pi_2"), nil)
	w.refunded(map[string]string{"settlement:paid:pi_4": "pi_4", extra2: "pi_2"})
	w.state("confirmed refunded delivered")
	w.retry(nil)
}

// The right payment takes the reservation's reference over from a stored extra
// one, whose refund continues from its receipt.
func TestPaymentAfterStoredExtraOnes(t *testing.T) {
	t.Run("one", func(t *testing.T) {
		w := unpaidWorld(t)
		w.legacy(bookiusdto.CompetitionEntryDeliveryFailed, "pi_2")
		w.settle(w.paid, nil)
		w.state(confirmedPaid)
		w.retry(nil)
		w.refunded(map[string]string{extra2: "pi_2"})
		w.cancel(nil)
		w.refunded(map[string]string{extra2: "pi_2", cancel1: "pi_1"})
	})
	t.Run("two", func(t *testing.T) {
		w := unpaidWorld(t)
		w.legacy(bookiusdto.CompetitionEntryDeliveryFailed, "pi_2", "pi_3")
		w.settle(w.paid, nil)
		w.retry(nil)
		w.cancel(nil)
		w.refunded(map[string]string{cancel1: "pi_1"})
		w.settle(w.extra("pi_2"), nil)
		w.settle(w.extra("pi_3"), nil)
		w.refunded(map[string]string{cancel1: "pi_1", extra2: "pi_2", extra3: "pi_3"})
		w.state("cancelled refunded delivered")
	})
}

// Stored: an extra payment, then the right one, whose reference replaced it. A
// cancellation refunds the right one, and news of the extra one refunds that.
func TestStoredExtraPaymentThatLostItsReference(t *testing.T) {
	w := paidWorld(t)
	w.legacy(bookiusdto.CompetitionEntryDeliveryFailed, "pi_2")
	w.change(func(d *models4bookius.CompetitionEntryReservationDbo) {
		d.Reservation.PaymentState, d.RefundReference = bookiusdto.CompetitionEntryPaymentPaid, "pi_1"
	})
	w.retry(nil)
	w.refunded(map[string]string{})
	w.ledger.failing["pi_1"] = true
	w.cancel(errRefund)
	clear(w.ledger.failing)
	w.retry(nil)
	w.refunded(map[string]string{cancel1: "pi_1"})
	w.settle(w.extra("pi_2"), nil)
	w.refunded(map[string]string{cancel1: "pi_1", extra2: "pi_2"})
	w.state("cancelled refunded delivered")
}

// Refunds requested by a stored cancellation continue under their attempt ID.
func TestStoredCancellationRefundIsFinished(t *testing.T) {
	w := paidWorld(t)
	w.ledger.failing["pi_1"] = true
	w.cancel(errRefund)
	clear(w.ledger.failing)
	w.now = w.now.Add(time.Hour)
	w.settle(w.extra("pi_2"), nil)
	w.state("cancelled refund_pending failed") // Still about pi_1.
	w.retry(nil)
	w.refunded(map[string]string{extra2: "pi_2", cancel1: "pi_1"})
	w.state("cancelled refunded delivered")
}

// A failing confirmation does not hold up refunds.
func TestRetryAttemptsEveryAction(t *testing.T) {
	w := unpaidWorld(t)
	w.sink.err = errors.New("sink timeout")
	w.settle(w.paid, w.sink.err)
	w.ledger.failing["pi_2"] = true
	w.settle(w.extra("pi_2"), errRefund)
	w.retry(w.sink.err)
	w.retry(errRefund)
	clear(w.ledger.failing)
	w.retry(w.sink.err)
	w.refunded(map[string]string{extra2: "pi_2"})
	w.sink.err = nil
	w.retry(nil)
}

package facade4bookius

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	bookiusdto "github.com/sneat-co/sneat-ext-contracts/bookius/dto4bookius"
)

type resolverFunc func() (CompetitionEntryAdmission, error)

func (f resolverFunc) ResolveCompetitionEntryAdmission(context.Context, bookiusdto.CompetitionEntryReservationRequest) (CompetitionEntryAdmission, error) {
	return f()
}

type cancellationFunc func() (bookiusdto.CompetitionEntryCancellationValidation, error)

func (f cancellationFunc) ValidateCompetitionEntryCancellation(context.Context, bookiusdto.CompetitionEntryReservation, bookiusdto.CancelCompetitionEntryReservationRequest) (bookiusdto.CompetitionEntryCancellationValidation, error) {
	return f()
}

func TestAdmissionIsRequired(t *testing.T) {
	errResolver := errors.New("resolver down")
	admission := func(change func(*CompetitionEntryAdmission)) CompetitionEntryAdmissionResolver {
		return resolverFunc(func() (CompetitionEntryAdmission, error) {
			a := competitionEntryAdmission(2500, false)
			change(&a)
			return a, nil
		})
	}
	for name, tt := range map[string]struct {
		resolver CompetitionEntryAdmissionResolver
		want     error
	}{
		"not configured":    {nil, ErrCompetitionEntryUnavailable},
		"resolver fails":    {resolverFunc(func() (CompetitionEntryAdmission, error) { return CompetitionEntryAdmission{}, errResolver }), errResolver},
		"no payer":          {admission(func(a *CompetitionEntryAdmission) { a.PayerReference = " " }), ErrCompetitionEntryUnavailable},
		"no capacity":       {admission(func(a *CompetitionEntryAdmission) { a.Capacity = 0 }), ErrCompetitionEntryUnavailable},
		"negative price":    {admission(func(a *CompetitionEntryAdmission) { a.Offer.AmountMinor = -1 }), ErrCompetitionEntryUnavailable},
		"no currency":       {admission(func(a *CompetitionEntryAdmission) { a.Offer.Currency = "" }), ErrCompetitionEntryUnavailable},
		"no offer":          {admission(func(a *CompetitionEntryAdmission) { a.Offer.OfferReference = "" }), ErrCompetitionEntryUnavailable},
		"no offer version":  {admission(func(a *CompetitionEntryAdmission) { a.Offer.OfferVersion = 0 }), ErrCompetitionEntryUnavailable},
		"no offer checksum": {admission(func(a *CompetitionEntryAdmission) { a.Offer.OfferChecksum = "md5:1" }), ErrCompetitionEntryUnavailable},
		"closed":            {admission(func(a *CompetitionEntryAdmission) { a.RegistrationLocked = true }), ErrCompetitionEntryLocked},
		"open":              {admission(func(*CompetitionEntryAdmission) {}), nil},
	} {
		now := competitionNow
		f := newBookingTestFacade(&now)
		f.SetCompetitionEntryOptions(CompetitionEntryOptions{AdmissionResolver: tt.resolver})
		r, err := f.ReserveCompetitionEntry(ctx, competitionEntryRequest("entry-1"))
		if !errors.Is(err, tt.want) || (r.ID == "") != (tt.want != nil) {
			t.Errorf("%s: %+v, %v; want %v", name, r, err, tt.want)
		}
	}
}

// Every refused command leaves the reservation as it was.
func TestCompetitionEntryCommandsRefused(t *testing.T) {
	errValidator := errors.New("validator down")
	approve := func(w *competitionWorld) error {
		return ran(w.ApproveCompetitionEntryReservation(ctx, bookiusdto.ApproveCompetitionEntryReservationRequest{CommandID: "approve-1", ReservationID: w.entry.ID}))
	}
	promote := func(w *competitionWorld) error {
		return ran(w.PromoteCompetitionEntryWaitlist(ctx, bookiusdto.PromoteCompetitionEntryWaitlistRequest{CommandID: "promote-1", ReservationID: w.entry.ID}))
	}
	checkout := func(w *competitionWorld) error { return ran(w.BeginCompetitionEntryCheckout(ctx, w.entry.ID)) }
	expire := func(w *competitionWorld) error {
		return ran(w.ExpireCompetitionEntryReservation(ctx, bookiusdto.ExpireCompetitionEntryReservationRequest{CommandID: "expire-1", ReservationID: w.entry.ID}))
	}
	cancel := func(w *competitionWorld) error {
		return ran(w.CancelCompetitionEntryReservation(ctx, cancelCommand(w.entry.ID)))
	}
	validator := func(v bookiusdto.CompetitionEntryCancellationValidation, err error) func(*competitionWorld) error {
		return func(w *competitionWorld) error {
			w.competitionEntry.CancellationValidator = cancellationFunc(func() (bookiusdto.CompetitionEntryCancellationValidation, error) { return v, err })
			return cancel(w)
		}
	}
	for name, tt := range map[string]struct {
		run  func(*competitionWorld) error
		want error
	}{
		"reserve without a request": {func(w *competitionWorld) error {
			return ran(w.ReserveCompetitionEntry(ctx, bookiusdto.CompetitionEntryReservationRequest{}))
		}, bookiusdto.ErrInvalidCompetitionEntry},
		"approve without a command": {func(w *competitionWorld) error {
			return ran(w.ApproveCompetitionEntryReservation(ctx, bookiusdto.ApproveCompetitionEntryReservationRequest{}))
		}, bookiusdto.ErrInvalidCompetitionEntry},
		"promote without a command": {func(w *competitionWorld) error {
			return ran(w.PromoteCompetitionEntryWaitlist(ctx, bookiusdto.PromoteCompetitionEntryWaitlistRequest{}))
		}, bookiusdto.ErrInvalidCompetitionEntry},
		"expire without a command": {func(w *competitionWorld) error {
			return ran(w.ExpireCompetitionEntryReservation(ctx, bookiusdto.ExpireCompetitionEntryReservationRequest{}))
		}, bookiusdto.ErrInvalidCompetitionEntry},
		"cancel without a command": {func(w *competitionWorld) error {
			return ran(w.CancelCompetitionEntryReservation(ctx, bookiusdto.CancelCompetitionEntryReservationRequest{}))
		}, bookiusdto.ErrInvalidCompetitionEntry},
		"settlement without a payment": {func(w *competitionWorld) error {
			return ran(w.RecordCompetitionEntrySettlement(ctx, bookiusdto.SettlementNotification{}))
		}, bookiusdto.ErrInvalidCompetitionEntry},
		"approve what is held":               {approve, ErrCompetitionEntryConflict},
		"promote what is held":               {promote, ErrCompetitionEntryConflict},
		"expire before its time":             {expire, ErrCompetitionEntryConflict},
		"checkout after its time":            {func(w *competitionWorld) error { w.now = w.now.Add(15 * time.Minute); return checkout(w) }, ErrCompetitionEntryConflict},
		"cancel without a validator":         {func(w *competitionWorld) error { w.competitionEntry.CancellationValidator = nil; return cancel(w) }, ErrCompetitionEntryUnavailable},
		"cancel while the validator is down": {validator(bookiusdto.CompetitionEntryCancellationValidation{}, errValidator), errValidator},
		"cancel without authorisation":       {validator(bookiusdto.CompetitionEntryCancellationValidation{}, nil), bookiusdto.ErrInvalidCompetitionEntry},
		"unknown reservation": {func(w *competitionWorld) error {
			for _, err := range []error{ran(w.GetCompetitionEntryReservation(ctx, "missing")), ran(w.BeginCompetitionEntryCheckout(ctx, "missing")), w.RetryCompetitionEntryActions(ctx, "missing")} {
				if !errors.Is(err, ErrCompetitionEntryNotFound) {
					return err
				}
			}
			return ran(w.CancelCompetitionEntryReservation(ctx, cancelCommand("missing")))
		}, ErrCompetitionEntryNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newCompetitionWorld(t, 2500, false)
			before := *w.stored(t)
			if err := tt.run(w); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if after := *w.stored(t); !reflect.DeepEqual(after, before) {
				t.Fatalf("reservation changed:\n got %+v\nwant %+v", after, before)
			}
		})
	}
}

func TestApprovalAndPromotion(t *testing.T) {
	w := newCompetitionWorld(t, 2500, true)
	second := must[bookiusdto.CompetitionEntryReservation](t)(w.ReserveCompetitionEntry(ctx, competitionEntryRequest("entry-2")))
	if w.entry.State != bookiusdto.ReservationRequested || second.State != bookiusdto.ReservationRequested {
		t.Fatalf("states = %s, %s", w.entry.State, second.State)
	}
	approve := func(id bookiusdto.CompetitionEntryReservationID) (bookiusdto.CompetitionEntryReservation, error) {
		return w.ApproveCompetitionEntryReservation(ctx, bookiusdto.ApproveCompetitionEntryReservationRequest{CommandID: "approve-" + string(id), ReservationID: id})
	}
	held := must[bookiusdto.CompetitionEntryReservation](t)(approve(w.entry.ID))
	if held.State != bookiusdto.ReservationHeld || !held.ExpiresAt.Equal(w.now.Add(15*time.Minute)) || held.BookingRevision != 2 {
		t.Fatalf("approved = %+v", held)
	}
	w.now = w.now.Add(time.Minute)
	if again := must[bookiusdto.CompetitionEntryReservation](t)(approve(w.entry.ID)); !reflect.DeepEqual(again, held) {
		t.Fatalf("repeated approval = %+v, want %+v", again, held)
	}
	if err := ran(approve(second.ID)); !errors.Is(err, ErrCompetitionEntryConflict) {
		t.Fatalf("approval beyond capacity: %v", err)
	}

	w, promote := waitlistedWorld(t)
	promoted := must[bookiusdto.CompetitionEntryReservation](t)(w.PromoteCompetitionEntryWaitlist(ctx, promote))
	if promoted.State != bookiusdto.ReservationHeld || promoted.EntryReference != "entry-2" {
		t.Fatalf("promoted = %+v", promoted)
	}
}

// Checkout is idempotent: the provider is asked once.
func TestCheckoutIsReopenedNotRepeated(t *testing.T) {
	w := newCompetitionWorld(t, 2500, false)
	w.competitionEntry.Payments = nil
	if err := ran(w.BeginCompetitionEntryCheckout(ctx, w.entry.ID)); !errors.Is(err, ErrCompetitionEntryUnavailable) {
		t.Fatalf("without payments: %v", err)
	}
	w.competitionEntry.Payments = w.payments
	first := must[bookiusdto.CheckoutProjection](t)(w.BeginCompetitionEntryCheckout(ctx, w.entry.ID))
	if first.CheckoutURL != "https://checkout.test/checkout_reservation-1" || first.State != bookiusdto.ReservationCheckout {
		t.Fatalf("checkout = %+v", first)
	}
	if again := must[bookiusdto.CheckoutProjection](t)(w.BeginCompetitionEntryCheckout(ctx, w.entry.ID)); !reflect.DeepEqual(again, first) || len(w.payments.opened) != 1 {
		t.Fatalf("again = %+v after %d checkouts, want %+v", again, len(w.payments.opened), first)
	}
}

// A provider answer for a superseded checkout changes nothing.
func TestCheckoutRaces(t *testing.T) {
	for name, openErr := range map[string]error{"opened": nil, "failed": errors.New("provider down")} {
		w := newCompetitionWorld(t, 2500, false)
		w.payments.openErr = openErr
		interleave(t, w.Facade, "Begin", 2, func() {
			changeReservation(t, w.Facade, w.entry.ID, func(d *models4bookius.CompetitionEntryReservationDbo) {
				d.ChargeReference, d.CheckoutAttemptID = "cs_other", "attempt-other"
			})
		})
		want := openErr
		if want == nil {
			want = ErrCompetitionEntryConflict
		}
		if err := ran(w.BeginCompetitionEntryCheckout(ctx, w.entry.ID)); !errors.Is(err, want) {
			t.Fatalf("%s: error = %v, want %v", name, err, want)
		}
		if d := w.stored(t); d.ChargeReference != "cs_other" || d.CheckoutLastError != "" {
			t.Fatalf("%s: superseding checkout overwritten: %+v", name, d)
		}
	}
}

// A payment attempt that failed does not undo the one that succeeded.
func TestFailedPaymentAttempts(t *testing.T) {
	failed := func(paid bookiusdto.SettlementNotification) bookiusdto.SettlementNotification {
		paid.SettlementID, paid.Status = "failed:pi_0", bookiusdto.SettlementFailed
		return paid
	}
	t.Run("before the payment", func(t *testing.T) {
		w := newCompetitionWorld(t, 2500, false)
		paid := w.paid(t)
		r := must[bookiusdto.CompetitionEntryReservation](t)(w.RecordCompetitionEntrySettlement(ctx, failed(paid)))
		if r.PaymentState != bookiusdto.CompetitionEntryPaymentFailed || r.State != bookiusdto.ReservationCheckout {
			t.Fatalf("failed attempt: %+v", r)
		}
		r = must[bookiusdto.CompetitionEntryReservation](t)(w.RecordCompetitionEntrySettlement(ctx, paid))
		if r.PaymentState != bookiusdto.CompetitionEntryPaymentPaid || r.State != bookiusdto.ReservationConfirmed {
			t.Fatalf("second attempt: %+v", r)
		}
	})
	t.Run("reported after the payment", func(t *testing.T) {
		now := competitionNow
		f, payments, paid := confirmedPaidEntry(t, &now)
		r := must[bookiusdto.CompetitionEntryReservation](t)(f.RecordCompetitionEntrySettlement(ctx, failed(paid)))
		if r.PaymentState != bookiusdto.CompetitionEntryPaymentPaid || r.State != bookiusdto.ReservationConfirmed {
			t.Fatalf("paid entry became %+v", r)
		}
		r = must[bookiusdto.CompetitionEntryReservation](t)(f.CancelCompetitionEntryReservation(ctx, cancelCommand(paid.ReservationID)))
		if r.PaymentState != bookiusdto.CompetitionEntryPaymentRefunded || !reflect.DeepEqual(payments.refunded, []string{"pi_1"}) {
			t.Fatalf("cancelled: %+v, refunded %v", r, payments.refunded)
		}
	})
}

// SettlementID deduplicates deliveries. The same payment announced by a second
// event is not a second payment, so it must not be refunded.
func TestSamePaymentReportedByAnotherEventIsNotRefunded(t *testing.T) {
	now := competitionNow
	f, payments, paid := confirmedPaidEntry(t, &now)
	before := must[bookiusdto.CompetitionEntryReservation](t)(f.GetCompetitionEntryReservation(ctx, paid.ReservationID))
	again := paid
	again.SettlementID = "completed:pi_1"
	for range 2 {
		r := must[bookiusdto.CompetitionEntryReservation](t)(f.RecordCompetitionEntrySettlement(ctx, again))
		if !reflect.DeepEqual(r, before) || len(payments.refunded) != 0 {
			t.Fatalf("reservation %+v, refunded %v", r, payments.refunded)
		}
	}
	again.AmountMinor++
	if err := ran(f.RecordCompetitionEntrySettlement(ctx, again)); !errors.Is(err, ErrCompetitionEntryConflict) {
		t.Fatalf("event reused for another amount: %v", err)
	}
}

func cancelledUnconfirmedWorld(t *testing.T) *competitionWorld {
	t.Helper()
	w := newCompetitionWorld(t, 2500, false)
	note := w.paid(t)
	w.sink.err = errors.New("sink timeout")
	if err := ran(w.RecordCompetitionEntrySettlement(ctx, note)); !errors.Is(err, w.sink.err) {
		t.Fatal(err)
	}
	w.sink.err, w.sink.reservations = nil, nil
	w.payments.refundErr = errors.New("refund timeout")
	if err := ran(w.CancelCompetitionEntryReservation(ctx, cancelCommand(w.entry.ID))); !errors.Is(err, w.payments.refundErr) {
		t.Fatal(err)
	}
	return w
}

// The retry finishes the refund under the attempt it began with, and does not
// confirm the entry cancelled in the meantime.
func TestRetryAfterCancellation(t *testing.T) {
	w := cancelledUnconfirmedWorld(t)
	if err := w.RetryCompetitionEntryActions(ctx, w.entry.ID); !errors.Is(err, w.payments.refundErr) {
		t.Fatalf("refund still failing: %v", err)
	}
	w.payments.refundErr = nil
	if err := w.RetryCompetitionEntryActions(ctx, w.entry.ID); err != nil {
		t.Fatal(err)
	}
	d := w.stored(t)
	if d.Reservation.State != bookiusdto.ReservationCancelled || d.Reservation.PaymentState != bookiusdto.CompetitionEntryPaymentRefunded || d.RefundLastError != "" {
		t.Fatalf("reservation = %+v", d)
	}
	if len(w.sink.reservations) != 0 {
		t.Fatalf("a cancelled entry was confirmed: %+v", w.sink.reservations)
	}
	if want := []string{"bookius-checkout:reservation-1", "cancel:cancel-1", "cancel:cancel-1", "cancel:cancel-1"}; !reflect.DeepEqual(w.payments.attemptIDs, want) {
		t.Fatalf("attempts = %v, want %v", w.payments.attemptIDs, want)
	}
	if err := w.RetryCompetitionEntryActions(ctx, w.entry.ID); err != nil || len(w.payments.refunded) != 3 {
		t.Fatalf("retry with nothing to do: %v, refunded %v", err, w.payments.refunded)
	}
}

func TestExternalActionsFailClosed(t *testing.T) {
	w := cancelledUnconfirmedWorld(t)
	w.competitionEntry.Payments = nil
	if err := w.RetryCompetitionEntryActions(ctx, w.entry.ID); !errors.Is(err, ErrCompetitionEntryUnavailable) {
		t.Fatalf("refund without payments: %v", err)
	}
	w.competitionEntry.Payments = w.payments
	w.payments.refundErr, w.payments.refunded = nil, nil
	// Another retry delivers the refund between this one's two reads.
	interleave(t, w.Facade, "Get ", 2, func() {
		if err := w.RetryCompetitionEntryActions(ctx, w.entry.ID); err != nil {
			t.Fatal(err)
		}
	})
	if err := w.RetryCompetitionEntryActions(ctx, w.entry.ID); err != nil || len(w.payments.refunded) != 1 {
		t.Fatalf("concurrent retries: %v, refunded %v", err, w.payments.refunded)
	}

	free := newCompetitionWorld(t, 0, false)
	free.competitionEntry.ConfirmationSink = nil
	if err := ran(free.BeginCompetitionEntryCheckout(ctx, free.entry.ID)); !errors.Is(err, ErrCompetitionEntryUnavailable) {
		t.Fatalf("confirmation without a sink: %v", err)
	}
	if d := free.stored(t); d.Reservation.State != bookiusdto.ReservationConfirmed || d.Reservation.ConfirmationDelivery != bookiusdto.CompetitionEntryDeliveryPending {
		t.Fatalf("reservation = %+v", d.Reservation)
	}
}

// A hold holding money that runs out gives the money back, now or on a retry.
func TestExpiringAPaidHoldRefundsIt(t *testing.T) {
	w := newCompetitionWorld(t, 2500, false)
	changeReservation(t, w.Facade, w.entry.ID, func(d *models4bookius.CompetitionEntryReservationDbo) {
		d.Reservation.PaymentState, d.RefundReference = bookiusdto.CompetitionEntryPaymentPaid, "pi_1"
	})
	w.now = w.now.Add(time.Hour)
	w.payments.refundErr = errors.New("refund timeout")
	expire := func() (bookiusdto.CompetitionEntryReservation, error) {
		return w.ExpireCompetitionEntryReservation(ctx, bookiusdto.ExpireCompetitionEntryReservationRequest{CommandID: "expire-1", ReservationID: w.entry.ID})
	}
	// The refund is queued with the expiry, before the provider is asked: a
	// crash in between must not lose it.
	interleave(t, w.Facade, "Get ", 1, func() {
		if d := w.stored(t).Reservation; d.State != bookiusdto.ReservationExpired || d.RefundDelivery != bookiusdto.CompetitionEntryDeliveryPending {
			t.Errorf("reservation before the refund = %+v", d)
		}
	})
	if r, err := expire(); !errors.Is(err, w.payments.refundErr) || r.State != bookiusdto.ReservationExpired || r.PaymentState != bookiusdto.CompetitionEntryPaymentRefundPending {
		t.Fatalf("%+v, %v", r, err)
	}
	w.payments.refundErr = nil
	if err := w.RetryCompetitionEntryActions(ctx, w.entry.ID); err != nil {
		t.Fatal(err)
	}
	if r, err := expire(); err != nil || r.PaymentState != bookiusdto.CompetitionEntryPaymentRefunded {
		t.Fatalf("%+v, %v", r, err)
	}
	if want := []string{"refund:reservation-1", "refund:reservation-1"}; !reflect.DeepEqual(w.payments.attemptIDs, want) || !reflect.DeepEqual(w.payments.refunded, []string{"pi_1", "pi_1"}) {
		t.Fatalf("attempts = %v refunding %v", w.payments.attemptIDs, w.payments.refunded)
	}
}

func TestCancellationIsFinalAndRepeatable(t *testing.T) {
	w := newCompetitionWorld(t, 2500, false)
	cancelled := must[bookiusdto.CompetitionEntryReservation](t)(w.CancelCompetitionEntryReservation(ctx, cancelCommand(w.entry.ID)))
	if cancelled.State != bookiusdto.ReservationCancelled {
		t.Fatalf("cancelled = %+v", cancelled)
	}
	if again := must[bookiusdto.CompetitionEntryReservation](t)(w.CancelCompetitionEntryReservation(ctx, cancelCommand(w.entry.ID))); !reflect.DeepEqual(again, cancelled) {
		t.Fatalf("repeated = %+v", again)
	}
	another := cancelCommand(w.entry.ID)
	another.CommandID = "cancel-2"
	if err := ran(w.CancelCompetitionEntryReservation(ctx, another)); !errors.Is(err, ErrCompetitionEntryConflict) {
		t.Fatalf("second cancellation: %v", err)
	}
}

// The request index and the uniqueness claim are written together; if one is
// lost, the other still answers.
func TestReservationIndexesBackEachOtherUp(t *testing.T) {
	w := newCompetitionWorld(t, 2500, false)
	remove := func(key *record.Key) {
		t.Helper()
		if err := w.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error { return tx.Delete(ctx, key) }); err != nil {
			t.Fatal(err)
		}
	}
	index := dal4bookius.NewCompetitionEntryRequestEntry("request-entry-1")
	remove(index.Key)
	again := must[bookiusdto.CompetitionEntryReservation](t)(w.ReserveCompetitionEntry(ctx, competitionEntryRequest("entry-1")))
	if again.ID != w.entry.ID {
		t.Fatalf("reserved again as %+v", again)
	}
	w = newCompetitionWorld(t, 2500, false)
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(w.entry.ID))
	remove(entry.Key)
	if err := ran(w.ReserveCompetitionEntry(ctx, competitionEntryRequest("entry-1"))); !errors.Is(err, ErrCompetitionEntryNotFound) {
		t.Fatalf("reservation lost: %v", err)
	}
}

// A retried refund repeats its attempt ID, or the provider would pay out twice.
func TestRetriesRepeatTheSameRefundAttempt(t *testing.T) {
	w := newCompetitionWorld(t, 2500, false)
	changeReservation(t, w.Facade, w.entry.ID, func(d *models4bookius.CompetitionEntryReservationDbo) {
		d.Reservation.PaymentState, d.Reservation.RefundDelivery = bookiusdto.CompetitionEntryPaymentRefundPending, bookiusdto.CompetitionEntryDeliveryFailed
		d.SettlementReceipts = map[string]models4bookius.CompetitionEntrySettlementReceiptDbo{"paid:0": {Completed: true}}
		for _, n := range []string{"3", "2", "1"} {
			d.SettlementReceipts["paid:"+n] = models4bookius.CompetitionEntrySettlementReceiptDbo{RefundReference: "pi_" + n}
		}
	})
	w.payments.refundErr = errors.New("refund timeout")
	var want []string
	for range 10 {
		want = append(want, "settlement:paid:1", "settlement:paid:2", "settlement:paid:3")
		if err := w.RetryCompetitionEntryActions(ctx, w.entry.ID); !errors.Is(err, w.payments.refundErr) {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(w.payments.attemptIDs, want) {
		t.Fatalf("attempts = %v, want %v", w.payments.attemptIDs, want)
	}
}

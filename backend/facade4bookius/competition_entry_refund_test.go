package facade4bookius

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	bookiusdto "github.com/sneat-co/sneat-ext-contracts/bookius/dto4bookius"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// confirmedPaidEntry reserves, opens checkout and settles a 2500 EUR entry, so
// it is confirmed and paid. Capacity is 1 (competitionEntryAdmission).
func confirmedPaidEntry(t *testing.T, now *time.Time) (*Facade, *competitionEntryTestPayments, bookiusdto.SettlementNotification) {
	t.Helper()
	payments, sink := new(competitionEntryTestPayments), new(competitionEntryTestSink)
	f := newCompetitionEntryTestFacade(now, competitionEntryAdmission(2500, false), payments, sink)
	r, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := f.BeginCompetitionEntryCheckout(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	paid := bookiusdto.SettlementNotification{SettlementID: "paid:pi_1", SettlementReference: string(checkout.CheckoutID), RefundReference: "pi_1", ReservationID: r.ID, Status: bookiusdto.SettlementPaid, AmountMinor: 2500, Currency: "EUR", OccurredAt: *now}
	confirmed, err := f.RecordCompetitionEntrySettlement(context.Background(), paid)
	if err != nil {
		t.Fatal(err)
	}
	if confirmed.State != bookiusdto.ReservationConfirmed || confirmed.PaymentState != bookiusdto.CompetitionEntryPaymentPaid {
		t.Fatalf("seed: %#v", confirmed)
	}
	return f, payments, paid
}

// refundNote is a provider refund of the entry's charge, as the host maps a
// charge.refunded event: the provider charge as reference, the refund id.
func refundNote(paid bookiusdto.SettlementNotification, refundID string, amount int64, now time.Time) bookiusdto.SettlementNotification {
	return bookiusdto.SettlementNotification{SettlementID: bookiusdto.SettlementID("refunded:" + refundID), SettlementReference: "ch_1", RefundReference: refundID, ReservationID: paid.ReservationID, Status: bookiusdto.SettlementRefunded, AmountMinor: amount, Currency: "EUR", OccurredAt: now}
}

func storedEntry(t *testing.T, f *Facade, id bookiusdto.CompetitionEntryReservationID) *dal4bookius.CompetitionEntryReservationEntry {
	t.Helper()
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(id))
	if err := f.db.Get(context.Background(), entry.Record); err != nil {
		t.Fatal(err)
	}
	return &entry
}

// A full refund made at the provider (for example in its dashboard) cancels
// the service: the confirmed entry is released and its place freed.
func TestCompetitionEntry_FullRefundReleasesConfirmedEntry(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	f, payments, paid := confirmedPaidEntry(t, &now)
	now = now.Add(time.Hour)

	result, err := f.RecordCompetitionEntrySettlement(context.Background(), refundNote(paid, "re_1", 2500, now))
	if err != nil {
		t.Fatal(err)
	}
	if result.State != bookiusdto.ReservationRefunded || result.PaymentState != bookiusdto.CompetitionEntryPaymentRefunded || result.RefundDelivery != bookiusdto.CompetitionEntryDeliveryDelivered {
		t.Fatalf("result=%#v", result)
	}
	if len(payments.refunded) != 0 {
		t.Fatalf("Bookius must not refund again: %v", payments.refunded)
	}
	// The place is free: the same entry can book again, and capacity is back.
	again := competitionEntryRequest("entry-1")
	again.RequestID = "request-entry-1-again"
	rebooked, err := f.ReserveCompetitionEntry(context.Background(), again)
	if err != nil {
		t.Fatalf("released entry must free its uniqueness claim: %v", err)
	}
	if rebooked.State != bookiusdto.ReservationHeld {
		t.Fatalf("released entry must free its capacity: %s", rebooked.State)
	}

	// Redelivery of the same refund is a no-op.
	revision := storedEntry(t, f, paid.ReservationID).Data.Reservation.BookingRevision
	replay, err := f.RecordCompetitionEntrySettlement(context.Background(), refundNote(paid, "re_1", 2500, now))
	if err != nil {
		t.Fatal(err)
	}
	if replay.State != bookiusdto.ReservationRefunded || replay.BookingRevision != revision {
		t.Fatalf("replay=%#v, revision %d", replay, revision)
	}
}

// A partial refund is goodwill: the entry stays confirmed and paid. The
// receipt is kept so the refund is not reapplied on redelivery.
func TestCompetitionEntry_PartialRefundKeepsEntry(t *testing.T) {
	for name, note := range map[string]func(bookiusdto.SettlementNotification, time.Time) bookiusdto.SettlementNotification{
		"smaller amount": func(paid bookiusdto.SettlementNotification, now time.Time) bookiusdto.SettlementNotification {
			return refundNote(paid, "re_part", 1000, now)
		},
		"other currency": func(paid bookiusdto.SettlementNotification, now time.Time) bookiusdto.SettlementNotification {
			n := refundNote(paid, "re_part", 2500, now)
			n.Currency = "USD"
			return n
		},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
			f, _, paid := confirmedPaidEntry(t, &now)
			partial := note(paid, now)
			result, err := f.RecordCompetitionEntrySettlement(context.Background(), partial)
			if err != nil {
				t.Fatal(err)
			}
			if result.State != bookiusdto.ReservationConfirmed || result.PaymentState != bookiusdto.CompetitionEntryPaymentPaid || result.RefundDelivery != bookiusdto.CompetitionEntryDeliveryNone {
				t.Fatalf("partial refund changed the entry: %#v", result)
			}
			stored := storedEntry(t, f, paid.ReservationID)
			if _, ok := stored.Data.SettlementReceipts[string(partial.SettlementID)]; !ok {
				t.Fatal("partial refund receipt missing")
			}
			if _, err = f.RecordCompetitionEntrySettlement(context.Background(), partial); err != nil {
				t.Fatalf("redelivery: %v", err)
			}
		})
	}
}

// Bookius refunds an extra payment on an already confirmed entry (mismatch
// path). That refund's echo is full for ITS charge, but the entry's own
// payment stands, so the entry must not be released.
func TestCompetitionEntry_RefundOfExtraPaymentKeepsConfirmedEntry(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	f, payments, paid := confirmedPaidEntry(t, &now)
	extra := paid
	extra.SettlementID, extra.SettlementReference, extra.RefundReference = "paid:pi_2", "cs_second", "pi_2"
	if _, err := f.RecordCompetitionEntrySettlement(context.Background(), extra); err != nil {
		t.Fatal(err)
	}
	if len(payments.refunded) != 1 || payments.refunded[0] != "pi_2" {
		t.Fatalf("expected Bookius to refund the extra payment, got %v", payments.refunded)
	}
	result, err := f.RecordCompetitionEntrySettlement(context.Background(), refundNote(paid, "re_extra", 2500, now))
	if err != nil {
		t.Fatal(err)
	}
	if result.State != bookiusdto.ReservationConfirmed {
		t.Fatalf("the refund of an extra payment released a paid entry: %#v", result)
	}
}

// A refund of Bookius' own cancellation refund changes nothing further: the
// entry is already cancelled and released.
func TestCompetitionEntry_RefundEchoOfCancelledEntry(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	f, payments, paid := confirmedPaidEntry(t, &now)
	f.competitionEntry.CancellationValidator = competitionEntryTestCancellationValidator{bookiusdto.CompetitionEntryCancellationValidation{Authorized: true, RefundAuthorized: true, CurrentTournamentVersion: 10, RegistrationLocked: true, AuthoriserReference: "organiser", AuthorityEvidence: "current-lock", ValidatedAt: now}}
	cancelled, err := f.CancelCompetitionEntryReservation(context.Background(), bookiusdto.CancelCompetitionEntryReservationRequest{CommandID: "cancel-1", ReservationID: paid.ReservationID, Origin: bookiusdto.CompetitionEntryCancellationOrganiser, ActorReference: "organiser", AuthorityEvidence: "session", Reason: "event moved"})
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.State != bookiusdto.ReservationCancelled || len(payments.refunded) != 1 {
		t.Fatalf("seed cancel: %#v refunds=%v", cancelled, payments.refunded)
	}
	result, err := f.RecordCompetitionEntrySettlement(context.Background(), refundNote(paid, "re_cancel", 2500, now))
	if err != nil {
		t.Fatal(err)
	}
	if result.State != bookiusdto.ReservationCancelled || result.PaymentState != bookiusdto.CompetitionEntryPaymentRefunded {
		t.Fatalf("result=%#v", result)
	}
}

// A storage failure while releasing the place is returned (the rail retries)
// and leaves the entry confirmed.
func TestCompetitionEntry_FullRefundReleaseFailureIsReturned(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	db := &competitionEntryRetryFractureDB{DB: sneatcoretesting.NewMemoryDB()}
	payments, sink := new(competitionEntryTestPayments), new(competitionEntryTestSink)
	f := newCompetitionEntryTestFacadeWithDB(db, &now, competitionEntryAdmission(2500, false), payments, sink)
	r, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := f.BeginCompetitionEntryCheckout(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	paid := bookiusdto.SettlementNotification{SettlementID: "paid:pi_1", SettlementReference: string(checkout.CheckoutID), RefundReference: "pi_1", ReservationID: r.ID, Status: bookiusdto.SettlementPaid, AmountMinor: 2500, Currency: "EUR", OccurredAt: now}
	if _, err = f.RecordCompetitionEntrySettlement(context.Background(), paid); err != nil {
		t.Fatal(err)
	}
	injected := errors.New("target read failed")
	target := dal4bookius.NewCompetitionEntryTargetEntry(competitionEntryTargetKey(competitionEntryRequest("entry-1").Target))
	db.arm(target.Key, func() error { return injected })
	if _, err = f.RecordCompetitionEntrySettlement(context.Background(), refundNote(paid, "re_fail", 2500, now)); !errors.Is(err, injected) {
		t.Fatalf("err = %v, want the injected failure", err)
	}
	if got := storedEntry(t, f, r.ID).Data.Reservation.State; got != bookiusdto.ReservationConfirmed {
		t.Fatalf("a failed release must leave the entry confirmed, got %s", got)
	}
}

func TestInitCompetitionEntryTargetMaps(t *testing.T) {
	target := &models4bookius.CompetitionEntryTargetDbo{}
	initCompetitionEntryTargetMaps(target)
	if target.ActiveReservation == nil || target.HeldReservation == nil || target.OccupiedReservation == nil {
		t.Fatalf("maps not initialised: %#v", target)
	}
}

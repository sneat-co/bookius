package facade4bookius

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sneat-co/bookius/backend/dal4bookius"
	bookiusdto "github.com/sneat-co/sneat-ext-contracts/bookius/dto4bookius"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type competitionEntryTestResolver struct{ admission CompetitionEntryAdmission }

func (r competitionEntryTestResolver) ResolveCompetitionEntryAdmission(context.Context, bookiusdto.CompetitionEntryReservationRequest) (CompetitionEntryAdmission, error) {
	return r.admission, nil
}

type competitionEntryTestCancellationValidator struct {
	validation bookiusdto.CompetitionEntryCancellationValidation
}

func (v competitionEntryTestCancellationValidator) ValidateCompetitionEntryCancellation(context.Context, bookiusdto.CompetitionEntryReservation, bookiusdto.CancelCompetitionEntryReservationRequest) (bookiusdto.CompetitionEntryCancellationValidation, error) {
	return v.validation, nil
}

type competitionEntryTestPayments struct {
	mu                           sync.Mutex
	opened, refunded, attemptIDs []string
	openErr, refundErr           error
}

func (p *competitionEntryTestPayments) OpenCompetitionEntryCheckout(_ context.Context, attemptID string, r bookiusdto.CompetitionEntryReservation, _ string) (string, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.attemptIDs = append(p.attemptIDs, attemptID)
	ref := "checkout_" + string(r.ID)
	p.opened = append(p.opened, ref)
	if p.openErr != nil {
		return "", "", p.openErr
	}
	return ref, "https://checkout.test/" + ref, nil
}
func (p *competitionEntryTestPayments) RefundCompetitionEntry(_ context.Context, attemptID, ref string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.attemptIDs = append(p.attemptIDs, attemptID)
	p.refunded = append(p.refunded, ref)
	return p.refundErr
}

type competitionEntryTestSink struct {
	reservations []bookiusdto.CompetitionEntryReservation
	err          error
}

func (s *competitionEntryTestSink) ConfirmCompetitionEntry(_ context.Context, r bookiusdto.CompetitionEntryReservation) error {
	s.reservations = append(s.reservations, r)
	return s.err
}

func TestCompetitionEntry_CheckoutRetryUsesStableAttempt(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	payments := &competitionEntryTestPayments{openErr: errors.New("provider timeout")}
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(2500, false), payments, new(competitionEntryTestSink))
	r, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.BeginCompetitionEntryCheckout(context.Background(), r.ID); err == nil {
		t.Fatal("expected provider error")
	}
	payments.openErr = nil
	checkout, err := f.BeginCompetitionEntryCheckout(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if checkout.CheckoutID == "" || len(payments.attemptIDs) != 2 || payments.attemptIDs[0] != payments.attemptIDs[1] {
		t.Fatalf("attempts=%v checkout=%#v", payments.attemptIDs, checkout)
	}
}

func TestCompetitionEntry_FreeConfirmationFailureIsDurableAndRetryable(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	sink := &competitionEntryTestSink{err: errors.New("sink unavailable")}
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(0, false), new(competitionEntryTestPayments), sink)
	r, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.BeginCompetitionEntryCheckout(context.Background(), r.ID); err == nil {
		t.Fatal("expected sink failure")
	}
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(r.ID))
	if err = f.db.Get(context.Background(), entry.Record); err != nil {
		t.Fatal(err)
	}
	if entry.Data.Reservation.State != bookiusdto.ReservationConfirmed || entry.Data.Reservation.ConfirmationDelivery != bookiusdto.CompetitionEntryDeliveryFailed {
		t.Fatalf("reservation=%#v", entry.Data.Reservation)
	}
	sink.err = nil
	if _, err = f.BeginCompetitionEntryCheckout(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	if err = f.db.Get(context.Background(), entry.Record); err != nil {
		t.Fatal(err)
	}
	if entry.Data.Reservation.ConfirmationDelivery != bookiusdto.CompetitionEntryDeliveryDelivered {
		t.Fatalf("delivery=%s", entry.Data.Reservation.ConfirmationDelivery)
	}
}

func newCompetitionEntryTestFacade(now *time.Time, admission CompetitionEntryAdmission, payments *competitionEntryTestPayments, sink *competitionEntryTestSink) *Facade {
	var seq atomic.Int64
	validation := bookiusdto.CompetitionEntryCancellationValidation{Authorized: true, RefundAuthorized: true, CurrentTournamentVersion: 9, AuthorityEvidence: "competios-validation", ValidatedAt: *now}
	return NewFacade(sneatcoretesting.NewMemoryDB(), Options{Now: func() time.Time { return *now }, NewID: func() string { return fmt.Sprintf("reservation-%d", seq.Add(1)) }, CompetitionEntry: CompetitionEntryOptions{AdmissionResolver: competitionEntryTestResolver{admission}, CancellationValidator: competitionEntryTestCancellationValidator{validation}, Payments: payments, ConfirmationSink: sink}})
}

func competitionEntryRequest(entry string) bookiusdto.CompetitionEntryReservationRequest {
	return bookiusdto.CompetitionEntryReservationRequest{RequestID: "request-" + entry, Target: bookiusdto.CompetitionEntryTarget{ExtensionID: "competios", EventID: "event", TournamentID: "tournament", CompetitionID: "competition", TargetVersion: 7}, ParticipantReference: "participant", EntryReference: entry}
}
func competitionEntryAdmission(amount int64, approval bool) CompetitionEntryAdmission {
	return CompetitionEntryAdmission{PayerReference: "payer", Capacity: 1, RequiresApproval: approval, Offer: CompetitionEntryOffer{AmountMinor: amount, Currency: "EUR", OfferReference: "offer", OfferVersion: 3, OfferChecksum: "sha256:" + strings.Repeat("a", 64)}}
}

func TestCompetitionEntry_HoldCapacityAndIdempotency(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	payments, sink := new(competitionEntryTestPayments), new(competitionEntryTestSink)
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(2500, false), payments, sink)
	first, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	if err != nil {
		t.Fatal(err)
	}
	if first.State != bookiusdto.ReservationHeld || first.ExpiresAt == nil || !first.ExpiresAt.Equal(now.Add(15*time.Minute)) {
		t.Fatalf("first = %#v", first)
	}
	replay, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	if err != nil || replay.ID != first.ID {
		t.Fatalf("replay = %#v, %v", replay, err)
	}
	second, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-2"))
	if err != nil {
		t.Fatal(err)
	}
	if second.State != bookiusdto.ReservationWaitlisted {
		t.Fatalf("second state = %s", second.State)
	}
}

func TestCompetitionEntry_RequestIDIsGloballyUnique(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(2500, false), new(competitionEntryTestPayments), new(competitionEntryTestSink))
	first := competitionEntryRequest("entry-1")
	if _, err := f.ReserveCompetitionEntry(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	changed := competitionEntryRequest("entry-2")
	changed.RequestID = first.RequestID
	if _, err := f.ReserveCompetitionEntry(context.Background(), changed); !errors.Is(err, ErrCompetitionEntryConflict) {
		t.Fatalf("reused request ID error = %v", err)
	}
}

func TestCompetitionEntry_ConcurrentReservationsCannotOversubscribe(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(2500, false), new(competitionEntryTestPayments), new(competitionEntryTestSink))
	results := make(chan bookiusdto.CompetitionEntryReservation, 2)
	failures := make(chan error, 2)
	var wg sync.WaitGroup
	for _, entryID := range []string{"entry-1", "entry-2"} {
		wg.Add(1)
		go func(entryID string) {
			defer wg.Done()
			result, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest(entryID))
			if err != nil {
				failures <- err
				return
			}
			results <- result
		}(entryID)
	}
	wg.Wait()
	close(results)
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	held, waitlisted := 0, 0
	for result := range results {
		if result.State == bookiusdto.ReservationHeld {
			held++
		}
		if result.State == bookiusdto.ReservationWaitlisted {
			waitlisted++
		}
	}
	if held != 1 || waitlisted != 1 {
		t.Fatalf("held=%d waitlisted=%d", held, waitlisted)
	}
}

func TestCompetitionEntry_FreeCheckoutConfirmsExplicitFree(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	payments, sink := new(competitionEntryTestPayments), new(competitionEntryTestSink)
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(0, false), payments, sink)
	r, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := f.BeginCompetitionEntryCheckout(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if checkout.State != bookiusdto.ReservationConfirmed || len(payments.opened) != 0 || len(sink.reservations) != 1 {
		t.Fatalf("checkout=%#v opens=%d confirms=%d", checkout, len(payments.opened), len(sink.reservations))
	}
	if sink.reservations[0].ConfirmationEvidence.Kind != bookiusdto.CompetitionEntryConfirmationEvidenceFree {
		t.Fatal("missing explicit free evidence")
	}
	duplicate := competitionEntryRequest("entry-1")
	duplicate.RequestID = "request-duplicate"
	if _, err := f.ReserveCompetitionEntry(context.Background(), duplicate); err == nil {
		t.Fatal("confirmed entry must retain the target+entry uniqueness claim")
	}
	second, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-2"))
	if err != nil {
		t.Fatal(err)
	}
	if second.State != bookiusdto.ReservationWaitlisted {
		t.Fatalf("confirmed booking did not retain capacity: %s", second.State)
	}
}

func TestCompetitionEntry_LateSettlementRefundsAndNeverConfirms(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	payments, sink := &competitionEntryTestPayments{refundErr: errors.New("refund timeout")}, new(competitionEntryTestSink)
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(2500, false), payments, sink)
	r, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := f.BeginCompetitionEntryCheckout(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(16 * time.Minute)
	if _, err = f.ExpireCompetitionEntryReservation(context.Background(), bookiusdto.ExpireCompetitionEntryReservationRequest{CommandID: "expire-1", ReservationID: r.ID}); err != nil {
		t.Fatal(err)
	}
	note := bookiusdto.SettlementNotification{SettlementID: "delivery-1", SettlementReference: string(checkout.CheckoutID), RefundReference: "refund-1", ReservationID: r.ID, Status: bookiusdto.SettlementPaid, AmountMinor: 2500, Currency: "EUR", OccurredAt: now}
	if _, err = f.RecordCompetitionEntrySettlement(context.Background(), note); err == nil {
		t.Fatal("expected refund failure")
	}
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(r.ID))
	if err = f.db.Get(context.Background(), entry.Record); err != nil {
		t.Fatal(err)
	}
	if entry.Data.Reservation.State != bookiusdto.ReservationExpired || entry.Data.Reservation.RefundDelivery != bookiusdto.CompetitionEntryDeliveryFailed || entry.Data.SettlementReceipts["delivery-1"].Completed {
		t.Fatalf("after failure: %#v", entry.Data)
	}
	payments.refundErr = nil
	settled, err := f.RecordCompetitionEntrySettlement(context.Background(), note)
	if err != nil {
		t.Fatal(err)
	}
	if settled.State != bookiusdto.ReservationExpired || settled.PaymentState != bookiusdto.CompetitionEntryPaymentRefunded || len(payments.refunded) != 2 || payments.attemptIDs[len(payments.attemptIDs)-1] != payments.attemptIDs[len(payments.attemptIDs)-2] || len(sink.reservations) != 0 {
		t.Fatalf("settled=%#v refunds=%v confirms=%d", settled, payments.refunded, len(sink.reservations))
	}
}

func TestCompetitionEntry_ChargebackDoesNotRewriteConfirmedBooking(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	payments, sink := new(competitionEntryTestPayments), new(competitionEntryTestSink)
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(2500, false), payments, sink)
	r, _ := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	checkout, _ := f.BeginCompetitionEntryCheckout(context.Background(), r.ID)
	paid := bookiusdto.SettlementNotification{SettlementID: "paid-1", SettlementReference: string(checkout.CheckoutID), RefundReference: "refund-1", ReservationID: r.ID, Status: bookiusdto.SettlementPaid, AmountMinor: 2500, Currency: "EUR", OccurredAt: now}
	if _, err := f.RecordCompetitionEntrySettlement(context.Background(), paid); err != nil {
		t.Fatal(err)
	}
	paid.SettlementID, paid.Status = "refund-1", bookiusdto.SettlementRefunded
	result, err := f.RecordCompetitionEntrySettlement(context.Background(), paid)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != bookiusdto.ReservationConfirmed || result.PaymentState != bookiusdto.CompetitionEntryPaymentRefunded {
		t.Fatalf("result=%#v", result)
	}
}

func TestCompetitionEntry_PaidConfirmationOutboxRetries(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	payments := new(competitionEntryTestPayments)
	sink := &competitionEntryTestSink{err: errors.New("sink timeout")}
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(2500, false), payments, sink)
	r, _ := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	checkout, _ := f.BeginCompetitionEntryCheckout(context.Background(), r.ID)
	note := bookiusdto.SettlementNotification{SettlementID: "paid", SettlementReference: string(checkout.CheckoutID), RefundReference: "refund", ReservationID: r.ID, Status: bookiusdto.SettlementPaid, AmountMinor: 2500, Currency: "EUR", OccurredAt: now}
	if _, err := f.RecordCompetitionEntrySettlement(context.Background(), note); err == nil {
		t.Fatal("expected sink failure")
	}
	sink.err = nil
	if err := f.RetryCompetitionEntryActions(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	result, err := f.GetCompetitionEntryReservation(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != bookiusdto.ReservationConfirmed || result.ConfirmationDelivery != bookiusdto.CompetitionEntryDeliveryDelivered || len(sink.reservations) != 2 {
		t.Fatalf("result=%#v deliveries=%d", result, len(sink.reservations))
	}
}

func TestCompetitionEntry_LockedParticipantCancelsWithoutRefund(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	payments, sink := new(competitionEntryTestPayments), new(competitionEntryTestSink)
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(2500, false), payments, sink)
	r, _ := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	checkout, _ := f.BeginCompetitionEntryCheckout(context.Background(), r.ID)
	_, err := f.RecordCompetitionEntrySettlement(context.Background(), bookiusdto.SettlementNotification{SettlementID: "paid", SettlementReference: string(checkout.CheckoutID), RefundReference: "refund", ReservationID: r.ID, Status: bookiusdto.SettlementPaid, AmountMinor: 2500, Currency: "EUR", OccurredAt: now})
	if err != nil {
		t.Fatal(err)
	}
	f.competitionEntry.CancellationValidator = competitionEntryTestCancellationValidator{bookiusdto.CompetitionEntryCancellationValidation{Authorized: true, RefundAuthorized: false, CurrentTournamentVersion: 10, RegistrationLocked: true, AuthorityEvidence: "current-lock", ValidatedAt: now}}
	command := bookiusdto.CancelCompetitionEntryReservationRequest{CommandID: "cancel", ReservationID: r.ID, Origin: bookiusdto.CompetitionEntryCancellationParticipant, ActorReference: "participant", AuthorityEvidence: "session", Reason: "cannot attend"}
	result, err := f.CancelCompetitionEntryReservation(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != bookiusdto.ReservationCancelled || result.PaymentState != bookiusdto.CompetitionEntryPaymentPaid || len(payments.refunded) != 0 {
		t.Fatalf("result=%#v refunds=%v", result, payments.refunded)
	}
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(r.ID))
	if err = f.db.Get(context.Background(), entry.Record); err != nil {
		t.Fatal(err)
	}
	if entry.Data.CancellationAudit == nil || !entry.Data.CancellationAudit.RegistrationLocked || entry.Data.CancellationAudit.Reason != command.Reason {
		t.Fatalf("audit=%#v", entry.Data.CancellationAudit)
	}
}

func TestCompetitionEntry_OrganiserRefundFailureRetriesSameCommand(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	payments, sink := &competitionEntryTestPayments{refundErr: errors.New("refund timeout")}, new(competitionEntryTestSink)
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(2500, false), payments, sink)
	r, _ := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	checkout, _ := f.BeginCompetitionEntryCheckout(context.Background(), r.ID)
	_, _ = f.RecordCompetitionEntrySettlement(context.Background(), bookiusdto.SettlementNotification{SettlementID: "paid", SettlementReference: string(checkout.CheckoutID), RefundReference: "refund", ReservationID: r.ID, Status: bookiusdto.SettlementPaid, AmountMinor: 2500, Currency: "EUR", OccurredAt: now})
	f.competitionEntry.CancellationValidator = competitionEntryTestCancellationValidator{bookiusdto.CompetitionEntryCancellationValidation{Authorized: true, RefundAuthorized: true, CurrentTournamentVersion: 10, RegistrationLocked: true, AuthoriserReference: "organiser", AuthorityEvidence: "current-lock", ValidatedAt: now}}
	command := bookiusdto.CancelCompetitionEntryReservationRequest{CommandID: "cancel", ReservationID: r.ID, Origin: bookiusdto.CompetitionEntryCancellationOrganiser, ActorReference: "organiser", AuthorityEvidence: "session", Reason: "event cancelled"}
	if _, err := f.CancelCompetitionEntryReservation(context.Background(), command); err == nil {
		t.Fatal("expected refund failure")
	}
	payments.refundErr = nil
	result, err := f.CancelCompetitionEntryReservation(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != bookiusdto.ReservationCancelled || result.PaymentState != bookiusdto.CompetitionEntryPaymentRefunded || len(payments.refunded) != 2 {
		t.Fatalf("result=%#v refunds=%v", result, payments.refunded)
	}
	if payments.attemptIDs[len(payments.attemptIDs)-1] != payments.attemptIDs[len(payments.attemptIDs)-2] {
		t.Fatalf("attempts=%v", payments.attemptIDs)
	}
}

func TestCompetitionEntry_ExpiryNeverTransitionsConfirmed(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(0, false), new(competitionEntryTestPayments), new(competitionEntryTestSink))
	r, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.BeginCompetitionEntryCheckout(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	now = now.Add(20 * time.Minute)
	_, err = f.ExpireCompetitionEntryReservation(context.Background(), bookiusdto.ExpireCompetitionEntryReservationRequest{CommandID: "expire-confirmed", ReservationID: r.ID})
	if !errors.Is(err, ErrCompetitionEntryConflict) {
		t.Fatalf("expire confirmed error = %v", err)
	}
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(r.ID))
	if err = f.db.Get(context.Background(), entry.Record); err != nil {
		t.Fatal(err)
	}
	if entry.Data.Reservation.State != bookiusdto.ReservationConfirmed {
		t.Fatalf("state = %s", entry.Data.Reservation.State)
	}
}

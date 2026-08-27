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

	"github.com/dal-go/dalgo/adapters/dalgo2memory"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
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
	return newCompetitionEntryTestFacadeWithDB(sneatcoretesting.NewMemoryDB(), now, admission, payments, sink)
}

func newCompetitionEntryTestFacadeWithDB(db dal.DB, now *time.Time, admission CompetitionEntryAdmission, payments *competitionEntryTestPayments, sink *competitionEntryTestSink) *Facade {
	var seq atomic.Int64
	validation := bookiusdto.CompetitionEntryCancellationValidation{Authorized: true, RefundAuthorized: true, CurrentTournamentVersion: 9, AuthorityEvidence: "competios-validation", ValidatedAt: *now}
	return NewFacade(db, Options{Now: func() time.Time { return *now }, NewID: func() string { return fmt.Sprintf("reservation-%d", seq.Add(1)) }, CompetitionEntry: CompetitionEntryOptions{AdmissionResolver: competitionEntryTestResolver{admission}, CancellationValidator: competitionEntryTestCancellationValidator{validation}, Payments: payments, ConfirmationSink: sink}})
}

// competitionEntryRetryFractureDB decorates a dal.DB so that, once armed, a
// single Get on a chosen key -- made from inside a RunReadwriteTransaction
// callback -- performs an external, non-transactional commit on that SAME
// key before returning control to the still-open attempt. Firestore's write
// buffer (and dalgo2memory's FirestoreProfile) is transaction-local, but the
// key's commit VERSION is global, so that external write invalidates the
// in-flight attempt's snapshot: at commit time dalgo2memory detects the
// mismatch, aborts, and retries the whole callback from scratch -- exactly
// once, deterministically, with no goroutine or timing race. This is the
// technique proven in sneat-co/debtus PR #97 (there, an injectable business
// dependency supplied the mid-transaction hook; competition_entry.go has no
// such seam, so the hook is placed on Get itself here) and pinned upstream
// by dal-go/dalgo's own TestOptimisticConcurrencyRetry_ConflictThenSucceeds.
//
// It is inert until armed, so setup transactions that happen to read the
// same key are unaffected; call arm() once, immediately before the call
// under test.
type competitionEntryRetryFractureDB struct {
	dal.DB
	armed    bool
	fired    bool
	calls    int
	key      *record.Key
	fracture func() error
}

func (f *competitionEntryRetryFractureDB) arm(key *record.Key, fracture func() error) {
	f.key, f.fracture, f.armed = key, fracture, true
}

func (f *competitionEntryRetryFractureDB) RunReadwriteTransaction(ctx context.Context, worker dal.RWTxWorker, options ...dal.TransactionOption) error {
	return f.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return worker(ctx, &competitionEntryRetryFractureTx{ReadwriteTransaction: tx, db: f})
	}, options...)
}

type competitionEntryRetryFractureTx struct {
	dal.ReadwriteTransaction
	db *competitionEntryRetryFractureDB
}

func (t *competitionEntryRetryFractureTx) Get(ctx context.Context, rec record.Record) error {
	if err := t.ReadwriteTransaction.Get(ctx, rec); err != nil {
		return err
	}
	if t.db.armed && !t.db.fired && rec.Key().Equal(t.db.key) {
		t.db.fired = true
		t.db.calls++
		return t.db.fracture()
	}
	return nil
}

// competitionEntrySeed inserts records via a plain read-write transaction --
// dal.DB exposes writes only through a transaction, never as a top-level
// Insert/Set method.
func competitionEntrySeed(t *testing.T, db dal.DB, records ...record.Record) {
	t.Helper()
	if err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		for _, rec := range records {
			if err := tx.Insert(ctx, rec); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("seed records: %v", err)
	}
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

// TestCompetitionEntry_SettlementRetryDoesNotLeakStaleRefundIntoConfirmedBranch
// is the regression test for the retry-latch fix in
// RecordCompetitionEntrySettlement: refundRef is declared outside the
// RunReadwriteTransaction callback, assigned only on the refund-pending
// branch, and read after the transaction returns to decide whether to call
// the real-money refund port.
//
// This test forces a single-threaded, deterministic retry that crosses
// branches: the first (soon-to-be-aborted) attempt reads the reservation as
// a stale, already-expired Checkout -- so it takes the refund-pending
// branch and sets refundRef -- then an external commit (fired from inside
// this attempt's own Get, before it has a chance to commit) extends the
// SAME reservation's expiry into the future. That invalidates the first
// attempt's snapshot: it aborts, and the retried second attempt reads the
// now-current, still-valid Checkout and takes the confirmed/paid success
// branch instead, which never touches refundRef. Without a per-attempt
// reset, the committed (second) attempt's success is followed by a
// completely spurious refund driven by the first, rolled-back attempt's
// stale decision -- real money leaving for a booking that just confirmed
// successfully.
func TestCompetitionEntry_SettlementRetryDoesNotLeakStaleRefundIntoConfirmedBranch(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	db := dalgo2memory.New(dalgo2memory.FirestoreProfile())
	fixture := &competitionEntryRetryFractureDB{DB: db}
	payments, sink := new(competitionEntryTestPayments), new(competitionEntryTestSink)
	f := newCompetitionEntryTestFacadeWithDB(fixture, &now, competitionEntryAdmission(2500, false), payments, sink)

	r, err := f.ReserveCompetitionEntry(context.Background(), competitionEntryRequest("entry-1"))
	if err != nil {
		t.Fatal(err)
	}
	checkout, err := f.BeginCompetitionEntryCheckout(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Capture the checkout-open reservation now, before arming the fixture,
	// so the external fracture commit below can replay a full, valid record
	// with only ExpiresAt extended -- not a partial blind overwrite.
	winning := dal4bookius.NewCompetitionEntryReservationEntry(string(r.ID))
	if err = db.Get(context.Background(), winning.Record); err != nil {
		t.Fatal(err)
	}

	// Advance past the hold's expiry: the settlement webhook's first attempt
	// now sees a stale, expired Checkout reservation, forcing it into the
	// refund-pending branch.
	now = now.Add(16 * time.Minute)
	extendedExpiry := now.Add(15 * time.Minute)
	winning.Data.Reservation.ExpiresAt = &extendedExpiry

	fixture.arm(winning.Key, func() error {
		return db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Set(ctx, winning.Record)
		})
	})

	note := bookiusdto.SettlementNotification{SettlementID: "paid-1", SettlementReference: string(checkout.CheckoutID), RefundReference: "refund-must-not-be-issued", ReservationID: r.ID, Status: bookiusdto.SettlementPaid, AmountMinor: 2500, Currency: "EUR", OccurredAt: now}
	result, err := f.RecordCompetitionEntrySettlement(context.Background(), note)
	if err != nil {
		t.Fatal(err)
	}
	if fixture.calls != 1 {
		t.Fatalf("fracture Get calls = %d, want exactly 1 (the aborted first attempt's read only)", fixture.calls)
	}
	if result.State != bookiusdto.ReservationConfirmed || result.PaymentState != bookiusdto.CompetitionEntryPaymentPaid {
		t.Fatalf("result = %#v, want the retried attempt's Confirmed/Paid outcome", result)
	}
	if len(payments.refunded) != 0 {
		t.Fatalf("refunded = %v, want no refund: the committed (retried) attempt confirmed payment -- "+
			"a stale refundRef from the aborted first attempt must not leak into it", payments.refunded)
	}
}

// TestCompetitionEntry_ExpireRetryDoesNotLeakStaleRefundIntoIdempotentReplay
// is the mirrored regression test for closeCompetitionEntry, which shares
// RecordCompetitionEntrySettlement's exact shape: refundRef is declared
// outside the transaction callback, set only when the closing entry's
// PaymentState is Paid, and read after the transaction returns.
//
// The first attempt observes an (artificially seeded) Held-but-already-Paid
// reservation, so it takes the refund branch and sets refundRef, then
// aborts because an external commit -- fired from this attempt's own Get --
// marks the SAME expire command as already applied (as a genuinely
// concurrent process would leave behind). The retried second attempt then
// takes the idempotent CommandIDs-already-seen branch, which never touches
// refundRef and never decides a refund. Without a per-attempt reset, the
// committed (second) attempt's idempotent no-op is followed by a spurious
// refund driven by the first, rolled-back attempt's stale decision.
func TestCompetitionEntry_ExpireRetryDoesNotLeakStaleRefundIntoIdempotentReplay(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	db := dalgo2memory.New(dalgo2memory.FirestoreProfile())
	fixture := &competitionEntryRetryFractureDB{DB: db}
	payments, sink := new(competitionEntryTestPayments), new(competitionEntryTestSink)
	f := newCompetitionEntryTestFacadeWithDB(fixture, &now, competitionEntryAdmission(2500, false), payments, sink)

	const reservationID = "reservation-1"
	targetKey := competitionEntryTargetKey(competitionEntryRequest("entry-1").Target)
	target := dal4bookius.NewCompetitionEntryTargetEntry(targetKey)
	target.Data.Capacity = 1
	target.Data.ActiveReservation = map[string]string{"entry-1": reservationID}
	target.Data.OccupiedReservation = map[string]string{"entry-1": reservationID}
	target.Data.HeldReservation = map[string]string{"entry-1": reservationID}
	competitionEntrySeed(t, db, target.Record)

	pastExpiry := now.Add(-time.Minute)
	entry := dal4bookius.NewCompetitionEntryReservationEntry(reservationID)
	entry.Data.Reservation = bookiusdto.CompetitionEntryReservation{ID: bookiusdto.CompetitionEntryReservationID(reservationID), RequestID: "request-entry-1", Target: competitionEntryRequest("entry-1").Target, ParticipantReference: "participant", EntryReference: "entry-1", BookingRevision: 3, State: bookiusdto.ReservationHeld, AmountMinor: 2500, Currency: "EUR", PaymentState: bookiusdto.CompetitionEntryPaymentPaid, ExpiresAt: &pastExpiry}
	entry.Data.PayerReference, entry.Data.TargetID = "payer", targetKey
	entry.Data.RefundReference = "refund-must-not-be-issued"
	entry.Data.SettlementReceipts = map[string]models4bookius.CompetitionEntrySettlementReceiptDbo{}
	entry.Data.SettlementIDs = map[string]bool{}
	entry.Data.CommandIDs = map[string]bool{}
	entry.Data.CreatedAt, entry.Data.UpdatedAt = now, now
	competitionEntrySeed(t, db, entry.Record)

	// The state a genuinely concurrent process that already applied this
	// exact expire command would leave behind: CommandIDs already marks
	// "expire-1" as seen, so a retried attempt reading this must take the
	// idempotent no-op branch.
	alreadyApplied := dal4bookius.NewCompetitionEntryReservationEntry(reservationID)
	*alreadyApplied.Data = *entry.Data
	alreadyApplied.Data.CommandIDs = map[string]bool{"expire-1": true}
	alreadyApplied.Data.Reservation.State = bookiusdto.ReservationExpired
	alreadyApplied.Data.Reservation.BookingRevision++

	fixture.arm(entry.Key, func() error {
		return db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Set(ctx, alreadyApplied.Record)
		})
	})

	result, err := f.ExpireCompetitionEntryReservation(context.Background(), bookiusdto.ExpireCompetitionEntryReservationRequest{CommandID: "expire-1", ReservationID: bookiusdto.CompetitionEntryReservationID(reservationID)})
	if err != nil {
		t.Fatal(err)
	}
	if fixture.calls != 1 {
		t.Fatalf("fracture Get calls = %d, want exactly 1 (the aborted first attempt's read only)", fixture.calls)
	}
	if result.State != bookiusdto.ReservationExpired {
		t.Fatalf("result = %#v, want the retried attempt's idempotent-replay outcome", result)
	}
	if len(payments.refunded) != 0 {
		t.Fatalf("refunded = %v, want no refund: the committed (retried) attempt was a no-op replay -- "+
			"a stale refundRef from the aborted first attempt must not leak into it", payments.refunded)
	}
}

// TestCompetitionEntry_CancelRetryDoesNotLeakStaleRefundIntoIdempotentReplay
// is the second mirrored regression test, for cancelCompetitionEntry's
// needsRefund latch: declared outside the transaction callback, set true
// only when the cancelling entry's PaymentState is Paid and the validation
// authorises a refund, and read after the transaction returns.
//
// The shape is identical to the closeCompetitionEntry case above: the first
// attempt sets needsRefund and aborts against an external commit that marks
// the same cancel command as already applied; the retried attempt takes the
// idempotent no-op branch, which never touches needsRefund.
func TestCompetitionEntry_CancelRetryDoesNotLeakStaleRefundIntoIdempotentReplay(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	db := dalgo2memory.New(dalgo2memory.FirestoreProfile())
	fixture := &competitionEntryRetryFractureDB{DB: db}
	payments, sink := new(competitionEntryTestPayments), new(competitionEntryTestSink)
	f := newCompetitionEntryTestFacadeWithDB(fixture, &now, competitionEntryAdmission(2500, false), payments, sink)
	f.competitionEntry.CancellationValidator = competitionEntryTestCancellationValidator{bookiusdto.CompetitionEntryCancellationValidation{Authorized: true, RefundAuthorized: true, CurrentTournamentVersion: 9, AuthoriserReference: "organiser", AuthorityEvidence: "current-lock", ValidatedAt: now}}

	const reservationID = "reservation-1"
	targetKey := competitionEntryTargetKey(competitionEntryRequest("entry-1").Target)
	target := dal4bookius.NewCompetitionEntryTargetEntry(targetKey)
	target.Data.Capacity = 1
	target.Data.ActiveReservation = map[string]string{"entry-1": reservationID}
	target.Data.OccupiedReservation = map[string]string{"entry-1": reservationID}
	target.Data.HeldReservation = map[string]string{"entry-1": reservationID}
	competitionEntrySeed(t, db, target.Record)

	entry := dal4bookius.NewCompetitionEntryReservationEntry(reservationID)
	entry.Data.Reservation = bookiusdto.CompetitionEntryReservation{ID: bookiusdto.CompetitionEntryReservationID(reservationID), RequestID: "request-entry-1", Target: competitionEntryRequest("entry-1").Target, ParticipantReference: "participant", EntryReference: "entry-1", BookingRevision: 3, State: bookiusdto.ReservationConfirmed, AmountMinor: 2500, Currency: "EUR", PaymentState: bookiusdto.CompetitionEntryPaymentPaid}
	entry.Data.PayerReference, entry.Data.TargetID = "payer", targetKey
	entry.Data.RefundReference = "refund-must-not-be-issued"
	entry.Data.SettlementReceipts = map[string]models4bookius.CompetitionEntrySettlementReceiptDbo{}
	entry.Data.SettlementIDs = map[string]bool{}
	entry.Data.CommandIDs = map[string]bool{}
	entry.Data.CreatedAt, entry.Data.UpdatedAt = now, now
	competitionEntrySeed(t, db, entry.Record)

	alreadyApplied := dal4bookius.NewCompetitionEntryReservationEntry(reservationID)
	*alreadyApplied.Data = *entry.Data
	alreadyApplied.Data.CommandIDs = map[string]bool{"cancel-1": true}
	alreadyApplied.Data.Reservation.State = bookiusdto.ReservationCancelled
	alreadyApplied.Data.Reservation.BookingRevision++

	fixture.arm(entry.Key, func() error {
		return db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			return tx.Set(ctx, alreadyApplied.Record)
		})
	})

	command := bookiusdto.CancelCompetitionEntryReservationRequest{CommandID: "cancel-1", ReservationID: bookiusdto.CompetitionEntryReservationID(reservationID), Origin: bookiusdto.CompetitionEntryCancellationOrganiser, ActorReference: "organiser", AuthorityEvidence: "session", Reason: "event cancelled"}
	result, err := f.CancelCompetitionEntryReservation(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	if fixture.calls != 1 {
		t.Fatalf("fracture Get calls = %d, want exactly 1 (the aborted first attempt's read only)", fixture.calls)
	}
	if result.State != bookiusdto.ReservationCancelled {
		t.Fatalf("result = %#v, want the retried attempt's idempotent-replay outcome", result)
	}
	if len(payments.refunded) != 0 {
		t.Fatalf("refunded = %v, want no refund: the committed (retried) attempt was a no-op replay -- "+
			"a stale needsRefund from the aborted first attempt must not leak into it", payments.refunded)
	}
}

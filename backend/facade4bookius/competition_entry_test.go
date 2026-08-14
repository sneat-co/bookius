package facade4bookius

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	bookiusdto "github.com/sneat-co/ext-bookius/backend/dto4bookius"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type competitionEntryTestResolver struct{ admission CompetitionEntryAdmission }

func (r competitionEntryTestResolver) ResolveCompetitionEntryAdmission(context.Context, bookiusdto.CompetitionEntryReservationRequest) (CompetitionEntryAdmission, error) {
	return r.admission, nil
}

type competitionEntryTestPayments struct{ opened, refunded []string }

func (p *competitionEntryTestPayments) OpenCompetitionEntryCheckout(_ context.Context, r bookiusdto.CompetitionEntryReservation, _ string) (string, string, error) {
	ref := "checkout_" + string(r.ID)
	p.opened = append(p.opened, ref)
	return ref, "https://checkout.test/" + ref, nil
}
func (p *competitionEntryTestPayments) RefundCompetitionEntry(_ context.Context, ref string) error {
	p.refunded = append(p.refunded, ref)
	return nil
}

type competitionEntryTestSink struct {
	reservations []bookiusdto.CompetitionEntryReservation
}

func (s *competitionEntryTestSink) ConfirmCompetitionEntry(_ context.Context, r bookiusdto.CompetitionEntryReservation) error {
	s.reservations = append(s.reservations, r)
	return nil
}

func newCompetitionEntryTestFacade(now *time.Time, admission CompetitionEntryAdmission, payments *competitionEntryTestPayments, sink *competitionEntryTestSink) *Facade {
	seq := 0
	return NewFacade(sneatcoretesting.NewMemoryDB(), Options{Now: func() time.Time { return *now }, NewID: func() string { seq++; return fmt.Sprintf("reservation-%d", seq) }, CompetitionEntry: CompetitionEntryOptions{AdmissionResolver: competitionEntryTestResolver{admission}, Payments: payments, ConfirmationSink: sink}})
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
}

func TestCompetitionEntry_LateSettlementRefundsAndNeverConfirms(t *testing.T) {
	now := time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)
	payments, sink := new(competitionEntryTestPayments), new(competitionEntryTestSink)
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
	settled, err := f.RecordCompetitionEntrySettlement(context.Background(), bookiusdto.SettlementNotification{SettlementID: "delivery-1", SettlementReference: string(checkout.CheckoutID), RefundReference: "refund-1", ReservationID: r.ID, Status: bookiusdto.SettlementPaid, AmountMinor: 2500, Currency: "EUR", OccurredAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if settled.State != bookiusdto.ReservationRefunded || settled.PaymentState != bookiusdto.CompetitionEntryPaymentRefunded || len(payments.refunded) != 1 || len(sink.reservations) != 0 {
		t.Fatalf("settled=%#v refunds=%v confirms=%d", settled, payments.refunded, len(sink.reservations))
	}
}

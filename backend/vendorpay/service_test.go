package vendorpay

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCommitmentStartRef_RoundTripsAllowedIdentifiers(t *testing.T) {
	for _, id := range []string{"outing:123", "option_user:1", "ABC"} {
		ref, ok := StartRef(id)
		if !ok {
			t.Fatalf("StartRef(%q) rejected a valid identifier", id)
		}
		got, err := CommitmentIDFromStartRef(ref)
		if err != nil || got != id {
			t.Fatalf("CommitmentIDFromStartRef(%q) = %q, %v; want %q, nil", ref, got, err, id)
		}
	}
}

func TestCommitmentIDFromStartRef_RejectsUnsafePayloads(t *testing.T) {
	for _, ref := range []string{"", "with space", "with/slash", "with\\slash", "colon:in-ref", "emoji🙂"} {
		if _, err := CommitmentIDFromStartRef(ref); !errors.Is(err, ErrMalformedRef) {
			t.Errorf("CommitmentIDFromStartRef(%q) error = %v; want ErrMalformedRef", ref, err)
		}
	}
}

func TestStartRef_RejectsIdentifiersThatWouldNotRoundTrip(t *testing.T) {
	for _, id := range []string{"", "with-hyphen", "with space", "with/slash", "with\\slash", "dot.ted", "emoji🙂"} {
		if ref, ok := StartRef(id); ok || ref != "" {
			t.Errorf("StartRef(%q) = %q, %v; want a rejection", id, ref, ok)
		}
	}
}

// echoService answers with what it was asked.
type echoService struct{}

func (echoService) LoadInvoice(_ context.Context, id string) (Invoice, error) {
	return Invoice{CommitmentID: id, AmountCents: 100}, nil
}

func (echoService) Settle(_ context.Context, id, charge string, now time.Time) (SettleResult, error) {
	return SettleResult{CommitmentID: id + " " + charge + " " + now.Format(time.DateOnly)}, nil
}

func TestPaymentsFailClosedAndDelegate(t *testing.T) {
	t.Cleanup(func() { SetService(nil) })
	ctx, now := context.Background(), time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)
	SetService(nil)
	if invoice, err := LoadForInvoice(ctx, "outing:1"); err == nil || errors.Is(err, ErrMalformedRef) || invoice != (Invoice{}) {
		t.Fatalf("invoice without a service: %+v, %v", invoice, err)
	}
	if settled, err := SettleOnPayment(ctx, "outing:1", "charge", now); err == nil || errors.Is(err, ErrMalformedRef) || settled != (SettleResult{}) {
		t.Fatalf("settlement without a service: %+v, %v", settled, err)
	}
	SetService(echoService{})
	if _, err := LoadForInvoice(ctx, ""); !errors.Is(err, ErrMalformedRef) {
		t.Fatalf("invoice without an ID: %v", err)
	}
	if _, err := SettleOnPayment(ctx, "", "charge", now); !errors.Is(err, ErrMalformedRef) {
		t.Fatalf("settlement without an ID: %v", err)
	}
	if invoice, err := LoadForInvoice(ctx, "outing:1"); err != nil || invoice != (Invoice{CommitmentID: "outing:1", AmountCents: 100}) {
		t.Fatalf("invoice = %+v, %v", invoice, err)
	}
	if settled, err := SettleOnPayment(ctx, "outing:1", "charge", now); err != nil || settled.CommitmentID != "outing:1 charge 2027-01-10" {
		t.Fatalf("settlement = %+v, %v", settled, err)
	}
}

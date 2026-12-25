package botapp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sneat-co/bookius/backend/vendorpay"
)

type fakePaymentService struct {
	invoice vendorpay.Invoice
}

func (s fakePaymentService) LoadInvoice(_ context.Context, id string) (vendorpay.Invoice, error) {
	if s.invoice.CommitmentID == "" {
		s.invoice.CommitmentID = id
	}
	return s.invoice, nil
}

func (fakePaymentService) Settle(_ context.Context, id, _ string, _ time.Time) (vendorpay.SettleResult, error) {
	return vendorpay.SettleResult{CommitmentID: id, AlreadyPaid: true}, nil
}

func TestVendorPaymentService_MapsPaymentPortToBotContract(t *testing.T) {
	vendorpay.SetService(fakePaymentService{invoice: vendorpay.Invoice{AmountCents: 1250, Currency: "EUR", Description: "Lunch"}})
	service := NewVendorPaymentService()

	id, err := service.CommitmentIDFromStartRef("outing-123")
	if err != nil || id != "outing:123" {
		t.Fatalf("CommitmentIDFromStartRef = %q, %v", id, err)
	}
	invoice, err := service.LoadInvoice(context.Background(), id)
	if err != nil {
		t.Fatalf("LoadInvoice: %v", err)
	}
	if invoice.CommitmentID != id || invoice.AmountCents != 1250 || invoice.Currency != "EUR" || invoice.Description != "Lunch" {
		t.Fatalf("unexpected invoice: %+v", invoice)
	}
	settlement, err := service.SettlePayment(context.Background(), id, "charge-1", time.Now())
	if err != nil {
		t.Fatalf("SettlePayment: %v", err)
	}
	if !settlement.AlreadyPaid {
		t.Fatalf("unexpected settlement: %+v", settlement)
	}
}

func TestVendorPaymentService_RejectsIncompleteInvoice(t *testing.T) {
	vendorpay.SetService(fakePaymentService{invoice: vendorpay.Invoice{AmountCents: 1250, Description: "Lunch"}})

	_, err := NewVendorPaymentService().LoadInvoice(context.Background(), "outing:123")
	if err == nil {
		t.Fatal("LoadInvoice() error = nil, want incomplete contract invoice to be rejected")
	}
}

func TestVendorPaymentService_RejectsMalformedCommitments(t *testing.T) {
	vendorpay.SetService(fakePaymentService{invoice: vendorpay.Invoice{AmountCents: 1250, Currency: "EUR", Description: "Lunch"}})
	service, ctx := NewVendorPaymentService(), context.Background()
	if _, err := service.LoadInvoice(ctx, ""); !errors.Is(err, vendorpay.ErrMalformedRef) {
		t.Fatalf("LoadInvoice: %v", err)
	}
	if settlement, err := service.SettlePayment(ctx, "", "charge-1", time.Now()); !errors.Is(err, vendorpay.ErrMalformedRef) || settlement.AlreadyPaid {
		t.Fatalf("SettlePayment: %+v, %v", settlement, err)
	}
}

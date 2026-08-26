package botapp

import (
	"context"
	"time"

	"github.com/sneat-co/bookius/backend/vendorpay"
	botcontract "github.com/sneat-co/sneat-ext-contracts/bookius/botapp"
)

// VendorPaymentService adapts Bookius's provider-neutral payment port to the
// bot delivery contract. Commitment persistence remains behind vendorpay.
type VendorPaymentService struct{}

// NewVendorPaymentService returns the hosted vendor-bot payment capability.
func NewVendorPaymentService() *VendorPaymentService {
	return &VendorPaymentService{}
}

func (VendorPaymentService) CommitmentIDFromStartRef(ref string) (string, error) {
	return vendorpay.CommitmentIDFromStartRef(ref)
}

func (VendorPaymentService) LoadInvoice(ctx context.Context, commitmentID string) (botcontract.Invoice, error) {
	invoice, err := vendorpay.LoadForInvoice(ctx, commitmentID)
	if err != nil {
		return botcontract.Invoice{}, err
	}
	result := botcontract.Invoice{
		CommitmentID: invoice.CommitmentID,
		AmountCents:  invoice.AmountCents,
		Currency:     invoice.Currency,
		Description:  invoice.Description,
	}
	if err = result.Validate(); err != nil {
		return botcontract.Invoice{}, err
	}
	return result, nil
}

func (VendorPaymentService) SettlePayment(ctx context.Context, commitmentID, chargeID string, now time.Time) (botcontract.Settlement, error) {
	result, err := vendorpay.SettleOnPayment(ctx, commitmentID, chargeID, now)
	if err != nil {
		return botcontract.Settlement{}, err
	}
	return botcontract.Settlement{AlreadyPaid: result.AlreadyPaid}, nil
}

var _ botcontract.PaymentService = (*VendorPaymentService)(nil)

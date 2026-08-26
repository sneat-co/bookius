// Copyright 2026 Sneat
// Package botapp exposes Bookius application services tailored for bot delivery.
package botapp

import (
	"context"

	"github.com/sneat-co/bookius/backend/facade4bookius"
	botcontract "github.com/sneat-co/sneat-ext-contracts/bookius/botapp"
)

// FacadeVendorManagementService adapts the Bookius facade to the neutral bot
// application service. It is constructed by the host composition root after
// that root has selected the database implementation.
type FacadeVendorManagementService struct {
	facade *facade4bookius.Facade
}

// NewFacadeVendorManagementService returns the facade-backed bot service.
func NewFacadeVendorManagementService(facade *facade4bookius.Facade) *FacadeVendorManagementService {
	return &FacadeVendorManagementService{facade: facade}
}

// GetVendorBotView returns a delivery-safe representation of a vendor bot.
func (s *FacadeVendorManagementService) GetVendorBotView(ctx context.Context, code string) (botcontract.VendorBotView, error) {
	v, err := s.facade.GetVendorBotView(ctx, code)
	if err != nil {
		return botcontract.VendorBotView{}, err
	}
	return botcontract.VendorBotView{
		Code:               v.Code,
		Title:              v.Title,
		Enabled:            v.Enabled,
		OwnerUserID:        v.OwnerUserID,
		PaymentsConfigured: v.PaymentsConfigured,
	}, nil
}

// SetProviderToken stores an opaque provider-token reference for a vendor bot.
func (s *FacadeVendorManagementService) SetProviderToken(ctx context.Context, code, providerTokenRef string) error {
	return s.facade.SetProviderToken(ctx, code, providerTokenRef)
}

var _ botcontract.VendorManagementService = (*FacadeVendorManagementService)(nil)

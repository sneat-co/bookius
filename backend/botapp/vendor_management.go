// Copyright 2026 Sneat
// Package botapp exposes Bookius application services tailored for bot delivery.
package botapp

import (
	"context"

	"github.com/sneat-co/bookius/backend/facade4bookius"
)

// VendorBotView is the delivery-safe vendor-bot projection. It intentionally
// omits persistence records and secret references.
type VendorBotView struct {
	Code               string
	Title              string
	Enabled            bool
	OwnerUserID        string
	PaymentsConfigured bool
}

// VendorManagementService is the Bookius capability required by the hosted
// vendor-bot management UI. Delivery adapters depend on this interface rather
// than a database, facade constructor, or persistence model.
type VendorManagementService interface {
	GetVendorBotView(context.Context, string) (VendorBotView, error)
	SetProviderToken(context.Context, string, string) error
}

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
func (s *FacadeVendorManagementService) GetVendorBotView(ctx context.Context, code string) (VendorBotView, error) {
	v, err := s.facade.GetVendorBotView(ctx, code)
	if err != nil {
		return VendorBotView{}, err
	}
	return VendorBotView{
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

var _ VendorManagementService = (*FacadeVendorManagementService)(nil)

// Copyright 2026 Sneat
package botapp

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/bookius/backend/facade4bookius"
	botcontract "github.com/sneat-co/sneat-ext-contracts/bookius/botapp"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestFacadeVendorManagementService_UsesDeliverySafeView(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	facade := facade4bookius.NewFacade(sneatcoretesting.NewMemoryDB(), facade4bookius.Options{})
	if err := facade.RegisterVendorBot(ctx, facade4bookius.RegisterVendorBotRequest{
		Code: "AcmePayBot", Title: "Acme Pay", BotTokenRef: "bot-token", OwnerUserID: "owner-1",
	}); err != nil {
		t.Fatalf("RegisterVendorBot: %v", err)
	}

	service := NewFacadeVendorManagementService(facade)
	view, err := service.GetVendorBotView(ctx, "AcmePayBot")
	if err != nil {
		t.Fatalf("GetVendorBotView: %v", err)
	}
	if view.Code != "AcmePayBot" || view.Title != "Acme Pay" || view.OwnerUserID != "owner-1" || !view.Enabled || view.PaymentsConfigured {
		t.Fatalf("unexpected view: %+v", view)
	}

	if err := service.SetProviderToken(ctx, view.Code, "enc:provider-token"); err != nil {
		t.Fatalf("SetProviderToken: %v", err)
	}
	view, err = service.GetVendorBotView(ctx, view.Code)
	if err != nil {
		t.Fatalf("GetVendorBotView after update: %v", err)
	}
	if !view.PaymentsConfigured {
		t.Fatalf("PaymentsConfigured = false after setting token: %+v", view)
	}
}

func TestFacadeVendorManagementService_UnknownBot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	service := NewFacadeVendorManagementService(facade4bookius.NewFacade(sneatcoretesting.NewMemoryDB(), facade4bookius.Options{}))
	if view, err := service.GetVendorBotView(ctx, "Missing"); !errors.Is(err, facade4bookius.ErrVendorBotNotFound) || view != (botcontract.VendorBotView{}) {
		t.Fatalf("view = %+v, %v", view, err)
	}
	if err := service.SetProviderToken(ctx, "Missing", "STRIPE"); !errors.Is(err, facade4bookius.ErrVendorBotNotFound) {
		t.Fatalf("SetProviderToken: %v", err)
	}
}

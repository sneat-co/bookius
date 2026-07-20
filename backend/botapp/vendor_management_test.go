// Copyright 2026 Sneat
package botapp

import (
	"context"
	"testing"

	"github.com/sneat-co/bookius/backend/facade4bookius"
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

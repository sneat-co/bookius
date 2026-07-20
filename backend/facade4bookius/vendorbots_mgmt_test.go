package facade4bookius

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestRegisterWithoutProviderThenConnect(t *testing.T) {
	ctx := context.Background()
	f := NewFacade(sneatcoretesting.NewMemoryDB(), Options{})

	// Register a vendor bot WITHOUT a provider token (payments to be set up later).
	if err := f.RegisterVendorBot(ctx, RegisterVendorBotRequest{
		Code: "AcmeEscapeBot", Title: "Acme Escape", BotTokenRef: "bt",
		VendorSpaceID: "company~acme", OwnerUserID: "owner1",
	}); err != nil {
		t.Fatalf("register without provider: %v", err)
	}
	bot, err := f.GetVendorBot(ctx, "AcmeEscapeBot")
	if err != nil {
		t.Fatal(err)
	}
	if bot.PaymentsConfigured() {
		t.Fatal("payments should be unconfigured after registration without a provider token")
	}
	if bot.OwnerUserID != "owner1" {
		t.Fatalf("owner = %q, want owner1", bot.OwnerUserID)
	}

	// Connect payments via the setup step.
	if err = f.SetProviderToken(ctx, "AcmeEscapeBot", "projects/x/secrets/acme-stripe/versions/latest"); err != nil {
		t.Fatalf("SetProviderToken: %v", err)
	}
	bot, _ = f.GetVendorBot(ctx, "AcmeEscapeBot")
	if !bot.PaymentsConfigured() {
		t.Fatal("payments should be configured after SetProviderToken")
	}

	// Disconnect.
	if err = f.SetProviderToken(ctx, "AcmeEscapeBot", ""); err != nil {
		t.Fatalf("disconnect: %v", err)
	}
	bot, _ = f.GetVendorBot(ctx, "AcmeEscapeBot")
	if bot.PaymentsConfigured() {
		t.Fatal("payments should be unconfigured after disconnect")
	}

	// SetProviderToken on an unknown bot.
	if err = f.SetProviderToken(ctx, "NoSuchBot", "ref"); !errors.Is(err, ErrVendorBotNotFound) {
		t.Fatalf("unknown bot = %v, want ErrVendorBotNotFound", err)
	}
}

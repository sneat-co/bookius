package facade4bookius

import (
	"context"
	"errors"
	"testing"

	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestGetVendorBotBySpace(t *testing.T) {
	ctx := context.Background()
	f := NewFacade(sneatcoretesting.NewMemoryDB(), Options{})

	mustRegister := func(code, space string) {
		if err := f.RegisterVendorBot(ctx, RegisterVendorBotRequest{
			Code: code, Title: code, BotTokenRef: "bt", ProviderTokenRef: "pt", VendorSpaceID: space,
		}); err != nil {
			t.Fatalf("register %s: %v", code, err)
		}
	}
	mustRegister("AcmeEscapeBot", "company~acme")
	mustRegister("OtherBot", "company~other")

	got, err := f.GetVendorBotBySpace(ctx, "company~acme")
	if err != nil {
		t.Fatalf("GetVendorBotBySpace: %v", err)
	}
	if got.Code != "AcmeEscapeBot" {
		t.Fatalf("got %s, want AcmeEscapeBot", got.Code)
	}
	resolved, ok, err := f.ResolveVendorBotBySpace(ctx, "company~acme")
	if err != nil || !ok || resolved.Code != "AcmeEscapeBot" {
		t.Fatalf("ResolveVendorBotBySpace = (%+v, %v, %v)", resolved, ok, err)
	}

	if _, err = f.GetVendorBotBySpace(ctx, "company~nobody"); !errors.Is(err, ErrVendorBotNotFound) {
		t.Fatalf("unknown space = %v, want ErrVendorBotNotFound", err)
	}
	if _, ok, err = f.ResolveVendorBotBySpace(ctx, "company~nobody"); err != nil || ok {
		t.Fatalf("ResolveVendorBotBySpace unknown = (ok=%v, err=%v)", ok, err)
	}
	if _, err = f.GetVendorBotBySpace(ctx, ""); !errors.Is(err, ErrVendorBotNotFound) {
		t.Fatalf("empty space = %v, want ErrVendorBotNotFound", err)
	}

	// A disabled bot linked to the space is not returned.
	if err = f.SetVendorBotEnabled(ctx, "AcmeEscapeBot", false); err != nil {
		t.Fatal(err)
	}
	if _, err = f.GetVendorBotBySpace(ctx, "company~acme"); !errors.Is(err, ErrVendorBotNotFound) {
		t.Fatalf("disabled bot returned; err = %v, want ErrVendorBotNotFound", err)
	}
}

// Copyright (c) Sneat Co.
package api4bookius

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/bookius/backend/facade4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type contactIdentity struct{ verified, valid bool }

func (c contactIdentity) UserID(context.Context, string) (string, bool) {
	return "visitor-uid", c.valid
}
func (c contactIdentity) VerifiedEmail(context.Context, string) (string, string, bool, bool) {
	return "visitor-uid", "visitor@example.com", c.verified, c.valid
}
func confirmationHTTPFixture(t *testing.T, identity Identity) (http.Handler, *facade4bookius.Facade, map[string]any) {
	t.Helper()
	now := time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)
	f := facade4bookius.NewFacade(sneatcoretesting.NewMemoryDB(), facade4bookius.Options{Now: func() time.Time { return now }})
	slot := models4bookius.BookingSlot{Start: now.Add(2 * time.Hour), End: now.Add(2*time.Hour + 20*time.Minute), Timezone: "Europe/Dublin"}
	if e := f.PublishPublicPage(context.Background(), "owner", facade4bookius.PublishPublicPageRequest{SpaceID: "space-1", Handle: "alex", DisplayName: "Alex", DurationMinutes: 20, Timezone: "Europe/Dublin", Slots: []models4bookius.BookingSlot{slot}}); e != nil {
		t.Fatal(e)
	}
	body := map[string]any{"handle": "alex", "spaceID": "space-1", "bookingTypeID": "personal-alex", "requestID": strings.Repeat("a", 64), "requestedSlot": map[string]string{"start": slot.Start.Format(time.RFC3339), "end": slot.End.Format(time.RFC3339), "timezone": "Europe/Dublin"}, "visitorName": "Visitor", "visitorEmail": "visitor@example.com", "subject": "Public topic", "message": "PRIVATE_CONTEXT", "userID": "forged-uid", "emailVerified": true}
	return NewHandler(func(context.Context) (*facade4bookius.Facade, error) { return f, nil }, identity, nil), f, body
}
func TestEveryPersonalCreatePathUsesTrustedContactProof(t *testing.T) {
	for _, path := range []string{PublicBookingCreatePath, BookingsCreatePath} {
		for _, verified := range []bool{false, true} {
			t.Run(path+map[bool]string{true: "verified", false: "unverified"}[verified], func(t *testing.T) {
				h, f, body := confirmationHTTPFixture(t, contactIdentity{verified: verified, valid: true})
				response := post(t, h, path, body, "token")
				if response.Code != 201 {
					t.Fatalf("create %d %s", response.Code, response.Body.String())
				}
				var result struct {
					ID    string `json:"id"`
					State string `json:"state"`
				}
				if e := json.Unmarshal(response.Body.Bytes(), &result); e != nil {
					t.Fatal(e)
				}
				expected := "awaiting-confirmation"
				if verified {
					expected = "confirmed"
				}
				if result.State != expected {
					t.Fatalf("untrusted contact bypassed lifecycle: %s", response.Body.String())
				}
				saved, e := f.GetBooking(context.Background(), "space-1", result.ID)
				if e != nil {
					t.Fatal(e)
				}
				if verified && saved.UserID != "visitor-uid" || !verified && saved.UserID != "" {
					t.Fatalf("forged UID accepted %+v", saved)
				}
				reference := post(t, h, PublicConfirmationGetPath, map[string]string{"handle": "alex", "reference": result.ID}, "")
				if reference.Code != 200 || strings.Contains(reference.Body.String(), "visitor@example.com") || strings.Contains(reference.Body.String(), "PRIVATE_CONTEXT") || strings.Contains(reference.Body.String(), "forged") {
					t.Fatalf("reference leaked %s", reference.Body.String())
				}
			})
		}
	}
}
func TestDisabledOrInvalidSignedInContactCannotCreatePersonalBooking(t *testing.T) {
	h, f, body := confirmationHTTPFixture(t, contactIdentity{valid: false})
	response := post(t, h, PublicBookingCreatePath, body, "invalid-token")
	if response.Code != 401 {
		t.Fatalf("invalid account accepted %d", response.Code)
	}
	bookings, e := f.OwnerBookings(context.Background(), "owner", "alex")
	if e != nil || len(bookings) != 0 {
		t.Fatal("invalid account created reservation")
	}
}
func TestUpcomingRequiresVerifiedIdentityWithoutHostSpaceMembership(t *testing.T) {
	h, _, body := confirmationHTTPFixture(t, contactIdentity{verified: true, valid: true})
	if response := post(t, h, PublicBookingCreatePath, body, "token"); response.Code != 201 {
		t.Fatal(response.Body.String())
	}
	list := post(t, h, UpcomingBookingsPath, map[string]any{}, "token")
	if list.Code != 200 || !strings.Contains(list.Body.String(), "Public topic") || strings.Contains(list.Body.String(), "visitor@example.com") || strings.Contains(list.Body.String(), "PRIVATE_CONTEXT") {
		t.Fatalf("upcoming %d %s", list.Code, list.Body.String())
	}
	unverified := h.(Handler)
	unverified.identity = contactIdentity{valid: true}
	if response := post(t, unverified, UpcomingBookingsPath, map[string]any{}, "token"); response.Code != 401 {
		t.Fatal("unverified upcoming access")
	}
}
func TestFinaliseIgnoresClientIdentityAndRequiresMatchingVerifiedAccount(t *testing.T) {
	h, _, body := confirmationHTTPFixture(t, contactIdentity{verified: false, valid: true})
	created := post(t, h, PublicBookingCreatePath, body, "")
	var result struct {
		ID string `json:"id"`
	}
	if e := json.Unmarshal(created.Body.Bytes(), &result); e != nil {
		t.Fatal(e)
	}
	unverified := post(t, h, BookingFinalisePath, map[string]any{"handle": "alex", "reference": result.ID, "email": "visitor@example.com", "emailVerified": true, "userID": "forged"}, "token")
	if unverified.Code != 401 {
		t.Fatal("client body forged verification")
	}
	authenticated := h.(Handler)
	authenticated.identity = contactIdentity{verified: true, valid: true}
	finalised := post(t, authenticated, BookingFinalisePath, map[string]string{"handle": "alex", "reference": result.ID}, "token")
	if finalised.Code != 200 || !strings.Contains(finalised.Body.String(), `"state":"confirmed"`) {
		t.Fatalf("verified finalise %d %s", finalised.Code, finalised.Body.String())
	}
}

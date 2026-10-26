package facade4bookius

import (
	"context"
	"testing"
	"time"
)

// A signed-in booker is identified by UserID, so demanding a visitor email as
// well forces every calling product to collect a contact detail the account
// already has. The email stays required for anonymous visitor bookings, which
// are the only case where it is the sole way to reach the booker.
func TestCreateBooking_SignedInBookerNeedsNoVisitorEmail(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	bt, err := f.CreateBookingType(ctx, bookingTypeRequest("table-3"))
	if err != nil {
		t.Fatalf("CreateBookingType: %v", err)
	}

	b, err := f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID,
		RequestedSlot: slot(time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC)),
		UserID:        "user-ada",
		VisitorName:   "Ada",
	})
	if err != nil {
		t.Fatalf("a signed-in booking without an email must be accepted: %v", err)
	}
	if b.UserID != "user-ada" {
		t.Errorf("UserID = %q, want user-ada", b.UserID)
	}
}

func TestCreateBooking_AnonymousBookerStillNeedsAValidEmail(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	bt, _ := f.CreateBookingType(ctx, bookingTypeRequest("table-3"))
	when := slot(time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC))

	if _, err := f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID, RequestedSlot: when, VisitorName: "Ada",
	}); err == nil {
		t.Error("an anonymous booking with no email was accepted")
	}
	if _, err := f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID, RequestedSlot: when, VisitorName: "Ada", VisitorEmail: "not-an-email",
	}); err == nil {
		t.Error("an anonymous booking with a malformed email was accepted")
	}
}

// A signed-in booker who does supply an email must still supply a usable one.
func TestCreateBooking_SignedInBookerStillValidatesASuppliedEmail(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	bt, _ := f.CreateBookingType(ctx, bookingTypeRequest("table-3"))
	if _, err := f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID,
		RequestedSlot: slot(time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC)),
		UserID:        "user-ada", VisitorName: "Ada", VisitorEmail: "nonsense",
	}); err == nil {
		t.Error("a malformed email was accepted because a UserID was present")
	}
}

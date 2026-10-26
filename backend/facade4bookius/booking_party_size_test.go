package facade4bookius

import (
	"context"
	"testing"
	"time"

	"github.com/strongo/validation"
)

// TestCreateBooking_PartySizeRoundTrip is the invariant a table booking needs:
// "a booking is a capacity hold WITH a party size" (decision 0005 §5). A party
// size that the create accepted but a read could not return would leave a venue
// holding a table for an unknown number of people.
func TestCreateBooking_PartySizeRoundTrip(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()
	bt, err := f.CreateBookingType(ctx, bookingTypeRequest("table-party"))
	if err != nil {
		t.Fatal(err)
	}
	req := bookingRequest(bt.ID, "ada", now.Add(time.Hour))
	req.PartySize = 5
	created, err := f.CreateBooking(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if created.PartySize != 5 {
		t.Fatalf("created.PartySize = %d, want 5", created.PartySize)
	}
	loaded, err := f.GetBooking(ctx, "space-1", created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.PartySize != 5 {
		t.Fatalf("loaded.PartySize = %d, want 5", loaded.PartySize)
	}
}

// TestCreateBooking_PartySizeIsOptional keeps the field additive: every caller
// that predates it (an anonymous visitor booking a consultation slot) must keep
// working, with 0 meaning "unspecified".
func TestCreateBooking_PartySizeIsOptional(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()
	bt, err := f.CreateBookingType(ctx, bookingTypeRequest("table-no-party"))
	if err != nil {
		t.Fatal(err)
	}
	created, err := f.CreateBooking(ctx, bookingRequest(bt.ID, "grace", now.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if created.PartySize != 0 {
		t.Fatalf("created.PartySize = %d, want 0 (unspecified)", created.PartySize)
	}
}

func TestCreateBooking_RejectsNegativePartySize(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()
	bt, err := f.CreateBookingType(ctx, bookingTypeRequest("table-bad-party"))
	if err != nil {
		t.Fatal(err)
	}
	req := bookingRequest(bt.ID, "hedy", now.Add(time.Hour))
	req.PartySize = -1
	if _, err = f.CreateBooking(ctx, req); err == nil {
		t.Fatal("expected a validation error for a negative party size")
	} else if !validation.IsValidationError(err) {
		t.Fatalf("expected a validation error, got %v", err)
	}
}

// TestListBookings_ReturnPartySize covers the list read path as well as the
// single-record read: GameTable's availability view reads bookings back through
// ListBookingsForSlotRange, and a party size dropped there is a party size the
// venue never sees.
func TestListBookings_ReturnPartySize(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()
	bt, err := f.CreateBookingType(ctx, bookingTypeRequest("table-list-party"))
	if err != nil {
		t.Fatal(err)
	}
	start := now.Add(time.Hour)
	req := bookingRequest(bt.ID, "ada", start)
	req.UserID = "user-1"
	req.PartySize = 3
	if _, err = f.CreateBooking(ctx, req); err != nil {
		t.Fatal(err)
	}
	inRange, err := f.ListBookingsForSlotRange(ctx, "space-1", bt.ID, start.Add(-time.Hour), start.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(inRange) != 1 || inRange[0].PartySize != 3 {
		t.Fatalf("ListBookingsForSlotRange party size = %+v, want one booking of 3", inRange)
	}
	byUser, err := f.ListBookingsByUser(ctx, "space-1", "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(byUser) != 1 || byUser[0].PartySize != 3 {
		t.Fatalf("ListBookingsByUser party size = %+v, want one booking of 3", byUser)
	}
}

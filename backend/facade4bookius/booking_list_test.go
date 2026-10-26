package facade4bookius

import (
	"context"
	"testing"
	"time"
)

func bookAt(t *testing.T, f *Facade, btID, name, userID string, start time.Time) Booking {
	t.Helper()
	b, err := f.CreateBooking(context.Background(), CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: btID,
		RequestedSlot: slot(start),
		VisitorName:   name,
		VisitorEmail:  name + "@example.com",
		UserID:        userID,
	})
	if err != nil {
		t.Fatalf("CreateBooking(%s): %v", name, err)
	}
	return b
}

// Sneat products book as signed-in users, so a booking must be able to carry
// the responsible user and be found by them — "my reservations" is the flow.
func TestCreateBooking_PersistsTheOptionalUserID(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	bt, _ := f.CreateBookingType(ctx, bookingTypeRequest("table-3"))
	b := bookAt(t, f, bt.ID, "ada", "user-ada", time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC))

	got, err := f.GetBooking(ctx, "space-1", b.ID)
	if err != nil {
		t.Fatalf("GetBooking: %v", err)
	}
	if got.UserID != "user-ada" {
		t.Errorf("UserID = %q, want user-ada", got.UserID)
	}
}

// UserID stays optional: anonymous visitor bookings are Bookius' original case
// and must keep working.
func TestCreateBooking_UserIDRemainsOptional(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	bt, _ := f.CreateBookingType(ctx, bookingTypeRequest("table-3"))
	if _, err := f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID,
		RequestedSlot: slot(time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC)),
		VisitorName:   "Ada",
		VisitorEmail:  "ada@example.com",
	}); err != nil {
		t.Errorf("a booking without a UserID must still be accepted: %v", err)
	}
}

func TestListBookingsByUser_ReturnsOnlyThatUsersBookings(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	t3, _ := f.CreateBookingType(ctx, bookingTypeRequest("table-3"))
	t4, _ := f.CreateBookingType(ctx, bookingTypeRequest("table-4"))

	bookAt(t, f, t3.ID, "ada", "user-ada", time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC))
	bookAt(t, f, t4.ID, "ada2", "user-ada", time.Date(2026, 9, 8, 19, 0, 0, 0, time.UTC))
	bookAt(t, f, t4.ID, "grace", "user-grace", time.Date(2026, 9, 9, 19, 0, 0, 0, time.UTC))

	got, err := f.ListBookingsByUser(ctx, "space-1", "user-ada")
	if err != nil {
		t.Fatalf("ListBookingsByUser: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d bookings, want 2: %+v", len(got), got)
	}
	// Across booking types, and in chronological order.
	if !got[0].RequestedSlot.Start.Before(got[1].RequestedSlot.Start) {
		t.Errorf("bookings are not ordered by slot start: %v then %v",
			got[0].RequestedSlot.Start, got[1].RequestedSlot.Start)
	}
	for _, b := range got {
		if b.UserID != "user-ada" {
			t.Errorf("booking %s belongs to %q, not user-ada", b.ID, b.UserID)
		}
	}
}

// A cancelled booking is not one of my reservations, and an empty userID must
// never match the anonymous bookings that have no user at all.
func TestListBookingsByUser_ExcludesCancelledAndNeverMatchesEmpty(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	bt, _ := f.CreateBookingType(ctx, bookingTypeRequest("table-3"))
	keep := bookAt(t, f, bt.ID, "ada", "user-ada", time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC))
	drop := bookAt(t, f, bt.ID, "ada2", "user-ada", time.Date(2026, 9, 8, 19, 0, 0, 0, time.UTC))
	// An anonymous booking with no UserID at all.
	if _, err := f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID,
		RequestedSlot: slot(time.Date(2026, 9, 9, 19, 0, 0, 0, time.UTC)),
		VisitorName:   "Anon", VisitorEmail: "anon@example.com",
	}); err != nil {
		t.Fatalf("anonymous CreateBooking: %v", err)
	}

	if err := f.CancelBooking(ctx, "space-1", drop.ID); err != nil {
		t.Fatalf("CancelBooking: %v", err)
	}

	got, err := f.ListBookingsByUser(ctx, "space-1", "user-ada")
	if err != nil {
		t.Fatalf("ListBookingsByUser: %v", err)
	}
	if len(got) != 1 || got[0].ID != keep.ID {
		t.Errorf("got %+v, want only the live booking %s", got, keep.ID)
	}

	empty, err := f.ListBookingsByUser(ctx, "space-1", "")
	if err != nil {
		t.Fatalf("ListBookingsByUser(\"\"): %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("an empty userID matched %d bookings; it must match none", len(empty))
	}
}

// Availability: what is booked on this table between these times. Cancelled
// bookings are excluded because they no longer occupy the table.
func TestListBookingsForSlotRange_ReturnsLiveBookingsInWindow(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	bt, _ := f.CreateBookingType(ctx, bookingTypeRequest("table-3"))
	other, _ := f.CreateBookingType(ctx, bookingTypeRequest("table-4"))

	inWindow := bookAt(t, f, bt.ID, "ada", "user-ada", time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC))
	cancelled := bookAt(t, f, bt.ID, "grace", "user-grace", time.Date(2026, 9, 7, 21, 0, 0, 0, time.UTC))
	bookAt(t, f, bt.ID, "hopper", "user-hopper", time.Date(2026, 9, 20, 19, 0, 0, 0, time.UTC)) // outside
	bookAt(t, f, other.ID, "other", "user-other", time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC)) // other table

	if err := f.CancelBooking(ctx, "space-1", cancelled.ID); err != nil {
		t.Fatalf("CancelBooking: %v", err)
	}

	from := time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)
	got, err := f.ListBookingsForSlotRange(ctx, "space-1", bt.ID, from, to)
	if err != nil {
		t.Fatalf("ListBookingsForSlotRange: %v", err)
	}
	if len(got) != 1 || got[0].ID != inWindow.ID {
		t.Errorf("got %+v, want only %s", got, inWindow.ID)
	}
}

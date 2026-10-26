package facade4bookius

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Cancelling must hand the slot back to the capacity authority. If it does not,
// a cancelled booking keeps a table held forever and the venue silently loses
// inventory — the failure is invisible until someone is turned away from an
// empty table.
func TestCancelBooking_ReleasesTheSlotForSomeoneElse(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	bt, err := f.CreateBookingType(ctx, bookingTypeRequest("table-3"))
	if err != nil {
		t.Fatalf("CreateBookingType: %v", err)
	}
	when := slot(time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC))

	first, err := f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID, RequestedSlot: when, VisitorName: "Ada", VisitorEmail: "ada@example.com",
	})
	if err != nil {
		t.Fatalf("first CreateBooking: %v", err)
	}

	// Capacity 1 by default, so the table is now held.
	if _, err = f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID, RequestedSlot: when, VisitorName: "Grace", VisitorEmail: "grace@example.com",
	}); !errors.Is(err, ErrBookingSlotFull) {
		t.Fatalf("second booking error = %v, want ErrBookingSlotFull", err)
	}

	if err = f.CancelBooking(ctx, "space-1", first.ID); err != nil {
		t.Fatalf("CancelBooking: %v", err)
	}

	// The whole point: the slot is free again.
	if _, err = f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID, RequestedSlot: when, VisitorName: "Grace", VisitorEmail: "grace@example.com",
	}); err != nil {
		t.Errorf("booking after cancellation failed — the slot was never released: %v", err)
	}
}

func TestCancelBooking_MarksTheBookingCancelled(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	bt, _ := f.CreateBookingType(ctx, bookingTypeRequest("table-3"))
	b, err := f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID,
		RequestedSlot: slot(time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC)),
		VisitorName:   "Ada", VisitorEmail: "ada@example.com",
	})
	if err != nil {
		t.Fatalf("CreateBooking: %v", err)
	}

	now = now.Add(time.Hour)
	if err = f.CancelBooking(ctx, "space-1", b.ID); err != nil {
		t.Fatalf("CancelBooking: %v", err)
	}

	got, err := f.GetBooking(ctx, "space-1", b.ID)
	if err != nil {
		t.Fatalf("GetBooking: %v", err)
	}
	if got.State != "cancelled" {
		t.Errorf("State = %q, want cancelled", got.State)
	}
	if !got.UpdatedAt.Equal(now) {
		t.Errorf("UpdatedAt = %v, want %v", got.UpdatedAt, now)
	}
}

// Cancelling twice must not double-release capacity, or one cancellation could
// free a slot another booking legitimately holds.
func TestCancelBooking_IsIdempotent(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	bt, _ := f.CreateBookingType(ctx, bookingTypeRequest("table-3"))
	when := slot(time.Date(2026, 9, 7, 19, 0, 0, 0, time.UTC))
	b, _ := f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID, RequestedSlot: when, VisitorName: "Ada", VisitorEmail: "ada@example.com",
	})

	if err := f.CancelBooking(ctx, "space-1", b.ID); err != nil {
		t.Fatalf("first CancelBooking: %v", err)
	}
	if err := f.CancelBooking(ctx, "space-1", b.ID); err != nil {
		t.Fatalf("second CancelBooking should be a no-op, got: %v", err)
	}

	// Someone took the freed slot; a third cancel of the old id must not evict them.
	replacement, err := f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID, RequestedSlot: when, VisitorName: "Grace", VisitorEmail: "grace@example.com",
	})
	if err != nil {
		t.Fatalf("replacement CreateBooking: %v", err)
	}
	if err = f.CancelBooking(ctx, "space-1", b.ID); err != nil {
		t.Fatalf("third CancelBooking: %v", err)
	}
	if _, err = f.CreateBooking(ctx, CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bt.ID, RequestedSlot: when, VisitorName: "Hopper", VisitorEmail: "hopper@example.com",
	}); !errors.Is(err, ErrBookingSlotFull) {
		t.Errorf("re-cancelling an already-cancelled booking evicted booking %s", replacement.ID)
	}
}

func TestCancelBooking_UnknownBookingIsNotFound(t *testing.T) {
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	err := f.CancelBooking(context.Background(), "space-1", "no-such-booking")
	if !errors.Is(err, ErrBookingNotFound) {
		t.Errorf("CancelBooking error = %v, want ErrBookingNotFound", err)
	}
}

func TestCancelBooking_RejectsAnEmptyID(t *testing.T) {
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	if err := f.CancelBooking(context.Background(), "space-1", "  "); err == nil {
		t.Error("CancelBooking accepted a blank id")
	}
}

func TestListBookingsForSlotRange_RejectsAnEmptyBookingType(t *testing.T) {
	now := time.Date(2026, 9, 1, 18, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)

	from := time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC)
	if _, err := f.ListBookingsForSlotRange(context.Background(), "space-1", "", from, from.Add(24*time.Hour)); err == nil {
		t.Error("ListBookingsForSlotRange accepted a blank bookingTypeID")
	}
}

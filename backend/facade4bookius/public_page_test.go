package facade4bookius

import (
	"context"
	"errors"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"testing"
	"time"
)

func TestPublicPageBooking(t *testing.T) {
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()
	req := PublishPublicPageRequest{SpaceID: "space-1", Handle: "alex", DisplayName: "Alex", Timezone: "Europe/Dublin", DurationMinutes: 60, Slots: []models4bookius.BookingSlot{slot(now.Add(time.Hour))}}
	if err := f.PublishPublicPage(ctx, "owner", req); err != nil {
		t.Fatal(err)
	}
	if err := f.PublishPublicPage(ctx, "stranger", req); !errors.Is(err, ErrHandleTaken) {
		t.Fatalf("handle takeover: %v", err)
	}
	alias := req
	alias.Handle = "alex-alias"
	if err := f.PublishPublicPage(ctx, "owner", alias); !errors.Is(err, ErrHandleTaken) {
		t.Fatalf("owner alias accepted: %v", err)
	}
	page, err := f.GetPublicPage(ctx, "alex")
	if err != nil || len(page.Slots) != 1 {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	booking := bookingRequest("ignored", "visitor", now.Add(2*time.Hour))
	if _, err = f.CreatePublicBooking(ctx, "alex", booking); err == nil {
		t.Fatal("unpublished slot accepted")
	}
	booking.RequestedSlot = req.Slots[0]
	made, err := f.CreatePublicBooking(ctx, "alex", booking)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := f.GetBooking(ctx, "space-1", made.ID)
	if err != nil || loaded.VisitorEmail != "visitor@example.com" {
		t.Fatalf("persistence: %+v %v", loaded, err)
	}
	if _, err = f.CreatePublicBooking(ctx, "alex", booking); !errors.Is(err, ErrBookingSlotFull) {
		t.Fatalf("double booking: %v", err)
	}
	page, err = f.GetPublicPage(ctx, "alex")
	if err != nil || len(page.Slots) != 0 {
		t.Fatalf("booked slot still available: %+v %v", page, err)
	}
	if _, err = f.OwnerBookings(ctx, "stranger", "alex"); !errors.Is(err, ErrHandleTaken) {
		t.Fatal("visitor data exposed")
	}
	list, err := f.OwnerBookings(ctx, "owner", "alex")
	if err != nil || len(list) != 1 {
		t.Fatalf("owner list: %+v %v", list, err)
	}
}

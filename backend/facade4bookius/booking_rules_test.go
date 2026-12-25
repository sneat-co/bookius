package facade4bookius

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/strongo/validation"
)

func TestCreateBookingTypeRejectsInvalidRequests(t *testing.T) {
	now := competitionNow
	f := newBookingTestFacade(&now)
	for name, invalidate := range map[string]func(*CreateBookingTypeRequest){
		"capacity":         func(r *CreateBookingTypeRequest) { r.Capacity = -1 },
		"slug":             func(r *CreateBookingTypeRequest) { r.Slug = "admin" },
		"confirmationMode": func(r *CreateBookingTypeRequest) { r.ConfirmationMode = "telepathy" },
	} {
		req := bookingTypeRequest("table-4")
		invalidate(&req)
		if err := ran(f.CreateBookingType(ctx, req)); !validation.IsValidationError(err) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	// None of them claimed the slug.
	must[BookingType](t)(f.CreateBookingType(ctx, bookingTypeRequest("table-4")))
}

// A slot target that forgot a booking must not stop its cancellation, nor lose
// the bookings it does know.
func TestCancelBookingForgottenByItsSlot(t *testing.T) {
	now := competitionNow
	f := newBookingTestFacade(&now)
	table := must[BookingType](t)(f.CreateBookingType(ctx, bookingTypeRequest("table-4")))
	b := must[Booking](t)(f.CreateBooking(ctx, bookingRequest(table.ID, "ann", now)))
	target := dal4bookius.NewBookingSlotTargetEntry("space-1", bookingSlotTargetKey(table.ID, b.RequestedSlot))
	others := map[string]bool{"someone-else": true}
	change(t, f.db, target.Record, func(d *models4bookius.BookingSlotTargetDbo) { d.OccupiedBookings = others })
	if err := f.CancelBooking(ctx, "space-1", b.ID); err != nil {
		t.Fatal(err)
	}
	if got := must[Booking](t)(f.GetBooking(ctx, "space-1", b.ID)).State; got != models4bookius.BookingStateCancelled {
		t.Fatalf("state = %s", got)
	}
	if err := f.db.Get(ctx, target.Record); err != nil || !reflect.DeepEqual(target.Data.OccupiedBookings, others) {
		t.Fatalf("target = %+v, %v", target.Data, err)
	}
}

func TestPublishPublicPageRejectsInvalidPages(t *testing.T) {
	now := competitionNow
	f := newBookingTestFacade(&now)
	start := now.Add(time.Hour)
	valid := func() PublishPublicPageRequest {
		return PublishPublicPageRequest{SpaceID: "space-1", Handle: "alex", DisplayName: "Alex", Timezone: "Europe/Dublin", DurationMinutes: 60, Slots: []models4bookius.BookingSlot{slot(start), slot(start.Add(time.Hour))}}
	}
	for name, invalidate := range map[string]func(*PublishPublicPageRequest){
		"space":              func(r *PublishPublicPageRequest) { r.SpaceID = "a/b" },
		"handle":             func(r *PublishPublicPageRequest) { r.Handle = "a" },
		"blank name":         func(r *PublishPublicPageRequest) { r.DisplayName = " " },
		"long name":          func(r *PublishPublicPageRequest) { r.DisplayName = strings.Repeat("n", 121) },
		"short meetings":     func(r *PublishPublicPageRequest) { r.DurationMinutes = 4 },
		"long meetings":      func(r *PublishPublicPageRequest) { r.DurationMinutes = 481 },
		"too many slots":     func(r *PublishPublicPageRequest) { r.Slots = make([]models4bookius.BookingSlot, 101) },
		"timezone":           func(r *PublishPublicPageRequest) { r.Timezone = "Mars/Olympus" },
		"past slot":          func(r *PublishPublicPageRequest) { r.Slots[0] = slot(now) },
		"slot duration":      func(r *PublishPublicPageRequest) { r.DurationMinutes = 30 },
		"overlapping slots":  func(r *PublishPublicPageRequest) { r.Slots[1] = slot(start.Add(59 * time.Minute)) },
		"anonymous (no uid)": nil,
	} {
		req, owner := valid(), "owner"
		if invalidate == nil {
			owner = ""
		} else {
			invalidate(&req)
		}
		if err := f.PublishPublicPage(ctx, owner, req); !validation.IsValidationError(err) {
			t.Errorf("%s: error = %v", name, err)
		}
		if err := ran(f.GetPublicPage(ctx, "alex")); !errors.Is(err, ErrPublicPageNotFound) {
			t.Fatalf("%s: page was published: %v", name, err)
		}
	}
	if err := f.PublishPublicPage(ctx, "owner", valid()); err != nil {
		t.Fatal(err)
	}
}

// The page index and the page itself have to agree on who owns the handle.
func TestPageOwnershipMismatches(t *testing.T) {
	w := newCalendarWorld(t)
	republish := PublishPublicPageRequest{SpaceID: "space-1", Handle: "alex", DisplayName: "Alex", Timezone: "Europe/Dublin", DurationMinutes: 45}
	if err := w.PublishPublicPage(ctx, "owner", republish); err != nil {
		t.Fatal(err)
	}
	// A length outside the standard ones stays offered.
	page := must[PublicPage](t)(w.GetPublicPage(ctx, "alex"))
	if page.DurationMinutes != 45 || !reflect.DeepEqual(page.DurationOptions, []int{10, 15, 20, 30, 60, 45}) || len(page.Slots) != 0 {
		t.Fatalf("page = %+v", page)
	}
	change(t, w.db, dal4bookius.NewBookingTypeEntry("space-1", "personal-alex").Record, func(b *models4bookius.BookingTypeDbo) { b.OwnerUserID = "other" })
	if err := w.PublishPublicPage(ctx, "owner", republish); !errors.Is(err, ErrHandleTaken) {
		t.Fatalf("republished over another owner's page: %v", err)
	}
	if err := ran(w.CreatePublicBooking(ctx, "alex", w.req)); !errors.Is(err, ErrPublicPageNotFound) {
		t.Fatalf("booked a page with a mismatched owner: %v", err)
	}
	if err := ran(w.OwnerBookings(ctx, "owner", "Not A Handle")); !errors.Is(err, ErrPublicPageNotFound) {
		t.Fatalf("malformed handle: %v", err)
	}
}

func TestVendorBotRecordsStayValid(t *testing.T) {
	now := competitionNow
	f := newBookingTestFacade(&now)
	invalid := registerBot
	invalid.Code = "acme-bot"
	if err := f.RegisterVendorBot(ctx, invalid); !validation.IsValidationError(err) {
		t.Fatalf("error = %v", err)
	}
	if err := ran(f.GetVendorBot(ctx, "acme-bot")); !errors.Is(err, ErrVendorBotNotFound) {
		t.Fatalf("invalid bot was registered: %v", err)
	}
	if err := f.RegisterVendorBot(ctx, registerBot); err != nil {
		t.Fatal(err)
	}
	stored := func() *models4bookius.VendorBotDbo {
		entry := dal4bookius.NewVendorBotEntry("AcmeBot")
		if err := f.db.Get(ctx, entry.Record); err != nil {
			t.Fatal(err)
		}
		return entry.Data
	}
	// A record from before titles were required, stored without validation.
	type legacyVendorBot models4bookius.VendorBotDbo
	legacy := legacyVendorBot(*stored())
	legacy.Title = ""
	putRecords(t, f.db, record.NewRecordWithData(dal4bookius.NewVendorBotEntry("AcmeBot").Key, &legacy))
	if err := f.SetProviderToken(ctx, "AcmeBot", "STRIPE"); !validation.IsValidationError(err) || stored().ProviderTokenRef != "" {
		t.Fatalf("error = %v, bot %+v", err, stored())
	}
}

package facade4bookius

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestBookingSpaceIsolationWithCollidingIDs(t *testing.T) {
	now := time.Now().UTC()
	f := NewFacade(sneatcoretesting.NewMemoryDB(), Options{Now: func() time.Time { return now }, NewID: func() string { return "shared" }})
	for _, space := range []string{"space-1", "space-2"} {
		req := bookingTypeRequest("same-slug")
		req.SpaceID = space
		req.EnforceNoOverlap = true
		typ, err := f.CreateBookingType(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		booking := bookingRequest(typ.ID, "visitor", now)
		booking.SpaceID = space
		booking.UserID = "same-user"
		if _, err := f.CreateBooking(t.Context(), booking); err != nil {
			t.Fatal(err)
		}
	}
	for _, space := range []string{"space-1", "space-2"} {
		if typ, err := f.GetBookingType(t.Context(), space, "shared"); err != nil || typ.SpaceID != space {
			t.Fatalf("type=%+v err=%v", typ, err)
		}
		if booking, err := f.GetBooking(t.Context(), space, "shared"); err != nil || booking.SpaceID != space {
			t.Fatalf("booking=%+v err=%v", booking, err)
		}
		if rows, err := f.ListBookingsByUser(t.Context(), space, "same-user"); err != nil || len(rows) != 1 || rows[0].SpaceID != space {
			t.Fatalf("list crossed space: %+v %v", rows, err)
		}
	}
	if err := f.CancelBooking(t.Context(), "space-1", "shared"); err != nil {
		t.Fatal(err)
	}
	f.newID = func() string { return "next" }
	req := bookingRequest("shared", "next", now)
	req.SpaceID = "space-2"
	if _, err := f.CreateBooking(t.Context(), req); !errors.Is(err, ErrBookingSlotFull) {
		t.Fatalf("foreign capacity released: %v", err)
	}
	req.SpaceID = "space-1"
	if _, err := f.CreateBooking(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if err := f.CancelBooking(t.Context(), "foreign", "shared"); !errors.Is(err, ErrBookingNotFound) {
		t.Fatalf("foreign cancel=%v", err)
	}
}

func TestBookingStoredOwnerMismatchAndLegacyRootsAreRejected(t *testing.T) {
	now := time.Now().UTC()
	f := newBookingTestFacade(&now)
	typ, err := f.CreateBookingType(t.Context(), bookingTypeRequest("scope"))
	if err != nil {
		t.Fatal(err)
	}
	entry := dal4bookius.NewBookingTypeEntry("space-1", typ.ID)
	*entry.Data = typ.BookingTypeDbo
	entry.Data.SpaceID = "foreign"
	if err := f.db.RunReadwriteTransaction(t.Context(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		if err := tx.Set(ctx, record.NewRecordWithData(record.NewKeyWithID("bookiusBookingTypes", "old"), &typ.BookingTypeDbo)); err != nil {
			return err
		}
		old := models4bookius.BookingDbo{SpaceID: "space-1", BookingTypeID: typ.ID, State: models4bookius.BookingStateConfirmed, UserID: "old-user", RequestedSlot: slot(now)}
		return tx.Set(ctx, record.NewRecordWithData(record.NewKeyWithID("bookiusBookings", "old"), &old))
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.GetBookingType(t.Context(), "space-1", typ.ID); !errors.Is(err, ErrBookingTypeNotFound) {
		t.Fatalf("corrupt owner read=%v", err)
	}
	if _, err := f.CreateBooking(t.Context(), bookingRequest(typ.ID, "visitor", now)); !errors.Is(err, ErrBookingTypeNotFound) {
		t.Fatalf("corrupt owner booked=%v", err)
	}
	if _, err := f.GetBookingType(t.Context(), "space-1", "old"); !errors.Is(err, ErrBookingTypeNotFound) {
		t.Fatal("old type fallback", err)
	}
	if _, err := f.GetBooking(t.Context(), "space-1", "old"); !errors.Is(err, ErrBookingNotFound) {
		t.Fatal("old booking fallback", err)
	}
	if rows, err := f.ListBookingsByUser(t.Context(), "space-1", "old-user"); err != nil || len(rows) != 0 {
		t.Fatal("old query fallback", rows, err)
	}
}

type scopedBookingQueryDB struct {
	dal.DB
	t      *testing.T
	parent string
	calls  int
}

func (db *scopedBookingQueryDB) ExecuteQueryToRecordsReader(ctx context.Context, q dal.Query) (dal.RecordsReader, error) {
	query := q.(dal.StructuredQuery)
	source := query.From().Base().(dal.CollectionRef)
	if source.Parent() == nil || source.Parent().String() != db.parent {
		db.t.Fatalf("unscoped query: %s", source.Path())
	}
	key := query.IntoRecord().Key()
	if key.Parent() == nil || key.Parent().String() != db.parent {
		db.t.Fatalf("unscoped result: %v", key)
	}
	db.calls++
	return db.DB.ExecuteQueryToRecordsReader(ctx, q)
}
func TestBookingAndVendorQueryParents(t *testing.T) {
	db := &scopedBookingQueryDB{DB: sneatcoretesting.NewMemoryDB(), t: t, parent: "spaces/space-1/ext/bookius"}
	f := NewFacade(db, Options{})
	if _, err := f.ListBookingsByUser(t.Context(), "space-1", "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ListBookingsForSlotRange(t.Context(), "space-1", "type", time.Time{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ListBookingsForSlotRangeByTypes(t.Context(), "space-1", []string{"type"}, time.Time{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	db.parent = "ext/bookius"
	if _, err := f.ListEnabledVendorBots(t.Context()); err != nil {
		t.Fatal(err)
	}
	if db.calls != 4 {
		t.Fatalf("queries checked=%d", db.calls)
	}
	for leaf, key := range map[string]*record.Key{"bookingTypes": dal4bookius.NewBookingTypeEntry("space-1", "id").Key, "bookings": dal4bookius.NewBookingEntry("space-1", "id").Key, "slotTargets": dal4bookius.NewBookingSlotTargetEntry("space-1", "id").Key, "bookingTypeLocks": dal4bookius.NewBookingTypeLockEntry("space-1", "id").Key} {
		if key.String() != "spaces/space-1/ext/bookius/"+leaf+"/id" {
			t.Fatal(key)
		}
	}
	if key := dal4bookius.NewVendorBotKey("vendor"); key.String() != "ext/bookius/vendorBots/vendor" {
		t.Fatal(key)
	}
}

func TestMalformedBookingScopeFailsBeforeDatabaseAccess(t *testing.T) {
	f := NewFacade(nil, Options{})
	for _, space := range []string{"", " ", "bad/space", "bad%2Fspace", " space-1", "space-1 ", ".", "..", "__reserved__", string([]byte{0xff})} {
		t.Run(space, func(t *testing.T) {
			typeReq := bookingTypeRequest("scope")
			typeReq.SpaceID = space
			if _, err := f.CreateBookingType(t.Context(), typeReq); err == nil {
				t.Fatal("type create accepted malformed scope")
			}
			req := bookingRequest("type", "visitor", time.Now())
			req.SpaceID = space
			if _, err := f.CreateBooking(t.Context(), req); err == nil {
				t.Fatal("booking create accepted malformed scope")
			}
			if _, err := f.GetBookingType(t.Context(), space, "type"); err == nil {
				t.Fatal("type read accepted malformed scope")
			}
			if _, err := f.ResolveBookingTypeIDBySlug(t.Context(), space, "slug"); err == nil {
				t.Fatal("slug read accepted malformed scope")
			}
			if _, err := f.GetBooking(t.Context(), space, "booking"); err == nil {
				t.Fatal("booking read accepted malformed scope")
			}
			if err := f.CancelBooking(t.Context(), space, "booking"); err == nil {
				t.Fatal("cancel accepted malformed scope")
			}
			if _, err := f.ListBookingsByUser(t.Context(), space, "user"); err == nil {
				t.Fatal("user list accepted malformed scope")
			}
			if _, err := f.ListBookingsForSlotRange(t.Context(), space, "type", time.Time{}, time.Now()); err == nil {
				t.Fatal("slot list accepted malformed scope")
			}
			if _, err := f.ListBookingsForSlotRangeByTypes(t.Context(), space, []string{"type"}, time.Time{}, time.Now()); err == nil {
				t.Fatal("types list accepted malformed scope")
			}
		})
	}
	for _, factory := range []func(){func() { dal4bookius.NewBookingTypeEntry("bad/space", "type") }, func() { dal4bookius.NewBookingEntry("bad/space", "booking") }, func() { dal4bookius.NewBookingSlotTargetEntry("bad/space", "slot") }, func() { dal4bookius.NewBookingTypeLockEntry("bad/space", "lock") }} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("factory constructed malformed scope")
				}
			}()
			factory()
		}()
	}
}

func TestBookingCorruptStoredOwnerCannotReadCancelOrUndercount(t *testing.T) {
	now := time.Now().UTC()
	f := newBookingTestFacade(&now)
	typ, err := f.CreateBookingType(t.Context(), bookingTypeRequest("booking-owner"))
	if err != nil {
		t.Fatal(err)
	}
	req := bookingRequest(typ.ID, "visitor", now)
	req.UserID = "user"
	booking, err := f.CreateBooking(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	entry := dal4bookius.NewBookingEntry("space-1", booking.ID)
	*entry.Data = booking.BookingDbo
	entry.Data.SpaceID = "foreign"
	if err := f.db.RunReadwriteTransaction(t.Context(), func(ctx context.Context, tx dal.ReadwriteTransaction) error { return tx.Set(ctx, entry.Record) }); err != nil {
		t.Fatal(err)
	}
	if _, err := f.GetBooking(t.Context(), "space-1", booking.ID); !errors.Is(err, ErrBookingNotFound) {
		t.Fatalf("foreign owner read: %v", err)
	}
	if err := f.CancelBooking(t.Context(), "space-1", booking.ID); !errors.Is(err, ErrBookingNotFound) {
		t.Fatalf("foreign owner cancel: %v", err)
	}
	if _, err := f.ListBookingsByUser(t.Context(), "space-1", "user"); err == nil {
		t.Fatal("corrupt scope was silently omitted from occupancy scan")
	}
	if err := f.db.Get(t.Context(), entry.Record); err != nil {
		t.Fatal(err)
	}
	if entry.Data.State != models4bookius.BookingStateConfirmed {
		t.Fatal("wrong-scope cancellation mutated booking")
	}
}

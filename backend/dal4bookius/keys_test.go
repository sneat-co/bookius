package dal4bookius

import (
	"testing"

	"github.com/dal-go/record"
)

// These paths are stored data: changing one orphans existing records.
func TestEntriesArePlacedAtTheirPaths(t *testing.T) {
	check := func(gotID, gotFullID string, key *record.Key, r record.Record, data any, wantFullID, wantPath string) {
		t.Helper()
		if gotID != "x" || gotFullID != wantFullID || key.String() != wantPath || r.Key() != key || r.Data() != data {
			t.Errorf("entry %q (%q) at %s, want %q at %s", gotID, gotFullID, key, wantFullID, wantPath)
		}
	}
	bookingType := NewBookingTypeEntry("space1", "x")
	check(bookingType.ID, bookingType.FullID, bookingType.Key, bookingType.Record, bookingType.Data, "space1:x", "spaces/space1/ext/bookius/bookingTypes/x")
	booking := NewBookingEntry("space1", "x")
	check(booking.ID, booking.FullID, booking.Key, booking.Record, booking.Data, "space1:x", "spaces/space1/ext/bookius/bookings/x")
	target := NewBookingSlotTargetEntry("space1", "x")
	check(target.ID, target.FullID, target.Key, target.Record, target.Data, "space1:x", "spaces/space1/ext/bookius/slotTargets/x")
	lock := NewBookingTypeLockEntry("space1", "x")
	check(lock.ID, lock.FullID, lock.Key, lock.Record, lock.Data, "space1:x", "spaces/space1/ext/bookius/bookingTypeLocks/x")
	entryTarget := NewCompetitionEntryTargetEntry("x")
	check(entryTarget.ID, entryTarget.FullID, entryTarget.Key, entryTarget.Record, entryTarget.Data, "x", "bookiusCompetitionEntryTargets/x")
	request := NewCompetitionEntryRequestEntry("x")
	check(request.ID, request.FullID, request.Key, request.Record, request.Data, "x", "bookiusCompetitionEntryRequests/x")
	reservation := NewCompetitionEntryReservationEntry("x")
	check(reservation.ID, reservation.FullID, reservation.Key, reservation.Record, reservation.Data, "x", "bookiusCompetitionEntryReservations/x")
	bot := NewVendorBotEntry("x")
	check(bot.ID, bot.FullID, bot.Key, bot.Record, bot.Data, "x", "ext/bookius/vendorBots/x")
}

func TestBookingSpaceIDCannotEscapeItsPath(t *testing.T) {
	if err := ValidateBookingSpaceID("space1"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "a/b", ".."} {
		if err := ValidateBookingSpaceID(id); err == nil {
			t.Errorf("%q accepted", id)
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("a key was built for %q", id)
				}
			}()
			BookingRootKey(id)
		}()
	}
}

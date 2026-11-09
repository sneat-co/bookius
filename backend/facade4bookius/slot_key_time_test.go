package facade4bookius

import (
	"testing"
	"time"

	"github.com/sneat-co/bookius/backend/models4bookius"
)

func TestBookingSlotTargetKey_IgnoresSubMicrosecondPrecision(t *testing.T) {
	start := time.Date(2026, 11, 9, 10, 0, 0, 123456789, time.UTC)
	nanos := models4bookius.BookingSlot{Start: start, End: start.Add(time.Hour)}
	micros := models4bookius.BookingSlot{Start: start.Truncate(time.Microsecond), End: start.Add(time.Hour).Truncate(time.Microsecond)}
	if a, b := bookingSlotTargetKey("t", nanos), bookingSlotTargetKey("t", micros); a != b {
		t.Fatalf("key differs after microsecond round-trip: %s vs %s", a, b)
	}
}

func TestSlotKeyTime_WholeSecondFormatUnchanged(t *testing.T) {
	ts := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	if got, want := slotKeyTime(ts), "2026-11-09T10:00:00.000000000Z"; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

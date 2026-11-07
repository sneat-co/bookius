package facade4bookius

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/strongo/validation"
)

func windowRequest(bookingTypeID, visitor string, start time.Time, d time.Duration) CreateBookingRequest {
	return CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bookingTypeID,
		RequestedSlot: models4bookius.BookingSlot{Start: start, End: start.Add(d)},
		VisitorName:   visitor,
		VisitorEmail:  visitor + "@example.com",
	}
}

// A caller that has lost the id it was handed — or crashed between claiming a
// slug and recording the id — must be able to find the booking type again.
// Without this the slug is claimed forever and the resource is permanently
// unprovisionable: CreateBookingType returns ErrBookingTypeSlugTaken and there
// is no way back to the id that took it.
func TestResolveBookingTypeIDBySlug_ReturnsTheClaimedID(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	created, err := f.CreateBookingType(ctx, bookingTypeRequest("table-7"))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := f.ResolveBookingTypeIDBySlug(ctx, "space-1", "table-7")
	if err != nil {
		t.Fatalf("ResolveBookingTypeIDBySlug: %v", err)
	}
	if resolved != created.ID {
		t.Errorf("resolved %q, want %q", resolved, created.ID)
	}
}

// Resolution is scoped per space: two venues may both have a "table-1".
func TestResolveBookingTypeIDBySlug_IsScopedToTheSpace(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	mine, err := f.CreateBookingType(ctx, bookingTypeRequest("table-1"))
	if err != nil {
		t.Fatal(err)
	}
	other := bookingTypeRequest("table-1")
	other.SpaceID = "space-2"
	theirs, err := f.CreateBookingType(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	if mine.ID == theirs.ID {
		t.Fatal("two spaces produced the same booking type id")
	}

	got, err := f.ResolveBookingTypeIDBySlug(ctx, "space-2", "table-1")
	if err != nil {
		t.Fatal(err)
	}
	if got != theirs.ID {
		t.Errorf("resolved %q, want space-2's %q", got, theirs.ID)
	}
}

func TestResolveBookingTypeIDBySlug_UnknownSlugIsNotFound(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	if _, err := f.ResolveBookingTypeIDBySlug(context.Background(), "space-1", "never-claimed"); !errors.Is(err, ErrBookingTypeNotFound) {
		t.Errorf("error = %v, want ErrBookingTypeNotFound", err)
	}
}

func TestResolveBookingTypeIDBySlug_RejectsEmptyInput(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()
	if _, err := f.ResolveBookingTypeIDBySlug(ctx, "", "table-1"); err == nil {
		t.Error("accepted an empty spaceID")
	}
	if _, err := f.ResolveBookingTypeIDBySlug(ctx, "space-1", ""); err == nil {
		t.Error("accepted an empty slug")
	}
}

// THE bug this guard closes. Capacity is keyed on the EXACT window, so two
// overlapping-but-different windows hash to two different capacity targets and
// both succeed — a capacity-1 resource (one table, one room, one chair) is
// double-booked with no refusal anywhere. EnforceNoOverlap makes "overlaps"
// and "contends" the same thing.
func TestCreateBooking_EnforceNoOverlap_RejectsAnOverlappingWindow(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	req := bookingTypeRequest("table-overlap")
	req.EnforceNoOverlap = true
	bt, err := f.CreateBookingType(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !bt.EnforceNoOverlap {
		t.Fatal("EnforceNoOverlap did not persist on the booking type")
	}

	start := now.Add(time.Hour)
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "ada", start, 3*time.Hour)); err != nil {
		t.Fatalf("first booking: %v", err)
	}

	overlapping := []struct {
		name   string
		offset time.Duration
		length time.Duration
	}{
		{"starts inside", time.Hour, 3 * time.Hour},
		{"ends inside", -time.Hour, 3 * time.Hour},
		{"contains", -time.Hour, 5 * time.Hour},
		{"contained by", time.Hour, time.Hour},
		{"identical", 0, 3 * time.Hour},
	}
	for _, tc := range overlapping {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.CreateBooking(ctx, windowRequest(bt.ID, "grace", start.Add(tc.offset), tc.length))
			if !errors.Is(err, ErrBookingSlotFull) {
				t.Errorf("error = %v, want ErrBookingSlotFull", err)
			}
		})
	}
}

// Touching windows do not overlap: a 18:00-21:00 hold must not block 21:00.
func TestCreateBooking_EnforceNoOverlap_AllowsAdjacentWindows(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	req := bookingTypeRequest("table-adjacent")
	req.EnforceNoOverlap = true
	bt, err := f.CreateBookingType(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	start := now.Add(time.Hour)
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "ada", start, 3*time.Hour)); err != nil {
		t.Fatalf("first booking: %v", err)
	}
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "grace", start.Add(3*time.Hour), 3*time.Hour)); err != nil {
		t.Errorf("an adjacent window must be bookable: %v", err)
	}
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "hedy", start.Add(-3*time.Hour), 3*time.Hour)); err != nil {
		t.Errorf("a preceding adjacent window must be bookable: %v", err)
	}
}

// A cancelled booking has released the resource, so it must stop blocking.
func TestCreateBooking_EnforceNoOverlap_IgnoresCancelledBookings(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	req := bookingTypeRequest("table-cancelled")
	req.EnforceNoOverlap = true
	bt, err := f.CreateBookingType(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	start := now.Add(time.Hour)
	first, err := f.CreateBooking(ctx, windowRequest(bt.ID, "ada", start, 3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.CancelBooking(ctx, "space-1", first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "grace", start.Add(time.Hour), 3*time.Hour)); err != nil {
		t.Errorf("a cancelled booking still blocked an overlapping window: %v", err)
	}
}

// The guard is scoped to one booking type: table 1 being busy says nothing
// about table 2.
func TestCreateBooking_EnforceNoOverlap_IsScopedToTheBookingType(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	mk := func(slug string) BookingType {
		req := bookingTypeRequest(slug)
		req.EnforceNoOverlap = true
		bt, err := f.CreateBookingType(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return bt
	}
	one, two := mk("table-one"), mk("table-two")
	start := now.Add(time.Hour)
	if _, err := f.CreateBooking(ctx, windowRequest(one.ID, "ada", start, 3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.CreateBooking(ctx, windowRequest(two.ID, "grace", start.Add(time.Hour), 3*time.Hour)); err != nil {
		t.Errorf("a hold on one booking type blocked another: %v", err)
	}
}

// Backward compatibility, stated as a test: a booking type that does not opt in
// keeps the old exact-window behaviour, overlaps included. Every caller that
// predates this field — the api4bookius HTTP path among them — is unaffected.
func TestCreateBooking_OverlapGuardIsOptIn(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	bt, err := f.CreateBookingType(ctx, bookingTypeRequest("table-legacy"))
	if err != nil {
		t.Fatal(err)
	}
	if bt.EnforceNoOverlap || bt.EnforceSlotDuration {
		t.Fatal("guards must default to off")
	}
	start := now.Add(time.Hour)
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "ada", start, 3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "grace", start.Add(time.Hour), 3*time.Hour)); err != nil {
		t.Errorf("without opting in, an overlapping window must still be accepted: %v", err)
	}
	// The exact-window capacity refusal still stands, opted in or not.
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "hedy", start, 3*time.Hour)); !errors.Is(err, ErrBookingSlotFull) {
		t.Errorf("exact-window capacity error = %v, want ErrBookingSlotFull", err)
	}
}

// DurationMinutes was validated at type creation and then never consulted,
// so a "60 minute consultation" booking type happily accepted a nine-hour
// window. Opt-in, so no existing caller changes.
func TestCreateBooking_EnforceSlotDuration(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	req := bookingTypeRequest("table-duration")
	req.DurationMinutes = 180
	req.EnforceSlotDuration = true
	bt, err := f.CreateBookingType(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !bt.EnforceSlotDuration {
		t.Fatal("EnforceSlotDuration did not persist")
	}

	start := now.Add(time.Hour)
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "ada", start, 3*time.Hour)); err != nil {
		t.Fatalf("a window of exactly the declared duration must be accepted: %v", err)
	}
	for _, wrong := range []time.Duration{2 * time.Hour, 4 * time.Hour, 181 * time.Minute} {
		if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "grace", start.Add(24*time.Hour), wrong)); err == nil {
			t.Errorf("a %v window was accepted against a 180-minute booking type", wrong)
		}
	}
}

// A confirmed booking whose slot target has gone missing is a bug state, not a
// routine one. Cancellation must still succeed — the caller asked for the
// booking to be cancelled and it is — but it must not pass silently.
func TestCancelBooking_ConfirmedBookingWithNoSlotTargetStillCancels(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	bt, err := f.CreateBookingType(ctx, bookingTypeRequest("table-bugstate"))
	if err != nil {
		t.Fatal(err)
	}
	booking, err := f.CreateBooking(ctx, bookingRequest(bt.ID, "ada", now.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}

	// Delete the capacity target behind the booking's back: the state a lost
	// write or a bad migration would leave.
	target := dal4bookius.NewBookingSlotTargetEntry("space-1", bookingSlotTargetKey("space-1", booking.BookingTypeID, booking.RequestedSlot))
	if err = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.Delete(ctx, target.Key)
	}); err != nil {
		t.Fatalf("deleting the slot target: %v", err)
	}

	if err = f.CancelBooking(ctx, "space-1", booking.ID); err != nil {
		t.Fatalf("CancelBooking: %v", err)
	}
	loaded, err := f.GetBooking(ctx, "space-1", booking.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.State != models4bookius.BookingStateCancelled {
		t.Errorf("state = %q, want cancelled", loaded.State)
	}
}

// One scan must answer for a whole set of resources: a venue building a floor
// view of twelve tables previously paid for twelve full collection scans.
func TestListBookingsForSlotRangeByTypes(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	mk := func(slug string) BookingType {
		bt, err := f.CreateBookingType(ctx, bookingTypeRequest(slug))
		if err != nil {
			t.Fatal(err)
		}
		return bt
	}
	one, two, three := mk("tbl-1"), mk("tbl-2"), mk("tbl-3")
	day := time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)

	for _, seed := range []struct {
		bt    BookingType
		start time.Time
	}{
		{one, day.Add(18 * time.Hour)},
		{two, day.Add(12 * time.Hour)},
		{three, day.Add(15 * time.Hour)},
		{one, day.Add(48 * time.Hour)}, // a different day
	} {
		if _, err := f.CreateBooking(ctx, windowRequest(seed.bt.ID, "ada", seed.start, time.Hour)); err != nil {
			t.Fatal(err)
		}
	}

	got, err := f.ListBookingsForSlotRangeByTypes(ctx, "space-1", []string{one.ID, two.ID}, day, day.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d bookings, want 2 (table three and the next day excluded): %+v", len(got), got)
	}
	// Ordered by slot start: table two's noon hold precedes table one's evening.
	if got[0].BookingTypeID != two.ID || got[1].BookingTypeID != one.ID {
		t.Errorf("got order %s,%s — want %s,%s (by slot start)",
			got[0].BookingTypeID, got[1].BookingTypeID, two.ID, one.ID)
	}
}

// "No resources" must never silently mean "every resource" — a caller that
// resolved an empty table set would otherwise render every other venue's holds.
func TestListBookingsForSlotRangeByTypes_EmptySetMatchesNothing(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	bt, err := f.CreateBookingType(ctx, bookingTypeRequest("tbl-lonely"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "ada", now.Add(time.Hour), time.Hour)); err != nil {
		t.Fatal(err)
	}
	for name, ids := range map[string][]string{
		"nil":        nil,
		"empty":      {},
		"only blank": {"", "   "},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := f.ListBookingsForSlotRangeByTypes(ctx, "space-1", ids, now, now.Add(48*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 0 {
				t.Errorf("got %d bookings, want none", len(got))
			}
		})
	}
}

// readLockSeq returns the contention document's Seq, or -1 when the document
// does not exist.
func readLockSeq(t *testing.T, f *Facade, bookingTypeID string) int64 {
	t.Helper()
	entry := dal4bookius.NewBookingTypeLockEntry("space-1", bookingTypeID)
	if err := f.db.Get(context.Background(), entry.Record); err != nil {
		if record.IsNotFound(err) {
			return -1
		}
		t.Fatalf("reading the booking type lock: %v", err)
	}
	return entry.Data.Seq
}

// Two goroutines racing for OVERLAPPING BUT DIFFERENT windows on one table.
//
// This is the case the exact-window capacity target cannot catch: the two
// bookings write different booking documents AND different slot-target
// documents, so without the contention document they share nothing to conflict
// on and both commit.
//
// NOTE ON WHAT THIS TEST PROVES. The in-memory dalgo backend tracks its read
// set at collection granularity, so it detects the phantom and would pass this
// test even with the guard removed. Firestore would not: its adapter routes
// queries through the plain client, never the transaction, so the overlap scan
// contributes nothing to the read set. That is exactly why the mechanism
// assertions below exist — they check the contention document is really read
// and written inside the transaction, which is the part that has to be true for
// production to behave like this test.
func TestCreateBooking_ConcurrentOverlappingWindowsCannotBothWin(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	req := bookingTypeRequest("table-race")
	req.EnforceNoOverlap = true
	bt, err := f.CreateBookingType(ctx, req)
	if err != nil {
		t.Fatal(err)
	}

	start := now.Add(time.Hour)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	// Deliberately DIFFERENT windows that overlap: 10:00-13:00 and 11:00-14:00.
	for i, offset := range []time.Duration{0, time.Hour} {
		wg.Add(1)
		go func(i int, offset time.Duration) {
			defer wg.Done()
			_, err := f.CreateBooking(ctx, windowRequest(bt.ID, fmt.Sprintf("racer%d", i), start.Add(offset), 3*time.Hour))
			results <- err
		}(i, offset)
	}
	wg.Wait()
	close(results)

	var succeeded, refused int
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, ErrBookingSlotFull):
			refused++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if succeeded != 1 || refused != 1 {
		t.Errorf("got %d succeeded and %d refused, want exactly one of each — the table was double-booked",
			succeeded, refused)
	}
}

// MECHANISM: the contention document must be written inside the booking's
// transaction, and only for booking types that opted in.
func TestCreateBooking_OverlapGuardWritesTheContentionDocument(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	guarded := bookingTypeRequest("table-guarded")
	guarded.EnforceNoOverlap = true
	withGuard, err := f.CreateBookingType(ctx, guarded)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := f.CreateBookingType(ctx, bookingTypeRequest("table-plain"))
	if err != nil {
		t.Fatal(err)
	}

	if seq := readLockSeq(t, f, withGuard.ID); seq != -1 {
		t.Errorf("a contention document existed before any booking (seq %d)", seq)
	}

	start := now.Add(time.Hour)
	if _, err = f.CreateBooking(ctx, windowRequest(withGuard.ID, "ada", start, 3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if seq := readLockSeq(t, f, withGuard.ID); seq != 1 {
		t.Errorf("contention seq = %d after one booking, want 1", seq)
	}
	// A second, non-overlapping booking bumps it again: every writer on this
	// booking type must touch the same document, or they cannot collide.
	if _, err = f.CreateBooking(ctx, windowRequest(withGuard.ID, "grace", start.Add(3*time.Hour), 3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if seq := readLockSeq(t, f, withGuard.ID); seq != 2 {
		t.Errorf("contention seq = %d after two bookings, want 2", seq)
	}

	// A booking type that did not opt in pays no contention cost at all.
	if _, err = f.CreateBooking(ctx, windowRequest(plain.ID, "hedy", start, 3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if seq := readLockSeq(t, f, plain.ID); seq != -1 {
		t.Errorf("a booking type without the guard got a contention document (seq %d)", seq)
	}
}

// MECHANISM: the contention bump must be part of the transaction, not a
// side-effect beside it. A refused booking must leave the document untouched —
// if the bump survived a failed attempt, it would be running outside the
// transaction and could not serialize anything.
func TestCreateBooking_RefusedBookingDoesNotBumpTheContentionDocument(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()

	req := bookingTypeRequest("table-rollback")
	req.EnforceNoOverlap = true
	bt, err := f.CreateBookingType(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	start := now.Add(time.Hour)
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "ada", start, 3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	before := readLockSeq(t, f, bt.ID)

	// Refused by the overlap guard.
	if _, err = f.CreateBooking(ctx, windowRequest(bt.ID, "grace", start.Add(time.Hour), 3*time.Hour)); !errors.Is(err, ErrBookingSlotFull) {
		t.Fatalf("expected ErrBookingSlotFull, got %v", err)
	}
	if after := readLockSeq(t, f, bt.ID); after != before {
		t.Errorf("contention seq moved from %d to %d on a REFUSED booking; the bump is not inside the transaction",
			before, after)
	}
}

// The guard and a capacity above 1 are contradictory: the guard would silently
// hold the type to one booking whatever capacity said.
func TestCreateBookingType_RejectsOverlapGuardWithCapacityAboveOne(t *testing.T) {
	now := time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	req := bookingTypeRequest("table-contradiction")
	req.EnforceNoOverlap = true
	req.Capacity = 6
	_, err := f.CreateBookingType(context.Background(), req)
	if err == nil {
		t.Fatal("accepted EnforceNoOverlap alongside capacity 6")
	}
	if !validation.IsValidationError(err) {
		t.Errorf("expected a validation error, got %v", err)
	}
	// Capacity 1 is the coherent combination and must still work.
	req.Capacity = 1
	if _, err = f.CreateBookingType(context.Background(), req); err != nil {
		t.Errorf("EnforceNoOverlap with capacity 1 was refused: %v", err)
	}
}

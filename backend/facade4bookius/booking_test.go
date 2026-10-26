package facade4bookius

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/sneat-co/sneat-go-core/slugs"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func newBookingTestFacade(now *time.Time) *Facade {
	var seq atomic.Int64
	return NewFacade(sneatcoretesting.NewMemoryDB(), Options{
		Now:   func() time.Time { return *now },
		NewID: func() string { return fmt.Sprintf("id-%d", seq.Add(1)) },
	})
}

func bookingTypeRequest(slug string) CreateBookingTypeRequest {
	return CreateBookingTypeRequest{
		SpaceID:         "space-1",
		Title:           "Table for 4",
		Slug:            slug,
		DurationMinutes: 60,
		TargetKind:      "table",
	}
}

func slot(start time.Time) models4bookius.BookingSlot {
	return models4bookius.BookingSlot{Start: start, End: start.Add(time.Hour)}
}

func bookingRequest(bookingTypeID, visitor string, start time.Time) CreateBookingRequest {
	return CreateBookingRequest{SpaceID: "space-1",
		BookingTypeID: bookingTypeID,
		RequestedSlot: slot(start),
		VisitorName:   visitor,
		VisitorEmail:  visitor + "@example.com",
	}
}

func TestCreateBookingType_HappyPath(t *testing.T) {
	now := time.Date(2026, 8, 17, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	bt, err := f.CreateBookingType(context.Background(), bookingTypeRequest("table-4"))
	if err != nil {
		t.Fatal(err)
	}
	if bt.ID == "" {
		t.Fatal("expected a generated ID")
	}
	if bt.Capacity != 1 {
		t.Fatalf("expected default capacity 1, got %d", bt.Capacity)
	}
	if bt.ConfirmationMode != models4bookius.BookingConfirmationAutomatic {
		t.Fatalf("expected default confirmation mode automatic, got %s", bt.ConfirmationMode)
	}
	if bt.CreatedAt != now || bt.UpdatedAt != now {
		t.Fatal("expected timestamps to be set from the clock")
	}
	loaded, err := f.GetBookingType(context.Background(), "space-1", bt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Slug != "table-4" {
		t.Fatalf("loaded slug = %s", loaded.Slug)
	}
}

func TestCreateBookingType_RejectsMissingFields(t *testing.T) {
	now := time.Now()
	f := newBookingTestFacade(&now)
	cases := []CreateBookingTypeRequest{
		{},
		{SpaceID: "space-1"},
		{SpaceID: "space-1", Title: "T"},
		{SpaceID: "space-1", Title: "T", Slug: "t"},
		{SpaceID: "space-1", Title: "T", Slug: "t", DurationMinutes: 30},
	}
	for i, req := range cases {
		if _, err := f.CreateBookingType(context.Background(), req); err == nil {
			t.Fatalf("case %d: expected validation error", i)
		}
	}
}

func TestCreateBookingType_DuplicateSlugInSameSpaceIsRejected(t *testing.T) {
	now := time.Now()
	f := newBookingTestFacade(&now)
	if _, err := f.CreateBookingType(context.Background(), bookingTypeRequest("table-4")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.CreateBookingType(context.Background(), bookingTypeRequest("table-4")); !errors.Is(err, ErrBookingTypeSlugTaken) {
		t.Fatalf("expected ErrBookingTypeSlugTaken, got %v", err)
	}
}

func TestCreateBookingType_SameSlugDifferentSpaceIsAllowed(t *testing.T) {
	now := time.Now()
	f := newBookingTestFacade(&now)
	req := bookingTypeRequest("table-4")
	if _, err := f.CreateBookingType(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	req.SpaceID = "space-2"
	if _, err := f.CreateBookingType(context.Background(), req); err != nil {
		t.Fatalf("expected slug reuse across spaces to succeed, got %v", err)
	}
}

// TestCreateBookingType_ClaimsSlugInSharedSlugsPackage proves the migration
// actually landed the claim in the shared sneat-go-core slugs package's own
// storage under spaces/{space}/ext/bookius/slugNamespaces/bookingType/claims, not just that the
// BookingTypeDbo's own Slug field got set. Before this migration there was
// no way to observe this independently of the hash-keyed legacy collection.
func TestCreateBookingType_ClaimsSlugInSharedSlugsPackage(t *testing.T) {
	now := time.Now()
	f := newBookingTestFacade(&now)
	bt, err := f.CreateBookingType(context.Background(), bookingTypeRequest("table-4"))
	if err != nil {
		t.Fatal(err)
	}
	info, err := slugs.Resolve(context.Background(), f.db, bookingTypeSlugNamespace(bt.SpaceID), "table-4")
	if err != nil {
		t.Fatal(err)
	}
	if info.TargetID != bt.ID {
		t.Fatalf("expected the claim to point at booking type %s, got %s", bt.ID, info.TargetID)
	}
	if info.TargetKind != bookingTypeSlugTargetKind {
		t.Fatalf("expected target kind %q, got %q", bookingTypeSlugTargetKind, info.TargetKind)
	}
}

// TestCreateBookingType_SlugClaimRollsBackWithTheBookingTypeOnTxFailure is
// the migration's central proof: slugs.Claim writes into the SAME
// transaction CreateBookingType uses for the type record, per Decision
// 0001's "claim-joins-the-caller-transaction" requirement. This forces the
// booking type's own insert to fail (by pre-planting a record at the ID the
// facade's deterministic test ID generator is about to hand out) AFTER the
// slug claim has already succeeded inside that same transaction, and proves
// the whole transaction rolls back together: no orphan claim survives to
// block a later, correct create from using the same slug.
//
// This test needs the buffered, commit-on-success transaction mode: every
// write inside a read-write transaction is deferred until the callback
// returns nil, which is what a real transactional backend (e.g. Firestore)
// does and what this test needs to observe, so that a later failure in the
// SAME transaction undoes an earlier write. sneat-go-core v0.66.6 made
// sneatcoretesting.NewMemoryDB() emulate exactly that (dalgo2memory's
// Firestore profile) by default, so this no longer needs a bespoke
// dalgo2memory construction — it uses the same helper as every other test in
// this file.
func TestCreateBookingType_SlugClaimRollsBackWithTheBookingTypeOnTxFailure(t *testing.T) {
	now := time.Now()
	var seq atomic.Int64
	db := sneatcoretesting.NewMemoryDB()
	f := NewFacade(db, Options{
		Now:   func() time.Time { return now },
		NewID: func() string { return fmt.Sprintf("id-%d", seq.Add(1)) },
	})
	// f's ID generator hands out "id-1" on its very first call, which is the
	// call CreateBookingType is about to make below. Planting a booking type
	// at that ID directly (bypassing CreateBookingType, so no slug is
	// claimed for it) makes CreateBookingType's own tx.Insert of the type
	// record collide, once slugs.Claim has already succeeded for "table-4".
	if err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := dal4bookius.NewBookingTypeEntry("space-1", "id-1")
		entry.Data.SpaceID = "space-1"
		entry.Data.Title = "Pre-existing"
		entry.Data.Slug = "pre-existing"
		entry.Data.DurationMinutes = 30
		entry.Data.TargetKind = "table"
		entry.Data.ConfirmationMode = models4bookius.BookingConfirmationAutomatic
		entry.Data.Capacity = 1
		return tx.Insert(ctx, entry.Record)
	}); err != nil {
		t.Fatal(err)
	}

	_, err := f.CreateBookingType(context.Background(), bookingTypeRequest("table-4"))
	if err == nil {
		t.Fatal("expected the booking type ID collision to fail CreateBookingType")
	}
	if errors.Is(err, ErrBookingTypeSlugTaken) {
		t.Fatalf("expected a plain insert failure, not ErrBookingTypeSlugTaken: %v", err)
	}

	// If the claim from the failed attempt had survived the rollback, this
	// retry (which consumes a fresh, non-colliding ID) would be refused as
	// taken. It must succeed instead, proving the earlier claim was rolled
	// back along with the booking type insert that failed beside it.
	if _, err := f.CreateBookingType(context.Background(), bookingTypeRequest("table-4")); err != nil {
		t.Fatalf("expected the slug to still be free after the rollback, got %v", err)
	}
}

func TestCreateBooking_HappyPath(t *testing.T) {
	now := time.Date(2026, 8, 17, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	bt, err := f.CreateBookingType(context.Background(), bookingTypeRequest("table-4"))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 8, 17, 18, 0, 0, 0, time.UTC)
	b, err := f.CreateBooking(context.Background(), bookingRequest(bt.ID, "alice", start))
	if err != nil {
		t.Fatal(err)
	}
	if b.State != models4bookius.BookingStateConfirmed {
		t.Fatalf("expected confirmed state, got %s", b.State)
	}
	if b.SpaceID != "space-1" {
		t.Fatalf("expected booking to preserve its requested owning space, got %s", b.SpaceID)
	}
	loaded, err := f.GetBooking(context.Background(), "space-1", b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.VisitorName != "alice" {
		t.Fatalf("loaded visitor = %s", loaded.VisitorName)
	}
}

func TestCreateBooking_UnknownBookingTypeIsRejected(t *testing.T) {
	now := time.Now()
	f := newBookingTestFacade(&now)
	_, err := f.CreateBooking(context.Background(), bookingRequest("does-not-exist", "alice", now))
	if !errors.Is(err, ErrBookingTypeNotFound) {
		t.Fatalf("expected ErrBookingTypeNotFound, got %v", err)
	}
}

func TestCreateBooking_RejectsMissingFields(t *testing.T) {
	now := time.Now()
	f := newBookingTestFacade(&now)
	bt, err := f.CreateBookingType(context.Background(), bookingTypeRequest("table-4"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []CreateBookingRequest{
		{},
		{SpaceID: "space-1"},
		{SpaceID: "space-1", BookingTypeID: bt.ID},
		{SpaceID: "space-1", BookingTypeID: bt.ID, RequestedSlot: slot(now)},
		{SpaceID: "space-1", BookingTypeID: bt.ID, RequestedSlot: slot(now), VisitorName: "alice"},
		{SpaceID: "space-1", BookingTypeID: bt.ID, RequestedSlot: slot(now), VisitorName: "alice", VisitorEmail: "not-an-email"},
		{SpaceID: "space-1", BookingTypeID: bt.ID, RequestedSlot: models4bookius.BookingSlot{Start: now, End: now}, VisitorName: "alice", VisitorEmail: "a@b.com"},
	}
	for i, req := range cases {
		if _, err := f.CreateBooking(context.Background(), req); err == nil {
			t.Fatalf("case %d: expected validation error", i)
		}
	}
}

// TestCreateBooking_SecondBookingAgainstFullSlotIsRefused is the scope-floor
// proof: a BookingType with Capacity 1 accepts exactly one booking for a
// given slot; a second sequential attempt against the SAME slot is refused
// by the backend (ErrBookingSlotFull), never left for the browser to police.
func TestCreateBooking_SecondBookingAgainstFullSlotIsRefused(t *testing.T) {
	now := time.Date(2026, 8, 17, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	req := bookingTypeRequest("table-4")
	req.Capacity = 1
	bt, err := f.CreateBookingType(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 8, 17, 18, 0, 0, 0, time.UTC)
	if _, err := f.CreateBooking(context.Background(), bookingRequest(bt.ID, "alice", start)); err != nil {
		t.Fatal(err)
	}
	_, err = f.CreateBooking(context.Background(), bookingRequest(bt.ID, "bob", start))
	if !errors.Is(err, ErrBookingSlotFull) {
		t.Fatalf("expected ErrBookingSlotFull for the second booking, got %v", err)
	}
	// A different slot on the same booking type is unaffected.
	otherStart := start.Add(2 * time.Hour)
	if _, err := f.CreateBooking(context.Background(), bookingRequest(bt.ID, "carol", otherStart)); err != nil {
		t.Fatalf("expected a booking against a different slot to succeed, got %v", err)
	}
}

// TestCreateBooking_ConcurrentBookingsCannotOversubscribeTheSameSlot proves
// the refusal holds under a genuine race, not just when requests happen to
// arrive in order: two goroutines race for the last unit of capacity on the
// identical slot, and exactly one may win.
func TestCreateBooking_ConcurrentBookingsCannotOversubscribeTheSameSlot(t *testing.T) {
	now := time.Date(2026, 8, 17, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	req := bookingTypeRequest("table-4")
	req.Capacity = 1
	bt, err := f.CreateBookingType(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 8, 17, 18, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, visitor := range []string{"alice", "bob"} {
		wg.Add(1)
		go func(visitor string) {
			defer wg.Done()
			_, err := f.CreateBooking(context.Background(), bookingRequest(bt.ID, visitor, start))
			results <- err
		}(visitor)
	}
	wg.Wait()
	close(results)
	successes, refusals := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrBookingSlotFull):
			refusals++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if successes != 1 || refusals != 1 {
		t.Fatalf("expected exactly one success and one refusal under a race, got successes=%d refusals=%d", successes, refusals)
	}
}

// TestCreateBooking_CapacityAboveOneAllowsMultipleBookingsThenRefuses proves
// the authority counts occupancy against Capacity, not just "any" prior
// booking — a two-seat slot admits two bookings and refuses the third.
func TestCreateBooking_CapacityAboveOneAllowsMultipleBookingsThenRefuses(t *testing.T) {
	now := time.Date(2026, 8, 17, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	req := bookingTypeRequest("table-4")
	req.Capacity = 2
	bt, err := f.CreateBookingType(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 8, 17, 18, 0, 0, 0, time.UTC)
	if _, err := f.CreateBooking(context.Background(), bookingRequest(bt.ID, "alice", start)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.CreateBooking(context.Background(), bookingRequest(bt.ID, "bob", start)); err != nil {
		t.Fatal(err)
	}
	_, err = f.CreateBooking(context.Background(), bookingRequest(bt.ID, "carol", start))
	if !errors.Is(err, ErrBookingSlotFull) {
		t.Fatalf("expected the third booking against a two-seat slot to be refused, got %v", err)
	}
}

func TestGetBooking_NotFound(t *testing.T) {
	now := time.Now()
	f := newBookingTestFacade(&now)
	if _, err := f.GetBooking(context.Background(), "space-1", "missing"); !errors.Is(err, ErrBookingNotFound) {
		t.Fatalf("expected ErrBookingNotFound, got %v", err)
	}
}

func TestGetBookingType_NotFound(t *testing.T) {
	now := time.Now()
	f := newBookingTestFacade(&now)
	if _, err := f.GetBookingType(context.Background(), "space-1", "missing"); !errors.Is(err, ErrBookingTypeNotFound) {
		t.Fatalf("expected ErrBookingTypeNotFound, got %v", err)
	}
}

func TestResolveBookingTypeSlugRejectsForeignTarget(t *testing.T) {
	now := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()
	req := bookingTypeRequest("foreign")
	req.SpaceID = "space2"
	target, err := f.CreateBookingType(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []slugs.TargetKind{"other", bookingTypeSlugTargetKind} {
		slug := string(kind) + "-claim"
		err = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
			_, err := slugs.Claim(ctx, tx, bookingTypeSlugNamespace("space1"), slug, target.ID, kind)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.ResolveBookingTypeIDBySlug(ctx, "space1", slug); !errors.Is(err, ErrBookingTypeNotFound) {
			t.Fatalf("kind %s: %v", kind, err)
		}
	}
}

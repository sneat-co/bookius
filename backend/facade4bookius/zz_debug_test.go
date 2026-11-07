package facade4bookius

import (
    "context"
    "fmt"
    "testing"
    "time"

    "github.com/dal-go/record"
    "github.com/sneat-co/bookius/backend/dal4bookius"
    "github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

func TestZZDebug(t *testing.T) {
    now := time.Now().UTC()
    f := NewFacade(sneatcoretesting.NewMemoryDB(), Options{Now: func() time.Time { return now }, NewID: func() string { return "shared" }})
    for _, space := range []string{"space-1", "space-2"} {
        req := bookingTypeRequest("same-slug")
        req.SpaceID = space
        req.EnforceNoOverlap = true
        typ, err := f.CreateBookingType(context.Background(), req)
        if err != nil { t.Fatal(err) }
        br := bookingRequest(typ.ID, "visitor", now)
        br.SpaceID = space
        br.UserID = "same-user"
        b, err := f.CreateBooking(context.Background(), br)
        if err != nil { t.Fatal(err) }
        key := bookingSlotTargetKey(space, typ.ID, br.RequestedSlot)
        rec := dal4bookius.NewBookingSlotTargetEntry(space, key)
        if err := f.db.Get(context.Background(), rec.Record); err != nil { t.Fatal(err) }
        fmt.Printf("AFTER CREATE: space=%s key=%s b=%s map=%v\n", space, key, b.ID, rec.Data.OccupiedBookings)
    }
    // Inspect the target record under space-1 directly
    key := bookingSlotTargetKey("space-1", "shared", slot(now))
    rec := dal4bookius.NewBookingSlotTargetEntry("space-1", key)
    if err := f.db.Get(context.Background(), rec.Record); err != nil { t.Fatal(err) }
    fmt.Printf("DIRECT TARGET BEFORE CANCEL: key=%s map=%v\n", key, rec.Data.OccupiedBookings)
    if err := f.CancelBooking(context.Background(), "space-1", "shared"); err != nil { t.Fatal(err) }
    if err := f.db.Get(context.Background(), rec.Record); err != nil { if !record.IsNotFound(err) { t.Fatal(err) } } else { fmt.Printf("DIRECT TARGET AFTER CANCEL: key=%s map=%v\n", key, rec.Data.OccupiedBookings) }
    fmt.Println("done")
}

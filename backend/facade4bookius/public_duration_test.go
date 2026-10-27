package facade4bookius

import (
	"context"
	"errors"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"sync"
	"testing"
	"time"
)

func durationProfile(t *testing.T) (*Facade, time.Time) {
	t.Helper()
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	start := now.Add(time.Hour)
	var slots []models4bookius.BookingSlot
	for _, offset := range []int{0, 20, 40, 120, 140, 160} {
		s := start.Add(time.Duration(offset) * time.Minute)
		slots = append(slots, models4bookius.BookingSlot{Start: s, End: s.Add(20 * time.Minute)})
	}
	for i, j := 0, len(slots)-1; i < j; i, j = i+1, j-1 {
		slots[i], slots[j] = slots[j], slots[i]
	}
	if err := f.PublishPublicPage(context.Background(), "owner", PublishPublicPageRequest{SpaceID: "space-1", Handle: "alex", DisplayName: "Alex", Timezone: "Europe/Dublin", DurationMinutes: 20, Slots: slots}); err != nil {
		t.Fatal(err)
	}
	return f, start
}
func TestPublicDurationsFromLegacySlots(t *testing.T) {
	for _, duration := range []int{10, 15, 20, 30, 60} {
		t.Run((time.Duration(duration) * time.Minute).String(), func(t *testing.T) {
			f, start := durationProfile(t)
			p, err := f.GetPublicPage(context.Background(), "alex", duration)
			if err != nil || p.DurationMinutes != duration || len(p.Slots) != 120/duration {
				t.Fatalf("page=%+v err=%v", p, err)
			}
			for _, s := range p.Slots {
				if s.End.Sub(s.Start) != time.Duration(duration)*time.Minute {
					t.Fatalf("wrong duration %+v", s)
				}
				if s.Start.Before(start.Add(2*time.Hour)) && s.End.After(start.Add(time.Hour)) {
					t.Fatalf("crossed gap %+v", s)
				}
			}
			req := bookingRequest("ignored", "guest", start)
			req.RequestedSlot = p.Slots[0]
			if _, err = f.CreatePublicBooking(context.Background(), "alex", req); err != nil {
				t.Fatal(err)
			}
		})
	}
	f, _ := durationProfile(t)
	p, err := f.GetPublicPage(context.Background(), "alex")
	if err != nil || p.DurationMinutes != 20 || len(p.Slots) != 6 {
		t.Fatalf("legacy contract: %+v %v", p, err)
	}
	if _, err = f.GetPublicPage(context.Background(), "alex", 25); err == nil {
		t.Fatal("unsupported duration accepted")
	}
}
func TestPublicMixedDurationsOverlapAndRemainders(t *testing.T) {
	f, start := durationProfile(t)
	ctx := context.Background()
	req := bookingRequest("personal-alex", "guest", start)
	req.SpaceID = "space-1"
	req.RequestedSlot = models4bookius.BookingSlot{Start: start, End: start.Add(10 * time.Minute)}
	made, err := f.CreateBooking(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.GetPublicPage(ctx, "alex", 10)
	if err != nil || len(p.Slots) != 11 || !p.Slots[0].Start.Equal(start.Add(10*time.Minute)) {
		t.Fatalf("remainder: %+v %v", p, err)
	}
	req.RequestedSlot.End = start.Add(30 * time.Minute)
	if _, err = f.CreateBooking(ctx, req); !errors.Is(err, ErrBookingSlotFull) {
		t.Fatalf("cross-duration overlap=%v", err)
	}
	for _, s := range []models4bookius.BookingSlot{{Start: start.Add(5 * time.Minute), End: start.Add(15 * time.Minute)}, {Start: start, End: start.Add(25 * time.Minute)}, {Start: start.Add(50 * time.Minute), End: start.Add(110 * time.Minute)}, {Start: start, End: start.Add(10*time.Minute + time.Second)}} {
		req.RequestedSlot = s
		if _, err = f.CreateBooking(ctx, req); err == nil {
			t.Fatalf("generic path accepted tampered slot %+v", s)
		}
	}
	if err = f.CancelBooking(ctx, "space-1", made.ID); err != nil {
		t.Fatal(err)
	}
	p, err = f.GetPublicPage(ctx, "alex", 60)
	if err != nil || len(p.Slots) != 2 {
		t.Fatalf("cancelled booking blocked availability: %+v %v", p, err)
	}
}
func TestPublicDifferentDurationsRace(t *testing.T) {
	f, start := durationProfile(t)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, duration := range []int{10, 60} {
		wg.Add(1)
		go func(duration int) {
			defer wg.Done()
			req := bookingRequest("ignored", "guest", start)
			req.RequestedSlot = models4bookius.BookingSlot{Start: start, End: start.Add(time.Duration(duration) * time.Minute)}
			_, err := f.CreatePublicBooking(context.Background(), "alex", req)
			results <- err
		}(duration)
	}
	wg.Wait()
	close(results)
	success, full := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrBookingSlotFull) {
			full++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || full != 1 {
		t.Fatalf("success=%d full=%d", success, full)
	}
}

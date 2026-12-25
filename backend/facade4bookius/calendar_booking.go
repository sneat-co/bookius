// Copyright (c) Sneat Co.
package facade4bookius

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/googlecalendar"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/strongo/validation"
)

func calendarBookingID(req CreateBookingRequest) string {
	return digest(req.SpaceID + "/" + req.BookingTypeID + "/" + req.RequestID)
}
func bookingFingerprint(req CreateBookingRequest) string {
	if req.personalContact {
		req.UserID = "" // Personal contact identity is authorized separately from the retry payload.
	}
	req.calendar = nil
	req.calendarOwner = ""
	req.fingerprint = ""
	b, _ := json.Marshal(req)
	return digest(string(b))
}
func (f *Facade) calendarBusy(ctx context.Context, typ BookingType, c *calendarConnection, from, to time.Time) ([]googlecalendar.Interval, error) {
	if c.Subject == "" {
		return nil, nil
	}
	if c.WriteCalendar == "" || len(c.ConflictCalendars) == 0 {
		return nil, googlecalendar.ErrUnavailable
	}
	access, e := f.accessToken(ctx, typ.SpaceID, typ.OwnerUserID, c)
	if e != nil {
		return nil, e
	}
	return f.googleCalendar.Provider.Busy(ctx, access, c.ConflictCalendars, from, to)
}
func conflictsCalendar(slot models4bookius.BookingSlot, busy []googlecalendar.Interval) bool {
	for _, b := range busy {
		if slot.Start.Before(b.End) && b.Start.Before(slot.End) {
			return true
		}
	}
	return false
}

// CreateBooking is shared by anonymous public pages and generic callers, so a
// connected personal page cannot bypass calendar checks via bookings_create.
// The request must have been validated by the caller.
func (f *Facade) createBooking(ctx context.Context, req CreateBookingRequest) (Booking, error) {
	typ, e := f.GetBookingType(ctx, req.SpaceID, req.BookingTypeID)
	if e != nil {
		return Booking{}, e
	}
	if typ.OwnerUserID == "" {
		return f.reserveBooking(ctx, req)
	}
	c, e := f.loadConnection(ctx, req.SpaceID, typ.OwnerUserID)
	if e != nil {
		return Booking{}, e
	}
	// Confirmed/cancelled capabilities remain recoverable after disconnect.
	if isPrivateRequestID(req.RequestID) {
		req.fingerprint = bookingFingerprint(req)
		if existing, e := f.GetBooking(ctx, req.SpaceID, calendarBookingID(req)); e == nil {
			if existing.RequestFingerprint != req.fingerprint {
				return Booking{}, ErrCalendarAuth
			}
			if existing.State != models4bookius.BookingStatePendingCalendar || c.Subject == "" {
				return existing, nil
			}
			return f.reconcileCalendarBooking(ctx, existing, c), nil
		} else if !errors.Is(e, ErrBookingNotFound) {
			return Booking{}, e
		}
	}
	if c.Subject == "" {
		return f.reserveBooking(ctx, req)
	}
	if !isPrivateRequestID(req.RequestID) {
		return Booking{}, validation.NewErrBadRequestFieldValue("requestID", "use a private random retry identifier")
	}
	if !validCalendarEmail(req.VisitorEmail) {
		return Booking{}, validation.NewErrBadRequestFieldValue("visitorEmail", "use a valid email address")
	}
	req.calendar = c
	req.calendarOwner = typ.OwnerUserID
	req.fingerprint = bookingFingerprint(req)
	busy, e := f.calendarBusy(ctx, typ, c, req.RequestedSlot.Start, req.RequestedSlot.End)
	if e != nil {
		return Booking{}, e
	}
	if conflictsCalendar(req.RequestedSlot, busy) {
		return Booking{}, ErrBookingSlotFull
	}
	booking, e := f.reserveBooking(ctx, req)
	if e != nil {
		return Booking{}, e
	}
	return f.reconcileCalendarBooking(ctx, booking, c), nil
}
func bookingEvent(b Booking, host string) googlecalendar.Event {
	e := googlecalendar.Event{ID: b.CalendarEventID, Summary: b.Subject, Description: fmt.Sprintf("Meeting with %s\nDuration: %d minutes\nTimezone: %s\n\n%s", b.VisitorName, int(b.RequestedSlot.End.Sub(b.RequestedSlot.Start)/time.Minute), b.RequestedSlot.Timezone, b.Message), Start: googlecalendar.EventTime{DateTime: b.RequestedSlot.Start, TimeZone: b.RequestedSlot.Timezone}, End: googlecalendar.EventTime{DateTime: b.RequestedSlot.End, TimeZone: b.RequestedSlot.Timezone}, Attendees: []googlecalendar.Attendee{{Email: host}, {Email: b.VisitorEmail}}}
	if strings.TrimSpace(e.Summary) == "" {
		e.Summary = "Meeting with " + b.VisitorName
	}
	e.ExtendedProperties.Private = map[string]string{"bookiusBooking": b.ID, "bookiusSpace": b.SpaceID, "bookiusFingerprint": b.RequestFingerprint}
	return e
}
func eventMatches(got, want googlecalendar.Event) bool {
	if got.ID != want.ID || got.Status == "cancelled" || !got.Start.DateTime.Equal(want.Start.DateTime) || !got.End.DateTime.Equal(want.End.DateTime) {
		return false
	}
	for k, v := range want.ExtendedProperties.Private {
		if got.ExtendedProperties.Private[k] != v {
			return false
		}
	}
	for _, a := range want.Attendees {
		found := false
		for _, b := range got.Attendees {
			if strings.EqualFold(a.Email, b.Email) {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// updateBooking changes a stored booking in a transaction of its own, unless
// change reports that there is nothing to save.
func (f *Facade) updateBooking(ctx context.Context, spaceID, id string, change func(*models4bookius.BookingDbo) (save bool, err error)) error {
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := dal4bookius.NewBookingEntry(spaceID, id)
		if e := tx.Get(ctx, entry.Record); e != nil {
			return e
		}
		if save, e := change(entry.Data); e != nil || !save {
			return e
		}
		return tx.Set(ctx, entry.Record)
	})
}

// reconcileCalendarBooking brings a pending booking in line with its Google
// event. Whatever fails, the booking stays pending and is reconciled again by
// the next retry, so the result is the booking as far as it got, not an error.
func (f *Facade) reconcileCalendarBooking(ctx context.Context, b Booking, c *calendarConnection) Booking {
	if b.State != models4bookius.BookingStatePendingCalendar {
		return b
	}
	if c.Generation != b.CalendarGeneration || c.WriteCalendar != b.CalendarID {
		return b
	}
	lease := capability()
	e := f.updateBooking(ctx, b.SpaceID, b.ID, func(dbo *models4bookius.BookingDbo) (bool, error) {
		if dbo.State != models4bookius.BookingStatePendingCalendar || dbo.CalendarLeaseUntil.After(f.now()) {
			return false, ErrCalendarPending
		}
		dbo.CalendarLease = lease
		dbo.CalendarLeaseUntil = f.now().Add(90 * time.Second)
		b = Booking{ID: b.ID, BookingDbo: *dbo}
		return true, nil
	})
	if e != nil {
		return b
	}
	defer f.releaseCalendarLease(ctx, b, lease)
	access, e := f.accessToken(ctx, b.SpaceID, b.CalendarOwner, c)
	if e != nil {
		return b
	}
	want := bookingEvent(b, c.Email)
	event, e := f.googleCalendar.Provider.Get(ctx, access, b.CalendarID, b.CalendarEventID)
	if errors.Is(e, googlecalendar.ErrNotFound) {
		busy, be := f.googleCalendar.Provider.Busy(ctx, access, c.ConflictCalendars, b.RequestedSlot.Start, b.RequestedSlot.End)
		if be != nil {
			return b
		}
		if conflictsCalendar(b.RequestedSlot, busy) {
			if b.CalendarAttempted {
				return b
			}
			return f.finishCalendarBooking(ctx, b, false)
		}
		e = f.updateBooking(ctx, b.SpaceID, b.ID, func(dbo *models4bookius.BookingDbo) (bool, error) {
			if dbo.CalendarLease != lease {
				return false, ErrCalendarPending
			}
			dbo.CalendarAttempted = true
			return true, nil
		})
		if e != nil {
			return b
		}
		event, e = f.googleCalendar.Provider.Insert(ctx, access, b.CalendarID, want)
		if errors.Is(e, googlecalendar.ErrRejected) && !b.CalendarAttempted {
			return f.finishCalendarBooking(ctx, b, false)
		}
		// A timeout or 409 is never proof of an event. GET its deterministic ID and
		// verify ownership, slot and both attendees before committing confirmation.
		if e != nil {
			event, e = f.googleCalendar.Provider.Get(ctx, access, b.CalendarID, b.CalendarEventID)
		}
	}
	if e != nil || !eventMatches(event, want) {
		return b
	}
	return f.finishCalendarBooking(ctx, b, true)
}
func (f *Facade) finishCalendarBooking(ctx context.Context, b Booking, confirmed bool) Booking {
	result := b
	e := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := dal4bookius.NewBookingEntry(b.SpaceID, b.ID)
		if e := tx.Get(ctx, entry.Record); e != nil {
			return e
		}
		cr := connectionRecord(b.SpaceID, b.CalendarOwner)
		if e := tx.Get(ctx, cr); e != nil {
			return e
		}
		c := cr.Data().(*calendarConnection)
		if c.Generation != b.CalendarGeneration || entry.Data.CalendarLease != b.CalendarLease {
			return ErrCalendarAuth
		}
		if entry.Data.State != models4bookius.BookingStatePendingCalendar {
			result = Booking{ID: b.ID, BookingDbo: *entry.Data}
			return nil
		}
		var target record.Record
		if !confirmed {
			t := dal4bookius.NewBookingSlotTargetEntry(b.SpaceID, bookingSlotTargetKey(b.BookingTypeID, b.RequestedSlot))
			target = t.Record
			if e := tx.Get(ctx, target); e != nil {
				return e
			}
			delete(t.Data.OccupiedBookings, b.ID)
		}
		if confirmed {
			entry.Data.State = models4bookius.BookingStateConfirmed
		} else {
			entry.Data.State = models4bookius.BookingStateCancelled
		}
		entry.Data.UpdatedAt = f.now()
		if c.Pending <= 0 {
			return ErrCalendarAuth
		}
		c.Pending--
		if e := tx.Set(ctx, cr); e != nil {
			return e
		}
		if target != nil {
			if e := tx.Set(ctx, target); e != nil {
				return e
			}
		}
		if e := tx.Set(ctx, entry.Record); e != nil {
			return e
		}
		result = Booking{ID: b.ID, BookingDbo: *entry.Data}
		return nil
	})
	if e != nil {
		return b
	}
	return result
}

func (f *Facade) releaseCalendarLease(ctx context.Context, b Booking, lease string) {
	_ = f.updateBooking(context.WithoutCancel(ctx), b.SpaceID, b.ID, func(dbo *models4bookius.BookingDbo) (bool, error) {
		if dbo.CalendarLease != lease {
			return false, nil
		}
		dbo.CalendarLease = ""
		dbo.CalendarLeaseUntil = time.Time{}
		return true, nil
	})
}

// Copyright (c) Sneat Co.
package facade4bookius

import (
	"context"
	"strings"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/strongo/validation"
)

// VerificationLinkIssuer reuses the platform's Firebase email sign-in link.
// The returned login credential must stay in memory and never enter a record.
type VerificationLinkIssuer interface {
	EmailSignInLink(context.Context, string, string) (string, error)
}

func (f *Facade) createEmailHold(ctx context.Context, req CreateBookingRequest) (Booking, error) {
	if e := req.validate(); e != nil {
		return Booking{}, e
	}
	t, e := f.GetBookingType(ctx, req.SpaceID, req.BookingTypeID)
	if e != nil {
		return Booking{}, e
	}
	if t.PublicHandle == "" {
		return f.createBooking(ctx, req)
	}
	req.personalContact = true
	req.VisitorEmail = strings.ToLower(strings.TrimSpace(req.VisitorEmail))
	if !validCalendarEmail(req.VisitorEmail) {
		return Booking{}, validation.NewErrBadRequestFieldValue("visitorEmail", "use a valid email address")
	}
	if req.RequestID == "" {
		req.RequestID = capability()
	}
	if len(req.RequestID) < 32 || len(req.RequestID) > 200 {
		return Booking{}, validation.NewErrBadRequestFieldValue("requestID", "private retry identifier required")
	}
	if contact := req.VerifiedContact; contact != nil && contact.UID != "" && contact.Verified && strings.EqualFold(strings.TrimSpace(contact.Email), req.VisitorEmail) {
		originalFingerprint := bookingFingerprint(req)
		if existing, readErr := f.GetBooking(ctx, req.SpaceID, calendarBookingID(req)); readErr == nil && existing.UserID != "" && existing.UserID != contact.UID {
			return Booking{}, ErrCalendarAuth
		}
		if existing, readErr := f.GetBooking(ctx, req.SpaceID, calendarBookingID(req)); readErr == nil && existing.State == models4bookius.BookingStateAwaitingConfirmation {
			if existing.RequestFingerprint != originalFingerprint {
				return Booking{}, ErrCalendarAuth
			}
			if _, e = f.FinaliseEmailBooking(ctx, contact.UID, contact.Email, t.PublicHandle, existing.ID, true); e != nil {
				return Booking{}, e
			}
			return f.GetBooking(ctx, existing.SpaceID, existing.ID)
		}
		req.UserID = contact.UID
		result, createErr := f.createBooking(ctx, req)
		if createErr == nil && result.State == models4bookius.BookingStateConfirmed {
			_ = f.sendBookingConfirmations(ctx, t, result, false)
			if saved, readErr := f.GetBooking(ctx, result.SpaceID, result.ID); readErr == nil {
				result = saved
			}
		}
		return result, createErr
	}
	req.fingerprint = bookingFingerprint(req)
	if existing, e := f.GetBooking(ctx, req.SpaceID, calendarBookingID(req)); e == nil {
		if existing.RequestFingerprint != req.fingerprint {
			return Booking{}, ErrCalendarAuth
		}
		if existing.State == models4bookius.BookingStateAwaitingConfirmation {
			_ = f.sendVerification(ctx, t, existing)
		}
		return f.GetBooking(ctx, existing.SpaceID, existing.ID)
	} else if !errorsIsNotFound(e) {
		return Booking{}, e
	}
	c, e := f.loadConnection(ctx, t.SpaceID, t.OwnerUserID)
	if e != nil {
		return Booking{}, e
	}
	busy, e := f.calendarBusy(ctx, t, c, req.RequestedSlot.Start, req.RequestedSlot.End)
	if e != nil {
		return Booking{}, e
	}
	if conflictsCalendar(req.RequestedSlot, busy) {
		return Booking{}, ErrBookingSlotFull
	}
	if c.Subject != "" {
		req.calendar = c
		req.calendarOwner = t.OwnerUserID
	}
	req.emailHold = true
	b, e := f.reserveBooking(ctx, req)
	if e != nil {
		return b, e
	}
	_ = f.sendVerification(ctx, t, b)
	return f.GetBooking(ctx, b.SpaceID, b.ID)
}
func errorsIsNotFound(e error) bool { return e == ErrBookingNotFound }

// FinaliseEmailBooking requires identity from a verified Firebase token, never
// an email/UID supplied by the request body. Expiry only releases capacity: a
// late verified visitor can atomically reacquire a future published free slot.
func (f *Facade) FinaliseEmailBooking(ctx context.Context, uid, email, handle, id string, verified bool) (PublicConfirmation, error) {
	if uid == "" || !verified {
		return PublicConfirmation{}, ErrCalendarAuth
	}
	t, e := f.publicType(ctx, handle)
	if e != nil {
		return PublicConfirmation{}, e
	}
	b, e := f.GetBooking(ctx, t.SpaceID, id)
	if e != nil || b.BookingTypeID != t.ID || !strings.EqualFold(strings.TrimSpace(email), b.VisitorEmail) {
		return PublicConfirmation{}, ErrCalendarAuth
	}
	if b.UserID != "" && b.UserID != uid {
		return PublicConfirmation{}, ErrCalendarAuth
	}
	if b.State == models4bookius.BookingStateConfirmed {
		if b.UserID == "" {
			e = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				r := dal4bookius.NewBookingEntry(b.SpaceID, b.ID)
				if e := tx.Get(ctx, r.Record); e != nil {
					return e
				}
				if r.Data.State != models4bookius.BookingStateConfirmed {
					return ErrBookingSlotFull
				}
				if r.Data.UserID != "" && r.Data.UserID != uid {
					return ErrCalendarAuth
				}
				r.Data.UserID = uid
				r.Data.UpdatedAt = f.now()
				b = Booking{ID: b.ID, BookingDbo: *r.Data}
				return tx.Set(ctx, r.Record)
			})
			if e != nil {
				return PublicConfirmation{}, e
			}
		}
		return f.confirmationView(t, b), nil
	}
	if b.State == models4bookius.BookingStatePendingCalendar {
		c, e := f.loadConnection(ctx, t.SpaceID, t.OwnerUserID)
		if e != nil {
			return PublicConfirmation{}, e
		}
		b, e = f.reconcileCalendarBooking(ctx, b, c)
		if e != nil {
			return PublicConfirmation{}, e
		}
		if b.State == models4bookius.BookingStateConfirmed {
			_ = f.sendBookingConfirmations(ctx, t, b, false)
		}
		return f.confirmationView(t, b), nil
	}
	if b.State != models4bookius.BookingStateAwaitingConfirmation {
		return PublicConfirmation{}, ErrBookingSlotFull
	}
	c, e := f.loadConnection(ctx, t.SpaceID, t.OwnerUserID)
	if e != nil {
		return PublicConfirmation{}, e
	}
	busy, e := f.calendarBusy(ctx, t, c, b.RequestedSlot.Start, b.RequestedSlot.End)
	if e != nil {
		return PublicConfirmation{}, e
	}
	if conflictsCalendar(b.RequestedSlot, busy) {
		return PublicConfirmation{}, ErrBookingSlotFull
	}
	now := f.now()
	e = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := dal4bookius.NewBookingEntry(b.SpaceID, b.ID)
		if e := tx.Get(ctx, entry.Record); e != nil {
			return e
		}
		if entry.Data.State != models4bookius.BookingStateAwaitingConfirmation {
			b = Booking{ID: b.ID, BookingDbo: *entry.Data}
			return nil
		}
		typ := dal4bookius.NewBookingTypeEntry(t.SpaceID, t.ID)
		if e := tx.Get(ctx, typ.Record); e != nil {
			return e
		}
		allowed := false
		for _, slot := range publicSlots(*typ.Data, int(b.RequestedSlot.End.Sub(b.RequestedSlot.Start)/time.Minute)) {
			if slot.Start.After(now) && slot.Start.Equal(b.RequestedSlot.Start) && slot.End.Equal(b.RequestedSlot.End) {
				allowed = true
			}
		}
		if !allowed {
			return ErrBookingSlotFull
		}
		lock := dal4bookius.NewBookingTypeLockEntry(b.SpaceID, b.BookingTypeID)
		if e := tx.Get(ctx, lock.Record); e != nil {
			return e
		}
		cr := connectionRecord(t.SpaceID, t.OwnerUserID)
		if e := tx.Get(ctx, cr); e != nil && !record.IsNotFound(e) {
			return e
		}
		current := cr.Data().(*calendarConnection)
		if current.Generation != c.Generation || current.Disconnecting {
			return ErrCalendarAuth
		}
		overlaps, e := listBookingsWith(ctx, tx, b.SpaceID, func(v *models4bookius.BookingDbo) bool {
			return v.BookingTypeID == b.BookingTypeID && (v.State != models4bookius.BookingStateAwaitingConfirmation || v.HoldUntil.After(now)) && v.RequestedSlot.Start.Before(b.RequestedSlot.End) && b.RequestedSlot.Start.Before(v.RequestedSlot.End)
		})
		if e != nil {
			return e
		}
		for _, other := range overlaps {
			if other.ID != b.ID {
				return ErrBookingSlotFull
			}
		}
		target := dal4bookius.NewBookingSlotTargetEntry(b.SpaceID, bookingSlotTargetKey(b.SpaceID, b.BookingTypeID, b.RequestedSlot))
		if e := tx.Get(ctx, target.Record); e != nil {
			return e
		}
		for occupied := range target.Data.OccupiedBookings {
			held := dal4bookius.NewBookingEntry(b.SpaceID, occupied)
			if e := tx.Get(ctx, held.Record); e != nil {
				return e
			}
			if held.Data.State == models4bookius.BookingStateAwaitingConfirmation && !held.Data.HoldUntil.After(now) {
				delete(target.Data.OccupiedBookings, occupied)
			}
		}
		if !target.Data.OccupiedBookings[b.ID] && len(target.Data.OccupiedBookings) >= target.Data.Capacity {
			return ErrBookingSlotFull
		}
		entry.Data.UserID = uid
		entry.Data.HoldUntil = time.Time{}
		entry.Data.UpdatedAt = now
		entry.Data.State = models4bookius.BookingStateConfirmed
		if current.Subject != "" {
			if current.WriteCalendar == "" {
				return ErrCalendarAuth
			}
			entry.Data.State = models4bookius.BookingStatePendingCalendar
			entry.Data.CalendarOwner = t.OwnerUserID
			entry.Data.CalendarID = current.WriteCalendar
			entry.Data.CalendarGeneration = current.Generation
			entry.Data.CalendarEventID = b.ID
			current.Pending++
		}
		target.Data.OccupiedBookings[b.ID] = true
		lock.Data.Seq++
		lock.Data.UpdatedAt = now
		if current.Subject != "" {
			if e := tx.Set(ctx, cr); e != nil {
				return e
			}
		}
		if e := tx.Set(ctx, lock.Record); e != nil {
			return e
		}
		if e := tx.Set(ctx, target.Record); e != nil {
			return e
		}
		if e := tx.Set(ctx, entry.Record); e != nil {
			return e
		}
		b = Booking{ID: b.ID, BookingDbo: *entry.Data}
		return nil
	})
	if e != nil {
		return PublicConfirmation{}, e
	}
	if b.UserID != uid {
		return PublicConfirmation{}, ErrCalendarAuth
	}
	if b.State == models4bookius.BookingStatePendingCalendar {
		b, e = f.reconcileCalendarBooking(ctx, b, c)
		if e != nil {
			return PublicConfirmation{}, e
		}
	}
	if b.State == models4bookius.BookingStateConfirmed {
		_ = f.sendBookingConfirmations(ctx, t, b, false)
	}
	saved, readErr := f.GetBooking(ctx, b.SpaceID, b.ID)
	if readErr == nil {
		b = saved
	}
	return f.confirmationView(t, b), nil
}

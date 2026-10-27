// Copyright (c) Sneat Co.
package facade4bookius

import (
	"context"
	"errors"
	"fmt"
	"github.com/dal-go/record"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/strongo/validation"
)

// ErrConfirmationNotSent is reserved for a failure before provider submission.
// All other send errors are uncertain and require explicit owner acknowledgement.
var ErrConfirmationNotSent = errors.New("confirmation was not submitted to email provider")

type ConfirmationEmail struct {
	To      string
	Subject string
	Text    string
}
type ConfirmationEmailSender interface {
	SendConfirmation(context.Context, ConfirmationEmail) (string, error)
}
type PublicConfirmation struct {
	HoldUntil           time.Time                   `json:"holdUntil,omitempty"`
	ReservationActive   bool                        `json:"reservationActive"`
	ID                  string                      `json:"id"`
	Handle              string                      `json:"handle"`
	DisplayName         string                      `json:"displayName"`
	State               models4bookius.BookingState `json:"state"`
	RequestedSlot       models4bookius.BookingSlot  `json:"requestedSlot"`
	Subject             string                      `json:"subject,omitempty"`
	CalendarInvitations bool                        `json:"calendarInvitations"`
	ConfirmationEmail   string                      `json:"confirmationEmail"`
}

var confirmationReference = regexp.MustCompile(`^(?:[a-f0-9]{64}|[A-Za-z0-9_-]{32})$`)

func ConfirmationURL(handle, id string) string {
	return "https://book-online.app/meet/" + handle + "/confirmation/" + id
}
func (f *Facade) ConfirmationEmailStatus(b Booking) string {
	state := "not-sent"
	if f.confirmationEmail == nil {
		state = "unavailable"
	}
	role := "visitor"
	if b.State == models4bookius.BookingStateAwaitingConfirmation {
		role = "verification"
	}
	if v, ok := b.ConfirmationEmails[role]; ok {
		state = v.State
		if state == "sending" && v.StartedAt.Add(90*time.Second).Before(f.now()) {
			state = "uncertain"
		}
	}
	return state
}
func (f *Facade) confirmationView(t BookingType, b Booking) PublicConfirmation {
	state := f.ConfirmationEmailStatus(b)
	return PublicConfirmation{HoldUntil: b.HoldUntil, ReservationActive: b.State == models4bookius.BookingStateAwaitingConfirmation && b.HoldUntil.After(f.now()), ID: b.ID, Handle: t.PublicHandle, DisplayName: t.Title, State: b.State, RequestedSlot: b.RequestedSlot, Subject: b.Subject, CalendarInvitations: b.CalendarEventID != "" && b.State == models4bookius.BookingStateConfirmed, ConfirmationEmail: state}
}

// GetPublicConfirmation is a read-only capability projection. The reference is
// deliberately different from the private booking retry key and grants no mutation.
func (f *Facade) GetPublicConfirmation(ctx context.Context, handle, id string) (PublicConfirmation, error) {
	if !confirmationReference.MatchString(id) {
		return PublicConfirmation{}, ErrBookingNotFound
	}
	t, e := f.publicType(ctx, handle)
	if e != nil {
		return PublicConfirmation{}, ErrBookingNotFound
	}
	b, e := f.GetBooking(ctx, t.SpaceID, id)
	if e != nil || b.BookingTypeID != t.ID || b.BookingPageID != "" && b.BookingPageID != handle {
		return PublicConfirmation{}, ErrBookingNotFound
	}
	return f.confirmationView(t, b), nil
}
func (f *Facade) CreateBooking(ctx context.Context, req CreateBookingRequest) (Booking, error) {
	return f.createEmailHold(ctx, req)
}
func (f *Facade) SendOwnerConfirmation(ctx context.Context, owner, handle, id string, allowDuplicateRisk bool) (PublicConfirmation, error) {
	t, e := f.ownedType(ctx, owner, handle)
	if e != nil {
		return PublicConfirmation{}, e
	}
	b, e := f.GetBooking(ctx, t.SpaceID, id)
	if e != nil || b.BookingTypeID != t.ID {
		return PublicConfirmation{}, ErrBookingNotFound
	}
	if b.State != models4bookius.BookingStateConfirmed && b.State != models4bookius.BookingStateAwaitingConfirmation {
		return PublicConfirmation{}, validation.NewErrBadRequestFieldValue("booking", "only confirmed bookings receive confirmation email")
	}
	if f.confirmationEmail == nil {
		return PublicConfirmation{}, ErrConfirmationNotSent
	}
	if b.State == models4bookius.BookingStateAwaitingConfirmation {
		e = f.sendConfirmationRecipient(ctx, t, b, "verification", b.VisitorEmail, allowDuplicateRisk)
	} else {
		e = f.sendBookingConfirmations(ctx, t, b, allowDuplicateRisk)
	}
	if e != nil {
		return PublicConfirmation{}, e
	}
	b, e = f.GetBooking(ctx, b.SpaceID, b.ID)
	if e != nil {
		return PublicConfirmation{}, e
	}
	return f.confirmationView(t, b), nil
}
func (f *Facade) sendBookingConfirmations(ctx context.Context, t BookingType, b Booking, allowDuplicateRisk bool) error {
	if b.State != models4bookius.BookingStateConfirmed || f.confirmationEmail == nil {
		return nil
	}
	recipients := map[string]string{"visitor": b.VisitorEmail}
	c, e := f.loadConnection(ctx, t.SpaceID, t.OwnerUserID)
	if e != nil {
		return e
	}
	if c.Subject != "" && validCalendarEmail(c.Email) && !strings.EqualFold(c.Email, b.VisitorEmail) {
		recipients["host"] = c.Email
	}
	for _, role := range []string{"visitor", "host"} {
		email := recipients[role]
		if !validCalendarEmail(email) {
			continue
		}
		if e = f.sendConfirmationRecipient(ctx, t, b, role, email, allowDuplicateRisk); e != nil {
			return e
		}
	}
	return nil
}
func (f *Facade) sendConfirmationRecipient(ctx context.Context, t BookingType, b Booking, role, email string, allowDuplicateRisk bool) error {
	attempt := capability()
	send := false
	e := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		send = false
		r := dal4bookius.NewBookingEntry(b.SpaceID, b.ID)
		if e := tx.Get(ctx, r.Record); e != nil {
			return e
		}
		if r.Data.State != models4bookius.BookingStateConfirmed && (role != "verification" || r.Data.State != models4bookius.BookingStateAwaitingConfirmation) {
			return nil
		}
		if r.Data.ConfirmationEmails == nil {
			r.Data.ConfirmationEmails = map[string]models4bookius.ConfirmationEmailDelivery{}
		}
		v := r.Data.ConfirmationEmails[role]
		if v.State == "accepted" {
			return nil
		}
		if v.State == "sending" {
			if v.StartedAt.Add(90 * time.Second).After(f.now()) {
				return nil
			}
			v.State = "uncertain"
		}
		if v.State == "uncertain" && !allowDuplicateRisk {
			r.Data.ConfirmationEmails[role] = v
			return tx.Set(ctx, r.Record)
		}
		r.Data.ConfirmationEmails[role] = models4bookius.ConfirmationEmailDelivery{State: "sending", Attempt: attempt, StartedAt: f.now()}
		send = true
		return tx.Set(ctx, r.Record)
	})
	if e != nil || !send {
		return e
	}
	zone := b.RequestedSlot.Timezone
	location, e := time.LoadLocation(zone)
	if e != nil {
		location = time.UTC
		zone = "UTC"
	}
	text := fmt.Sprintf("Your booking with %s is confirmed.\n\n%s – %s (%s)\nTopic: %s\n\nView and share this confirmation:\n%s\n\nReference: %s\n", t.Title, b.RequestedSlot.Start.In(location).Format("Mon 2 Jan 2006 15:04"), b.RequestedSlot.End.In(location).Format("15:04"), zone, b.Subject, ConfirmationURL(t.PublicHandle, b.ID), b.ID)
	emailSubject := "Booking confirmed: " + t.Title
	var providerID string
	var sendErr error
	if role == "visitor" && b.UserID == "" && f.verificationLinks != nil {
		if accountLink, linkErr := f.verificationLinks.EmailSignInLink(ctx, email, "https://book-online.app/booking-finalise/"+b.ID+"?handle="+t.PublicHandle); linkErr == nil {
			text += "\nSign in to view your upcoming bookings:\n" + accountLink + "\n"
		}
	}
	if role == "verification" {
		emailSubject = "Verify your email to confirm your booking"
		if f.verificationLinks == nil {
			sendErr = ErrConfirmationNotSent
		} else {
			link, linkErr := f.verificationLinks.EmailSignInLink(ctx, email, "https://book-online.app/booking-finalise/"+b.ID+"?handle="+t.PublicHandle)
			if linkErr != nil {
				sendErr = ErrConfirmationNotSent
			} else {
				text = fmt.Sprintf("Verify your email to finalise your booking with %s.\n\n%s – %s (%s)\nTopic: %s\n\nYour slot is held until %s. After that, you can still confirm if the time remains available.\n\nSign in and confirm your booking:\n%s\n\nBooking details (read-only):\n%s\n", t.Title, b.RequestedSlot.Start.In(location).Format("Mon 2 Jan 2006 15:04"), b.RequestedSlot.End.In(location).Format("15:04"), zone, b.Subject, b.HoldUntil.In(location).Format("15:04"), link, ConfirmationURL(t.PublicHandle, b.ID))
			}
		}
	}
	if sendErr == nil {
		sendCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		providerID, sendErr = f.confirmationEmail.SendConfirmation(sendCtx, ConfirmationEmail{To: email, Subject: emailSubject, Text: text})
		cancel()
	}
	state := "accepted"
	if sendErr != nil || providerID == "" {
		state = "uncertain"
		providerID = ""
		if errors.Is(sendErr, ErrConfirmationNotSent) {
			state = "failed"
		}
	}
	finalCtx, finish := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finish()
	return f.db.RunReadwriteTransaction(finalCtx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		r := dal4bookius.NewBookingEntry(b.SpaceID, b.ID)
		if e := tx.Get(ctx, r.Record); e != nil {
			return e
		}
		v := r.Data.ConfirmationEmails[role]
		if v.Attempt != attempt {
			return nil
		}
		v.State = state
		v.ProviderID = providerID
		r.Data.ConfirmationEmails[role] = v
		return tx.Set(ctx, r.Record)
	})
}

func (f *Facade) sendVerification(ctx context.Context, t BookingType, b Booking) error {
	if b.State != models4bookius.BookingStateAwaitingConfirmation || f.confirmationEmail == nil {
		return nil
	}
	return f.sendConfirmationRecipient(ctx, t, b, "verification", b.VisitorEmail, false)
}

// UpcomingBookings is scoped by the verified Firebase UID, not by membership
// in another person's host space. Collection-group ancestry is checked again.
func (f *Facade) UpcomingBookings(ctx context.Context, uid string) ([]PublicConfirmation, error) {
	result := []PublicConfirmation{}
	if uid == "" {
		return result, ErrCalendarAuth
	}
	q := dal.From(dal.NewCollectionGroupRef("bookings", "")).NewQuery().WhereField("userID", dal.Equal, uid).WhereField("requestedSlot.start", dal.GreaterOrEqual, f.now()).OrderBy(dal.AscendingField("requestedSlot.start")).Limit(100).SelectIntoRecord(func() record.Record {
		return record.NewRecordWithIncompleteKey("bookings", reflect.String, &models4bookius.BookingDbo{})
	})
	records, e := dal.ExecuteQueryAndReadAllToRecords(ctx, q, f.db)
	if e != nil {
		return nil, e
	}
	for _, r := range records {
		key := r.Key()
		parent := key.Parent()
		if parent == nil || parent.Collection() != "ext" || parent.ID != "bookius" || parent.Parent() == nil || parent.Parent().Collection() != "spaces" || parent.Parent().Parent() != nil {
			continue
		}
		b := r.Data().(*models4bookius.BookingDbo)
		if b.UserID != uid || parent.Parent().ID != b.SpaceID || b.State == models4bookius.BookingStateCancelled || b.RequestedSlot.Start.Before(f.now()) {
			continue
		}
		t, e := f.GetBookingType(ctx, b.SpaceID, b.BookingTypeID)
		if e != nil {
			return nil, e
		}
		if t.PublicHandle == "" {
			continue
		}
		id, _ := key.ID.(string)
		result = append(result, f.confirmationView(t, Booking{ID: id, BookingDbo: *b}))
	}
	return result, nil
}

func (f *Facade) ConfirmationRetryNeedsAcknowledgement(b Booking) bool {
	for _, v := range b.ConfirmationEmails {
		if v.State == "uncertain" || v.State == "sending" && !v.StartedAt.Add(90*time.Second).After(f.now()) {
			return true
		}
	}
	return false
}

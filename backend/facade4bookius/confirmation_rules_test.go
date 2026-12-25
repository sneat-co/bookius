package facade4bookius

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/googlecalendar"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/strongo/validation"
)

func TestConfirmationEmailStatus(t *testing.T) {
	now := competitionNow
	delivery := func(state string, age time.Duration) map[string]models4bookius.ConfirmationEmailDelivery {
		return map[string]models4bookius.ConfirmationEmailDelivery{"visitor": {State: state, StartedAt: now.Add(-age)}}
	}
	withSender := newBookingTestFacade(&now)
	withSender.confirmationEmail = &confirmationSenderFake{}
	for name, tt := range map[string]struct {
		f                   *Facade
		emails              map[string]models4bookius.ConfirmationEmailDelivery
		want                string
		needsAcknowledgment bool
	}{
		"no sender":        {f: newBookingTestFacade(&now), want: "unavailable"},
		"never sent":       {f: withSender, want: "not-sent"},
		"accepted":         {f: withSender, emails: delivery("accepted", time.Hour), want: "accepted"},
		"failed":           {f: withSender, emails: delivery("failed", time.Hour), want: "failed"},
		"being sent":       {f: withSender, emails: delivery("sending", 89*time.Second), want: "sending"},
		"sending for ages": {f: withSender, emails: delivery("sending", 91*time.Second), want: "uncertain", needsAcknowledgment: true},
		"uncertain":        {f: withSender, emails: delivery("uncertain", 0), want: "uncertain", needsAcknowledgment: true},
	} {
		b := Booking{BookingDbo: models4bookius.BookingDbo{State: models4bookius.BookingStateConfirmed, ConfirmationEmails: tt.emails}}
		if got := tt.f.ConfirmationEmailStatus(b); got != tt.want {
			t.Errorf("%s: status = %q, want %q", name, got, tt.want)
		}
		if got := tt.f.ConfirmationRetryNeedsAcknowledgement(b); got != tt.needsAcknowledgment {
			t.Errorf("%s: needs acknowledgement = %v", name, got)
		}
	}
}

func TestConfirmationsAreFoundOnlyByTheirReference(t *testing.T) {
	w := newCalendarWorld(t)
	held := must[Booking](t)(w.CreateBooking(ctx, w.req))
	for name, reference := range map[string]struct{ handle, id string }{
		"malformed reference": {"alex", "../" + held.ID},
		"malformed handle":    {"A", held.ID},
		"unknown page":        {"other", held.ID},
		"unknown booking":     {"alex", strings.Repeat("f", 64)},
	} {
		if got, err := w.GetPublicConfirmation(ctx, reference.handle, reference.id); !errors.Is(err, ErrBookingNotFound) || got.ID != "" {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	changeBooking(t, w.Facade, held.ID, func(b *models4bookius.BookingDbo) { b.BookingPageID = "another-page" })
	if err := ran(w.GetPublicConfirmation(ctx, "alex", held.ID)); !errors.Is(err, ErrBookingNotFound) {
		t.Errorf("booking of another page: %v", err)
	}
}

func TestSendOwnerConfirmationRefusals(t *testing.T) {
	w := newCalendarWorld(t)
	held := must[Booking](t)(w.CreateBooking(ctx, w.req))
	send := func(owner, id string) error {
		return ran(w.SendOwnerConfirmation(ctx, owner, "alex", id, true))
	}
	if err := send("other", held.ID); !errors.Is(err, ErrHandleTaken) {
		t.Fatalf("another user: %v", err)
	}
	w.confirmationEmail = nil
	if err := send("owner", held.ID); !errors.Is(err, ErrConfirmationNotSent) {
		t.Fatalf("without a sender: %v", err)
	}
	if err := w.CancelBooking(ctx, "space-1", held.ID); err != nil {
		t.Fatal(err)
	}
	if err := send("owner", held.ID); !validation.IsValidationError(err) {
		t.Fatalf("cancelled booking: %v", err)
	}
	if len(w.mail.messages) != 1 {
		t.Fatalf("%d emails, want the original one", len(w.mail.messages))
	}
}

// linkStub fails to issue sign-in links.
type linkStub struct{}

func (linkStub) EmailSignInLink(context.Context, string, string) (string, error) {
	return "", errors.New("firebase down")
}

// verification state after a hold was made while no verification link could be
// issued: known not to have been sent, so a plain retry may send it.
func TestVerificationWithoutALinkIsNotSent(t *testing.T) {
	for name, issuer := range map[string]VerificationLinkIssuer{"not configured": nil, "failing": linkStub{}} {
		w := newCalendarWorld(t)
		w.verificationLinks = issuer
		held := must[Booking](t)(w.CreateBooking(ctx, w.req))
		if got := w.ConfirmationEmailStatus(held); got != "failed" || len(w.mail.messages) != 0 {
			t.Fatalf("%s: status %q, %d emails", name, got, len(w.mail.messages))
		}
		w.verificationLinks = verificationLinkFake{}
		held = must[Booking](t)(w.CreateBooking(ctx, w.req))
		if got := w.ConfirmationEmailStatus(held); got != "accepted" || len(w.mail.messages) != 1 {
			t.Fatalf("%s: status %q after a retry, %d emails", name, got, len(w.mail.messages))
		}
	}
}

func TestConfirmationEmailText(t *testing.T) {
	w := newCalendarWorld(t)
	b := must[Booking](t)(w.createBooking(ctx, w.req))
	for zone, want := range map[string]string{
		"Asia/Tokyo":   "Sun 10 Jan 2027 20:00 – 21:00 (Asia/Tokyo)",
		"Mars/Olympus": "Sun 10 Jan 2027 11:00 – 12:00 (UTC)",
	} {
		w.mail.messages = nil
		changeBooking(t, w.Facade, b.ID, func(b *models4bookius.BookingDbo) {
			b.RequestedSlot.Timezone, b.ConfirmationEmails = zone, nil
		})
		must[PublicConfirmation](t)(w.SendOwnerConfirmation(ctx, "owner", "alex", b.ID, false))
		var to []string
		for _, message := range w.mail.messages {
			to = append(to, message.To)
			if !strings.Contains(message.Text, want) || message.Subject != "Booking confirmed: Alex" {
				t.Errorf("%s: %+v, want text with %q", zone, message, want)
			}
		}
		if !reflect.DeepEqual(to, []string{"visitor@example.com", "host@example.com"}) {
			t.Errorf("%s: sent to %v", zone, to)
		}
	}
}

// Emails are not sent for a booking that changed meanwhile, nor twice.
func TestConfirmationEmailRaces(t *testing.T) {
	for name, tt := range map[string]struct {
		allowDuplicateRisk bool
		meanwhile          func(*calendarWorld, *models4bookius.BookingDbo)
		want               string // Status of the visitor's email.
	}{
		"cancelled": {meanwhile: func(_ *calendarWorld, b *models4bookius.BookingDbo) { b.State = models4bookius.BookingStateCancelled }},
		"being sent by another request": {allowDuplicateRisk: true, meanwhile: func(w *calendarWorld, b *models4bookius.BookingDbo) {
			b.ConfirmationEmails = map[string]models4bookius.ConfirmationEmailDelivery{"visitor": {State: "sending", StartedAt: *w.now}, "host": {State: "accepted"}}
		}, want: "sending"},
		"abandoned by a crashed request": {meanwhile: func(w *calendarWorld, b *models4bookius.BookingDbo) {
			b.ConfirmationEmails = map[string]models4bookius.ConfirmationEmailDelivery{"visitor": {State: "sending", StartedAt: w.now.Add(-time.Hour)}, "host": {State: "accepted"}}
		}, want: "uncertain"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newCalendarWorld(t)
			b := must[Booking](t)(w.createBooking(ctx, w.req))
			interleave(t, w.Facade, "Begin", 1, func() {
				changeBooking(t, w.Facade, b.ID, func(dbo *models4bookius.BookingDbo) { tt.meanwhile(w, dbo) })
			})
			must[PublicConfirmation](t)(w.SendOwnerConfirmation(ctx, "owner", "alex", b.ID, tt.allowDuplicateRisk))
			if len(w.mail.messages) != 0 {
				t.Fatalf("sent %+v", w.mail.messages)
			}
			if got := w.booking(b.ID).ConfirmationEmails["visitor"].State; got != tt.want {
				t.Fatalf("visitor email is %q, want %q", got, tt.want)
			}
		})
	}
	t.Run("overtaken by another attempt", func(t *testing.T) {
		w := newCalendarWorld(t)
		b := must[Booking](t)(w.createBooking(ctx, w.req))
		// Transactions 1 and 2 claim and complete the visitor's email.
		interleave(t, w.Facade, "Begin", 2, func() {
			changeBooking(t, w.Facade, b.ID, func(dbo *models4bookius.BookingDbo) {
				dbo.ConfirmationEmails["visitor"] = models4bookius.ConfirmationEmailDelivery{State: "sending", Attempt: "newer"}
			})
		})
		must[PublicConfirmation](t)(w.SendOwnerConfirmation(ctx, "owner", "alex", b.ID, true))
		if got := w.booking(b.ID).ConfirmationEmails["visitor"]; got.State != "sending" || got.Attempt != "newer" {
			t.Fatalf("the newer attempt was overwritten: %+v", got)
		}
	})
}

// Without an email provider verified visitors still get their booking.
func TestVerifiedBookingWithoutAnEmailSender(t *testing.T) {
	w := newCalendarWorld(t)
	w.confirmationEmail = nil
	b := must[Booking](t)(w.CreateBooking(ctx, verifiedRequest(w.req)))
	if b.State != models4bookius.BookingStateConfirmed || w.ConfirmationEmailStatus(b) != "unavailable" {
		t.Fatalf("booking = %+v", b)
	}
}

func TestUpcomingBookingsAreTheVisitorsOwn(t *testing.T) {
	w := newCalendarWorld(t)
	if got, err := w.UpcomingBookings(ctx, ""); !errors.Is(err, ErrCalendarAuth) || len(got) != 0 {
		t.Fatalf("anonymous: %+v, %v", got, err)
	}
	mine := must[Booking](t)(w.CreateBooking(ctx, verifiedRequest(w.req)))
	// Records which the collection group query matches but which are not
	// bookings of this visitor on a personal page.
	table := must[BookingType](t)(w.CreateBookingType(ctx, bookingTypeRequest("table-4")))
	dbo := mine.BookingDbo
	foreign := func(parent *record.Key, change func(*models4bookius.BookingDbo)) {
		data := dbo
		change(&data)
		putRecords(t, w.db, record.NewRecordWithData(record.NewKeyWithParentAndID(parent, "bookings", "foreign-"+string(data.State)+data.BookingTypeID), &data))
	}
	keep := func(*models4bookius.BookingDbo) {}
	foreign(dal4bookius.BookingRootKey("space-2"), keep) // Its owner is space-1.
	foreign(record.NewKeyWithParentAndID(record.NewKeyWithID("spaces", "space-1"), "ext", "other"), keep)
	foreign(dal4bookius.BookingRootKey("space-1"), func(b *models4bookius.BookingDbo) { b.State = models4bookius.BookingStateCancelled })
	foreign(dal4bookius.BookingRootKey("space-1"), func(b *models4bookius.BookingDbo) { b.BookingTypeID = table.ID })
	got := must[[]PublicConfirmation](t)(w.UpcomingBookings(ctx, "uid"))
	if len(got) != 1 || got[0].ID != mine.ID || got[0].Handle != "alex" {
		t.Fatalf("upcoming = %+v, want only %s", got, mine.ID)
	}
}

func TestValidCalendarEmail(t *testing.T) {
	for _, valid := range []string{"a@b.co", "first.last+tag@sub-domain.example.com"} {
		if !validCalendarEmail(valid) {
			t.Errorf("%q rejected", valid)
		}
	}
	long := strings.Repeat("a", 64)
	for _, invalid := range []string{"", "a", "a@b", "Ann <a@b.co>", "a@b.co\r\nBcc: x@y.co", "a@-b.co", "a@b-.co", "a@b..co", "a@exämple.com", "a@ex_ample.com", long + "a@b.co", "a@" + long + ".co", "a@" + strings.Repeat("a.", 130) + "co"} {
		if validCalendarEmail(invalid) {
			t.Errorf("%q accepted", invalid)
		}
	}
}

func TestPersonalBookingRequestsAreChecked(t *testing.T) {
	invalid := func(err error) bool { return validation.IsValidationError(err) }
	is := func(want error) func(error) bool { return func(err error) bool { return errors.Is(err, want) } }
	hold := func(w *calendarWorld) { must[Booking](w.t)(w.CreateBooking(ctx, w.req)) }
	for name, tt := range map[string]struct {
		arrange func(*calendarWorld)
		want    func(error) bool
	}{
		"undeliverable email":        {func(w *calendarWorld) { w.req.VisitorEmail = "visitor@example" }, invalid},
		"guessable retry identifier": {func(w *calendarWorld) { w.req.RequestID = "1" }, invalid},
		"oversized retry identifier": {func(w *calendarWorld) { w.req.RequestID = strings.Repeat("a", 201) }, invalid},
		"unknown page":               {func(w *calendarWorld) { w.req.BookingTypeID = "personal-nobody" }, is(ErrBookingTypeNotFound)},
		"host is busy": {func(w *calendarWorld) {
			w.google.busy = []googlecalendar.Interval{{Start: w.req.RequestedSlot.Start, End: w.req.RequestedSlot.Start.Add(time.Minute)}}
		}, is(ErrBookingSlotFull)},
		"host calendar unavailable": {func(w *calendarWorld) { w.google.busyErr = errProvider }, is(errProvider)},
		"another verified visitor's booking": {func(w *calendarWorld) {
			must[Booking](w.t)(w.CreateBooking(ctx, verifiedRequest(w.req)))
			w.req = verifiedRequest(w.req)
			w.req.VerifiedContact.UID = "other-uid"
		}, is(ErrCalendarAuth)},
		"own hold with other details": {func(w *calendarWorld) {
			hold(w)
			w.req = verifiedRequest(w.req)
			w.req.Subject = "Something else"
		}, is(ErrCalendarAuth)},
		"own hold that cannot be finalised": {func(w *calendarWorld) {
			hold(w)
			w.req = verifiedRequest(w.req)
			w.google.busyErr = errProvider
		}, is(errProvider)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newCalendarWorld(t)
			tt.arrange(w)
			before := len(must[[]Booking](t)(w.OwnerBookings(ctx, "owner", "alex")))
			if b, err := w.CreateBooking(ctx, w.req); !tt.want(err) || b.ID != "" {
				t.Fatalf("booking %+v, error %v", b, err)
			}
			if after := len(must[[]Booking](t)(w.OwnerBookings(ctx, "owner", "alex"))); after != before {
				t.Fatalf("%d bookings, had %d", after, before)
			}
		})
	}
}

func TestFinaliseEmailBookingOutcomes(t *testing.T) {
	edit := func(change func(*models4bookius.BookingDbo)) func(*calendarWorld, Booking) {
		return func(w *calendarWorld, b Booking) { changeBooking(w.t, w.Facade, b.ID, change) }
	}
	inTransaction := func(hook func(*calendarWorld, Booking)) func(*calendarWorld, Booking) {
		return func(w *calendarWorld, b Booking) { interleave(w.t, w.Facade, "Begin", 1, func() { hook(w, b) }) }
	}
	reconnect := func(change func(*calendarConnection)) func(*calendarWorld, Booking) {
		return func(w *calendarWorld, _ Booking) { w.changeConnection(change) }
	}
	const awaiting = models4bookius.BookingStateAwaitingConfirmation
	for name, tt := range map[string]struct {
		arrange func(*calendarWorld, Booking)
		want    error
		state   models4bookius.BookingState
	}{
		"unknown page": {func(w *calendarWorld, b Booking) {
			change(w.t, w.db, handleRecord("alex"), func(h *publicHandle) { h.OwnerUserID = "other" })
		}, ErrPublicPageNotFound, awaiting},
		"claimed by another user":   {edit(func(b *models4bookius.BookingDbo) { b.UserID = "other" }), ErrCalendarAuth, awaiting},
		"cancelled":                 {edit(func(b *models4bookius.BookingDbo) { b.State = models4bookius.BookingStateCancelled }), ErrBookingSlotFull, models4bookius.BookingStateCancelled},
		"host calendar unavailable": {func(w *calendarWorld, _ Booking) { w.google.busyErr = errProvider }, errProvider, awaiting},
		"host is busy": {func(w *calendarWorld, b Booking) {
			w.google.busy = []googlecalendar.Interval{{Start: b.RequestedSlot.Start, End: b.RequestedSlot.End}}
		}, ErrBookingSlotFull, awaiting},
		"calendar reselected meanwhile": {inTransaction(reconnect(func(c *calendarConnection) { c.Generation = "new" })), ErrCalendarAuth, awaiting},
		"calendar disconnecting":        {inTransaction(reconnect(func(c *calendarConnection) { c.Disconnecting = true })), ErrCalendarAuth, awaiting},
		"calendar selection lost":       {inTransaction(reconnect(func(c *calendarConnection) { c.WriteCalendar = "" })), ErrCalendarAuth, awaiting},
		"finalised by another user meanwhile": {inTransaction(edit(func(b *models4bookius.BookingDbo) {
			b.State, b.UserID = models4bookius.BookingStateConfirmed, "other"
		})), ErrCalendarAuth, models4bookius.BookingStateConfirmed},
		"finalised by the same user meanwhile": {inTransaction(edit(func(b *models4bookius.BookingDbo) {
			b.State, b.UserID = models4bookius.BookingStateConfirmed, "uid"
		})), nil, models4bookius.BookingStateConfirmed},
		"slot target names another booking": {func(w *calendarWorld, b Booking) {
			target := dal4bookius.NewBookingSlotTargetEntry("space-1", bookingSlotTargetKey(b.BookingTypeID, b.RequestedSlot))
			change(w.t, w.db, target.Record, func(d *models4bookius.BookingSlotTargetDbo) { d.OccupiedBookings = map[string]bool{"cancelled": true} })
			cancelled := dal4bookius.NewBookingEntry("space-1", "cancelled")
			*cancelled.Data = models4bookius.BookingDbo{SpaceID: "space-1", State: models4bookius.BookingStateCancelled}
			putRecords(w.t, w.db, cancelled.Record)
		}, ErrBookingSlotFull, awaiting},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newCalendarWorld(t)
			held := must[Booking](t)(w.CreateBooking(ctx, w.req))
			tt.arrange(w, held)
			if err := finalise(w.Facade, held); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if got := w.booking(held.ID).State; got != tt.state || w.google.inserted != 0 {
				t.Fatalf("state = %s with %d events, want %s and none", got, w.google.inserted, tt.state)
			}
		})
	}
	t.Run("claim lost to another user", func(t *testing.T) {
		w := newCalendarWorld(t)
		b := must[Booking](t)(w.createBooking(ctx, w.req))
		interleave(t, w.Facade, "Begin", 1, func() {
			changeBooking(t, w.Facade, b.ID, func(b *models4bookius.BookingDbo) { b.UserID = "other" })
		})
		if err := finalise(w.Facade, b); !errors.Is(err, ErrCalendarAuth) || w.booking(b.ID).UserID != "other" {
			t.Fatalf("error = %v, booking %+v", err, w.booking(b.ID))
		}
	})
	t.Run("calendar event pending", func(t *testing.T) {
		w := newCalendarWorld(t)
		b := w.pending()
		got := must[PublicConfirmation](t)(w.FinaliseEmailBooking(ctx, "uid", b.VisitorEmail, "alex", b.ID, true))
		if got.State != models4bookius.BookingStateConfirmed || !got.CalendarInvitations || w.google.inserted != 1 || len(w.mail.messages) != 2 {
			t.Fatalf("%+v, %d events, %d emails", got, w.google.inserted, len(w.mail.messages))
		}
	})
}

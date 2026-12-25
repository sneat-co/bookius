package facade4bookius

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/googlecalendar"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/strongo/validation"
)

var errProvider = errors.New("provider failure")

// calendarStub is a calendarFake whose account answers can be replaced.
type calendarStub struct {
	*calendarFake
	token        *googlecalendar.Token
	exchangeErr  error
	accountErr   error
	calendars    *[]googlecalendar.Calendar
	calendarsErr error
	revokeErr    error
	revoked      []string
	reads        int
}

func (p *calendarStub) Exchange(ctx context.Context, code, verifier string) (googlecalendar.Token, error) {
	if p.exchangeErr != nil || p.token != nil {
		return valueOf(p.token), p.exchangeErr
	}
	return p.calendarFake.Exchange(ctx, code, verifier)
}

func (p *calendarStub) Refresh(ctx context.Context, refresh string) (googlecalendar.Token, error) {
	if p.token != nil {
		return *p.token, nil
	}
	return p.calendarFake.Refresh(ctx, refresh)
}

func (p *calendarStub) Account(ctx context.Context, access string) (googlecalendar.Account, error) {
	if p.accountErr != nil {
		return googlecalendar.Account{}, p.accountErr
	}
	return p.calendarFake.Account(ctx, access)
}

func (p *calendarStub) Calendars(ctx context.Context, access string) ([]googlecalendar.Calendar, error) {
	if p.calendarsErr != nil || p.calendars != nil {
		return valueOf(p.calendars), p.calendarsErr
	}
	return p.calendarFake.Calendars(ctx, access)
}

func (p *calendarStub) Get(ctx context.Context, access, calendar, id string) (googlecalendar.Event, error) {
	p.reads++
	return p.calendarFake.Get(ctx, access, calendar, id)
}

func (p *calendarStub) Revoke(_ context.Context, token string) error {
	p.revoked = append(p.revoked, token)
	return p.revokeErr
}

func valueOf[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

type cipherStub struct {
	testCipher
	sealErr, openErr error
	plaintext        []byte
}

func (c cipherStub) Seal(b, a []byte) ([]byte, error) {
	if c.sealErr != nil {
		return nil, c.sealErr
	}
	return c.testCipher.Seal(b, a)
}

func (c cipherStub) Open(b, a []byte) ([]byte, error) {
	if c.openErr != nil || c.plaintext != nil {
		return c.plaintext, c.openErr
	}
	return c.testCipher.Open(b, a)
}

// calendarWorld is a published page with a connected calendar and email.
type calendarWorld struct {
	*Facade
	t      *testing.T
	google *calendarStub
	mail   *confirmationSenderFake
	now    *time.Time
	req    CreateBookingRequest
}

func newCalendarWorld(t *testing.T) *calendarWorld {
	t.Helper()
	f, p, mail, now, req := confirmationFixture(t)
	w := &calendarWorld{Facade: f, t: t, google: &calendarStub{calendarFake: p}, mail: mail, now: now, req: req}
	f.googleCalendar.Provider = w.google
	return w
}

func (w *calendarWorld) connection() *calendarConnection {
	w.t.Helper()
	return must[*calendarConnection](w.t)(w.loadConnection(ctx, "space-1", "owner"))
}

func (w *calendarWorld) changeConnection(apply func(*calendarConnection)) {
	w.t.Helper()
	changeConnection(w.t, w.Facade, apply)
}

func (w *calendarWorld) booking(id string) Booking {
	w.t.Helper()
	return must[Booking](w.t)(w.GetBooking(ctx, "space-1", id))
}

// pending books while Google cannot say whether the event exists.
func (w *calendarWorld) pending() Booking {
	w.t.Helper()
	w.google.getErr = googlecalendar.ErrUnavailable
	b := must[Booking](w.t)(w.CreateBooking(ctx, verifiedRequest(w.req)))
	w.google.getErr = nil
	if b.State != models4bookius.BookingStatePendingCalendar {
		w.t.Fatalf("state = %s, want pending", b.State)
	}
	return b
}

func (w *calendarWorld) selectCalendars(write string, conflicts ...string) error {
	return w.SelectGoogleCalendars(ctx, "owner", "alex", write, conflicts)
}

func calendarIDs(n int) (ids []string, calendars []googlecalendar.Calendar) {
	for i := range n {
		ids = append(ids, fmt.Sprintf("calendar-%d", i))
		calendars = append(calendars, googlecalendar.Calendar{ID: ids[i], AccessRole: "owner"})
	}
	return ids, calendars
}

func TestCalendarSettingsRejectWithoutChangingTheConnection(t *testing.T) {
	state := strings.Repeat("s", 43)
	fifty, calendars := calendarIDs(51)
	start := func(owner, binding, spaceType string) func(*calendarWorld) error {
		return func(w *calendarWorld) error {
			return ran(w.StartGoogleCalendar(ctx, owner, "alex", binding, spaceType))
		}
	}
	unconfigured := func(run func(*calendarWorld) error) func(*calendarWorld) error {
		return func(w *calendarWorld) error { w.googleCalendar = GoogleCalendarOptions{}; return run(w) }
	}
	callback := func(state string) func(*calendarWorld) error {
		return func(w *calendarWorld) error { return ran(w.GoogleCalendarCallback(ctx, state, "code")) }
	}
	finish := func(state string) func(*calendarWorld) error {
		return func(w *calendarWorld) error {
			return w.FinishGoogleCalendar(ctx, "owner", "alex", "space-1", state, testBinding)
		}
	}
	choose := func(write string, conflicts ...string) func(*calendarWorld) error {
		return func(w *calendarWorld) error { return w.selectCalendars(write, conflicts...) }
	}
	withPending := func(run func(*calendarWorld) error) func(*calendarWorld) error {
		return func(w *calendarWorld) error {
			w.changeConnection(func(c *calendarConnection) { c.Pending = 1 })
			return run(w)
		}
	}
	for name, tt := range map[string]struct {
		run  func(*calendarWorld) error
		want error
	}{
		"start unconfigured":      {unconfigured(start("owner", testBinding, "personal")), googlecalendar.ErrUnavailable},
		"start for a group":       {start("owner", testBinding, "group"), ErrCalendarAuth},
		"start guessable binding": {start("owner", testBinding[:31], "family"), ErrCalendarAuth},
		"start oversized binding": {start("owner", strings.Repeat("b", 201), "company"), ErrCalendarAuth},
		"start by another user":   {start("other", testBinding, "personal"), ErrHandleTaken},
		"start anonymously":       {start("", testBinding, "personal"), ErrHandleTaken},
		"callback unconfigured":   {unconfigured(callback(state)), ErrCalendarAuth},
		"callback short state":    {callback(state[1:]), ErrCalendarAuth},
		"callback unknown state":  {callback(state), ErrCalendarAuth},
		"finish unconfigured":     {unconfigured(finish(state)), ErrCalendarAuth},
		"finish short state":      {finish(state[1:]), ErrCalendarAuth},
		"finish unknown state":    {finish(state), ErrCalendarAuth},
		"select nothing to write": {choose("", "primary-id"), ErrCalendarAuth},
		"select no conflicts":     {choose("primary-id"), ErrCalendarAuth},
		"select too many":         {choose(fifty[0], fifty...), ErrCalendarAuth},
		"select read-only":        {choose("other", "other"), ErrCalendarAuth},
		"select unknown conflict": {choose("primary-id", "stranger"), ErrCalendarAuth},
		"select same twice":       {choose("primary-id", "other", "other"), ErrCalendarAuth},
		"select fifty and another to write": {func(w *calendarWorld) error {
			w.google.calendars = &calendars
			return w.selectCalendars(fifty[50], fifty[:50]...)
		}, ErrCalendarAuth},
		"select while Google fails": {func(w *calendarWorld) error {
			w.google.calendarsErr = errProvider
			return w.selectCalendars("primary-id", "primary-id")
		}, errProvider},
		"select with bookings pending":     {withPending(choose("primary-id", "other")), ErrCalendarPending},
		"disconnect with bookings pending": {withPending(func(w *calendarWorld) error { return w.DisconnectGoogleCalendar(ctx, "owner", "alex") }), ErrCalendarPending},
		"disconnect unreadable token": {func(w *calendarWorld) error {
			w.googleCalendar.Cipher = cipherStub{openErr: errProvider}
			return w.DisconnectGoogleCalendar(ctx, "owner", "alex")
		}, ErrCalendarAuth},
		"disconnect while a booking is made": {func(w *calendarWorld) error {
			interleave(w.t, w.Facade, "Begin", 1, func() { w.changeConnection(func(c *calendarConnection) { c.Pending = 1 }) })
			return w.DisconnectGoogleCalendar(ctx, "owner", "alex")
		}, ErrCalendarPending},
		"context short state": {func(w *calendarWorld) error {
			return ran(w.GoogleOAuthContext(ctx, "owner", state[1:], testBinding))
		}, ErrCalendarAuth},
		"context short binding": {func(w *calendarWorld) error {
			return ran(w.GoogleOAuthContext(ctx, "owner", state, testBinding[:31]))
		}, ErrCalendarAuth},
		"context of another user": {func(w *calendarWorld) error {
			return ran(w.GoogleOAuthContext(ctx, "other", oauthState(w.t, w.Facade), testBinding))
		}, ErrCalendarAuth},
		"complete in another browser": {func(w *calendarWorld) error {
			return ran(w.CompleteGoogleCalendar(ctx, "owner", oauthState(w.t, w.Facade), strings.Repeat("c", 64), "code"))
		}, ErrCalendarAuth},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newCalendarWorld(t)
			before := *w.connection()
			if err := tt.run(w); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			after := *w.connection()
			after.Pending = before.Pending
			if !reflect.DeepEqual(after, before) || len(w.google.revoked) != 0 {
				t.Fatalf("connection changed:\n got %+v\nwant %+v", after, before)
			}
		})
	}
}

// The calendar to write to always counts as a conflict too, and a selection
// invalidates decisions made against the previous one.
func TestSelectGoogleCalendarsAddsTheWriteCalendar(t *testing.T) {
	w := newCalendarWorld(t)
	before := w.connection().Generation
	if err := w.selectCalendars("primary-id", "other"); err != nil {
		t.Fatal(err)
	}
	c := w.connection()
	if c.WriteCalendar != "primary-id" || !reflect.DeepEqual(c.ConflictCalendars, []string{"other", "primary-id"}) || c.Generation == before {
		t.Fatalf("connection = %+v", c)
	}
	interleave(t, w.Facade, "Begin", 1, func() {
		w.changeConnection(func(c *calendarConnection) { c.Generation = "reconnected" })
	})
	if err := w.selectCalendars("primary-id", "primary-id"); !errors.Is(err, ErrCalendarAuth) {
		t.Fatalf("selection for a replaced connection: %v", err)
	}
}

func TestCalendarCallbackReturnsProviderFailuresToTheSettingsPage(t *testing.T) {
	for name, breakIt := range map[string]func(*calendarWorld){
		"exchange refused":    func(w *calendarWorld) { w.google.exchangeErr = errProvider },
		"no offline access":   func(w *calendarWorld) { w.google.token = &googlecalendar.Token{AccessToken: "access"} },
		"account unavailable": func(w *calendarWorld) { w.google.accountErr = errProvider },
		"encryption down":     func(w *calendarWorld) { w.googleCalendar.Cipher = cipherStub{sealErr: errProvider} },
		"expired while waiting": func(w *calendarWorld) {
			interleave(w.t, w.Facade, "Begin", 2, func() { *w.now = w.now.Add(time.Hour) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newCalendarWorld(t)
			state := oauthState(t, w.Facade)
			breakIt(w)
			target, err := w.GoogleCalendarCallback(ctx, state, "code")
			if want := "https://book-online.app/space/personal/space-1/personal-booking?handle=alex&googleError=1"; err != nil || target != want {
				t.Fatalf("target = %q, %v; want %q", target, err, want)
			}
			info, err := w.CompleteGoogleCalendar(ctx, "owner", state, testBinding, "code")
			if name == "expired while waiting" {
				if !errors.Is(err, ErrCalendarAuth) {
					t.Fatalf("expired completion: %+v, %v", info, err)
				}
			} else if err != nil || !info.Failed || info.Ready || info.Finished {
				t.Fatalf("completion = %+v, %v; want failed", info, err)
			}
		})
	}
}

func TestCompleteGoogleCalendarIsRepeatable(t *testing.T) {
	w := newCalendarWorld(t)
	state := oauthState(t, w.Facade)
	must[GoogleOAuthContext](t)(w.CompleteGoogleCalendar(ctx, "owner", state, testBinding, "code"))
	connected := w.connection().Generation
	w.google.exchangeErr = errors.New("code used twice")
	info, err := w.CompleteGoogleCalendar(ctx, "owner", state, testBinding, "code")
	if err != nil || !info.Finished || info.Failed || w.connection().Generation != connected {
		t.Fatalf("repeated completion = %+v, %v", info, err)
	}
}

func TestPendingBookingsKeepTheirGoogleAccount(t *testing.T) {
	w := newCalendarWorld(t)
	w.pending()
	w.google.subject = "another-google-user"
	state := oauthState(t, w.Facade)
	must[string](t)(w.GoogleCalendarCallback(ctx, state, "code"))
	if err := w.FinishGoogleCalendar(ctx, "owner", "alex", "space-1", state, testBinding); !errors.Is(err, ErrCalendarPending) {
		t.Fatalf("error = %v, want pending", err)
	}
	if c := w.connection(); c.Subject != "google-owner" || c.Pending != 1 {
		t.Fatalf("connection = %+v", c)
	}
}

// Whatever makes the token unusable, the owner is told to reconnect and
// nothing is booked past the calendar.
func TestUnusableCalendarTokenAsksToReconnect(t *testing.T) {
	expired := func(w *calendarWorld) { *w.now = w.now.Add(59 * time.Minute) }
	for name, tt := range map[string]struct {
		breakIt func(*calendarWorld)
		want    error
	}{
		"being disconnected": {func(w *calendarWorld) { w.changeConnection(func(c *calendarConnection) { c.Disconnecting = true }) }, ErrCalendarAuth},
		"cannot be decrypted": {func(w *calendarWorld) {
			w.googleCalendar.Cipher = cipherStub{openErr: errProvider}
		}, ErrCalendarAuth},
		"is not a token": {func(w *calendarWorld) { w.googleCalendar.Cipher = cipherStub{plaintext: []byte("?")} }, ErrCalendarAuth},
		"lost permissions": {func(w *calendarWorld) {
			expired(w)
			w.google.token = &googlecalendar.Token{AccessToken: "access", Scope: "email", ExpiresIn: 3600}
		}, ErrCalendarAuth},
		"cannot be encrypted": {func(w *calendarWorld) { expired(w); w.googleCalendar.Cipher = cipherStub{sealErr: errProvider} }, ErrCalendarAuth},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newCalendarWorld(t)
			tt.breakIt(w)
			if status, err := w.GoogleCalendarStatus(ctx, "owner", "alex"); err != nil || !status.Connected || !status.Reconnect {
				t.Fatalf("status = %+v, %v", status, err)
			}
			if err := ran(w.GetPublicPage(ctx, "alex")); !errors.Is(err, tt.want) {
				t.Fatalf("page error = %v, want %v", err, tt.want)
			}
			if err := ran(w.CreateBooking(ctx, w.req)); !errors.Is(err, tt.want) {
				t.Fatalf("booking error = %v, want %v", err, tt.want)
			}
		})
	}
	t.Run("connection replaced during refresh", func(t *testing.T) {
		w := newCalendarWorld(t)
		expired(w)
		interleave(t, w.Facade, "Begin", 1, func() {
			w.changeConnection(func(c *calendarConnection) { c.Generation, c.EncryptedToken = "new", []byte("new") })
		})
		if err := w.selectCalendars("primary-id", "primary-id"); !errors.Is(err, ErrCalendarAuth) {
			t.Fatalf("error = %v", err)
		}
		if got := string(w.connection().EncryptedToken); got != "new" {
			t.Fatalf("refresh overwrote the new token with %q", got)
		}
	})
}

// Clients iterate these lists, so they are never null.
func TestGoogleCalendarStatusListsAreNeverNull(t *testing.T) {
	status := func(w *calendarWorld) (CalendarStatus, string) {
		s := must[CalendarStatus](t)(w.GoogleCalendarStatus(ctx, "owner", "alex"))
		raw := must[[]byte](t)(json.Marshal(s))
		return s, string(raw)
	}
	w := newCalendarWorld(t)
	if s, _ := status(w); !s.Connected || s.Reconnect || s.Email != "host@example.com" || s.WriteCalendar != "primary-id" || len(s.Calendars) != 2 || !reflect.DeepEqual(s.ConflictCalendars, []string{"primary-id"}) {
		t.Fatalf("status = %+v", s)
	}
	w.changeConnection(func(c *calendarConnection) { c.WriteCalendar, c.ConflictCalendars = "", nil })
	w.google.calendars = new([]googlecalendar.Calendar)
	if _, raw := status(w); !strings.Contains(raw, `"conflictCalendars":[],"calendars":[]`) {
		t.Fatalf("connected without a selection: %s", raw)
	}
	if err := ran(w.GetPublicPage(ctx, "alex")); !errors.Is(err, googlecalendar.ErrUnavailable) {
		t.Fatalf("page without conflict calendars: %v", err)
	}
	w.google.calendarsErr = errProvider
	if s, _ := status(w); !s.Reconnect {
		t.Fatalf("status = %+v, want reconnect", s)
	}
	if err := w.DisconnectGoogleCalendar(ctx, "owner", "alex"); err != nil {
		t.Fatal(err)
	}
	if s, raw := status(w); s.Connected || !strings.Contains(raw, `"conflictCalendars":[],"calendars":[]`) {
		t.Fatalf("disconnected: %s", raw)
	}
	if err := w.DisconnectGoogleCalendar(ctx, "owner", "alex"); err != nil || len(w.google.revoked) != 1 {
		t.Fatalf("disconnecting twice: %v, revoked %v", err, w.google.revoked)
	}
}

func TestDisconnectIsRetriedUntilGoogleRevokes(t *testing.T) {
	w := newCalendarWorld(t)
	w.google.revokeErr = errProvider
	if err := w.DisconnectGoogleCalendar(ctx, "owner", "alex"); !errors.Is(err, errProvider) {
		t.Fatal(err)
	}
	if c := w.connection(); !c.Disconnecting || len(c.EncryptedToken) == 0 {
		t.Fatalf("connection after a failed revocation: %+v", c)
	}
	w.google.revokeErr = nil
	interleave(t, w.Facade, "Begin", 2, func() {
		w.changeConnection(func(c *calendarConnection) { c.Disconnecting = false })
	})
	if err := w.DisconnectGoogleCalendar(ctx, "owner", "alex"); !errors.Is(err, ErrCalendarPending) {
		t.Fatalf("connection reused during revocation: %v", err)
	}
	if err := w.DisconnectGoogleCalendar(ctx, "owner", "alex"); err != nil {
		t.Fatal(err)
	}
	if c := w.connection(); c.Subject != "" || len(c.EncryptedToken) != 0 || c.Disconnecting {
		t.Fatalf("disconnected connection: %+v", c)
	}
	if !reflect.DeepEqual(w.google.revoked, []string{"refresh", "refresh", "refresh"}) {
		t.Fatalf("revoked = %v", w.google.revoked)
	}
}

// A pending booking is confirmed only against its own event, and cancelled only
// when Google certainly has none.
func TestPendingCalendarBookingOutcomes(t *testing.T) {
	event := func(change func(*googlecalendar.Event)) func(*calendarWorld, Booking) {
		return func(w *calendarWorld, b Booking) {
			e := bookingEvent(b, "host@example.com")
			change(&e)
			w.google.events[e.ID] = e
		}
	}
	busy := func(w *calendarWorld, b Booking) {
		w.google.busy = []googlecalendar.Interval{{Start: b.RequestedSlot.Start, End: b.RequestedSlot.End}}
	}
	beforeTransaction := func(nth int, hook func(*calendarWorld, Booking)) func(*calendarWorld, Booking) {
		return func(w *calendarWorld, b Booking) {
			interleave(w.t, w.Facade, "Begin", nth, func() { hook(w, b) })
		}
	}
	loseLease := func(w *calendarWorld, b Booking) {
		changeBooking(w.t, w.Facade, b.ID, func(b *models4bookius.BookingDbo) { b.CalendarLease = "another" })
	}
	const pending, confirmed, cancelled = models4bookius.BookingStatePendingCalendar, models4bookius.BookingStateConfirmed, models4bookius.BookingStateCancelled
	for name, tt := range map[string]struct {
		arrange  func(*calendarWorld, Booking)
		want     models4bookius.BookingState
		inserted int
	}{
		"no event yet":                   {func(*calendarWorld, Booking) {}, confirmed, 1},
		"own event":                      {event(func(*googlecalendar.Event) {}), confirmed, 0},
		"event deleted":                  {event(func(e *googlecalendar.Event) { e.Status = "cancelled" }), pending, 0},
		"event moved":                    {event(func(e *googlecalendar.Event) { e.Start.DateTime = e.Start.DateTime.Add(time.Minute) }), pending, 0},
		"visitor removed from the event": {event(func(e *googlecalendar.Event) { e.Attendees = e.Attendees[:1] }), pending, 0},
		"calendar reselected": {func(w *calendarWorld, _ Booking) {
			w.changeConnection(func(c *calendarConnection) { c.Generation = "new" })
		}, pending, 0},
		"reconciled by another request": {func(w *calendarWorld, b Booking) {
			changeBooking(w.t, w.Facade, b.ID, func(b *models4bookius.BookingDbo) { b.CalendarLeaseUntil = w.now.Add(time.Second) })
		}, pending, 0},
		"token unreadable": {func(w *calendarWorld, _ Booking) { w.googleCalendar.Cipher = cipherStub{openErr: errProvider} }, pending, 0},
		"busy unknown":     {func(w *calendarWorld, _ Booking) { w.google.busyErr = errProvider }, pending, 0},
		"host busy since":  {busy, cancelled, 0},
		"host busy, perhaps with this event": {func(w *calendarWorld, b Booking) {
			busy(w, b)
			changeBooking(w.t, w.Facade, b.ID, func(b *models4bookius.BookingDbo) { b.CalendarAttempted = true })
		}, pending, 0},
		"lease lost before inserting":  {beforeTransaction(2, loseLease), pending, 0},
		"lease lost before confirming": {beforeTransaction(3, loseLease), pending, 1},
		"confirmed meanwhile": {beforeTransaction(3, func(w *calendarWorld, b Booking) {
			changeBooking(w.t, w.Facade, b.ID, func(b *models4bookius.BookingDbo) { b.State = confirmed })
			w.changeConnection(func(c *calendarConnection) { c.Pending-- })
		}), confirmed, 1},
		"pending count corrupt": {beforeTransaction(3, func(w *calendarWorld, _ Booking) {
			w.changeConnection(func(c *calendarConnection) { c.Pending = 0 })
		}), pending, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newCalendarWorld(t)
			b := w.pending()
			tt.arrange(w, b)
			got := w.reconcileCalendarBooking(ctx, b, w.connection())
			saved := w.booking(b.ID)
			if got.State != tt.want || saved.State != tt.want || w.google.inserted != tt.inserted {
				t.Fatalf("returned %s, saved %s, %d events; want %s, %d", got.State, saved.State, w.google.inserted, tt.want, tt.inserted)
			}
			wantPending := 0
			if tt.want == pending && name != "pending count corrupt" {
				wantPending = 1
			}
			if c := w.connection(); c.Pending != wantPending {
				t.Fatalf("connection has %d pending bookings, want %d", c.Pending, wantPending)
			}
			target := dal4bookius.NewBookingSlotTargetEntry("space-1", bookingSlotTargetKey(b.BookingTypeID, b.RequestedSlot))
			if err := w.db.Get(ctx, target.Record); err != nil {
				t.Fatal(err)
			}
			if target.Data.OccupiedBookings[b.ID] != (tt.want != cancelled) {
				t.Fatalf("%s booking: slot occupied by %v", tt.want, target.Data.OccupiedBookings)
			}
		})
	}
}

// A rejected event releases the place, unless storage failed on the way: then
// the booking stays pending together with its place.
func TestRejectedCalendarBookingReleasesItsSlotOrStaysPending(t *testing.T) {
	var w *calendarWorld
	var id string
	disturb(t, func(t *testing.T) (*Facade, func() error) {
		w = newCalendarWorld(t)
		b := w.pending()
		id = b.ID
		w.google.rejected = true
		return w.Facade, func() error { w.reconcileCalendarBooking(ctx, b, w.connection()); return nil }
	}, func(f *Facade, call string) error {
		if strings.HasPrefix(call, "Get ") {
			return nil // The test's own read of the connection.
		}
		return errInjected
	}, func(f *Facade, _ func() error, call string, _ error) {
		b := w.booking(id)
		target := dal4bookius.NewBookingSlotTargetEntry("space-1", bookingSlotTargetKey(b.BookingTypeID, b.RequestedSlot))
		if err := f.db.Get(ctx, target.Record); err != nil {
			t.Fatal(err)
		}
		isPending := b.State == models4bookius.BookingStatePendingCalendar
		if w.connection().Pending == 1 != isPending || target.Data.OccupiedBookings[id] != isPending {
			t.Fatalf("after failed %q: %s booking, %+v, %+v", call, b.State, w.connection(), target.Data)
		}
	})
	if b := w.booking(id); b.State != models4bookius.BookingStateCancelled {
		t.Fatalf("undisturbed rejection left the booking %s", b.State)
	}
	// Cancelled is final: the owner may cancel it again without effect.
	if err := w.CancelBooking(ctx, "space-1", id); err != nil {
		t.Fatalf("cancelling a cancelled calendar booking: %v", err)
	}
}

func TestOwnerRetryIsBounded(t *testing.T) {
	w := newCalendarWorld(t)
	generation := w.connection().Generation
	for i := range 12 {
		b := dal4bookius.NewBookingEntry("space-1", fmt.Sprintf("booking-%02d", i))
		*b.Data = models4bookius.BookingDbo{SpaceID: "space-1", BookingTypeID: "personal-alex", State: models4bookius.BookingStatePendingCalendar, CalendarGeneration: generation, CalendarID: "primary-id", CalendarOwner: "owner"}
		if i == 0 {
			b.Data.State = models4bookius.BookingStateConfirmed
		}
		putRecords(t, w.db, b.Record)
	}
	w.google.getErr = googlecalendar.ErrUnavailable
	if err := w.RetryOwnerCalendarBookings(ctx, "owner", "alex"); err != nil {
		t.Fatal(err)
	}
	if w.google.reads != 10 {
		t.Fatalf("%d bookings retried, want 10 of 11", w.google.reads)
	}
}

// The page, its calendar and the booking may change between the checks and the
// transaction that takes the slot.
func TestReservationRechecksWhatChangedMeanwhile(t *testing.T) {
	bookingType := dal4bookius.NewBookingTypeEntry("space-1", "personal-alex")
	disconnected := func(w *calendarWorld) {
		if err := w.DisconnectGoogleCalendar(ctx, "owner", "alex"); err != nil {
			w.t.Fatal(err)
		}
	}
	nothing := func(*calendarWorld) {}
	for name, tt := range map[string]struct {
		arrange, meanwhile func(*calendarWorld)
		want               error
	}{
		"page deleted": {nothing, func(w *calendarWorld) {
			if err := w.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
				return tx.Delete(ctx, bookingType.Key)
			}); err != nil {
				w.t.Fatal(err)
			}
		}, ErrBookingTypeNotFound},
		"page of another space": {nothing, func(w *calendarWorld) {
			change(w.t, w.db, dal4bookius.NewBookingTypeEntry("space-1", "personal-alex").Record, func(b *models4bookius.BookingTypeDbo) { b.SpaceID = "space-2" })
		}, ErrBookingTypeNotFound},
		"calendar reselected": {nothing, func(w *calendarWorld) {
			w.changeConnection(func(c *calendarConnection) { c.Generation = "new" })
		}, ErrCalendarAuth},
		"calendar connected": {disconnected, func(w *calendarWorld) {
			w.changeConnection(func(c *calendarConnection) { c.Subject = "google-owner" })
		}, ErrCalendarAuth},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newCalendarWorld(t)
			tt.arrange(w)
			interleave(t, w.Facade, "Begin", 1, func() { tt.meanwhile(w) })
			if err := ran(w.createBooking(ctx, w.req)); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if err := ran(w.GetBooking(ctx, "space-1", calendarBookingID(w.req))); !errors.Is(err, ErrBookingNotFound) {
				t.Fatalf("a booking was stored: %v", err)
			}
		})
	}
	t.Run("same request completed", func(t *testing.T) {
		w := newCalendarWorld(t)
		var first Booking
		interleave(t, w.Facade, "Begin", 1, func() { first = must[Booking](t)(w.createBooking(ctx, w.req)) })
		second := must[Booking](t)(w.createBooking(ctx, w.req))
		if second.ID != first.ID || second.State != models4bookius.BookingStateConfirmed || w.google.inserted != 1 {
			t.Fatalf("first %+v, second %+v, %d events", first, second, w.google.inserted)
		}
	})
	t.Run("no retry identifier", func(t *testing.T) {
		w := newCalendarWorld(t)
		w.req.RequestID = "short"
		if err := ran(w.createBooking(ctx, w.req)); !validation.IsValidationError(err) {
			t.Fatalf("error = %v, want a validation error", err)
		}
	})
}

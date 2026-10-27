// Copyright (c) Sneat Co.
package facade4bookius

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/googlecalendar"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type testCipher struct{}

func (testCipher) Seal(b, a []byte) ([]byte, error) {
	return append([]byte(digest(string(a))+":"), b...), nil
}
func (testCipher) Open(b, a []byte) ([]byte, error) {
	prefix := digest(string(a)) + ":"
	if !strings.HasPrefix(string(b), prefix) {
		return nil, ErrCalendarAuth
	}
	return b[len(prefix):], nil
}

type calendarFake struct {
	rejected bool
	googlecalendar.Provider
	mu         sync.Mutex
	busy       []googlecalendar.Interval
	busyErr    error
	getErr     error
	inserted   int
	events     map[string]googlecalendar.Event
	uncertain  bool
	subject    string
	refreshErr bool
}

func (p *calendarFake) AuthorizationURL(state, verifier string) string {
	return "https://accounts.google.com/?state=" + state + "&challenge=" + digest(verifier)
}
func (p *calendarFake) Exchange(context.Context, string, string) (googlecalendar.Token, error) {
	return googlecalendar.Token{AccessToken: "access", RefreshToken: "refresh", ExpiresIn: 3600}, nil
}
func (p *calendarFake) Refresh(context.Context, string) (googlecalendar.Token, error) {
	if p.refreshErr {
		return googlecalendar.Token{}, googlecalendar.ErrUnavailable
	}
	return googlecalendar.Token{AccessToken: "renewed", ExpiresIn: 3600}, nil
}
func (p *calendarFake) Account(context.Context, string) (googlecalendar.Account, error) {
	sub := p.subject
	if sub == "" {
		sub = "google-owner"
	}
	return googlecalendar.Account{Subject: sub, Email: "host@example.com", EmailVerified: true}, nil
}
func (p *calendarFake) Calendars(context.Context, string) ([]googlecalendar.Calendar, error) {
	return []googlecalendar.Calendar{{ID: "primary-id", Summary: "Main", Primary: true, AccessRole: "owner"}, {ID: "other", Summary: "Other", AccessRole: "reader"}}, nil
}
func (p *calendarFake) Busy(context.Context, string, []string, time.Time, time.Time) ([]googlecalendar.Interval, error) {
	return p.busy, p.busyErr
}
func (p *calendarFake) Insert(_ context.Context, _, _ string, e googlecalendar.Event) (googlecalendar.Event, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.rejected {
		return googlecalendar.Event{}, googlecalendar.ErrRejected
	}
	if _, ok := p.events[e.ID]; ok {
		return googlecalendar.Event{}, googlecalendar.ErrConflict
	}
	p.inserted++
	p.events[e.ID] = e
	if p.uncertain {
		return googlecalendar.Event{}, googlecalendar.ErrUnavailable
	}
	return e, nil
}
func (p *calendarFake) Get(_ context.Context, _, _, id string) (googlecalendar.Event, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.getErr != nil {
		return googlecalendar.Event{}, p.getErr
	}
	if e, ok := p.events[id]; ok {
		return e, nil
	}
	return googlecalendar.Event{}, googlecalendar.ErrNotFound
}
func (p *calendarFake) Revoke(context.Context, string) error { return nil }
func calendarFixture(t *testing.T) (*Facade, *calendarFake, *time.Time, CreateBookingRequest) {
	t.Helper()
	now := time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	p := &calendarFake{events: map[string]googlecalendar.Event{}}
	f.googleCalendar = GoogleCalendarOptions{Provider: p, Cipher: testCipher{}}
	slot := slot(now.Add(2 * time.Hour))
	slot.Timezone = "Europe/Dublin"
	if e := f.PublishPublicPage(context.Background(), "owner", PublishPublicPageRequest{SpaceID: "space-1", Handle: "alex", DisplayName: "Alex", Timezone: "Europe/Dublin", DurationMinutes: 60, Slots: []models4bookius.BookingSlot{slot}}); e != nil {
		t.Fatal(e)
	}
	connectCalendar(t, f)
	req := CreateBookingRequest{RequestID: strings.Repeat("a", 64), SpaceID: "space-1", BookingTypeID: "personal-alex", RequestedSlot: slot, VisitorName: "Visitor", VisitorEmail: "visitor@example.com", Subject: "Demo", Message: "Existing project"}
	return f, p, &now, req
}
func connectCalendar(t *testing.T, f *Facade) {
	t.Helper()
	ctx := context.Background()
	binding := strings.Repeat("b", 64)
	target, e := f.StartGoogleCalendar(ctx, "owner", "alex", binding, "personal")
	if e != nil {
		t.Fatal(e)
	}
	u, _ := url.Parse(target)
	state := u.Query().Get("state")
	target, e = f.GoogleCalendarCallback(ctx, state, "authorization-code")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(target, "/space/personal/space-1/personal-booking?") {
		t.Fatalf("callback route %s", target)
	}
	if e = f.FinishGoogleCalendar(ctx, "owner", "alex", "space-1", state, binding); e != nil {
		t.Fatal(e)
	}
	if e = f.SelectGoogleCalendars(ctx, "owner", "alex", "primary-id", []string{"primary-id"}); e != nil {
		t.Fatal(e)
	}
}
func TestGoogleCalendarBusyAllDurationsAndOwnerWindows(t *testing.T) {
	f, p, _, req := calendarFixture(t)
	ctx := context.Background()
	p.busy = []googlecalendar.Interval{{Start: req.RequestedSlot.Start, End: req.RequestedSlot.End}}
	for _, d := range []int{10, 15, 20, 30, 60} {
		page, e := f.GetPublicPage(ctx, "alex", d)
		if e != nil || len(page.Slots) != 0 {
			t.Fatalf("duration %d: %+v %v", d, page, e)
		}
	}
	owner, e := f.OwnerPublicPageConfig(ctx, "owner", "alex")
	if e != nil || len(owner.Slots) != 1 {
		t.Fatalf("owner windows %+v %v", owner, e)
	}
	_, e = f.createBooking(ctx, req)
	if !errors.Is(e, ErrBookingSlotFull) {
		t.Fatalf("generic bypass %v", e)
	}
	p.busyErr = googlecalendar.ErrUnavailable
	if _, e = f.GetPublicPage(ctx, "alex"); e == nil {
		t.Fatal("provider failure exposed availability")
	}
}
func TestGoogleCalendarIdempotentTimeoutAndOwnership(t *testing.T) {
	f, p, _, req := calendarFixture(t)
	ctx := context.Background()
	p.uncertain = true
	made, e := f.createBooking(ctx, req)
	if e != nil || made.State != models4bookius.BookingStateConfirmed || p.inserted != 1 {
		t.Fatalf("booking %+v %v inserts %d", made, e, p.inserted)
	}
	again, e := f.createBooking(ctx, req)
	if e != nil || again.ID != made.ID || p.inserted != 1 {
		t.Fatal("retry duplicated invitation")
	}
	req.VisitorEmail = "attacker@example.com"
	if _, e = f.createBooking(ctx, req); e == nil {
		t.Fatal("request capability accepted a different payload")
	}
	event := p.events[made.ID]
	if len(event.Attendees) != 2 || event.Attendees[0].Email != "host@example.com" || !strings.Contains(event.Description, "Existing project") {
		t.Fatalf("invite content %+v", event)
	}
	if e = f.CancelBooking(ctx, made.SpaceID, made.ID); !errors.Is(e, ErrCalendarPending) {
		t.Fatalf("generic cancellation released Google event: %v", e)
	}
}
func TestGoogleCalendarPendingRetainsOccupancyAndRecovery(t *testing.T) {
	f, p, _, req := calendarFixture(t)
	ctx := context.Background()
	p.getErr = googlecalendar.ErrUnavailable
	made, e := f.createBooking(ctx, req)
	if e != nil || made.State != models4bookius.BookingStatePendingCalendar {
		t.Fatalf("%+v %v", made, e)
	}
	other := req
	other.RequestID = strings.Repeat("c", 64)
	other.RequestedSlot.End = other.RequestedSlot.Start.Add(20 * time.Minute)
	if _, e = f.createBooking(ctx, other); !errors.Is(e, ErrBookingSlotFull) {
		t.Fatalf("mixed duration overlap %v", e)
	}
	if e = f.DisconnectGoogleCalendar(ctx, "owner", "alex"); !errors.Is(e, ErrCalendarPending) {
		t.Fatalf("disconnect stranded pending: %v", e)
	}
	p.getErr = nil
	if e = f.RetryOwnerCalendarBookings(ctx, "owner", "alex"); e != nil {
		t.Fatal(e)
	}
	loaded, _ := f.GetBooking(ctx, made.SpaceID, made.ID)
	if loaded.State != models4bookius.BookingStateConfirmed || p.inserted != 1 {
		t.Fatalf("owner recovery %+v", loaded)
	}
}
func TestGoogleOAuthStateExpiryReplayAndBindings(t *testing.T) {
	f, _, now, _ := calendarFixture(t)
	ctx := context.Background()
	binding := strings.Repeat("d", 64)
	target, _ := f.StartGoogleCalendar(ctx, "owner", "alex", binding, "personal")
	u, _ := url.Parse(target)
	state := u.Query().Get("state")
	if _, e := f.GoogleCalendarCallback(ctx, state, "code"); e != nil {
		t.Fatal(e)
	}
	if _, e := f.GoogleCalendarCallback(ctx, state, "code"); e == nil {
		t.Fatal("callback replay")
	}
	if e := f.FinishGoogleCalendar(ctx, "stranger", "alex", "space-1", state, binding); e == nil {
		t.Fatal("wrong user")
	}
	if e := f.FinishGoogleCalendar(ctx, "owner", "alex", "space-1", state, strings.Repeat("e", 64)); e == nil {
		t.Fatal("wrong browser")
	}
	*now = now.Add(11 * time.Minute)
	if e := f.FinishGoogleCalendar(ctx, "owner", "alex", "space-1", state, binding); e == nil {
		t.Fatal("expired finish")
	}
	target, _ = f.StartGoogleCalendar(ctx, "owner", "alex", binding, "personal")
	u, _ = url.Parse(target)
	*now = now.Add(11 * time.Minute)
	if _, e := f.GoogleCalendarCallback(ctx, u.Query().Get("state"), "code"); e == nil {
		t.Fatal("expired callback")
	}
}
func TestGoogleEventRecoveryRejectsUnknownOwnership(t *testing.T) {
	f, p, _, req := calendarFixture(t)
	wrong := bookingEvent(Booking{ID: calendarBookingID(req), BookingDbo: models4bookius.BookingDbo{RequestedSlot: req.RequestedSlot}}, "host@example.com")
	wrong.ID = calendarBookingID(req)
	p.events[wrong.ID] = wrong
	made, e := f.createBooking(context.Background(), req)
	if e != nil || made.State != models4bookius.BookingStatePendingCalendar || p.inserted != 0 {
		t.Fatalf("unknown event accepted %+v %v", made, e)
	}
}
func TestGoogleTokenRefreshAndRevokedFailClosed(t *testing.T) {
	f, p, now, req := calendarFixture(t)
	*now = now.Add(61 * time.Minute)
	p.refreshErr = true
	if _, e := f.GetPublicPage(context.Background(), "alex"); e == nil {
		t.Fatal("revoked access exposed slots")
	}
	req.RequestedSlot.Start = now.Add(time.Hour)
	if _, e := f.createBooking(context.Background(), req); e == nil {
		t.Fatal("revoked access accepted booking")
	}
	status, e := f.GoogleCalendarStatus(context.Background(), "owner", "alex")
	if e != nil || !status.Reconnect {
		t.Fatalf("status %+v %v", status, e)
	}
}
func TestCalendarBookingDBFinalizationFailureIsRecoverable(t *testing.T) {
	// Simulate the durable post-provider/pre-finalization state directly: it is
	// exactly what survives a request crash or failed Firestore final write.
	f, p, _, req := calendarFixture(t)
	ctx := context.Background()
	c, _ := f.loadConnection(ctx, "space-1", "owner")
	req.calendar = c
	req.calendarOwner = "owner"
	req.fingerprint = bookingFingerprint(req)
	b, e := f.reserveBooking(ctx, req)
	if e != nil {
		t.Fatal(e)
	}
	p.events[b.ID] = bookingEvent(b, c.Email)
	made, e := f.createBooking(ctx, req)
	if e != nil || made.State != models4bookius.BookingStateConfirmed || p.inserted != 0 {
		t.Fatalf("crash recovery %+v %v", made, e)
	}
}
func TestGoogleReconnectPendingPreservesGeneration(t *testing.T) {
	f, p, _, req := calendarFixture(t)
	p.getErr = googlecalendar.ErrUnavailable
	_, _ = f.createBooking(context.Background(), req)
	before, _ := f.loadConnection(context.Background(), "space-1", "owner")
	binding := strings.Repeat("f", 64)
	target, _ := f.StartGoogleCalendar(context.Background(), "owner", "alex", binding, "personal")
	u, _ := url.Parse(target)
	state := u.Query().Get("state")
	_, _ = f.GoogleCalendarCallback(context.Background(), state, "code")
	if e := f.FinishGoogleCalendar(context.Background(), "owner", "alex", "space-1", state, binding); e != nil {
		t.Fatal(e)
	}
	after, _ := f.loadConnection(context.Background(), "space-1", "owner")
	if before.Generation != after.Generation || after.Pending != 1 || after.WriteCalendar != "primary-id" {
		t.Fatalf("reconnect stranded pending %+v", after)
	}
	raw, _ := json.Marshal(after)
	if strings.Contains(string(raw), "authorization-code") {
		t.Fatal("code persisted")
	}
}

func TestGoogleMixedDurationRaceAndDuplicateRetry(t *testing.T) {
	f, p, _, req := calendarFixture(t)
	ctx := context.Background()
	first := req
	first.RequestedSlot.End = first.RequestedSlot.Start.Add(20 * time.Minute)
	second := req
	second.RequestID = strings.Repeat("z", 64)
	second.RequestedSlot.End = second.RequestedSlot.Start.Add(30 * time.Minute)
	start := make(chan struct{})
	results := make(chan error, 2)
	var group sync.WaitGroup
	for _, r := range []CreateBookingRequest{first, second} {
		group.Add(1)
		go func(r CreateBookingRequest) {
			defer group.Done()
			<-start
			_, e := f.createBooking(ctx, r)
			results <- e
		}(r)
	}
	close(start)
	group.Wait()
	close(results)
	success, full := 0, 0
	for e := range results {
		if e == nil {
			success++
		} else if errors.Is(e, ErrBookingSlotFull) {
			full++
		} else {
			t.Fatal(e)
		}
	}
	if success != 1 || full != 1 || p.inserted != 1 {
		t.Fatalf("race successes=%d full=%d inserts=%d", success, full, p.inserted)
	}
}
func TestGoogleSameRequestConcurrentRetriesInsertOnce(t *testing.T) {
	f, p, _, req := calendarFixture(t)
	ctx := context.Background()
	var group sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			b, e := f.createBooking(ctx, req)
			if e == nil && b.ID != calendarBookingID(req) {
				e = errors.New("retry changed identity")
			}
			results <- e
		}()
	}
	group.Wait()
	close(results)
	for e := range results {
		if e != nil {
			t.Fatal(e)
		}
	}
	if p.inserted != 1 {
		t.Fatalf("duplicate invitations=%d", p.inserted)
	}
}
func TestGoogleMissingHostConfigurationFailsClosedForConnectedPage(t *testing.T) {
	f, _, _, req := calendarFixture(t)
	f.googleCalendar = GoogleCalendarOptions{}
	if _, e := f.GetPublicPage(context.Background(), "alex"); e == nil {
		t.Fatal("missing provider exposed connected availability")
	}
	if _, e := f.createBooking(context.Background(), req); e == nil {
		t.Fatal("missing provider accepted connected booking")
	}
}

func TestGoogleOAuthCancellationReturnsToSettingsWithoutChangingConnection(t *testing.T) {
	f, _, _, _ := calendarFixture(t)
	ctx := context.Background()
	before, _ := f.loadConnection(ctx, "space-1", "owner")
	target, e := f.StartGoogleCalendar(ctx, "owner", "alex", strings.Repeat("b", 64), "personal")
	if e != nil {
		t.Fatal(e)
	}
	u, _ := url.Parse(target)
	state := u.Query().Get("state")
	target, e = f.GoogleCalendarCallback(ctx, state, "")
	if e != nil || !strings.Contains(target, "/space/personal/space-1/personal-booking?") || !strings.Contains(target, "googleError=1") || strings.Contains(target, "googleState") {
		t.Fatalf("cancel journey %s %v", target, e)
	}
	after, _ := f.loadConnection(ctx, "space-1", "owner")
	if before.Generation != after.Generation {
		t.Fatal("cancel changed connection")
	}
	if _, e = f.GoogleCalendarCallback(ctx, state, "code"); e == nil {
		t.Fatal("cancel state replay")
	}
}

func TestGoogleStaleOAuthFinishCannotRestoreDisconnectedGrant(t *testing.T) {
	f, _, _, _ := calendarFixture(t)
	ctx := context.Background()
	binding := strings.Repeat("c", 64)
	target, e := f.StartGoogleCalendar(ctx, "owner", "alex", binding, "personal")
	if e != nil {
		t.Fatal(e)
	}
	u, _ := url.Parse(target)
	state := u.Query().Get("state")
	if _, e = f.GoogleCalendarCallback(ctx, state, "code"); e != nil {
		t.Fatal(e)
	}
	if e = f.DisconnectGoogleCalendar(ctx, "owner", "alex"); e != nil {
		t.Fatal(e)
	}
	if e = f.FinishGoogleCalendar(ctx, "owner", "alex", "space-1", state, binding); e == nil {
		t.Fatal("stale callback restored revoked connection")
	}
	connection, _ := f.loadConnection(ctx, "space-1", "owner")
	if connection.Subject != "" {
		t.Fatal("disconnected grant restored")
	}
}

func TestGoogleMalformedEmailCannotReserveOrWedgeConnection(t *testing.T) {
	f, p, _, req := calendarFixture(t)
	ctx := context.Background()
	for _, email := range []string{"@", "x@", "a@@b", "a@-bad.example", "Name <good@example.com>", "a@localhost", "a@bad..example"} {
		req.VisitorEmail = email
		if _, e := f.createBooking(ctx, req); e == nil {
			t.Fatalf("accepted %q", email)
		}
	}
	c, _ := f.loadConnection(ctx, "space-1", "owner")
	bookings, _ := f.OwnerBookings(ctx, "owner", "alex")
	if c.Pending != 0 || len(bookings) != 0 || p.inserted != 0 {
		t.Fatalf("malformed email reserved pending=%d bookings=%d inserts=%d", c.Pending, len(bookings), p.inserted)
	}
}
func TestGoogleDefinitiveFirstInsertRejectionReleasesReservation(t *testing.T) {
	f, p, _, req := calendarFixture(t)
	p.rejected = true
	b, e := f.createBooking(context.Background(), req)
	if e != nil || b.State != models4bookius.BookingStateCancelled {
		t.Fatalf("rejected event left pending %+v %v", b, e)
	}
	c, _ := f.loadConnection(context.Background(), "space-1", "owner")
	page, e := f.GetPublicPage(context.Background(), "alex", 60)
	if c.Pending != 0 || e != nil || len(page.Slots) != 1 {
		t.Fatalf("rejection did not release pending=%d page=%+v err=%v", c.Pending, page, e)
	}
}
func TestGoogleFinishMatchesAuthorizedHandleAndSpace(t *testing.T) {
	f, _, _, _ := calendarFixture(t)
	ctx := context.Background()
	binding := strings.Repeat("f", 64)
	target, _ := f.StartGoogleCalendar(ctx, "owner", "alex", binding, "personal")
	u, _ := url.Parse(target)
	state := u.Query().Get("state")
	_, _ = f.GoogleCalendarCallback(ctx, state, "code")
	for _, pair := range [][2]string{{"other", "space-1"}, {"alex", "other-space"}} {
		if e := f.FinishGoogleCalendar(ctx, "owner", pair[0], pair[1], state, binding); e == nil {
			t.Fatal("OAuth state attached outside authorized handle/space")
		}
	}
	if e := f.FinishGoogleCalendar(ctx, "owner", "alex", "space-1", state, binding); e != nil {
		t.Fatal(e)
	}
}

func TestGoogleLaterRejectionCannotReleasePriorUncertainAttempt(t *testing.T) {
	f, p, _, req := calendarFixture(t)
	ctx := context.Background()
	c, _ := f.loadConnection(ctx, "space-1", "owner")
	req.calendar = c
	req.calendarOwner = "owner"
	req.fingerprint = bookingFingerprint(req)
	b, e := f.reserveBooking(ctx, req)
	if e != nil {
		t.Fatal(e)
	}
	entry := dal4bookius.NewBookingEntry(b.SpaceID, b.ID)
	if e = f.db.Get(ctx, entry.Record); e != nil {
		t.Fatal(e)
	}
	entry.Data.CalendarAttempted = true
	if e = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error { return tx.Set(ctx, entry.Record) }); e != nil {
		t.Fatal(e)
	}
	p.rejected = true
	b, e = f.createBooking(ctx, req)
	if e != nil || b.State != models4bookius.BookingStatePendingCalendar {
		t.Fatalf("prior uncertain attempt released %+v %v", b, e)
	}
	c, _ = f.loadConnection(ctx, "space-1", "owner")
	if c.Pending != 1 {
		t.Fatal("prior uncertainty lost occupancy")
	}
}

func TestGoogleConfirmedRetrySurvivesDisconnect(t *testing.T) {
	f, p, _, req := calendarFixture(t)
	ctx := context.Background()
	made, e := f.createBooking(ctx, req)
	if e != nil || made.State != models4bookius.BookingStateConfirmed {
		t.Fatal(e)
	}
	if e = f.DisconnectGoogleCalendar(ctx, "owner", "alex"); e != nil {
		t.Fatal(e)
	}
	again, e := f.createBooking(ctx, req)
	if e != nil || again.ID != made.ID || again.State != models4bookius.BookingStateConfirmed || p.inserted != 1 {
		t.Fatalf("confirmed retry lost after disconnect %+v %v inserts=%d", again, e, p.inserted)
	}
}

func TestPublicNonconnectedRetryIsIdempotentAfterLostResponse(t *testing.T) {
	now := time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()
	available := slot(now.Add(2 * time.Hour))
	if e := f.PublishPublicPage(ctx, "owner", PublishPublicPageRequest{SpaceID: "space-1", Handle: "alex", DisplayName: "Alex", Timezone: "Europe/Dublin", DurationMinutes: 60, Slots: []models4bookius.BookingSlot{available}}); e != nil {
		t.Fatal(e)
	}
	req := CreateBookingRequest{RequestID: strings.Repeat("a", 64), RequestedSlot: available, VisitorName: "Guest", VisitorEmail: "guest@example.com"}
	made, e := f.CreatePublicBooking(ctx, "alex", req)
	if e != nil {
		t.Fatal(e)
	}
	now = now.Add(4 * time.Hour)
	again, e := f.CreatePublicBooking(ctx, "alex", req)
	if e != nil || again.ID != made.ID || again.State != models4bookius.BookingStateAwaitingConfirmation {
		t.Fatalf("nonconnected retry lost %+v %v", again, e)
	}
	req.VisitorEmail = "other@example.com"
	if _, e = f.CreatePublicBooking(ctx, "alex", req); e == nil {
		t.Fatal("nonconnected capability reused for different payload")
	}
}

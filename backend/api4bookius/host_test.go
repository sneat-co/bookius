package api4bookius

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/facade4bookius"
	"github.com/sneat-co/bookius/backend/googlecalendar"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type anyMap = map[string]any

var errHost = errors.New("PRIVATE host failure")

// faultyDB fails transactions and queries once broken, or a single read.
type faultyDB struct {
	dal.DB
	broken          bool
	reads, failRead int
}

func (db *faultyDB) Get(ctx context.Context, r record.Record) error {
	if db.reads++; db.reads == db.failRead {
		return errHost
	}
	return db.DB.Get(ctx, r)
}

func (db *faultyDB) RunReadwriteTransaction(ctx context.Context, f dal.RWTxWorker, o ...dal.TransactionOption) error {
	if db.broken {
		return errHost
	}
	return db.DB.RunReadwriteTransaction(ctx, f, o...)
}

func (db *faultyDB) ExecuteQueryToRecordsReader(ctx context.Context, q dal.Query) (dal.RecordsReader, error) {
	if db.broken {
		return nil, errHost
	}
	return db.DB.ExecuteQueryToRecordsReader(ctx, q)
}

// googleStub answers for one Google account.
type googleStub struct {
	googlecalendar.Provider
	unavailable error
}

func (g *googleStub) AuthorizationURL(state, _ string) string {
	return "https://accounts.google.com/?state=" + state
}

func (g *googleStub) Exchange(context.Context, string, string) (googlecalendar.Token, error) {
	return googlecalendar.Token{AccessToken: "access", RefreshToken: "refresh", ExpiresIn: 3600}, nil
}

func (g *googleStub) Account(context.Context, string) (googlecalendar.Account, error) {
	return googlecalendar.Account{Subject: "google-owner", Email: "host@example.com", EmailVerified: true}, nil
}

func (g *googleStub) Calendars(context.Context, string) ([]googlecalendar.Calendar, error) {
	return []googlecalendar.Calendar{{ID: "primary", AccessRole: "owner", Primary: true}}, g.unavailable
}

func (g *googleStub) Busy(context.Context, string, []string, time.Time, time.Time) ([]googlecalendar.Interval, error) {
	return nil, nil
}

// Get and Insert leave a booking pending: Google cannot say what happened.
func (g *googleStub) Get(context.Context, string, string, string) (googlecalendar.Event, error) {
	return googlecalendar.Event{}, googlecalendar.ErrUnavailable
}

func (g *googleStub) Revoke(context.Context, string) error { return nil }

type plainCipher struct{}

func (plainCipher) Seal(b, _ []byte) ([]byte, error) { return b, nil }
func (plainCipher) Open(b, _ []byte) ([]byte, error) { return b, nil }

type senderStub struct{ sent int }

func (s *senderStub) SendConfirmation(context.Context, facade4bookius.ConfirmationEmail) (string, error) {
	s.sent++
	return "accepted", nil
}

// ownerIdentity signs in as the owner, with a verified email.
type ownerIdentity struct{ stubIdentity }

func (i ownerIdentity) VerifiedEmail(context.Context, string) (string, string, bool, bool) {
	return i.userID, "visitor@example.com", true, true
}

// host is a handler over a published page of "owner", whose parts can be broken.
type host struct {
	Handler
	db     *faultyDB
	google *googleStub
	sender *senderStub
	facade *facade4bookius.Facade
}

const (
	slotStart = "2027-01-10T10:00:00Z"
	slotEnd   = "2027-01-10T10:30:00Z"
)

var (
	binding = strings.Repeat("b", 32)
	page    = anyMap{"spaceID": "space-1", "handle": "alex", "displayName": "Alex", "durationMinutes": 30, "timezone": "Europe/Dublin",
		"slots": []anyMap{{"start": slotStart, "end": slotEnd}}}
	visit = anyMap{"handle": "alex", "spaceID": "space-1", "bookingTypeID": "personal-alex", "requestID": strings.Repeat("a", 64),
		"requestedSlot": anyMap{"start": slotStart, "end": slotEnd}, "visitorName": "Visitor", "visitorEmail": "visitor@example.com"}
	handle = anyMap{"handle": "alex"}
)

func newHost(t *testing.T) *host {
	t.Helper()
	h := &host{db: &faultyDB{DB: sneatcoretesting.NewMemoryDB()}, google: &googleStub{}, sender: &senderStub{}}
	now := time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)
	h.facade = facade4bookius.NewFacade(h.db, facade4bookius.Options{
		Now:               func() time.Time { return now },
		GoogleCalendar:    facade4bookius.GoogleCalendarOptions{Provider: h.google, Cipher: plainCipher{}},
		ConfirmationEmail: h.sender,
	})
	h.getFacade = func(context.Context) (*facade4bookius.Facade, error) { return h.facade, nil }
	h.identity = ownerIdentity{stubIdentity{userID: "owner", ok: true}}
	h.membership = stubMembership{isMember: true}
	h.mustPost(t, PublicPagePublishPath, page, 200)
	return h
}

// mustPost returns the decoded answer of a request that gets the given status.
func (h *host) mustPost(t *testing.T, path string, body any, status int) anyMap {
	t.Helper()
	response := post(t, h, path, body, "token")
	if response.Code != status {
		t.Fatalf("%s: %d %s", path, response.Code, response.Body)
	}
	var result anyMap
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("%s: %v in %s", path, err, response.Body)
	}
	return result
}

// oauthState starts connecting Google and returns the state it was given.
func (h *host) oauthState(t *testing.T) string {
	t.Helper()
	started := h.mustPost(t, GoogleCalendarStartPath, anyMap{"handle": "alex", "binding": binding, "spaceType": "personal"}, 200)
	u, err := url.Parse(started["url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("state")
}

func (h *host) connect(t *testing.T) {
	t.Helper()
	info := h.mustPost(t, GoogleCalendarCompletePath, anyMap{"state": h.oauthState(t), "binding": binding, "code": "code"}, 200)
	if info["failed"] != false || info["spaceID"] != "space-1" {
		t.Fatalf("completion = %v", info)
	}
}

func signedOut(h *host)         { h.identity = stubIdentity{} }
func unwiredMembers(h *host)    { h.membership = nil }
func unknownMembers(h *host)    { h.membership = stubMembership{isMember: true, err: errHost} }
func notMember(h *host)         { h.membership = stubMembership{} }
func brokenStorage(h *host)     { h.db.broken = true }
func googleUnavailable(h *host) { h.google.unavailable = googlecalendar.ErrUnavailable }
func withoutFacade(h *host) {
	h.getFacade = func(context.Context) (*facade4bookius.Facade, error) { return nil, errHost }
}

func TestRequestsAreRefused(t *testing.T) {
	bookingType := anyMap{"spaceID": "space-1", "bookingType": anyMap{"title": "Table", "slug": "table", "durationMinutes": 60, "targetKind": "table"}}
	with := func(body anyMap, field string, value any) anyMap {
		changed := anyMap{field: value}
		for k, v := range body {
			if k != field {
				changed[k] = v
			}
		}
		return changed
	}
	badEnd := with(visit, "requestedSlot", anyMap{"start": slotStart, "end": "later"})
	oauth := anyMap{"state": strings.Repeat("s", 43), "binding": binding}
	for name, tt := range map[string]struct {
		path    string
		body    any
		arrange func(*host)
		status  int
		message string
	}{
		"type malformed":          {BookingTypesCreatePath, "text", nil, 400, "invalid booking type request"},
		"type without a facade":   {BookingTypesCreatePath, bookingType, withoutFacade, 500, "unable to create booking type"},
		"type storage failure":    {BookingTypesCreatePath, bookingType, brokenStorage, 500, "unable to create booking type"},
		"booking malformed":       {BookingsCreatePath, "text", nil, 400, "invalid booking request"},
		"booking bad slot end":    {BookingsCreatePath, badEnd, nil, 400, "RFC3339"},
		"booking without facade":  {BookingsCreatePath, visit, withoutFacade, 500, "unable to create booking"},
		"booking storage failure": {BookingsCreatePath, visit, brokenStorage, 500, "unable to create booking"},
		"booking invalid sign-in": {BookingsCreatePath, visit, func(h *host) { h.identity = contactIdentity{} }, 401, "sign in again"},

		"page malformed":                  {PublicPageGetPath, "text", nil, 400, "invalid booking page request"},
		"page without a facade":           {PublicPageGetPath, handle, withoutFacade, 500, "booking service unavailable"},
		"page unknown":                    {PublicPageGetPath, anyMap{"handle": "nobody"}, nil, 404, "booking page not found"},
		"publish into an unsafe space":    {PublicPagePublishPath, with(page, "spaceID", "a/b"), nil, 400, "invalid space"},
		"publish with members unwired":    {PublicPagePublishPath, page, unwiredMembers, 403, "space membership required"},
		"publish with members unknown":    {PublicPagePublishPath, page, unknownMembers, 500, "unable to verify membership"},
		"publish storage failure":         {PublicPagePublishPath, page, brokenStorage, 500, "unable to create booking"},
		"owner page with members unwired": {OwnerPageGetPath, handle, unwiredMembers, 403, "owner required"},
		"owner page with members unknown": {OwnerPageGetPath, handle, unknownMembers, 403, "membership required"},
		"owner bookings storage failure":  {OwnerBookingsListPath, handle, brokenStorage, 500, "unable to create booking"},
		"public booking bad slot":         {PublicBookingCreatePath, badEnd, nil, 400, "invalid slot"},

		"confirmation malformed":         {PublicConfirmationGetPath, "text", nil, 400, "invalid confirmation request"},
		"confirmation without a facade":  {PublicConfirmationGetPath, handle, withoutFacade, 503, "unavailable"},
		"confirmation unknown":           {PublicConfirmationGetPath, handle, nil, 404, "confirmation not found"},
		"upcoming without email sign-in": {UpcomingBookingsPath, anyMap{}, func(h *host) { h.identity = stubIdentity{userID: "owner", ok: true} }, 401, "verified sign-in required"},
		"upcoming storage failure":       {UpcomingBookingsPath, anyMap{}, brokenStorage, 503, "upcoming bookings unavailable"},
		"finalise unknown":               {BookingFinalisePath, handle, nil, 409, "could not be finalised"},
		"send signed out":                {OwnerConfirmationSendPath, handle, signedOut, 401, "sign in"},
		"send for another's page":        {OwnerConfirmationSendPath, handle, func(h *host) { h.identity = stubIdentity{userID: "other", ok: true} }, 403, "owner required"},
		"send with members unwired":      {OwnerConfirmationSendPath, handle, unwiredMembers, 403, "owner required"},
		"send with members unknown":      {OwnerConfirmationSendPath, handle, unknownMembers, 403, "membership required"},
		"send by a former member":        {OwnerConfirmationSendPath, handle, notMember, 403, "membership required"},
		"send unknown":                   {OwnerConfirmationSendPath, handle, nil, 400, "unable to send confirmation"},

		"completion signed out":         {GoogleCalendarCompletePath, oauth, signedOut, 401, "sign in"},
		"completion malformed":          {GoogleCalendarCompletePath, "text", nil, 400, "invalid connection request"},
		"completion without a facade":   {GoogleCalendarCompletePath, oauth, withoutFacade, 503, "calendar service unavailable"},
		"completion of an unknown flow": {GoogleCalendarCompletePath, oauth, nil, 400, "connection expired"},
		"calendar malformed":            {GoogleCalendarStatusPath, "text", nil, 400, "invalid calendar settings"},
		"calendar without a facade":     {GoogleCalendarStatusPath, handle, withoutFacade, 503, "calendar service unavailable"},
		"calendar members unwired":      {GoogleCalendarStatusPath, handle, unwiredMembers, 403, "membership required"},
		"start for a group space":       {GoogleCalendarStartPath, anyMap{"handle": "alex", "binding": binding, "spaceType": "group"}, nil, 400, "Unable to update Google Calendar"},
		"select while Google is down":   {GoogleCalendarSelectPath, anyMap{"handle": "alex", "writeCalendar": "primary", "conflictCalendars": []string{"primary"}}, googleUnavailable, 503, "Google Calendar unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHost(t)
			if name == "select while Google is down" {
				h.connect(t)
			}
			if tt.arrange != nil {
				tt.arrange(h)
			}
			answer := h.mustPost(t, tt.path, tt.body, tt.status)
			if message, _ := answer["error"].(string); !strings.Contains(message, tt.message) || strings.Contains(message, "PRIVATE") || len(answer) != 1 {
				t.Fatalf("answer = %v, want an error with %q", answer, tt.message)
			}
		})
	}
}

func TestOversizedBodiesAreRefused(t *testing.T) {
	h := newHost(t)
	for size, message := range map[int]string{4000: "confirmation not found", 4096: "invalid confirmation request"} {
		answer := post(t, h, PublicConfirmationGetPath, anyMap{"handle": strings.Repeat("a", size)}, "")
		if !strings.Contains(answer.Body.String(), message) {
			t.Errorf("%d bytes: %d %s, want %q", size, answer.Code, answer.Body, message)
		}
	}
}

// The whole of a host's calendar and confirmation settings over HTTP.
func TestCalendarSettingsOverHTTP(t *testing.T) {
	h := newHost(t)
	h.connect(t)
	status := func() anyMap { return h.mustPost(t, GoogleCalendarStatusPath, handle, 200) }
	if s := status(); s["connected"] != true || s["email"] != "host@example.com" || s["writeCalendar"] != nil {
		t.Fatalf("status = %v", s)
	}
	selection := anyMap{"handle": "alex", "writeCalendar": "primary", "conflictCalendars": []string{"primary"}}
	if got := h.mustPost(t, GoogleCalendarSelectPath, selection, 200); got["ok"] != true {
		t.Fatalf("selection = %v", got)
	}
	if s := status(); s["writeCalendar"] != "primary" {
		t.Fatalf("status = %v", s)
	}

	// Google does not answer, so the verified visitor's booking stays pending.
	booked := h.mustPost(t, PublicBookingCreatePath, visit, 201)
	if booked["state"] != "pending-calendar" || booked["calendarInvitations"] == true {
		t.Fatalf("booking = %v", booked)
	}
	if got := h.mustPost(t, GoogleCalendarRetryPath, handle, 200); got["ok"] != true {
		t.Fatalf("retry = %v", got)
	}
	for _, path := range []string{GoogleCalendarSelectPath, GoogleCalendarDisconnectPath} {
		if got := h.mustPost(t, path, selection, 409); !strings.Contains(got["error"].(string), "Retry pending") {
			t.Fatalf("%s with a pending booking = %v", path, got)
		}
	}
	if err := h.facade.RetryOwnerCalendarBookings(context.Background(), "owner", "alex"); err != nil {
		t.Fatal(err)
	}
	if s := status(); s["pending"] != 1.0 {
		t.Fatalf("status = %v", s)
	}
}

func TestDisconnectOverHTTP(t *testing.T) {
	h := newHost(t)
	h.connect(t)
	if got := h.mustPost(t, GoogleCalendarDisconnectPath, handle, 200); got["ok"] != true {
		t.Fatalf("disconnect = %v", got)
	}
	if s := h.mustPost(t, GoogleCalendarStatusPath, handle, 200); s["connected"] != false {
		t.Fatalf("status = %v", s)
	}
}

// The space may be left, or the flow finished, while the owner is at Google.
func TestCompletionChecksTheOriginalSpaceAgain(t *testing.T) {
	h := newHost(t)
	completion := anyMap{"state": h.oauthState(t), "binding": binding, "code": "code"}
	notMember(h)
	if got := h.mustPost(t, GoogleCalendarCompletePath, completion, 403); got["error"] != "original space membership required" {
		t.Fatalf("former member: %v", got)
	}
	h.membership = stubMembership{isMember: true}
	h.db.broken = true
	if got := h.mustPost(t, GoogleCalendarCompletePath, completion, 400); !strings.Contains(got["error"].(string), "could not be completed") {
		t.Fatalf("storage failure: %v", got)
	}
	h.db.broken = false
	if got := h.mustPost(t, GoogleCalendarCompletePath, completion, 200); got["failed"] != false {
		t.Fatalf("completion after a failure: %v", got)
	}
}

func TestOwnerSendsConfirmationOverHTTP(t *testing.T) {
	h := newHost(t)
	booked := h.mustPost(t, PublicBookingCreatePath, visit, 201)
	if booked["state"] != "confirmed" || h.sender.sent != 1 {
		t.Fatalf("booking = %v, %d emails", booked, h.sender.sent)
	}
	sent := h.mustPost(t, OwnerConfirmationSendPath, anyMap{"handle": "alex", "reference": booked["id"]}, 200)
	if sent["id"] != booked["id"] || h.sender.sent != 1 {
		t.Fatalf("already accepted: %v, %d emails", sent, h.sender.sent)
	}

	response := post(t, h, OwnerBookingsListPath, handle, "token")
	var list []anyMap
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil || response.Code != 200 {
		t.Fatalf("%d %s", response.Code, response.Body)
	}
	if len(list) != 1 || list[0]["ID"] != booked["id"] || list[0]["visitorEmail"] != "visitor@example.com" || list[0]["confirmationEmail"] != "accepted" || list[0]["emailRetryNeedsAcknowledgement"] != false {
		t.Fatalf("owner's bookings = %v", list)
	}
}

// Whichever read fails, the visitor either gets the booking or can repeat the
// request to get it; a booking already made is never reported as an error.
func TestPublicBookingSurvivesReadFailures(t *testing.T) {
	reportedWithoutConfirmation := false
	for failing := 1; ; failing++ {
		h := newHost(t)
		h.identity = nil
		h.db.failRead = h.db.reads + failing
		response := post(t, h, PublicBookingCreatePath, visit, "")
		if h.db.reads < h.db.failRead {
			break // Every read has failed once.
		}
		h.db.failRead = 0
		var first anyMap
		if err := json.Unmarshal(response.Body.Bytes(), &first); err != nil {
			t.Fatal(err)
		}
		again := h.mustPost(t, PublicBookingCreatePath, visit, 201)
		if response.Code == 201 && first["id"] != again["id"] || response.Code != 201 && first["error"] == nil {
			t.Fatalf("read %d: %d %v, then %v", failing, response.Code, first, again)
		}
		if _, complete := first["handle"]; response.Code == 201 && !complete {
			reportedWithoutConfirmation = true
			if len(first) != 4 || first["state"] != "awaiting-confirmation" || first["calendarInvitations"] != false || first["requestedSlot"].(anyMap)["start"] != slotStart {
				t.Fatalf("booking without a confirmation = %v", first)
			}
		}
	}
	if !reportedWithoutConfirmation {
		t.Fatal("no booking was reported without its confirmation")
	}
}

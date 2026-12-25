package facade4bookius

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	bookiusdto "github.com/sneat-co/sneat-ext-contracts/bookius/dto4bookius"
)

var errInjected = errors.New("injected storage failure")

// stepDB runs before ahead of every storage operation, in and out of
// transactions. An error from it fails that operation.
type stepDB struct {
	dal.DB
	before func(call string) error
}

func (s stepDB) Get(ctx context.Context, r record.Record) error {
	if err := s.before("Get " + r.Key().String()); err != nil {
		return err
	}
	return s.DB.Get(ctx, r)
}

func (s stepDB) ExecuteQueryToRecordsReader(ctx context.Context, query dal.Query) (dal.RecordsReader, error) {
	if err := s.before("Query"); err != nil {
		return nil, err
	}
	return s.DB.ExecuteQueryToRecordsReader(ctx, query)
}

func (s stepDB) RunReadwriteTransaction(ctx context.Context, worker dal.RWTxWorker, options ...dal.TransactionOption) error {
	if err := s.before("Begin"); err != nil {
		return err
	}
	return s.DB.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return worker(ctx, stepTx{ReadwriteTransaction: tx, before: s.before})
	}, options...)
}

type stepTx struct {
	dal.ReadwriteTransaction
	before func(call string) error
}

func (s stepTx) Get(ctx context.Context, r record.Record) error {
	if err := s.before("tx.Get " + r.Key().String()); err != nil {
		return err
	}
	return s.ReadwriteTransaction.Get(ctx, r)
}

func (s stepTx) ExecuteQueryToRecordsReader(ctx context.Context, query dal.Query) (dal.RecordsReader, error) {
	if err := s.before("tx.Query"); err != nil {
		return nil, err
	}
	return s.ReadwriteTransaction.ExecuteQueryToRecordsReader(ctx, query)
}

func (s stepTx) Set(ctx context.Context, r record.Record) error {
	if err := s.before("tx.Set " + r.Key().String()); err != nil {
		return err
	}
	return s.ReadwriteTransaction.Set(ctx, r)
}

func (s stepTx) Insert(ctx context.Context, r record.Record, options ...dal.InsertOption) error {
	if err := s.before("tx.Insert " + r.Key().String()); err != nil {
		return err
	}
	return s.ReadwriteTransaction.Insert(ctx, r, options...)
}

// operation is one facade call against a world prepared for it.
type operation func(t *testing.T) (*Facade, func() error)

// disturb runs an operation once per storage call it makes, with hook ahead of
// that one call, and hands every disturbed run to check. In hook and check the
// facade works on the undisturbed database.
func disturb(t *testing.T, prepare operation, hook func(f *Facade, call string) error, check func(f *Facade, run func() error, call string, err error)) {
	t.Helper()
	for at := 1; ; at++ {
		f, run := prepare(t)
		clean := f.db
		calls, disturbed := 0, ""
		stepped := stepDB{DB: clean}
		stepped.before = func(call string) error {
			if calls++; calls != at {
				return nil
			}
			disturbed = call
			f.db = clean
			defer func() { f.db = stepped }()
			return hook(f, call)
		}
		f.db = stepped
		err := run()
		f.db = clean
		if calls < at {
			if err != nil {
				t.Fatalf("undisturbed operation: %v", err)
			}
			if at == 1 {
				t.Fatal("operation made no storage calls")
			}
			return
		}
		check(f, run, disturbed, err)
	}
}

// interleave runs hook ahead of the nth storage call that starts with call, as a
// concurrent request would.
func interleave(t *testing.T, f *Facade, call string, nth int, hook func()) {
	t.Helper()
	clean, seen := f.db, 0
	stepped := stepDB{DB: clean}
	stepped.before = func(got string) error {
		if strings.HasPrefix(got, call) {
			if seen++; seen == nth {
				f.db = clean
				hook()
				f.db = stepped
			}
		}
		return nil
	}
	f.db = stepped
	t.Cleanup(func() {
		if seen < nth {
			t.Errorf("only %d calls of %q, want %d", seen, call, nth)
		}
	})
}

func failStep(*Facade, string) error { return errInjected }

// putRecords stores fixtures or overwrites stored state, valid or not.
func putRecords(t *testing.T, db dal.DB, records ...record.Record) {
	t.Helper()
	if err := db.RunReadwriteTransaction(context.Background(), func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		return tx.SetMulti(ctx, records)
	}); err != nil {
		t.Fatal(err)
	}
}

// change rewrites a stored record in place.
func change[T any](t *testing.T, db dal.DB, r record.Record, apply func(*T)) {
	t.Helper()
	if err := db.Get(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	apply(r.Data().(*T))
	putRecords(t, db, r)
}

func changeBooking(t *testing.T, f *Facade, id string, apply func(*models4bookius.BookingDbo)) {
	t.Helper()
	change(t, f.db, dal4bookius.NewBookingEntry("space-1", id).Record, apply)
}

func changeConnection(t *testing.T, f *Facade, apply func(*calendarConnection)) {
	t.Helper()
	change(t, f.db, connectionRecord("space-1", "owner"), apply)
}

func changeReservation(t *testing.T, f *Facade, id bookiusdto.CompetitionEntryReservationID, apply func(*models4bookius.CompetitionEntryReservationDbo)) {
	t.Helper()
	change(t, f.db, dal4bookius.NewCompetitionEntryReservationEntry(string(id)).Record, apply)
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// ran adapts a facade method call to the outcome of an operation.
func ran[T any](_ T, err error) error { return err }

var ctx = context.Background()

var testBinding = strings.Repeat("b", 64)

// oauthState starts connecting a Google account and returns the state its
// callback arrives with.
func oauthState(t *testing.T, f *Facade) string {
	t.Helper()
	target := must[string](t)(f.StartGoogleCalendar(ctx, "owner", "alex", testBinding, "personal"))
	u := must[*url.URL](t)(url.Parse(target))
	return u.Query().Get("state")
}

func paidNote(f bookiusdto.CompetitionEntryReservationID, checkout bookiusdto.CheckoutProjection, settlement string, now time.Time) bookiusdto.SettlementNotification {
	return bookiusdto.SettlementNotification{SettlementID: bookiusdto.SettlementID("paid:" + settlement), SettlementReference: string(checkout.CheckoutID), RefundReference: settlement, ReservationID: f, Status: bookiusdto.SettlementPaid, AmountMinor: 2500, Currency: "EUR", OccurredAt: now}
}

func cancelCommand(id bookiusdto.CompetitionEntryReservationID) bookiusdto.CancelCompetitionEntryReservationRequest {
	return bookiusdto.CancelCompetitionEntryReservationRequest{CommandID: "cancel-1", ReservationID: id, Origin: bookiusdto.CompetitionEntryCancellationOrganiser, ActorReference: "organiser", AuthorityEvidence: "session", Reason: "event moved"}
}

var competitionNow = time.Date(2026, 8, 14, 12, 0, 0, 0, time.UTC)

type competitionWorld struct {
	*Facade
	now      time.Time
	payments *competitionEntryTestPayments
	sink     *competitionEntryTestSink
	entry    bookiusdto.CompetitionEntryReservation
}

// newCompetitionWorld reserves one place of one for entry-1.
func newCompetitionWorld(t *testing.T, amount int64, approval bool) *competitionWorld {
	t.Helper()
	w := &competitionWorld{now: competitionNow, payments: new(competitionEntryTestPayments), sink: new(competitionEntryTestSink)}
	w.Facade = newCompetitionEntryTestFacade(&w.now, competitionEntryAdmission(amount, approval), w.payments, w.sink)
	w.competitionEntry.ReleaseOnFullRefund = true
	w.entry = must[bookiusdto.CompetitionEntryReservation](t)(w.ReserveCompetitionEntry(ctx, competitionEntryRequest("entry-1")))
	return w
}

// paid opens the checkout of entry-1 and returns the news of its payment.
func (w *competitionWorld) paid(t *testing.T) bookiusdto.SettlementNotification {
	t.Helper()
	checkout := must[bookiusdto.CheckoutProjection](t)(w.BeginCompetitionEntryCheckout(ctx, w.entry.ID))
	return paidNote(w.entry.ID, checkout, "pi_1", w.now)
}

func (w *competitionWorld) stored(t *testing.T) *models4bookius.CompetitionEntryReservationDbo {
	t.Helper()
	return storedEntry(t, w.Facade, w.entry.ID).Data
}

// waitlistedWorld has entry-1's place freed again and entry-2 waiting for it.
func waitlistedWorld(t *testing.T) (*competitionWorld, bookiusdto.PromoteCompetitionEntryWaitlistRequest) {
	t.Helper()
	w := newCompetitionWorld(t, 2500, false)
	second := must[bookiusdto.CompetitionEntryReservation](t)(w.ReserveCompetitionEntry(ctx, competitionEntryRequest("entry-2")))
	must[bookiusdto.CompetitionEntryReservation](t)(w.CancelCompetitionEntryReservation(ctx, cancelCommand(w.entry.ID)))
	return w, bookiusdto.PromoteCompetitionEntryWaitlistRequest{CommandID: "promote-1", ReservationID: second.ID}
}

var registerBot = RegisterVendorBotRequest{Code: "AcmeBot", Title: "Acme", BotTokenRef: "BOT", VendorSpaceID: "acme"}

// onVendorBot is an operation on a registered vendor bot.
func onVendorBot(run func(f *Facade) error) operation {
	return func(t *testing.T) (*Facade, func() error) {
		now := competitionNow
		f := newBookingTestFacade(&now)
		if err := f.RegisterVendorBot(ctx, registerBot); err != nil {
			t.Fatal(err)
		}
		return f, func() error { return run(f) }
	}
}

// onPage is an operation on a published page with a connected Google calendar.
func onPage(run func(f *Facade, req CreateBookingRequest) error) operation {
	return func(t *testing.T) (*Facade, func() error) {
		f, _, _, _, req := confirmationFixture(t)
		return f, func() error { return run(f, req) }
	}
}

// onHold is onPage with a booking awaiting its email confirmation.
func onHold(run func(f *Facade, held Booking) error) operation {
	return func(t *testing.T) (*Facade, func() error) {
		f, _, _, _, req := confirmationFixture(t)
		held := must[Booking](t)(f.CreateBooking(ctx, req))
		return f, func() error { return run(f, held) }
	}
}

func finalise(f *Facade, held Booking) error {
	return ran(f.FinaliseEmailBooking(ctx, "uid", held.VisitorEmail, "alex", held.ID, true))
}

// onTable is an operation on a guarded booking type with one booking.
func onTable(run func(f *Facade, booked Booking) error) operation {
	return func(t *testing.T) (*Facade, func() error) {
		now := competitionNow
		f := newBookingTestFacade(&now)
		req := bookingTypeRequest("table-4")
		req.EnforceNoOverlap = true
		table := must[BookingType](t)(f.CreateBookingType(ctx, req))
		booked := must[Booking](t)(f.CreateBooking(ctx, bookingRequest(table.ID, "ann", now.Add(time.Hour))))
		return f, func() error { return run(f, booked) }
	}
}

func verifiedRequest(req CreateBookingRequest) CreateBookingRequest {
	req.VerifiedContact = &VerifiedContact{UID: "uid", Email: req.VisitorEmail, Verified: true}
	return req
}

func onCompetition(amount int64, approval bool, run func(w *competitionWorld) error) operation {
	return func(t *testing.T) (*Facade, func() error) {
		w := newCompetitionWorld(t, amount, approval)
		return w.Facade, func() error { return run(w) }
	}
}

// Whichever storage call fails, the failure is reported and repeating the
// operation completes the job.
func TestStorageFailuresAreReportedAndRepeatable(t *testing.T) {
	for name, tt := range map[string]struct {
		operation operation
		// masks are errors reported in place of the cause.
		masks []error
		// bestEffort marks an operation that may leave work to a later retry.
		bestEffort bool
	}{
		"CreateBookingType": {operation: func(t *testing.T) (*Facade, func() error) {
			now := competitionNow
			f := newBookingTestFacade(&now)
			return f, func() error { return ran(f.CreateBookingType(ctx, bookingTypeRequest("table-4"))) }
		}},
		"GetBookingType": {operation: onTable(func(f *Facade, b Booking) error { return ran(f.GetBookingType(ctx, "space-1", b.BookingTypeID)) })},
		"ResolveBookingTypeIDBySlug": {operation: onTable(func(f *Facade, _ Booking) error {
			return ran(f.ResolveBookingTypeIDBySlug(ctx, "space-1", "table-4"))
		})},
		"first CreateBooking": {operation: func(t *testing.T) (*Facade, func() error) {
			now := competitionNow
			f := newBookingTestFacade(&now)
			req := bookingTypeRequest("table-4")
			req.EnforceNoOverlap = true
			table := must[BookingType](t)(f.CreateBookingType(ctx, req))
			return f, func() error { return ran(f.CreateBooking(ctx, bookingRequest(table.ID, "ann", now))) }
		}},
		"later CreateBooking": {operation: onTable(func(f *Facade, b Booking) error {
			return ran(f.CreateBooking(ctx, bookingRequest(b.BookingTypeID, "bob", b.RequestedSlot.End)))
		})},
		"CreateBooking in a slot used before": {operation: func(t *testing.T) (*Facade, func() error) {
			now := competitionNow
			f := newBookingTestFacade(&now)
			req := bookingTypeRequest("table-4")
			req.Capacity = 2
			table := must[BookingType](t)(f.CreateBookingType(ctx, req))
			must[Booking](t)(f.CreateBooking(ctx, bookingRequest(table.ID, "ann", now)))
			return f, func() error { return ran(f.CreateBooking(ctx, bookingRequest(table.ID, "bob", now))) }
		}},
		"GetBooking":         {operation: onTable(func(f *Facade, b Booking) error { return ran(f.GetBooking(ctx, "space-1", b.ID)) })},
		"CancelBooking":      {operation: onTable(func(f *Facade, b Booking) error { return f.CancelBooking(ctx, "space-1", b.ID) })},
		"ListBookingsByUser": {operation: onTable(func(f *Facade, _ Booking) error { return ran(f.ListBookingsByUser(ctx, "space-1", "u")) })},

		"PublishPublicPage": {operation: func(t *testing.T) (*Facade, func() error) {
			f, _, _, req := calendarFixture(t)
			return f, func() error {
				return f.PublishPublicPage(ctx, "owner", PublishPublicPageRequest{SpaceID: "space-1", Handle: "alex", DisplayName: "Alexandra", Timezone: "Europe/Dublin", DurationMinutes: 60, Slots: []models4bookius.BookingSlot{req.RequestedSlot}})
			}
		}},
		"GetPublicPage":       {operation: onPage(func(f *Facade, _ CreateBookingRequest) error { return ran(f.GetPublicPage(ctx, "alex")) })},
		"OwnerPublicPageType": {operation: onPage(func(f *Facade, _ CreateBookingRequest) error { return ran(f.OwnerPublicPageType(ctx, "owner", "alex")) })},
		"OwnerPublicPageConfig": {operation: onPage(func(f *Facade, _ CreateBookingRequest) error {
			return ran(f.OwnerPublicPageConfig(ctx, "owner", "alex"))
		})},
		"OwnerBookings": {operation: onHold(func(f *Facade, _ Booking) error { return ran(f.OwnerBookings(ctx, "owner", "alex")) })},
		"SendOwnerConfirmation": {operation: onHold(func(f *Facade, b Booking) error {
			return ran(f.SendOwnerConfirmation(ctx, "owner", "alex", b.ID, true))
		}), masks: []error{ErrBookingNotFound}},
		"SendOwnerConfirmation of a confirmed booking": {operation: func(t *testing.T) (*Facade, func() error) {
			f, _, sender, _, req := confirmationFixture(t)
			sender.failure = ErrConfirmationNotSent
			b := must[Booking](t)(f.CreateBooking(ctx, verifiedRequest(req)))
			return f, func() error { return ran(f.SendOwnerConfirmation(ctx, "owner", "alex", b.ID, true)) }
		}, masks: []error{ErrBookingNotFound}},
		"GetPublicConfirmation": {operation: onHold(func(f *Facade, b Booking) error { return ran(f.GetPublicConfirmation(ctx, "alex", b.ID)) }), masks: []error{ErrBookingNotFound}},
		"CreateBooking on a page without a calendar": {operation: func(t *testing.T) (*Facade, func() error) {
			f, _, _, _, req := confirmationFixture(t)
			if err := f.DisconnectGoogleCalendar(ctx, "owner", "alex"); err != nil {
				t.Fatal(err)
			}
			return f, func() error { return ran(f.createBooking(ctx, req)) }
		}},
		"RetryOwnerCalendarBookings": {operation: onPage(func(f *Facade, _ CreateBookingRequest) error {
			return f.RetryOwnerCalendarBookings(ctx, "owner", "alex")
		})},
		"FinaliseEmailBooking while pending": {operation: func(t *testing.T) (*Facade, func() error) {
			w := newCalendarWorld(t)
			b := w.pending()
			return w.Facade, func() error { return finalise(w.Facade, b) }
		}, masks: []error{ErrCalendarAuth}, bestEffort: true},
		"UpcomingBookings": {operation: func(t *testing.T) (*Facade, func() error) {
			f, _, _, _, req := confirmationFixture(t)
			must[Booking](t)(f.CreateBooking(ctx, verifiedRequest(req)))
			return f, func() error { return ran(f.UpcomingBookings(ctx, "uid")) }
		}},
		"claim of a confirmed booking": {operation: func(t *testing.T) (*Facade, func() error) {
			f, _, _, _, req := confirmationFixture(t)
			b := must[Booking](t)(f.createBooking(ctx, req))
			return f, func() error { return finalise(f, b) }
		}, masks: []error{ErrCalendarAuth}},

		"StartGoogleCalendar": {operation: onPage(func(f *Facade, _ CreateBookingRequest) error {
			return ran(f.StartGoogleCalendar(ctx, "owner", "alex", testBinding, "personal"))
		})},
		"FinishGoogleCalendar": {operation: func(t *testing.T) (*Facade, func() error) {
			f, _, _, _ := calendarFixture(t)
			state := oauthState(t, f)
			must[string](t)(f.GoogleCalendarCallback(ctx, state, "code"))
			return f, func() error { return f.FinishGoogleCalendar(ctx, "owner", "alex", "space-1", state, testBinding) }
		}, masks: []error{ErrCalendarAuth}},
		"GoogleOAuthContext": {operation: func(t *testing.T) (*Facade, func() error) {
			f, _, _, _ := calendarFixture(t)
			state := oauthState(t, f)
			return f, func() error { return ran(f.GoogleOAuthContext(ctx, "owner", state, testBinding)) }
		}, masks: []error{ErrCalendarAuth}},
		"GoogleCalendarStatus": {operation: onPage(func(f *Facade, _ CreateBookingRequest) error {
			return ran(f.GoogleCalendarStatus(ctx, "owner", "alex"))
		})},
		"SelectGoogleCalendars": {operation: onPage(func(f *Facade, _ CreateBookingRequest) error {
			return f.SelectGoogleCalendars(ctx, "owner", "alex", "primary-id", []string{"other"})
		})},
		"SelectGoogleCalendars with an expired token": {operation: func(t *testing.T) (*Facade, func() error) {
			f, _, now, _ := calendarFixture(t)
			*now = now.Add(2 * time.Hour)
			return f, func() error {
				return f.SelectGoogleCalendars(ctx, "owner", "alex", "primary-id", []string{"primary-id"})
			}
		}},
		"DisconnectGoogleCalendar": {operation: onPage(func(f *Facade, _ CreateBookingRequest) error {
			return f.DisconnectGoogleCalendar(ctx, "owner", "alex")
		})},

		"ReserveCompetitionEntry": {operation: func(t *testing.T) (*Facade, func() error) {
			now := competitionNow
			f := newCompetitionEntryTestFacade(&now, competitionEntryAdmission(2500, false), new(competitionEntryTestPayments), new(competitionEntryTestSink))
			return f, func() error { return ran(f.ReserveCompetitionEntry(ctx, competitionEntryRequest("entry-1"))) }
		}},
		"ReserveCompetitionEntry for a second entry": {operation: onCompetition(2500, false, func(w *competitionWorld) error {
			return ran(w.ReserveCompetitionEntry(ctx, competitionEntryRequest("entry-2")))
		})},
		"ReserveCompetitionEntry for a booked entry": {operation: onCompetition(2500, false, func(w *competitionWorld) error {
			req := competitionEntryRequest("entry-1")
			req.RequestID = "another"
			if err := ran(w.ReserveCompetitionEntry(ctx, req)); !errors.Is(err, ErrCompetitionEntryConflict) {
				return err
			}
			return nil
		})},
		"ApproveCompetitionEntryReservation": {operation: onCompetition(2500, true, func(w *competitionWorld) error {
			return ran(w.ApproveCompetitionEntryReservation(ctx, bookiusdto.ApproveCompetitionEntryReservationRequest{CommandID: "approve-1", ReservationID: w.entry.ID}))
		})},
		"PromoteCompetitionEntryWaitlist": {operation: func(t *testing.T) (*Facade, func() error) {
			w, promote := waitlistedWorld(t)
			return w.Facade, func() error { return ran(w.PromoteCompetitionEntryWaitlist(ctx, promote)) }
		}},
		"free checkout": {operation: onCompetition(0, false, func(w *competitionWorld) error {
			return ran(w.BeginCompetitionEntryCheckout(ctx, w.entry.ID))
		})},
		"paid checkout": {operation: onCompetition(2500, false, func(w *competitionWorld) error {
			return ran(w.BeginCompetitionEntryCheckout(ctx, w.entry.ID))
		})},
		"payment": {operation: func(t *testing.T) (*Facade, func() error) {
			w := newCompetitionWorld(t, 2500, false)
			note := w.paid(t)
			return w.Facade, func() error { return ran(w.RecordCompetitionEntrySettlement(ctx, note)) }
		}},
		"late payment": {operation: func(t *testing.T) (*Facade, func() error) {
			w := newCompetitionWorld(t, 2500, false)
			note := w.paid(t)
			w.now = w.now.Add(time.Hour)
			return w.Facade, func() error { return ran(w.RecordCompetitionEntrySettlement(ctx, note)) }
		}},
		"refund": {operation: func(t *testing.T) (*Facade, func() error) {
			now := competitionNow
			f, _, paid := confirmedPaidEntry(t, &now)
			return f, func() error {
				return ran(f.RecordCompetitionEntrySettlement(ctx, refundNote(paid, "re_1", 2500, now)))
			}
		}},
		"ExpireCompetitionEntryReservation": {operation: func(t *testing.T) (*Facade, func() error) {
			w := newCompetitionWorld(t, 2500, false)
			w.now = w.now.Add(time.Hour)
			return w.Facade, func() error {
				return ran(w.ExpireCompetitionEntryReservation(ctx, bookiusdto.ExpireCompetitionEntryReservationRequest{CommandID: "expire-1", ReservationID: w.entry.ID}))
			}
		}},
		"CancelCompetitionEntryReservation": {operation: func(t *testing.T) (*Facade, func() error) {
			now := competitionNow
			f, _, paid := confirmedPaidEntry(t, &now)
			return f, func() error { return ran(f.CancelCompetitionEntryReservation(ctx, cancelCommand(paid.ReservationID))) }
		}},
		"RetryCompetitionEntryActions": {operation: func(t *testing.T) (*Facade, func() error) {
			w := newCompetitionWorld(t, 2500, false)
			note := w.paid(t)
			w.sink.err = errors.New("sink timeout")
			if err := ran(w.RecordCompetitionEntrySettlement(ctx, note)); !errors.Is(err, w.sink.err) {
				t.Fatal(err)
			}
			w.sink.err = nil
			extra := note
			extra.SettlementID, extra.SettlementReference, extra.RefundReference = "paid:pi_2", "cs_2", "pi_2"
			w.payments.refundErr = errors.New("refund timeout")
			if err := ran(w.RecordCompetitionEntrySettlement(ctx, extra)); !errors.Is(err, w.payments.refundErr) {
				t.Fatal(err)
			}
			w.payments.refundErr = nil
			return w.Facade, func() error { return w.RetryCompetitionEntryActions(ctx, w.entry.ID) }
		}},

		"RegisterVendorBot": {operation: func(t *testing.T) (*Facade, func() error) {
			now := competitionNow
			f := newBookingTestFacade(&now)
			return f, func() error { return f.RegisterVendorBot(ctx, registerBot) }
		}},
		"re-RegisterVendorBot":    {operation: onVendorBot(func(f *Facade) error { return f.RegisterVendorBot(ctx, registerBot) })},
		"GetVendorBotView":        {operation: onVendorBot(func(f *Facade) error { return ran(f.GetVendorBotView(ctx, "AcmeBot")) })},
		"ResolveVendorBotBySpace": {operation: onVendorBot(func(f *Facade) error { _, _, err := f.ResolveVendorBotBySpace(ctx, "acme"); return err })},
		"SetProviderToken":        {operation: onVendorBot(func(f *Facade) error { return f.SetProviderToken(ctx, "AcmeBot", "STRIPE") })},
		"SetVendorBotEnabled":     {operation: onVendorBot(func(f *Facade) error { return f.SetVendorBotEnabled(ctx, "AcmeBot", false) })},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			disturb(t, tt.operation, failStep, func(_ *Facade, run func() error, call string, err error) {
				reported := errors.Is(err, errInjected) || err == nil && tt.bestEffort
				for _, mask := range tt.masks {
					reported = reported || errors.Is(err, mask)
				}
				if !reported {
					t.Fatalf("failure of %q reported as %v", call, err)
				}
				if err = run(); err != nil {
					t.Fatalf("repeated after failed %q: %v", call, err)
				}
			})
		})
	}
}

// A booking on a connected page survives any single storage failure: at worst
// it is left pending, and the owner's retry confirms it with one invitation.
func TestCalendarBookingsRecoverFromAnyStorageFailure(t *testing.T) {
	for name, create := range map[string]func(t *testing.T, f *Facade, req CreateBookingRequest) func() (string, error){
		"verified visitor": func(_ *testing.T, f *Facade, req CreateBookingRequest) func() (string, error) {
			return func() (string, error) {
				b, err := f.CreateBooking(ctx, verifiedRequest(req))
				return b.ID, err
			}
		},
		"confirmed hold": func(t *testing.T, f *Facade, req CreateBookingRequest) func() (string, error) {
			held := must[Booking](t)(f.CreateBooking(ctx, req))
			return func() (string, error) { return held.ID, finalise(f, held) }
		},
		"verified visitor returning to their hold": func(t *testing.T, f *Facade, req CreateBookingRequest) func() (string, error) {
			held := must[Booking](t)(f.CreateBooking(ctx, req))
			return func() (string, error) { return held.ID, ran(f.CreateBooking(ctx, verifiedRequest(req))) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var provider *calendarFake
			var clock *time.Time
			var id string
			prepare := func(t *testing.T) (*Facade, func() error) {
				f, p, _, now, req := confirmationFixture(t)
				provider, clock = p, now
				submit := create(t, f, req)
				return f, func() (err error) { id, err = submit(); return err }
			}
			disturb(t, prepare, failStep, func(f *Facade, run func() error, call string, err error) {
				if err != nil && !errors.Is(err, errInjected) && !errors.Is(err, ErrCalendarAuth) {
					t.Fatalf("failure of %q reported as %v", call, err)
				}
				if err != nil {
					if err = run(); err != nil {
						t.Fatalf("repeated after failed %q: %v", call, err)
					}
				}
				*clock = clock.Add(100 * time.Second) // The lease of a crashed attempt runs out.
				if err = f.RetryOwnerCalendarBookings(ctx, "owner", "alex"); err != nil {
					t.Fatal(err)
				}
				saved := must[Booking](t)(f.GetBooking(ctx, "space-1", id))
				connection := must[*calendarConnection](t)(f.loadConnection(ctx, "space-1", "owner"))
				if saved.State != models4bookius.BookingStateConfirmed || provider.inserted != 1 || connection.Pending != 0 {
					t.Fatalf("after failed %q: state %s, %d invitations, %d pending", call, saved.State, provider.inserted, connection.Pending)
				}
			})
		})
	}
}

// A hold is reported failed only if it was not taken; its email is sent by a
// repeated request.
func TestEmailHoldSurvivesAnyStorageFailure(t *testing.T) {
	var sender *confirmationSenderFake
	var request CreateBookingRequest
	prepare := func(t *testing.T) (*Facade, func() error) {
		f, _, mail, _, req := confirmationFixture(t)
		sender, request = mail, req
		return f, func() error { return ran(f.CreateBooking(ctx, req)) }
	}
	disturb(t, prepare, failStep, func(f *Facade, run func() error, call string, err error) {
		if err != nil && !errors.Is(err, errInjected) {
			t.Fatalf("failure of %q reported as %v", call, err)
		}
		if err = run(); err != nil {
			t.Fatalf("repeated after failed %q: %v", call, err)
		}
		held := must[Booking](t)(f.GetBooking(ctx, "space-1", calendarBookingID(request)))
		if held.State != models4bookius.BookingStateAwaitingConfirmation || len(sender.messages) != 1 {
			t.Fatalf("after failed %q: state %s, %d emails", call, held.State, len(sender.messages))
		}
	})
}

// Google's one-use code is not retried: whatever fails, the owner is sent back
// to the settings with an error or refused, and nothing gets connected.
func TestGoogleCallbackFailuresLeaveNothingConnected(t *testing.T) {
	var state, target string
	prepare := func(t *testing.T) (*Facade, func() error) {
		f, _, _, _ := calendarFixture(t)
		state = oauthState(t, f)
		return f, func() (err error) { target, err = f.GoogleCalendarCallback(ctx, state, "code"); return err }
	}
	disturb(t, prepare, failStep, func(f *Facade, _ func() error, call string, err error) {
		if err != nil && !errors.Is(err, ErrCalendarAuth) || err == nil && !strings.HasSuffix(target, "&googleError=1") {
			t.Fatalf("failure of %q: target %q, error %v", call, target, err)
		}
		if err = f.FinishGoogleCalendar(ctx, "owner", "alex", "space-1", state, testBinding); !errors.Is(err, ErrCalendarAuth) {
			t.Fatalf("finished after failed %q: %v", call, err)
		}
	})
}

// CompleteGoogleCalendar runs the whole connection in one go.
func TestCompleteGoogleCalendarStorageFailures(t *testing.T) {
	var state string
	var info GoogleOAuthContext
	prepare := func(t *testing.T) (*Facade, func() error) {
		f, _, _, _ := calendarFixture(t)
		state = oauthState(t, f)
		return f, func() (err error) {
			info, err = f.CompleteGoogleCalendar(ctx, "owner", state, testBinding, "code")
			return err
		}
	}
	disturb(t, prepare, failStep, func(_ *Facade, _ func() error, call string, err error) {
		if err == nil && !info.Failed || err != nil && !errors.Is(err, ErrCalendarAuth) && !errors.Is(err, errInjected) {
			t.Fatalf("failure of %q: %+v, %v", call, info, err)
		}
	})
	if info.Failed || !info.Ready || info.Handle != "alex" || info.SpaceID != "space-1" || info.SpaceType != "personal" {
		t.Fatalf("undisturbed: %+v", info)
	}
}

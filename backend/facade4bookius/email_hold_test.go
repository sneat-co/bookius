// Copyright (c) Sneat Co.
package facade4bookius

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
)

type confirmationSenderFake struct {
	mu       sync.Mutex
	messages []ConfirmationEmail
	failure  error
}

func (p *confirmationSenderFake) SendConfirmation(_ context.Context, message ConfirmationEmail) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.messages = append(p.messages, message)
	if p.failure != nil {
		return "", p.failure
	}
	return "provider-accepted", nil
}

type verificationLinkFake struct{}

func (verificationLinkFake) EmailSignInLink(context.Context, string, string) (string, error) {
	return "https://firebase.example/sign-in?oobCode=SECRET_LOGIN_CREDENTIAL", nil
}
func confirmationFixture(t *testing.T) (*Facade, *calendarFake, *confirmationSenderFake, *time.Time, CreateBookingRequest) {
	f, p, now, req := calendarFixture(t)
	sender := &confirmationSenderFake{}
	f.confirmationEmail = sender
	f.verificationLinks = verificationLinkFake{}
	return f, p, sender, now, req
}
func TestAwaitingConfirmationNoCalendarEventUntilVerifiedAndLateFreeFinalises(t *testing.T) {
	f, p, mail, now, req := confirmationFixture(t)
	ctx := context.Background()
	b, e := f.CreateBooking(ctx, req)
	if e != nil || b.State != models4bookius.BookingStateAwaitingConfirmation || !b.HoldUntil.Equal(now.Add(15*time.Minute)) || b.VerificationChannel != "email" {
		t.Fatalf("hold %+v %v", b, e)
	}
	if p.inserted != 0 || len(mail.messages) != 1 {
		t.Fatal("Google event/invitations created before contact verification")
	}
	encoded, _ := json.Marshal(b)
	if strings.Contains(string(encoded), "SECRET_LOGIN") {
		t.Fatal("login credential persisted")
	}
	if _, e = f.FinaliseEmailBooking(ctx, "uid", "visitor@example.com", "alex", b.ID, false); e == nil {
		t.Fatal("unverified identity finalised")
	}
	if _, e = f.FinaliseEmailBooking(ctx, "uid", "other@example.com", "alex", b.ID, true); e == nil {
		t.Fatal("another contact finalised")
	}
	*now = now.Add(16 * time.Minute)
	page, e := f.GetPublicPage(ctx, "alex", 60)
	if e != nil || len(page.Slots) != 1 {
		t.Fatalf("expired hold still blocks %+v %v", page, e)
	}
	result, e := f.FinaliseEmailBooking(ctx, "uid", "VISITOR@example.com", "alex", b.ID, true)
	if e != nil || result.State != models4bookius.BookingStateConfirmed || p.inserted != 1 {
		t.Fatalf("late free confirmation %+v %v", result, e)
	}
	if _, e = f.FinaliseEmailBooking(ctx, "uid", "visitor@example.com", "alex", b.ID, true); e != nil {
		t.Fatal(e)
	}
	if p.inserted != 1 || len(mail.messages) != 3 {
		t.Fatalf("replay duplicated event/email: %d/%d", p.inserted, len(mail.messages))
	}
	saved, _ := f.GetBooking(ctx, b.SpaceID, b.ID)
	if saved.UserID != "uid" {
		t.Fatal("verified UID not bound")
	}
}
func TestExpiredHoldAdmissionAndLateTakenRefused(t *testing.T) {
	f, p, _, now, req := confirmationFixture(t)
	ctx := context.Background()
	first, e := f.CreateBooking(ctx, req)
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(16 * time.Minute)
	other := req
	other.RequestID = strings.Repeat("z", 64)
	other.VisitorEmail = "other@example.com"
	other.RequestedSlot.End = other.RequestedSlot.Start.Add(20 * time.Minute)
	second, e := f.CreateBooking(ctx, other)
	if e != nil || second.State != models4bookius.BookingStateAwaitingConfirmation {
		t.Fatalf("expired capacity not released %+v %v", second, e)
	}
	if _, e = f.FinaliseEmailBooking(ctx, "first", "visitor@example.com", "alex", first.ID, true); !errors.Is(e, ErrBookingSlotFull) {
		t.Fatalf("late taken slot accepted %v", e)
	}
	if p.inserted != 0 {
		t.Fatal("refused finalisation sent invitation")
	}
}
func TestVerifiedMatchingContactInstantAndMismatchingContactHeld(t *testing.T) {
	f, p, mail, _, req := confirmationFixture(t)
	req.VerifiedContact = &VerifiedContact{UID: "verified", Email: req.VisitorEmail, Verified: true}
	b, e := f.CreateBooking(context.Background(), req)
	if e != nil || b.State != models4bookius.BookingStateConfirmed || p.inserted != 1 || b.UserID != "verified" {
		t.Fatalf("verified instant %+v %v", b, e)
	}
	if len(mail.messages) != 2 {
		t.Fatal("instant booking did not send participant confirmations")
	}
	f2, p2, _, _, r2 := confirmationFixture(t)
	r2.VerifiedContact = &VerifiedContact{UID: "verified", Email: "another@example.com", Verified: true}
	b, e = f2.CreateBooking(context.Background(), r2)
	if e != nil || b.State != models4bookius.BookingStateAwaitingConfirmation || p2.inserted != 0 || b.UserID != "" {
		t.Fatalf("mismatched contact bypassed proof %+v %v", b, e)
	}
}
func TestPublicConfirmationReferenceRedactsAndDoesNotMutate(t *testing.T) {
	f, p, mail, _, req := confirmationFixture(t)
	b, e := f.CreateBooking(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	result, e := f.GetPublicConfirmation(context.Background(), "alex", b.ID)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(result)
	for _, private := range []string{req.VisitorEmail, req.VisitorName, req.Message, "SECRET_LOGIN", "ProviderID", "RequestFingerprint"} {
		if private != "" && strings.Contains(string(raw), private) {
			t.Fatalf("reference leaked %s", private)
		}
	}
	if p.inserted != 0 || len(mail.messages) != 1 {
		t.Fatal("reference read mutated delivery")
	}
	if _, e = f.GetPublicConfirmation(context.Background(), "another", b.ID); e == nil {
		t.Fatal("wrong handle exposed confirmation")
	}
	if _, e = f.GetPublicConfirmation(context.Background(), "alex", strings.Repeat("f", 64)); e == nil {
		t.Fatal("missing reference exposed data")
	}
}
func TestEmailUncertaintyRequiresExplicitOwnerAcknowledgement(t *testing.T) {
	f, _, mail, _, req := confirmationFixture(t)
	mail.failure = errors.New("provider timeout with secret body")
	b, e := f.CreateBooking(context.Background(), req)
	if e != nil {
		t.Fatal(e)
	}
	if b.ConfirmationEmails["verification"].State != "uncertain" {
		t.Fatal("timeout claimed failure or delivery")
	}
	_, _ = f.CreateBooking(context.Background(), req)
	if len(mail.messages) != 1 {
		t.Fatal("uncertain replay duplicated email")
	}
	if _, e = f.SendOwnerConfirmation(context.Background(), "owner", "alex", b.ID, false); e != nil {
		t.Fatal(e)
	}
	if len(mail.messages) != 1 {
		t.Fatal("owner retry lacked acknowledgement")
	}
	mail.failure = nil
	if _, e = f.SendOwnerConfirmation(context.Background(), "owner", "alex", b.ID, true); e != nil {
		t.Fatal(e)
	}
	if len(mail.messages) != 2 {
		t.Fatal("explicit recovery did not retry")
	}
}
func TestConfirmationLatePastOrUnpublishedRejected(t *testing.T) {
	for _, kind := range []string{"past", "unpublished"} {
		t.Run(kind, func(t *testing.T) {
			f, p, _, now, req := confirmationFixture(t)
			b, e := f.CreateBooking(context.Background(), req)
			if e != nil {
				t.Fatal(e)
			}
			if kind == "past" {
				*now = req.RequestedSlot.Start.Add(time.Minute)
			} else {
				e = f.PublishPublicPage(context.Background(), "owner", PublishPublicPageRequest{SpaceID: req.SpaceID, Handle: "alex", DisplayName: "Alex", Timezone: "Europe/Dublin", DurationMinutes: 60})
				if e != nil {
					t.Fatal(e)
				}
			}
			if _, e = f.FinaliseEmailBooking(context.Background(), "uid", req.VisitorEmail, "alex", b.ID, true); e == nil {
				t.Fatal("past/unpublished finalised")
			}
			if p.inserted != 0 {
				t.Fatal("invalid finalisation created event")
			}
		})
	}
}

func TestHoldExpiryAllDurationsAndPendingCalendarNeverExpires(t *testing.T) {
	for _, minutes := range []int{10, 15, 20, 30, 60} {
		t.Run((time.Duration(minutes) * time.Minute).String(), func(t *testing.T) {
			f, p, _, now, req := confirmationFixture(t)
			req.RequestedSlot.End = req.RequestedSlot.Start.Add(time.Duration(minutes) * time.Minute)
			b, e := f.CreateBooking(context.Background(), req)
			if e != nil {
				t.Fatal(e)
			}
			page, e := f.GetPublicPage(context.Background(), "alex", minutes)
			if e != nil || len(page.Slots) != 60/minutes-1 {
				t.Fatalf("live hold duration %d page=%+v %v", minutes, page, e)
			}
			*now = now.Add(16 * time.Minute)
			page, e = f.GetPublicPage(context.Background(), "alex", minutes)
			if e != nil || len(page.Slots) != 60/minutes {
				t.Fatalf("expired hold duration %d page=%+v %v", minutes, page, e)
			}
			p.getErr = errors.New("provider timeout")
			result, e := f.FinaliseEmailBooking(context.Background(), "uid", req.VisitorEmail, "alex", b.ID, true)
			if e != nil || result.State != models4bookius.BookingStatePendingCalendar {
				t.Fatalf("provider uncertainty %+v %v", result, e)
			}
			*now = now.Add(16 * time.Minute)
			page, e = f.GetPublicPage(context.Background(), "alex", minutes)
			if e != nil || len(page.Slots) != 60/minutes-1 {
				t.Fatal("provider-pending slot released by email timer")
			}
		})
	}
}
func TestParallelLateReacquisitionHasSingleWinner(t *testing.T) {
	f, p, _, now, first := confirmationFixture(t)
	ctx := context.Background()
	a, e := f.CreateBooking(ctx, first)
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(16 * time.Minute)
	second := first
	second.RequestID = strings.Repeat("b", 64)
	second.VisitorEmail = "second@example.com"
	second.RequestedSlot.End = second.RequestedSlot.Start.Add(20 * time.Minute)
	b, e := f.CreateBooking(ctx, second)
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(16 * time.Minute)
	var group sync.WaitGroup
	results := make(chan error, 2)
	for _, candidate := range []struct{ id, email, uid string }{{a.ID, first.VisitorEmail, "one"}, {b.ID, second.VisitorEmail, "two"}} {
		group.Add(1)
		go func(id, email, uid string) {
			defer group.Done()
			_, e := f.FinaliseEmailBooking(ctx, uid, email, "alex", id, true)
			results <- e
		}(candidate.id, candidate.email, candidate.uid)
	}
	group.Wait()
	close(results)
	wins, full := 0, 0
	for e := range results {
		if e == nil {
			wins++
		} else if errors.Is(e, ErrBookingSlotFull) {
			full++
		} else {
			t.Fatal(e)
		}
	}
	if wins != 1 || full != 1 || p.inserted != 1 {
		t.Fatalf("late race wins=%d full=%d events=%d", wins, full, p.inserted)
	}
}
func TestRetryCapabilitySurvivesIdentityTransitions(t *testing.T) {
	for _, kind := range []string{"guest-to-verified", "verified-to-signed-out"} {
		t.Run(kind, func(t *testing.T) {
			f, p, _, _, req := confirmationFixture(t)
			ctx := context.Background()
			if kind == "verified-to-signed-out" {
				req.VerifiedContact = &VerifiedContact{UID: "uid", Email: req.VisitorEmail, Verified: true}
			}
			first, e := f.CreateBooking(ctx, req)
			if e != nil {
				t.Fatal(e)
			}
			if kind == "guest-to-verified" {
				req.VerifiedContact = &VerifiedContact{UID: "uid", Email: req.VisitorEmail, Verified: true}
				if _, e = f.CreateBooking(ctx, req); e != nil {
					t.Fatal(e)
				}
			} else {
				req.VerifiedContact = nil
			}
			again, e := f.CreateBooking(ctx, req)
			if e != nil || again.ID != first.ID || again.State != models4bookius.BookingStateConfirmed || p.inserted != 1 {
				t.Fatalf("identity transition retry %+v %v events=%d", again, e, p.inserted)
			}
		})
	}
}
func TestGuaranteedUnsentEmailRetriesWithoutPersistingLoginLink(t *testing.T) {
	f, _, mail, _, req := confirmationFixture(t)
	mail.failure = ErrConfirmationNotSent
	b, e := f.CreateBooking(context.Background(), req)
	if e != nil || b.ConfirmationEmails["verification"].State != "failed" {
		t.Fatalf("known unsent state %+v %v", b, e)
	}
	mail.failure = nil
	b, e = f.CreateBooking(context.Background(), req)
	if e != nil || b.ConfirmationEmails["verification"].State != "accepted" || len(mail.messages) != 2 {
		t.Fatal("known-unsent retry failed")
	}
	raw, _ := json.Marshal(b)
	if strings.Contains(string(raw), "SECRET_LOGIN") {
		t.Fatal("login credential persisted")
	}
}
func TestVerifiedLegacyClaimBindsUpcomingWithoutRebooking(t *testing.T) {
	f, p, mail, _, req := confirmationFixture(t)
	ctx := context.Background()
	if e := f.DisconnectGoogleCalendar(ctx, "owner", "alex"); e != nil {
		t.Fatal(e)
	}
	legacy, e := f.createBooking(ctx, req)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.SendOwnerConfirmation(ctx, "owner", "alex", legacy.ID, false); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(mail.messages[0].Text, "SECRET_LOGIN_CREDENTIAL") {
		t.Fatal("legacy owner email lacks account sign-in link")
	}
	before := len(mail.messages)
	for range 2 {
		if _, e = f.FinaliseEmailBooking(ctx, "uid", req.VisitorEmail, "alex", legacy.ID, true); e != nil {
			t.Fatal(e)
		}
	}
	if p.inserted != 0 || len(mail.messages) != before {
		t.Fatal("legacy claim recreated event or email")
	}
	list, e := f.UpcomingBookings(ctx, "uid")
	if e != nil || len(list) != 1 || list[0].ID != legacy.ID {
		t.Fatalf("upcoming %+v %v", list, e)
	}
}

func TestTrueLegacyRandom32ReferenceClaimsWithoutRebooking(t *testing.T) {
	f, p, mail, _, req := confirmationFixture(t)
	ctx := context.Background()
	if e := f.DisconnectGoogleCalendar(ctx, "owner", "alex"); e != nil {
		t.Fatal(e)
	}
	req.RequestID = ""
	f.newID = func() string { return "LegacyRandom_1234567890AbCdEfGhI" }
	legacy, e := f.createBooking(ctx, req)
	if e != nil {
		t.Fatal(e)
	}
	if len(legacy.ID) != 32 {
		t.Fatalf("fixture not legacy32: %s", legacy.ID)
	}
	if _, e = f.GetPublicConfirmation(ctx, "alex", legacy.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = f.SendOwnerConfirmation(ctx, "owner", "alex", legacy.ID, false); e != nil {
		t.Fatal(e)
	}
	if _, e = f.FinaliseEmailBooking(ctx, "uid", req.VisitorEmail, "alex", legacy.ID, true); e != nil {
		t.Fatal(e)
	}
	if p.inserted != 0 || len(mail.messages) != 1 {
		t.Fatal("legacy claim recreated event/email")
	}
}

type beforeClaimDB struct {
	dal.DB
	before func()
}

func (db *beforeClaimDB) RunReadwriteTransaction(ctx context.Context, worker dal.RWTxWorker, options ...dal.TransactionOption) error {
	if db.before != nil {
		before := db.before
		db.before = nil
		before()
	}
	return db.DB.RunReadwriteTransaction(ctx, worker, options...)
}
func TestLegacyClaimCannotReportConfirmedAfterConcurrentCancellation(t *testing.T) {
	f, _, _, _, req := confirmationFixture(t)
	ctx := context.Background()
	if e := f.DisconnectGoogleCalendar(ctx, "owner", "alex"); e != nil {
		t.Fatal(e)
	}
	b, e := f.createBooking(ctx, req)
	if e != nil {
		t.Fatal(e)
	}
	base := f.db
	wrapper := &beforeClaimDB{DB: base}
	wrapper.before = func() {
		f.db = base
		if e := f.CancelBooking(ctx, b.SpaceID, b.ID); e != nil {
			t.Fatal(e)
		}
		f.db = wrapper
	}
	f.db = wrapper
	if result, e := f.FinaliseEmailBooking(ctx, "uid", req.VisitorEmail, "alex", b.ID, true); e == nil || result.State == models4bookius.BookingStateConfirmed {
		t.Fatalf("cancelled legacy claim falsely confirmed %+v %v", result, e)
	}
	saved, _ := f.GetBooking(ctx, b.SpaceID, b.ID)
	if saved.State != models4bookius.BookingStateCancelled || saved.UserID != "" {
		t.Fatal("legacy cancelled claim mutated identity")
	}
}
func TestAnonymousContactReservationLimitAndReplay(t *testing.T) {
	f, _, mail, now, req := confirmationFixture(t)
	ctx := context.Background()
	var first CreateBookingRequest
	for i := range 3 {
		candidate := req
		candidate.RequestID = strings.Repeat(string(rune('a'+i)), 64)
		candidate.RequestedSlot.Start = req.RequestedSlot.Start.Add(time.Duration(i) * 10 * time.Minute)
		candidate.RequestedSlot.End = candidate.RequestedSlot.Start.Add(10 * time.Minute)
		if _, e := f.CreateBooking(ctx, candidate); e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			first = candidate
		}
	}
	if _, e := f.CreateBooking(ctx, first); e != nil {
		t.Fatal(e)
	}
	if len(mail.messages) != 3 {
		t.Fatal("accepted request replay resent verification")
	}
	fourth := req
	fourth.RequestID = strings.Repeat("z", 64)
	fourth.RequestedSlot.Start = req.RequestedSlot.Start.Add(30 * time.Minute)
	fourth.RequestedSlot.End = fourth.RequestedSlot.Start.Add(10 * time.Minute)
	if _, e := f.CreateBooking(ctx, fourth); e == nil {
		t.Fatal("new request IDs bypassed contact reservation limit")
	}
	if len(mail.messages) != 3 {
		t.Fatal("limited request sent email")
	}
	*now = now.Add(16 * time.Minute)
	if _, e := f.CreateBooking(ctx, fourth); e != nil {
		t.Fatalf("bounded window never resets %v", e)
	}
}

func TestNonpersonalRetryPreservesPredeploymentIdentityFingerprint(t *testing.T) {
	now := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	f := newBookingTestFacade(&now)
	ctx := context.Background()
	typ, err := f.CreateBookingType(ctx, bookingTypeRequest("legacy-table"))
	if err != nil {
		t.Fatal(err)
	}
	req := bookingRequest(typ.ID, "Visitor", now.Add(time.Hour))
	req.UserID = "existing-user"
	req.RequestID = strings.Repeat("legacy", 8)
	// This is the deployed pre-confirmation hash: UID remains part of the payload.
	encoded, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	persistedHash := digest(string(encoded))
	first, err := f.CreateBooking(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	entry := dal4bookius.NewBookingEntry(first.SpaceID, first.ID)
	if err = f.db.Get(ctx, entry.Record); err != nil {
		t.Fatal(err)
	}
	entry.Data.RequestFingerprint = persistedHash
	if err = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error { return tx.Set(ctx, entry.Record) }); err != nil {
		t.Fatal(err)
	}
	replay, err := f.CreateBooking(ctx, req)
	if err != nil || replay.ID != first.ID {
		t.Fatalf("pre-deployment retry rejected: %+v %v", replay, err)
	}
	req.UserID = "other-user"
	if _, err = f.CreateBooking(ctx, req); !errors.Is(err, ErrCalendarAuth) {
		t.Fatalf("different legacy identity accepted: %v", err)
	}
}

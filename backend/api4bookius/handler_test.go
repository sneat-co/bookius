package api4bookius

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sneat-co/bookius/backend/facade4bookius"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

type stubIdentity struct {
	userID string
	ok     bool
}

func (s stubIdentity) UserID(context.Context, string) (string, bool) { return s.userID, s.ok }

// stubMembership answers a fixed verdict for every space.
type stubMembership struct {
	isMember bool
	err      error
}

func (m stubMembership) IsMember(context.Context, string, string) (bool, error) {
	return m.isMember, m.err
}

func newTestHandler(t *testing.T, identity Identity) http.Handler {
	return newTestHandlerWith(t, identity, stubMembership{isMember: true})
}

func newTestHandlerWith(t *testing.T, identity Identity, membership SpaceMembership) http.Handler {
	t.Helper()
	var seq atomic.Int64
	now := time.Date(2026, 8, 17, 9, 0, 0, 0, time.UTC)
	f := facade4bookius.NewFacade(sneatcoretesting.NewMemoryDB(), facade4bookius.Options{
		Now:   func() time.Time { return now },
		NewID: func() string { return fmt.Sprintf("id-%d", seq.Add(1)) },
	})
	return NewHandler(func(context.Context) (*facade4bookius.Facade, error) { return f, nil }, identity, membership)
}

func post(t *testing.T, h http.Handler, path string, body any, auth string) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCreateBookingType_RequiresAuth(t *testing.T) {
	h := newTestHandler(t, stubIdentity{})
	rec := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{
		SpaceID:     "space-1",
		BookingType: bookingTypeBody{Title: "Table for 4", Slug: "table-4", DurationMinutes: 60, TargetKind: "table"},
	}, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCreateBookingType_HappyPath(t *testing.T) {
	h := newTestHandler(t, stubIdentity{userID: "user-1", ok: true})
	rec := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{
		SpaceID:     "space-1",
		BookingType: bookingTypeBody{Title: "Table for 4", Slug: "table-4", DurationMinutes: 60, TargetKind: "table"},
	}, "token")
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var view bookingTypeView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.ID == "" || view.Capacity != 1 || view.ConfirmationMode != "automatic" {
		t.Fatalf("unexpected view: %+v", view)
	}
}

func TestCreateBookingType_DuplicateSlugIs409(t *testing.T) {
	h := newTestHandler(t, stubIdentity{userID: "user-1", ok: true})
	body := createBookingTypeRequestBody{
		SpaceID:     "space-1",
		BookingType: bookingTypeBody{Title: "Table for 4", Slug: "table-4", DurationMinutes: 60, TargetKind: "table"},
	}
	first := post(t, h, BookingTypesCreatePath, body, "token")
	if first.Code != http.StatusCreated {
		t.Fatalf("expected first create to succeed with 201, got %d: %s", first.Code, first.Body.String())
	}
	second := post(t, h, BookingTypesCreatePath, body, "token")
	if second.Code != http.StatusConflict {
		t.Fatalf("expected duplicate slug to be refused with 409, got %d: %s", second.Code, second.Body.String())
	}
	var errBody map[string]string
	if err := json.Unmarshal(second.Body.Bytes(), &errBody); err != nil {
		t.Fatal(err)
	}
	// The external contract is unchanged by the migration onto the shared
	// slugs package: same status code, same response body.
	if want := "a booking type with this slug already exists for this space"; errBody["error"] != want {
		t.Fatalf("expected error message %q, got %+v", want, errBody)
	}
}

func TestCreateBooking_NoAuthRequired_AndSecondBookingOnFullSlotIsRefused(t *testing.T) {
	h := newTestHandler(t, stubIdentity{})
	typeRec := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{
		SpaceID:     "space-1",
		BookingType: bookingTypeBody{Title: "Table for 4", Slug: "table-4", DurationMinutes: 60, TargetKind: "table", Capacity: 1},
	}, "operator-token")
	// Booking-type creation still needs auth in this handler wiring.
	if typeRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected booking type create to require auth, got %d", typeRec.Code)
	}
	h2 := newTestHandler(t, stubIdentity{userID: "operator", ok: true})
	typeRec = post(t, h2, BookingTypesCreatePath, createBookingTypeRequestBody{
		SpaceID:     "space-1",
		BookingType: bookingTypeBody{Title: "Table for 4", Slug: "table-4", DurationMinutes: 60, TargetKind: "table", Capacity: 1},
	}, "operator-token")
	if typeRec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", typeRec.Code, typeRec.Body.String())
	}
	var bt bookingTypeView
	if err := json.Unmarshal(typeRec.Body.Bytes(), &bt); err != nil {
		t.Fatal(err)
	}

	slotStart := "2026-08-17T18:00:00Z"
	slotEnd := "2026-08-17T19:00:00Z"
	first := post(t, h2, BookingsCreatePath, createBookingRequestBody{SpaceID: "space-1",
		BookingTypeID: bt.ID,
		RequestedSlot: slotBody{Start: slotStart, End: slotEnd},
		VisitorName:   "alice",
		VisitorEmail:  "alice@example.com",
	}, "") // no auth header at all — anonymous visitor
	if first.Code != http.StatusCreated {
		t.Fatalf("expected first booking to succeed with 201, got %d: %s", first.Code, first.Body.String())
	}

	second := post(t, h2, BookingsCreatePath, createBookingRequestBody{SpaceID: "space-1",
		BookingTypeID: bt.ID,
		RequestedSlot: slotBody{Start: slotStart, End: slotEnd},
		VisitorName:   "bob",
		VisitorEmail:  "bob@example.com",
	}, "")
	if second.Code != http.StatusConflict {
		t.Fatalf("expected second booking against the full slot to be refused with 409, got %d: %s", second.Code, second.Body.String())
	}
	var errBody map[string]string
	if err := json.Unmarshal(second.Body.Bytes(), &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody["error"] == "" {
		t.Fatal("expected an error message body")
	}
}

func TestCreateBooking_UnknownBookingTypeIs404(t *testing.T) {
	h := newTestHandler(t, nil)
	rec := post(t, h, BookingsCreatePath, createBookingRequestBody{SpaceID: "space-1",
		BookingTypeID: "missing",
		RequestedSlot: slotBody{Start: "2026-08-17T18:00:00Z", End: "2026-08-17T19:00:00Z"},
		VisitorName:   "alice",
		VisitorEmail:  "alice@example.com",
	}, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCreateBooking_InvalidBodyIs400(t *testing.T) {
	h := newTestHandler(t, nil)
	rec := post(t, h, BookingsCreatePath, createBookingRequestBody{SpaceID: "space-1",
		BookingTypeID: "x",
		RequestedSlot: slotBody{Start: "not-a-time", End: "2026-08-17T19:00:00Z"},
		VisitorName:   "alice",
		VisitorEmail:  "alice@example.com",
	}, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandler_UnknownPathIs404(t *testing.T) {
	h := newTestHandler(t, nil)
	req := httptest.NewRequest(http.MethodPost, "/v0/bookius/unknown", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

func TestHandler_GetIsMethodNotAllowed(t *testing.T) {
	h := newTestHandler(t, nil)
	req := httptest.NewRequest(http.MethodGet, BookingsCreatePath, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}
}

// TestCreateBooking_PartySizeRoundTripsOverHTTP proves the optional party size
// survives the wire in both directions: a venue that posts "table for 5" gets
// 5 back, and a caller that omits the field is unaffected.
func TestCreateBooking_PartySizeRoundTripsOverHTTP(t *testing.T) {
	h := newTestHandler(t, stubIdentity{userID: "operator", ok: true})
	typeRec := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{
		SpaceID:     "space-1",
		BookingType: bookingTypeBody{Title: "Table for 6", Slug: "table-6", DurationMinutes: 60, TargetKind: "table", Capacity: 2},
	}, "operator-token")
	if typeRec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", typeRec.Code, typeRec.Body.String())
	}
	var bt bookingTypeView
	if err := json.Unmarshal(typeRec.Body.Bytes(), &bt); err != nil {
		t.Fatal(err)
	}
	rec := post(t, h, BookingsCreatePath, createBookingRequestBody{SpaceID: "space-1",
		BookingTypeID: bt.ID,
		RequestedSlot: slotBody{Start: "2026-09-01T18:00:00Z", End: "2026-09-01T19:00:00Z"},
		PartySize:     5,
		VisitorName:   "alice",
		VisitorEmail:  "alice@example.com",
	}, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var view bookingView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.PartySize != 5 {
		t.Fatalf("bookingView.partySize = %d, want 5", view.PartySize)
	}

	omitted := post(t, h, BookingsCreatePath, createBookingRequestBody{SpaceID: "space-1",
		BookingTypeID: bt.ID,
		RequestedSlot: slotBody{Start: "2026-09-01T18:00:00Z", End: "2026-09-01T19:00:00Z"},
		VisitorName:   "bob",
		VisitorEmail:  "bob@example.com",
	}, "")
	if omitted.Code != http.StatusCreated {
		t.Fatalf("expected a party-size-less booking to still succeed, got %d: %s", omitted.Code, omitted.Body.String())
	}
	if bytes.Contains(omitted.Body.Bytes(), []byte("partySize")) {
		t.Fatalf("expected an unspecified party size to be omitted from the response, got %s", omitted.Body.String())
	}
}

// TestCreateBooking_NegativePartySizeIs400 maps the facade's validation refusal
// onto the HTTP contract.
func TestCreateBooking_NegativePartySizeIs400(t *testing.T) {
	h := newTestHandler(t, stubIdentity{userID: "operator", ok: true})
	typeRec := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{
		SpaceID:     "space-1",
		BookingType: bookingTypeBody{Title: "Table for 6", Slug: "table-6b", DurationMinutes: 60, TargetKind: "table", Capacity: 1},
	}, "operator-token")
	var bt bookingTypeView
	if err := json.Unmarshal(typeRec.Body.Bytes(), &bt); err != nil {
		t.Fatal(err)
	}
	rec := post(t, h, BookingsCreatePath, createBookingRequestBody{SpaceID: "space-1",
		BookingTypeID: bt.ID,
		RequestedSlot: slotBody{Start: "2026-09-01T18:00:00Z", End: "2026-09-01T19:00:00Z"},
		PartySize:     -2,
		VisitorName:   "alice",
		VisitorEmail:  "alice@example.com",
	}, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a negative party size, got %d: %s", rec.Code, rec.Body.String())
	}
}

// Defining what becomes bookable under a space is an operator action. Until
// this check existed the endpoint authenticated but did not authorize, so any
// signed-in Sneat user could create booking types under any space's ID —
// including a space they had never heard of.
func TestCreateBookingType_RequiresSpaceMembership(t *testing.T) {
	h := newTestHandlerWith(t, stubIdentity{userID: "outsider", ok: true}, stubMembership{isMember: false})
	rec := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{
		SpaceID:     "space-someone-elses",
		BookingType: bookingTypeBody{Title: "Table", Slug: "table-x", DurationMinutes: 60, TargetKind: "table"},
	}, "outsider-token")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for a non-member, got %d: %s", rec.Code, rec.Body.String())
	}
}

// "We could not determine whether you operate this space" must never resolve
// to "go ahead".
func TestCreateBookingType_UnansweredMembershipIsRefused(t *testing.T) {
	h := newTestHandlerWith(t, stubIdentity{userID: "operator", ok: true}, stubMembership{err: context.DeadlineExceeded})
	rec := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{
		SpaceID:     "space-1",
		BookingType: bookingTypeBody{Title: "Table", Slug: "table-y", DurationMinutes: 60, TargetKind: "table"},
	}, "operator-token")
	if rec.Code == http.StatusCreated {
		t.Fatal("a booking type was created while membership was unverifiable")
	}
}

// A host that never wired the membership port fails closed rather than serving
// the old, unauthorized behaviour.
func TestCreateBookingType_NilMembershipFailsClosed(t *testing.T) {
	h := newTestHandlerWith(t, stubIdentity{userID: "operator", ok: true}, nil)
	rec := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{
		SpaceID:     "space-1",
		BookingType: bookingTypeBody{Title: "Table", Slug: "table-z", DurationMinutes: 60, TargetKind: "table"},
	}, "operator-token")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 with no membership port, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCreateBookingType_RequiresSpaceID(t *testing.T) {
	h := newTestHandler(t, stubIdentity{userID: "operator", ok: true})
	rec := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{
		BookingType: bookingTypeBody{Title: "Table", Slug: "table-nospace", DurationMinutes: 60, TargetKind: "table"},
	}, "operator-token")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 with no spaceID, got %d: %s", rec.Code, rec.Body.String())
	}
}

// The guard flags round-trip over HTTP, so a caller modelling one physical
// resource can opt in without a contract release.
func TestCreateBookingType_GuardFlagsRoundTripOverHTTP(t *testing.T) {
	h := newTestHandler(t, stubIdentity{userID: "operator", ok: true})
	rec := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{
		SpaceID: "space-1",
		BookingType: bookingTypeBody{
			Title: "Table 1", Slug: "table-guarded-http", DurationMinutes: 180, TargetKind: "table",
			Capacity: 1, EnforceNoOverlap: true, EnforceSlotDuration: true,
		},
	}, "operator-token")
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var view bookingTypeView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.EnforceNoOverlap || !view.EnforceSlotDuration {
		t.Errorf("guard flags did not survive the wire: %+v", view)
	}
}

// The contradictory pair is refused at the edge with a 400, not silently
// downgraded to capacity 1.
func TestCreateBookingType_OverlapGuardWithCapacityAboveOneIs400(t *testing.T) {
	h := newTestHandler(t, stubIdentity{userID: "operator", ok: true})
	rec := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{
		SpaceID: "space-1",
		BookingType: bookingTypeBody{
			Title: "Room", Slug: "room-contradiction", DurationMinutes: 60, TargetKind: "room",
			Capacity: 6, EnforceNoOverlap: true,
		},
	}, "operator-token")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCreateBookingRequiresExplicitSafeSpaceWithoutRequiringVisitorAuth(t *testing.T) {
	h := newTestHandler(t, stubIdentity{})
	for _, space := range []string{"", "bad/space", "bad%2Fspace", " space-1"} {
		rr := post(t, h, BookingsCreatePath, createBookingRequestBody{SpaceID: space, BookingTypeID: "type", RequestedSlot: slotBody{Start: "2026-08-17T18:00:00Z", End: "2026-08-17T19:00:00Z"}, VisitorName: "visitor", VisitorEmail: "visitor@example.com"}, "")
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("scope %q status=%d body=%s", space, rr.Code, rr.Body.String())
		}
	}
}

type malformedScopeMembership struct{}

func (malformedScopeMembership) IsMember(context.Context, string, string) (bool, error) {
	panic("malformed scope reached membership storage")
}
func TestMalformedBookingTypeSpaceFailsBeforeMembershipAccess(t *testing.T) {
	h := newTestHandlerWith(t, stubIdentity{userID: "operator", ok: true}, malformedScopeMembership{})
	for _, space := range []string{"bad/space", "bad%2Fspace", " space-1"} {
		rr := post(t, h, BookingTypesCreatePath, createBookingTypeRequestBody{SpaceID: space, BookingType: bookingTypeBody{Title: "Table", Slug: "table", DurationMinutes: 60, TargetKind: "table"}}, "token")
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("scope=%q status=%d", space, rr.Code)
		}
	}
}

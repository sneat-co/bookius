// Package api4bookius exposes Bookius' booking-lifecycle write path as a
// channel-neutral http.Handler. All request parsing, validation-to-status
// mapping and facade orchestration live here, in the Bookius repo — the host
// (sneat-go) only supplies a database-backed Facade and an identity port,
// mirroring togethered/backend/api4togd's public_night.go split between
// product logic (here) and host composition (there).
package api4bookius

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/sneat-co/bookius/backend/facade4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/strongo/validation"
)

// Path constants match the routes the Angular BookiusService already calls
// (libs/extensions/bookius/runtime/src/lib/services/bookius.service.ts) via
// SneatApiService.post('bookius/booking_types_create'|'bookius/bookings_create', ...),
// which resolves to the standard Sneat /v0/<extensionID>/<action> shape.
const (
	BookingTypesCreatePath = "/v0/bookius/booking_types_create"
	BookingsCreatePath     = "/v0/bookius/bookings_create"
)

// Identity resolves a verified bearer token to a Sneat user ID. Mirrors
// togethered/backend/api4togd.Identity so the host can reuse the same
// Firebase-token adapter for both extensions.
type VerifiedEmailIdentity interface {
	VerifiedEmail(context.Context, string) (uid, email string, verified, ok bool)
}

type Identity interface {
	UserID(ctx context.Context, bearerToken string) (string, bool)
}

// SpaceMembership answers whether a user belongs to a space. Defining what a
// space is stays with the host — Bookius must not import Spaceus or sneat-go
// (the dependency-direction check forbids it) — so this is a port the host
// implements, exactly like Identity.
type SpaceMembership interface {
	// IsMember reports whether userID is a member of spaceID. An error means
	// membership could not be determined, and the caller must refuse rather
	// than assume either answer.
	IsMember(ctx context.Context, userID, spaceID string) (bool, error)
}

// FacadeProvider supplies the request-scoped Bookius application facade.
type FacadeProvider func(context.Context) (*facade4bookius.Facade, error)

type Handler struct {
	getFacade  FacadeProvider
	identity   Identity
	membership SpaceMembership
}

// NewHandler builds the Bookius booking HTTP handler.
//
// identity may be nil, in which case every request is treated as anonymous
// (bookings_create still works; booking_types_create always 401s).
//
// membership may NOT be usefully nil: booking_types_create fails closed without
// it. Defining what becomes bookable under a space is an operator action, and
// a handler that cannot check who operates a space has no business performing
// one. This is deliberately a required constructor argument so a host that has
// not wired membership fails to compile rather than silently serving the old,
// unauthorized behaviour.
func NewHandler(getFacade FacadeProvider, identity Identity, membership SpaceMembership) http.Handler {
	return Handler{getFacade: getFacade, identity: identity, membership: membership}
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	switch r.URL.Path {
	case GoogleCalendarCompletePath:
		h.googleCalendarComplete(w, r)
	case PublicConfirmationGetPath, OwnerConfirmationSendPath, BookingFinalisePath, UpcomingBookingsPath:
		h.confirmation(w, r)
	case GoogleCalendarStartPath, GoogleCalendarStatusPath, GoogleCalendarSelectPath, GoogleCalendarDisconnectPath, GoogleCalendarRetryPath:
		h.googleCalendar(w, r)
	case OwnerPageGetPath, PublicPageGetPath, PublicPagePublishPath, PublicBookingCreatePath, OwnerBookingsListPath:
		h.publicPage(w, r)
	case BookingTypesCreatePath:
		h.createBookingType(w, r)
	case BookingsCreatePath:
		h.createBooking(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h Handler) userID(r *http.Request) (string, bool) {
	if h.identity == nil {
		return "", false
	}
	return h.identity.UserID(r.Context(), bearerToken(r))
}

// bookingTypeBody mirrors the fields of the frontend contract's
// BookiusCreateBookingTypeRequest/BookiusBookingTypeDbo
// (ext-bookius/frontend/src/dto/booking.ts) that this MVP persists.
// capacity is accepted as an extra, forward-compatible field: the published
// contract has no capacity concept yet (every booking type defaults to a
// single booking per exact slot, which is the correct default for the
// appointment/consultation use cases the scaffold UI shows); a caller that
// knows about multi-unit capacity (e.g. N tables) may pass it today without
// waiting for a contract change.
type bookingTypeBody struct {
	Title            string `json:"title"`
	Slug             string `json:"slug"`
	Description      string `json:"description,omitempty"`
	DurationMinutes  int    `json:"durationMinutes"`
	TargetKind       string `json:"targetKind"`
	ConfirmationMode string `json:"confirmationMode,omitempty"`
	Visibility       string `json:"visibility,omitempty"`
	Capacity         int    `json:"capacity,omitempty"`
	// Opt-in booking-time guards, same forward-compatible posture as capacity.
	// enforceNoOverlap is what a caller modelling one physical resource wants;
	// it is rejected alongside a capacity above 1.
	EnforceSlotDuration bool `json:"enforceSlotDuration,omitempty"`
	EnforceNoOverlap    bool `json:"enforceNoOverlap,omitempty"`
}

type createBookingTypeRequestBody struct {
	SpaceID     string          `json:"spaceID"`
	BookingType bookingTypeBody `json:"bookingType"`
}

type bookingTypeView struct {
	ID                  string `json:"id"`
	SpaceID             string `json:"spaceID"`
	Title               string `json:"title"`
	Slug                string `json:"slug"`
	Description         string `json:"description,omitempty"`
	DurationMinutes     int    `json:"durationMinutes"`
	TargetKind          string `json:"targetKind"`
	ConfirmationMode    string `json:"confirmationMode"`
	Visibility          string `json:"visibility,omitempty"`
	Capacity            int    `json:"capacity"`
	EnforceSlotDuration bool   `json:"enforceSlotDuration,omitempty"`
	EnforceNoOverlap    bool   `json:"enforceNoOverlap,omitempty"`
	CreatedAt           string `json:"createdAt"`
}

// createBookingType requires a verified caller who is a member of the target
// space. This is an operator action — it defines what becomes bookable, and
// under whose name — so authentication alone was never enough: until this
// check existed, any signed-in Sneat user could create booking types under any
// space's ID, including a space they had never heard of.
//
// Membership is required, not optional. A nil port or an unanswerable lookup
// refuses the request: "we could not determine whether you operate this space"
// must never resolve to "go ahead".
func (h Handler) createBookingType(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.userID(r)
	if !ok || userID == "" {
		writeError(w, http.StatusUnauthorized, "sign in to create a booking type")
		return
	}
	var body createBookingTypeRequestBody
	if !readBody(w, r, 32<<10, &body, "invalid booking type request") {
		return
	}
	if err := facade4bookius.ValidateBookingSpaceID(body.SpaceID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if h.membership == nil {
		writeError(w, http.StatusForbidden, "not allowed to create booking types for this space")
		return
	}
	isMember, err := h.membership.IsMember(r.Context(), userID, body.SpaceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "unable to verify space membership")
		return
	}
	if !isMember {
		writeError(w, http.StatusForbidden, "not allowed to create booking types for this space")
		return
	}
	f, err := h.getFacade(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "unable to create booking type")
		return
	}
	created, err := f.CreateBookingType(r.Context(), facade4bookius.CreateBookingTypeRequest{
		SpaceID:             body.SpaceID,
		Title:               body.BookingType.Title,
		Slug:                body.BookingType.Slug,
		Description:         body.BookingType.Description,
		DurationMinutes:     body.BookingType.DurationMinutes,
		TargetKind:          models4bookius.BookingTargetKind(body.BookingType.TargetKind),
		ConfirmationMode:    models4bookius.BookingConfirmationMode(body.BookingType.ConfirmationMode),
		Visibility:          models4bookius.BookingVisibility(body.BookingType.Visibility),
		Capacity:            body.BookingType.Capacity,
		EnforceSlotDuration: body.BookingType.EnforceSlotDuration,
		EnforceNoOverlap:    body.BookingType.EnforceNoOverlap,
	})
	if err != nil {
		writeBookingTypeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, bookingTypeView{
		ID: created.ID, SpaceID: created.SpaceID, Title: created.Title, Slug: created.Slug,
		Description: created.Description, DurationMinutes: created.DurationMinutes,
		TargetKind: string(created.TargetKind), ConfirmationMode: string(created.ConfirmationMode),
		Visibility: string(created.Visibility), Capacity: created.Capacity,
		EnforceSlotDuration: created.EnforceSlotDuration, EnforceNoOverlap: created.EnforceNoOverlap,
		CreatedAt: created.CreatedAt.UTC().Format(time.RFC3339),
	})
}

type slotBody struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone,omitempty"`
}

type createBookingRequestBody struct {
	RequestID     string   `json:"requestID,omitempty"`
	SpaceID       string   `json:"spaceID"`
	BookingTypeID string   `json:"bookingTypeID"`
	BookingPageID string   `json:"bookingPageID,omitempty"`
	RequestedSlot slotBody `json:"requestedSlot"`
	// PartySize is optional and forward-compatible, like Capacity above: the
	// published contract has no party-size concept yet, but a venue caller that
	// knows how many people the hold is for may send it today.
	PartySize    int    `json:"partySize,omitempty"`
	VisitorName  string `json:"visitorName"`
	VisitorEmail string `json:"visitorEmail"`
	VisitorPhone string `json:"visitorPhone,omitempty"`
	Subject      string `json:"subject,omitempty"`
	Message      string `json:"message,omitempty"`
}

type bookingView struct {
	ID            string   `json:"id"`
	SpaceID       string   `json:"spaceID"`
	BookingTypeID string   `json:"bookingTypeID"`
	BookingPageID string   `json:"bookingPageID,omitempty"`
	State         string   `json:"state"`
	RequestedSlot slotBody `json:"requestedSlot"`
	PartySize     int      `json:"partySize,omitempty"`
	VisitorName   string   `json:"visitorName,omitempty"`
	VisitorEmail  string   `json:"visitorEmail,omitempty"`
	VisitorPhone  string   `json:"visitorPhone,omitempty"`
	Subject       string   `json:"subject,omitempty"`
	Message       string   `json:"message,omitempty"`
	CreatedAt     string   `json:"createdAt"`
}

// createBooking deliberately does NOT require a verified caller: Bookius'
// public booking page (book-online.app/meet/:handle) serves visitors with no
// Sneat account, identified only by the visitorName/visitorEmail they supply
// — the same shape the existing frontend scaffold already collects. This is
// consistent with the platform's signup-at-submit posture for a single-actor
// booking read/write; nothing here connects two players, so it does not fall
// under the "account required" carve-out.
func (h Handler) createBooking(w http.ResponseWriter, r *http.Request) {
	var body createBookingRequestBody
	if !readBody(w, r, 32<<10, &body, "invalid booking request") {
		return
	}
	if err := facade4bookius.ValidateBookingSpaceID(body.SpaceID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	slot, err := parseSlot(body.RequestedSlot)
	if err != nil {
		writeError(w, http.StatusBadRequest, "requestedSlot.start/end must be RFC3339 timestamps")
		return
	}
	f, err := h.getFacade(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "unable to create booking")
		return
	}
	verified, ok := h.verifiedContact(w, r)
	if !ok {
		return
	}
	created, err := f.CreateBooking(r.Context(), facade4bookius.CreateBookingRequest{VerifiedContact: verified,
		RequestID:     body.RequestID,
		SpaceID:       body.SpaceID,
		BookingTypeID: body.BookingTypeID,
		BookingPageID: body.BookingPageID,
		RequestedSlot: slot,
		PartySize:     body.PartySize,
		VisitorName:   body.VisitorName,
		VisitorEmail:  body.VisitorEmail,
		VisitorPhone:  body.VisitorPhone,
		Subject:       body.Subject,
		Message:       body.Message,
	})
	if err != nil {
		writeBookingError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, bookingView{
		ID: created.ID, SpaceID: created.SpaceID, BookingTypeID: created.BookingTypeID,
		BookingPageID: created.BookingPageID, State: string(created.State),
		RequestedSlot: slotBody{
			Start:    created.RequestedSlot.Start.UTC().Format(time.RFC3339),
			End:      created.RequestedSlot.End.UTC().Format(time.RFC3339),
			Timezone: created.RequestedSlot.Timezone,
		},
		PartySize:   created.PartySize,
		VisitorName: created.VisitorName, VisitorEmail: created.VisitorEmail, VisitorPhone: created.VisitorPhone,
		Subject: created.Subject, Message: created.Message,
		CreatedAt: created.CreatedAt.UTC().Format(time.RFC3339),
	})
}

func parseSlot(body slotBody) (models4bookius.BookingSlot, error) {
	start, err := time.Parse(time.RFC3339, body.Start)
	if err != nil {
		return models4bookius.BookingSlot{}, err
	}
	end, err := time.Parse(time.RFC3339, body.End)
	if err != nil {
		return models4bookius.BookingSlot{}, err
	}
	return models4bookius.BookingSlot{Start: start, End: end, Timezone: body.Timezone}, nil
}

func writeBookingTypeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, facade4bookius.ErrBookingTypeSlugTaken):
		writeError(w, http.StatusConflict, "a booking type with this slug already exists for this space")
	case validation.IsValidationError(err):
		writeError(w, http.StatusBadRequest, "invalid booking type request")
	default:
		writeError(w, http.StatusInternalServerError, "unable to create booking type")
	}
}

func writeBookingError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, facade4bookius.ErrBookingTypeNotFound):
		writeError(w, http.StatusNotFound, "booking type not found")
	case errors.Is(err, facade4bookius.ErrBookingSlotFull):
		// This is the scope-floor refusal: the backend, not the browser,
		// refuses a second booking against an already-full slot.
		writeError(w, http.StatusConflict, "this slot is fully booked")
	case validation.IsValidationError(err):
		writeError(w, http.StatusBadRequest, "invalid booking request")
	default:
		writeError(w, http.StatusInternalServerError, "unable to create booking")
	}
}

// verifiedContact identifies the signed-in visitor making a booking, nil for an
// anonymous one. It answers a request with an invalid token itself.
func (h Handler) verifiedContact(w http.ResponseWriter, r *http.Request) (contact *facade4bookius.VerifiedContact, ok bool) {
	resolver, ok := h.identity.(VerifiedEmailIdentity)
	if !ok || bearerToken(r) == "" {
		return nil, true
	}
	uid, email, confirmed, valid := resolver.VerifiedEmail(r.Context(), bearerToken(r))
	if !valid {
		writeError(w, http.StatusUnauthorized, "sign in again to book")
		return nil, false
	}
	return &facade4bookius.VerifiedContact{UID: uid, Email: email, Verified: confirmed}, true
}

// readBody decodes a size-limited JSON body, answering a malformed one itself.
func readBody(w http.ResponseWriter, r *http.Request, limit int64, body any, invalid string) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(body); err != nil {
		writeError(w, http.StatusBadRequest, invalid)
		return false
	}
	return true
}

func bearerToken(r *http.Request) string {
	return strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

package api4bookius

import (
	"encoding/json"
	"errors"
	"github.com/sneat-co/bookius/backend/facade4bookius"
	"github.com/strongo/validation"
	"net/http"
	"strings"
)

const (
	OwnerPageGetPath        = "/v0/bookius/owner_page_get"
	PublicPageGetPath       = "/v0/bookius/public_page_get"
	PublicPagePublishPath   = "/v0/bookius/public_page_publish"
	PublicBookingCreatePath = "/v0/bookius/public_booking_create"
	OwnerBookingsListPath   = "/v0/bookius/owner_bookings_list"
)

func (h Handler) publicPage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		facade4bookius.PublishPublicPageRequest
		RequestID     string   `json:"requestID"`
		RequestedSlot slotBody `json:"requestedSlot"`
		VisitorName   string   `json:"visitorName"`
		VisitorEmail  string   `json:"visitorEmail"`
		Subject       string   `json:"subject"`
		Message       string   `json:"message"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&body); err != nil {
		writeError(w, 400, "invalid booking page request")
		return
	}
	body.Handle = strings.ToLower(strings.TrimSpace(body.Handle))
	owner := ""
	if r.URL.Path == PublicPagePublishPath || r.URL.Path == OwnerBookingsListPath || r.URL.Path == OwnerPageGetPath {
		var ok bool
		owner, ok = h.userID(r)
		if !ok || owner == "" {
			writeError(w, 401, "sign in to manage your booking page")
			return
		}
	}
	if r.URL.Path == PublicPagePublishPath {
		if err := facade4bookius.ValidateBookingSpaceID(body.SpaceID); err != nil {
			writeError(w, 400, "invalid space")
			return
		}
		if h.membership == nil {
			writeError(w, 403, "space membership required")
			return
		}
		member, err := h.membership.IsMember(r.Context(), owner, body.SpaceID)
		if err != nil {
			writeError(w, 500, "unable to verify membership")
			return
		}
		if !member {
			writeError(w, 403, "space membership required")
			return
		}
	}
	f, err := h.getFacade(r.Context())
	if err != nil {
		writeError(w, 500, "booking service unavailable")
		return
	}
	switch r.URL.Path {
	case OwnerPageGetPath:
		typ, e := f.OwnerPublicPageType(r.Context(), owner, body.Handle)
		if e != nil || h.membership == nil {
			writeError(w, 403, "booking page owner required")
			return
		}
		member, e := h.membership.IsMember(r.Context(), owner, typ.SpaceID)
		if e != nil || !member {
			writeError(w, 403, "space membership required")
			return
		}
		var page facade4bookius.PublicPage
		page, err = f.OwnerPublicPageConfig(r.Context(), owner, body.Handle)
		if err == nil {
			writeJSON(w, 200, page)
			return
		}

	case PublicPagePublishPath:
		err = f.PublishPublicPage(r.Context(), owner, body.PublishPublicPageRequest)
		if err == nil {
			writeJSON(w, 200, map[string]string{"handle": body.Handle})
			return
		}
	case PublicPageGetPath:
		var page facade4bookius.PublicPage
		page, err = f.GetPublicPage(r.Context(), body.Handle, body.DurationMinutes)
		if err == nil {
			writeJSON(w, 200, page)
			return
		}
	case OwnerBookingsListPath:
		var bookings []facade4bookius.Booking
		bookings, err = f.OwnerBookings(r.Context(), owner, body.Handle)
		if err == nil {
			if bookings == nil {
				bookings = []facade4bookius.Booking{}
			}
			views := make([]map[string]any, 0, len(bookings))
			for _, b := range bookings {
				views = append(views, map[string]any{"ID": b.ID, "state": b.State, "confirmationEmail": f.ConfirmationEmailStatus(b), "emailRetryNeedsAcknowledgement": f.ConfirmationRetryNeedsAcknowledgement(b), "visitorName": b.VisitorName, "visitorEmail": b.VisitorEmail, "subject": b.Subject, "message": b.Message, "requestedSlot": b.RequestedSlot})
			}
			writeJSON(w, 200, views)
			return
		}
	case PublicBookingCreatePath:
		slot, parseErr := parseSlot(body.RequestedSlot)
		if parseErr != nil {
			writeError(w, 400, "invalid slot")
			return
		}
		var verified *facade4bookius.VerifiedContact
		if resolver, ok := h.identity.(VerifiedEmailIdentity); ok && bearerToken(r) != "" {
			uid, email, confirmed, valid := resolver.VerifiedEmail(r.Context(), bearerToken(r))
			if !valid {
				writeError(w, 401, "sign in again to book")
				return
			}
			verified = &facade4bookius.VerifiedContact{UID: uid, Email: email, Verified: confirmed}
		}
		booking, createErr := f.CreatePublicBooking(r.Context(), body.Handle, facade4bookius.CreateBookingRequest{VerifiedContact: verified, RequestID: body.RequestID, RequestedSlot: slot, VisitorName: body.VisitorName, VisitorEmail: body.VisitorEmail, Subject: body.Subject, Message: body.Message})
		err = createErr
		if err == nil {
			if confirmation, readErr := f.GetPublicConfirmation(r.Context(), body.Handle, booking.ID); readErr == nil {
				writeJSON(w, 201, confirmation)
				return
			}
			writeJSON(w, 201, map[string]any{"id": booking.ID, "state": booking.State, "requestedSlot": booking.RequestedSlot, "calendarInvitations": booking.CalendarEventID != "" && booking.State == "confirmed"})
			return
		}
	}
	switch {
	case errors.Is(err, facade4bookius.ErrPublicPageNotFound):
		writeError(w, 404, "booking page not found")
	case errors.Is(err, facade4bookius.ErrHandleTaken):
		writeError(w, 403, "this handle belongs to another owner")
	case validation.IsValidationError(err):
		writeError(w, 400, "check the page details and select a published future slot")
	default:
		writeBookingError(w, err)
	}
}

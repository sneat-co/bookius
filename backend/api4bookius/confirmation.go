// Copyright (c) Sneat Co.
package api4bookius

import (
	"encoding/json"
	"net/http"
)

const BookingFinalisePath = "/v0/bookius/booking_finalise"
const UpcomingBookingsPath = "/v0/bookius/upcoming_bookings"
const PublicConfirmationGetPath = "/v0/bookius/public_confirmation_get"
const OwnerConfirmationSendPath = "/v0/bookius/owner_confirmation_send"

func (h Handler) confirmation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	var body struct {
		Handle             string `json:"handle"`
		Reference          string `json:"reference"`
		AllowDuplicateRisk bool   `json:"allowDuplicateRisk"`
	}
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); e != nil {
		writeError(w, 400, "invalid confirmation request")
		return
	}
	f, e := h.getFacade(r.Context())
	if e != nil {
		writeError(w, 503, "booking service unavailable")
		return
	}
	if r.URL.Path == BookingFinalisePath || r.URL.Path == UpcomingBookingsPath {
		resolver, ok := h.identity.(VerifiedEmailIdentity)
		if !ok {
			writeError(w, 401, "verified sign-in required")
			return
		}
		uid, email, verified, valid := resolver.VerifiedEmail(r.Context(), bearerToken(r))
		if !valid || !verified {
			writeError(w, 401, "verified sign-in required")
			return
		}
		if r.URL.Path == UpcomingBookingsPath {
			list, readErr := f.UpcomingBookings(r.Context(), uid)
			if readErr != nil {
				writeError(w, 503, "upcoming bookings unavailable")
				return
			}
			writeJSON(w, 200, list)
			return
		}
		result, finaliseErr := f.FinaliseEmailBooking(r.Context(), uid, email, body.Handle, body.Reference, verified)
		if finaliseErr != nil {
			writeError(w, 409, "booking could not be finalised; the time may be unavailable or belong to another contact")
			return
		}
		writeJSON(w, 200, result)
		return
	}
	if r.URL.Path == PublicConfirmationGetPath {
		confirmation, e := f.GetPublicConfirmation(r.Context(), body.Handle, body.Reference)
		if e != nil {
			writeError(w, 404, "confirmation not found")
			return
		}
		writeJSON(w, 200, confirmation)
		return
	}
	owner, ok := h.userID(r)
	if !ok || owner == "" {
		writeError(w, 401, "sign in to send confirmation")
		return
	}
	t, e := f.OwnerPublicPageType(r.Context(), owner, body.Handle)
	if e != nil || h.membership == nil {
		writeError(w, 403, "booking page owner required")
		return
	}
	member, e := h.membership.IsMember(r.Context(), owner, t.SpaceID)
	if e != nil || !member {
		writeError(w, 403, "space membership required")
		return
	}
	confirmation, e := f.SendOwnerConfirmation(r.Context(), owner, body.Handle, body.Reference, body.AllowDuplicateRisk)
	if e != nil {
		writeError(w, 400, "unable to send confirmation; only confirmed bookings can receive email")
		return
	}
	writeJSON(w, 200, confirmation)
}
func (h Handler) googleCalendarComplete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	owner, ok := h.userID(r)
	if !ok || owner == "" {
		writeError(w, 401, "sign in to complete Google connection")
		return
	}
	var body struct {
		State   string `json:"state"`
		Code    string `json:"code"`
		Binding string `json:"binding"`
	}
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); e != nil {
		writeError(w, 400, "invalid connection request")
		return
	}
	f, e := h.getFacade(r.Context())
	if e != nil {
		writeError(w, 503, "calendar service unavailable")
		return
	}
	info, e := f.GoogleOAuthContext(r.Context(), owner, body.State, body.Binding)
	if e != nil || h.membership == nil {
		writeError(w, 400, "connection expired or belongs to another browser or account")
		return
	}
	member, e := h.membership.IsMember(r.Context(), owner, info.SpaceID)
	if e != nil || !member {
		writeError(w, 403, "original space membership required")
		return
	}
	info, e = f.CompleteGoogleCalendar(r.Context(), owner, body.State, body.Binding, body.Code)
	if e != nil {
		writeError(w, 400, "connection could not be completed; return to settings to reconnect")
		return
	}
	writeJSON(w, 200, info)
}

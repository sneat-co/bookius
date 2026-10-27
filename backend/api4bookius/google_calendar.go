// Copyright (c) Sneat Co.
package api4bookius

import (
	"encoding/json"
	"errors"
	"github.com/sneat-co/bookius/backend/facade4bookius"
	"github.com/sneat-co/bookius/backend/googlecalendar"
	"net/http"
)

const (
	GoogleCalendarRetryPath      = "/v0/bookius/google_calendar_retry"
	GoogleCalendarCallbackPath   = "/v0/bookius/google_calendar_callback"
	GoogleCalendarStartPath      = "/v0/bookius/google_calendar_start"
	GoogleCalendarFinishPath     = "/v0/bookius/google_calendar_finish"
	GoogleCalendarStatusPath     = "/v0/bookius/google_calendar_status"
	GoogleCalendarSelectPath     = "/v0/bookius/google_calendar_select"
	GoogleCalendarDisconnectPath = "/v0/bookius/google_calendar_disconnect"
)

func (h Handler) googleCalendarCallback(w http.ResponseWriter, r *http.Request) {
	state, code := r.URL.Query().Get("state"), r.URL.Query().Get("code")
	r.URL.RawQuery = ""
	r.RequestURI = r.URL.Path
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	f, e := h.getFacade(r.Context())
	if e != nil {
		writeError(w, 503, "calendar service unavailable")
		return
	}
	target, e := f.GoogleCalendarCallback(r.Context(), state, code)
	if e != nil {
		writeError(w, 400, "Google connection could not be completed. Return to booking settings and connect again.")
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}
func (h Handler) googleCalendar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	owner, ok := h.userID(r)
	if !ok || owner == "" {
		writeError(w, 401, "sign in to manage Google Calendar")
		return
	}
	var body struct {
		Handle            string   `json:"handle"`
		State             string   `json:"state"`
		Binding           string   `json:"binding"`
		SpaceType         string   `json:"spaceType"`
		WriteCalendar     string   `json:"writeCalendar"`
		ConflictCalendars []string `json:"conflictCalendars"`
	}
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); e != nil {
		writeError(w, 400, "invalid calendar settings")
		return
	}
	f, e := h.getFacade(r.Context())
	if e != nil {
		writeError(w, 503, "calendar service unavailable")
		return
	}
	typ, e := f.OwnerPublicPageType(r.Context(), owner, body.Handle)
	if e != nil {
		writeError(w, 403, "booking page owner required")
		return
	}
	if h.membership == nil {
		writeError(w, 403, "space membership required")
		return
	}
	member, e := h.membership.IsMember(r.Context(), owner, typ.SpaceID)
	if e != nil || !member {
		writeError(w, 403, "space membership required")
		return
	}
	switch r.URL.Path {
	case GoogleCalendarStartPath:
		var target string
		target, e = f.StartGoogleCalendar(r.Context(), owner, body.Handle, body.Binding, body.SpaceType)
		if e == nil {
			writeJSON(w, 200, map[string]string{"url": target})
			return
		}
	case GoogleCalendarFinishPath:
		e = f.FinishGoogleCalendar(r.Context(), owner, body.Handle, typ.SpaceID, body.State, body.Binding)
	case GoogleCalendarStatusPath:
		var status facade4bookius.CalendarStatus
		status, e = f.GoogleCalendarStatus(r.Context(), owner, body.Handle)
		if e == nil {
			writeJSON(w, 200, status)
			return
		}
	case GoogleCalendarSelectPath:
		e = f.SelectGoogleCalendars(r.Context(), owner, body.Handle, body.WriteCalendar, body.ConflictCalendars)
	case GoogleCalendarRetryPath:
		e = f.RetryOwnerCalendarBookings(r.Context(), owner, body.Handle)
	case GoogleCalendarDisconnectPath:
		e = f.DisconnectGoogleCalendar(r.Context(), owner, body.Handle)
	}
	if e == nil {
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	switch {
	case errors.Is(e, facade4bookius.ErrCalendarPending):
		writeError(w, 409, "Retry pending calendar bookings before changing calendars or disconnecting.")
	case errors.Is(e, googlecalendar.ErrUnavailable):
		writeError(w, 503, "Google Calendar unavailable. Check configuration or reconnect.")
	default:
		writeError(w, 400, "Unable to update Google Calendar. Reconnect from booking settings.")
	}
}

package api4bookius

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestPublicBookingHTTPFlow(t *testing.T) {
	h := newTestHandler(t, stubIdentity{userID: "owner", ok: true})
	body := map[string]any{"spaceID": "space-1", "handle": " Alex ", "displayName": "Alex", "durationMinutes": 30, "timezone": "Europe/Dublin", "slots": []map[string]string{{"start": "2026-10-27T10:00:00Z", "end": "2026-10-27T10:30:00Z"}}}
	publish := post(t, h, PublicPagePublishPath, body, "token")
	if publish.Code != 200 || !strings.Contains(publish.Body.String(), `"handle":"alex"`) {
		t.Fatalf("publish: %d %s", publish.Code, publish.Body.String())
	}
	anonymous := h.(Handler)
	anonymous.identity = nil
	page := post(t, anonymous, PublicPageGetPath, map[string]string{"handle": "alex"}, "")
	if page.Code != 200 || strings.Contains(page.Body.String(), "owner") || strings.Contains(page.Body.String(), "space-1") {
		t.Fatalf("public read: %d %s", page.Code, page.Body.String())
	}
	request := map[string]any{"handle": "alex", "requestedSlot": map[string]string{"start": "2026-10-27T10:00:00Z", "end": "2026-10-27T10:30:00Z", "timezone": "Pacific/Auckland"}, "visitorName": "Visitor", "visitorEmail": "visitor@example.com", "subject": "Topic"}
	made := post(t, anonymous, PublicBookingCreatePath, request, "")
	if made.Code != http.StatusCreated || !strings.Contains(made.Body.String(), "Europe/Dublin") {
		t.Fatalf("create: %d %s", made.Code, made.Body.String())
	}
	duplicate := post(t, anonymous, PublicBookingCreatePath, request, "")
	if duplicate.Code != 409 {
		t.Fatalf("double booking=%d", duplicate.Code)
	}
	for _, path := range []string{PublicPagePublishPath, OwnerBookingsListPath} {
		r := post(t, anonymous, path, body, "")
		if r.Code != 401 {
			t.Fatalf("anonymous %s=%d", path, r.Code)
		}
	}
	other := h.(Handler)
	other.identity = stubIdentity{userID: "other", ok: true}
	r := post(t, other, OwnerBookingsListPath, map[string]string{"handle": "alex"}, "token")
	if r.Code != 403 {
		t.Fatalf("private bookings=%d", r.Code)
	}
}
func TestPublicPagePublishRequiresSpaceMembership(t *testing.T) {
	h := newTestHandlerWith(t, stubIdentity{userID: "owner", ok: true}, stubMembership{})
	r := post(t, h, PublicPagePublishPath, map[string]any{"spaceID": "space-1", "handle": "alex"}, "token")
	if r.Code != 403 {
		t.Fatalf("got %d", r.Code)
	}
}

func TestPublicPageDurationHTTPContract(t *testing.T) {
	h := newTestHandler(t, stubIdentity{userID: "owner", ok: true})
	publish := post(t, h, PublicPagePublishPath, map[string]any{"spaceID": "space-1", "handle": "alex", "displayName": "Alex", "durationMinutes": 20, "timezone": "Europe/Dublin", "slots": []map[string]string{{"start": "2026-10-27T13:00:00Z", "end": "2026-10-27T13:20:00Z"}, {"start": "2026-10-27T13:20:00Z", "end": "2026-10-27T13:40:00Z"}, {"start": "2026-10-27T13:40:00Z", "end": "2026-10-27T14:00:00Z"}}}, "token")
	if publish.Code != 200 {
		t.Fatalf("publish: %d %s", publish.Code, publish.Body.String())
	}
	for _, duration := range []int{10, 15, 20, 30, 60} {
		response := post(t, h, PublicPageGetPath, map[string]any{"handle": "alex", "durationMinutes": duration}, "")
		var page struct {
			DurationMinutes int                 `json:"durationMinutes"`
			Slots           []map[string]string `json:"slots"`
			DurationOptions []int               `json:"durationOptions"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if response.Code != 200 || page.DurationMinutes != duration || len(page.Slots) != 60/duration || len(page.DurationOptions) != 5 {
			t.Fatalf("duration%d: %d %+v", duration, response.Code, page)
		}
	}
	bad := post(t, h, PublicPageGetPath, map[string]any{"handle": "alex", "durationMinutes": 25}, "")
	if bad.Code != 400 {
		t.Fatalf("unsupported duration=%d", bad.Code)
	}
	request := createBookingRequestBody{SpaceID: "space-1", BookingTypeID: "personal-alex", RequestedSlot: slotBody{Start: "2026-10-27T13:05:00Z", End: "2026-10-27T13:15:00Z"}, VisitorName: "Guest", VisitorEmail: "guest@example.com"}
	bad = post(t, h, BookingsCreatePath, request, "")
	if bad.Code != 400 {
		t.Fatalf("generic bypass=%d %s", bad.Code, bad.Body.String())
	}
	request.RequestedSlot = slotBody{Start: "2026-10-27T13:00:00Z", End: "2026-10-27T13:10:00Z"}
	made := post(t, h, BookingsCreatePath, request, "")
	if made.Code != 201 {
		t.Fatalf("generic10m=%d %s", made.Code, made.Body.String())
	}
	request.RequestedSlot.End = "2026-10-27T14:00:00Z"
	clash := post(t, h, BookingsCreatePath, request, "")
	if clash.Code != 409 {
		t.Fatalf("cross-duration conflict=%d %s", clash.Code, clash.Body.String())
	}
}

func TestCalendarSettingsHTTPRequireOwnerAndMembership(t *testing.T) {
	h := newTestHandler(t, stubIdentity{userID: "owner", ok: true})
	published := post(t, h, PublicPagePublishPath, map[string]any{"spaceID": "space-1", "handle": "alex", "displayName": "Alex", "durationMinutes": 30, "timezone": "Europe/Dublin", "slots": []map[string]string{{"start": "2026-10-27T10:00:00Z", "end": "2026-10-27T10:30:00Z"}}}, "token")
	if published.Code != 200 {
		t.Fatal(published.Body.String())
	}
	status := post(t, h, GoogleCalendarStatusPath, map[string]string{"handle": "alex"}, "token")
	if status.Code != 200 || !strings.Contains(status.Body.String(), `"configured":false`) {
		t.Fatalf("unconfigured status: %d %s", status.Code, status.Body.String())
	}
	ownerPage := post(t, h, OwnerPageGetPath, map[string]string{"handle": "alex"}, "token")
	if ownerPage.Code != 200 || !strings.Contains(ownerPage.Body.String(), "10:00:00Z") {
		t.Fatalf("owner config %d %s", ownerPage.Code, ownerPage.Body.String())
	}
	for _, path := range []string{GoogleCalendarStartPath, GoogleCalendarFinishPath, GoogleCalendarStatusPath, GoogleCalendarSelectPath, GoogleCalendarDisconnectPath, GoogleCalendarRetryPath, OwnerPageGetPath} {
		anonymous := h.(Handler)
		anonymous.identity = nil
		if got := post(t, anonymous, path, map[string]string{"handle": "alex"}, ""); got.Code != 401 {
			t.Fatalf("anonymous %s=%d", path, got.Code)
		}
		outsider := h.(Handler)
		outsider.identity = stubIdentity{userID: "other", ok: true}
		if got := post(t, outsider, path, map[string]string{"handle": "alex"}, "token"); got.Code != 403 {
			t.Fatalf("outsider %s=%d", path, got.Code)
		}
		nonmember := h.(Handler)
		nonmember.membership = stubMembership{}
		if got := post(t, nonmember, path, map[string]string{"handle": "alex"}, "token"); got.Code != 403 {
			t.Fatalf("membership %s=%d", path, got.Code)
		}
	}
}

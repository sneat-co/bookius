package api4bookius

import (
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

// Copyright (c) Sneat Co.
package googlecalendar

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

var (
	ctx  = context.Background()
	from = time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)
)

// answering returns a client whose every request gets the given answer, and the
// last request it made with its body.
func answering(status int, body string) (*Client, *http.Request, *string) {
	last, sent := new(http.Request), new(string)
	return &Client{ClientID: "id", ClientSecret: "secret", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		*last = *r
		if r.Body != nil {
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			*sent = string(raw)
		}
		res := clientResponse(body)
		res.StatusCode = status
		return res, nil
	})}}, last, sent
}

func TestConfigured(t *testing.T) {
	for want, clients := range map[bool][]*Client{
		true:  {{ClientID: "id", ClientSecret: "secret"}},
		false: {nil, {}, {ClientID: "id"}, {ClientSecret: "secret"}},
	} {
		for _, c := range clients {
			if c.Configured() != want {
				t.Errorf("%+v: configured = %v", c, !want)
			}
		}
	}
}

func TestOperationsReturnWhatGoogleAnswers(t *testing.T) {
	const token = `{"access_token":"access","refresh_token":"refresh","token_type":"Bearer","expires_in":3600,"scope":"openid"}`
	granted := strings.Replace(token, "openid", strings.Join(Scopes, " "), 1)
	event := Event{ID: "event-1", Summary: "Talk", Start: EventTime{DateTime: from}}
	rawEvent, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		body     string
		run      func(*Client) (any, error)
		want     any
		endpoint string
		sent     string
	}{
		"exchange": {granted, func(c *Client) (any, error) { return c.Exchange(ctx, "code", "verifier") },
			Token{AccessToken: "access", RefreshToken: "refresh", TokenType: "Bearer", ExpiresIn: 3600, Scope: strings.Join(Scopes, " ")},
			"POST oauth2.googleapis.com/token", "grant_type=authorization_code"},
		"refresh": {token, func(c *Client) (any, error) { return c.Refresh(ctx, "refresh") },
			Token{AccessToken: "access", RefreshToken: "refresh", TokenType: "Bearer", ExpiresIn: 3600, Scope: "openid"},
			"POST oauth2.googleapis.com/token", "client_id=id&client_secret=secret&grant_type=refresh_token&refresh_token=refresh"},
		"account": {`{"sub":"subject","email":"owner@example.com","email_verified":true}`, func(c *Client) (any, error) { return c.Account(ctx, "access") },
			Account{Subject: "subject", Email: "owner@example.com", EmailVerified: true},
			"GET openidconnect.googleapis.com/v1/userinfo", ""},
		"busy": {`{"calendars":{"a":{"busy":[{"start":"2027-01-10T09:00:00Z","end":"2027-01-10T10:00:00Z"}]},"b":{"busy":[{"start":"2027-01-10T11:00:00Z","end":"2027-01-10T12:00:00Z"}]}}}`,
			func(c *Client) (any, error) {
				return c.Busy(ctx, "access", []string{"b", "a"}, from, from.Add(time.Hour))
			},
			[]Interval{{from.Add(2 * time.Hour), from.Add(3 * time.Hour)}, {from, from.Add(time.Hour)}},
			"POST www.googleapis.com/calendar/v3/freeBusy", `{"calendarExpansionMax":50,"items":[{"id":"b"},{"id":"a"}],"timeMax":"2027-01-10T10:00:00Z","timeMin":"2027-01-10T09:00:00Z"}`},
		"insert": {string(rawEvent), func(c *Client) (any, error) { return c.Insert(ctx, "access", "me/x", event) },
			event, "POST www.googleapis.com/calendar/v3/calendars/me%2Fx/events", `"id":"event-1"`},
		"get": {string(rawEvent), func(c *Client) (any, error) { return c.Get(ctx, "access", "me/x", "event/1") },
			event, "GET www.googleapis.com/calendar/v3/calendars/me%2Fx/events/event%2F1", ""},
		"revoke": {"not JSON", func(c *Client) (any, error) { return nil, c.Revoke(ctx, "refresh") },
			nil, "POST oauth2.googleapis.com/revoke", "token=refresh"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, request, sent := answering(200, tt.body)
			got, err := tt.run(c)
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, %v; want %+v", got, err, tt.want)
			}
			if endpoint := request.Method + " " + request.URL.Host + request.URL.EscapedPath(); endpoint != tt.endpoint {
				t.Fatalf("requested %q, want %q", endpoint, tt.endpoint)
			}
			if !strings.Contains(*sent, tt.sent) || (tt.sent == "") != (*sent == "") {
				t.Fatalf("sent %q, want %q", *sent, tt.sent)
			}
			wantAuth := "Bearer access"
			if request.URL.Host == "oauth2.googleapis.com" {
				wantAuth = ""
			}
			if auth := request.Header.Get("Authorization"); auth != wantAuth {
				t.Fatalf("authorization = %q, want %q", auth, wantAuth)
			}
		})
	}
}

func TestStatusesAreClassified(t *testing.T) {
	get := func(c *Client) error { _, err := c.Get(ctx, "access", "me", "event"); return err }
	revoke := func(c *Client) error { return c.Revoke(ctx, "refresh") }
	busy := func(c *Client) error {
		_, err := c.Busy(ctx, "access", []string{"me"}, from, from.Add(time.Hour))
		return err
	}
	refresh := func(c *Client) error { _, err := c.Refresh(ctx, "refresh"); return err }
	calendars := func(c *Client) error { _, err := c.Calendars(ctx, "access"); return err }
	for name, tt := range map[string]struct {
		run    func(*Client) error
		status int
		body   string
		want   error
	}{
		"refused":                   {get, 400, "{}", ErrRejected},
		"missing":                   {get, 404, "{}", ErrNotFound},
		"conflict":                  {get, 409, "{}", ErrConflict},
		"unauthorized":              {get, 401, "{}", ErrUnavailable},
		"redirect":                  {get, 304, "{}", ErrUnavailable},
		"malformed":                 {get, 200, "<html>secret", ErrUnavailable},
		"token already revoked":     {revoke, 400, "{}", nil},
		"revocation failed":         {revoke, 503, "{}", ErrUnavailable},
		"busy failed":               {busy, 503, "{}", ErrUnavailable},
		"refresh token refused":     {refresh, 400, "{}", ErrRejected},
		"incomplete token":          {refresh, 200, `{"access_token":"a","token_type":"Bearer"}`, ErrUnavailable},
		"calendars failed":          {calendars, 500, "{}", ErrUnavailable},
		"calendars that never end":  {calendars, 200, `{"nextPageToken":"same"}`, ErrUnavailable},
		"exchange refused":          {func(c *Client) error { _, err := c.Exchange(ctx, "code", "verifier"); return err }, 400, "{}", ErrRejected},
		"account without a subject": {func(c *Client) error { _, err := c.Account(ctx, "access"); return err }, 200, `{"email":"a@b.co","email_verified":true}`, ErrUnavailable},
	} {
		c, _, _ := answering(tt.status, tt.body)
		if err := tt.run(c); !errors.Is(err, tt.want) || err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: error = %v, want %v", name, err, tt.want)
		}
	}
}

func TestBusyRefusesUnboundedQueries(t *testing.T) {
	c := &Client{HTTP: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		t.Error("request sent")
		return clientResponse(`{}`), nil
	})}}
	for name, q := range map[string]struct {
		ids []string
		to  time.Time
	}{
		"no calendars":       {nil, from.Add(time.Hour)},
		"too many calendars": {make([]string, 51), from.Add(time.Hour)},
		"empty range":        {[]string{"a"}, from},
		"more than a year":   {[]string{"a"}, from.Add(366*24*time.Hour + 1)},
	} {
		if _, err := c.Busy(ctx, "access", q.ids, from, q.to); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

type brokenClose struct{ io.Reader }

func (brokenClose) Close() error { return errors.New("secret-access reset") }

func TestTransportFailuresAreSanitized(t *testing.T) {
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for name, run := range map[string]func() error{
		"connection failed": func() error {
			return (&Client{HTTP: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
				return nil, errors.New("secret-refresh")
			})}}).Revoke(ctx, "refresh")
		},
		"closing failed": func() error {
			return (&Client{HTTP: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: brokenClose{strings.NewReader("{}")}}, nil
			})}}).Revoke(ctx, "refresh")
		},
		// The default client is only reached with a cancelled context: no network.
		"default client": func() error { return new(Client).Revoke(cancelled, "refresh") },
		"malformed URL":  func() error { return new(Client).request(ctx, "GET", "://secret", "", nil, "", nil) },
	} {
		if err := run(); err != ErrUnavailable {
			t.Errorf("%s: error = %v, want %v", name, err, ErrUnavailable)
		}
	}
}

// A redirect is not followed: it would carry the bearer token elsewhere.
func TestDefaultClientDoesNotFollowRedirects(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer server.Close()
	if err := new(Client).request(ctx, "GET", server.URL+"/start", "access", nil, "", nil); err != ErrUnavailable {
		t.Fatalf("error = %v", err)
	}
	if !reflect.DeepEqual(paths, []string{"/start"}) {
		t.Fatalf("requested %v", paths)
	}
}

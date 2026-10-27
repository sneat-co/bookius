// Copyright (c) Sneat Co.
package googlecalendar

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func clientResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}
func TestFreeBusyRejectsPartialCalendarErrors(t *testing.T) {
	for _, body := range []string{`{"calendars":{}}`, `{"calendars":{"one":{"busy":[],"errors":[{"reason":"forbidden"}]}}}`, `{"calendars":{"one":{"busy":[{"start":"2027-01-01T10:00:00Z","end":"2027-01-01T09:00:00Z"}]}}}`} {
		c := &Client{HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "Bearer access" {
				t.Fatal("missing auth")
			}
			return clientResponse(body), nil
		})}}
		if _, e := c.Busy(context.Background(), "access", []string{"one"}, time.Now(), time.Now().Add(time.Hour)); e == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}
func TestAuthorizationPKCEAndScopes(t *testing.T) {
	c := &Client{ClientID: "client"}
	u, _ := url.Parse(c.AuthorizationURL("state", "verifier"))
	q := u.Query()
	if q.Get("redirect_uri") != RedirectURI || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "verifier" || q.Get("access_type") != "offline" {
		t.Fatalf("OAuth request %+v", q)
	}
	if !HasScopes(strings.Join(Scopes, " ")) || HasScopes("openid email") {
		t.Fatal("scope validation")
	}
}
func TestExchangeRequiresScopesAndSendsVerifier(t *testing.T) {
	c := &Client{ClientID: "id", ClientSecret: "secret", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if e := r.ParseForm(); e != nil {
			t.Fatal(e)
		}
		if r.PostForm.Get("code_verifier") != "verifier" || r.PostForm.Get("redirect_uri") != RedirectURI {
			t.Fatal("PKCE or redirect missing")
		}
		return clientResponse(`{"access_token":"secret-access","refresh_token":"secret-refresh","token_type":"Bearer","expires_in":3600,"scope":"openid email"}`), nil
	})}}
	if _, e := c.Exchange(context.Background(), "private-code", "verifier"); e == nil {
		t.Fatal("missing permissions accepted")
	}
}
func TestCalendarPaginationAndBound(t *testing.T) {
	calls := 0
	c := &Client{HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return clientResponse(`{"items":[{"id":"one"}],"nextPageToken":"next"}`), nil
		}
		if r.URL.Query().Get("pageToken") != "next" {
			t.Fatal("lost pagination")
		}
		return clientResponse(`{"items":[{"id":"two"}]}`), nil
	})}}
	list, e := c.Calendars(context.Background(), "access")
	if e != nil || len(list) != 2 {
		t.Fatalf("%v %v", list, e)
	}
	c.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
		items := make([]Calendar, 51)
		b, _ := json.Marshal(map[string]any{"items": items})
		return clientResponse(string(b)), nil
	})
	if _, e = c.Calendars(context.Background(), "access"); e == nil {
		t.Fatal("unbounded calendars")
	}
}
func TestInsertRequestsBothInvitationsAndSanitizesErrors(t *testing.T) {
	c := &Client{HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("sendUpdates") != "all" {
			t.Fatal("missing invitations")
		}
		return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader(`{"error":"secret-refresh private-code"}`))}, nil
	})}}
	_, e := c.Insert(context.Background(), "private-access", "calendar", Event{})
	if e == nil || strings.Contains(e.Error(), "private") || strings.Contains(e.Error(), "secret") {
		t.Fatalf("leaked provider response: %v", e)
	}
}
func TestUnverifiedGoogleAccountRejected(t *testing.T) {
	c := &Client{HTTP: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		return clientResponse(`{"sub":"subject","email":"owner@example.com","email_verified":false}`), nil
	})}}
	if _, e := c.Account(context.Background(), "access"); e == nil {
		t.Fatal("unverified host identity")
	}
}

func TestInsertClassifiesDefinitiveRejectionsSeparatelyFromUncertainty(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 410, 422, 409, 429, 500, 503} {
		c := &Client{HTTP: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		})}}
		_, e := c.Insert(context.Background(), "access", "calendar", Event{})
		definitive := status == 400 || status == 401 || status == 403 || status == 404 || status == 410 || status == 422
		if definitive && e != ErrRejected {
			t.Fatalf("status%d not definitive: %v", status, e)
		}
		if !definitive && e == ErrRejected {
			t.Fatalf("status%d uncertainty released", status)
		}
	}
}

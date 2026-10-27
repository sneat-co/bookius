// Copyright (c) Sneat Co.
// Package googlecalendar owns Google's OAuth and Calendar REST protocol.
package googlecalendar

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var ErrRejected = errors.New("google calendar rejected this event request")
var ErrUnavailable = errors.New("google calendar is unavailable; reconnect or retry")
var ErrNotFound = errors.New("calendar event not found")
var ErrConflict = errors.New("calendar event identifier already exists")

const RedirectURI = "https://api.sneat.cloud/v0/bookius/google_calendar_callback"

var Scopes = []string{"openid", "email", "https://www.googleapis.com/auth/calendar.events.freebusy", "https://www.googleapis.com/auth/calendar.events.owned", "https://www.googleapis.com/auth/calendar.calendarlist.readonly"}

type Token struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
}
type Account struct {
	Subject       string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
}
type Calendar struct {
	ID         string `json:"id"`
	Summary    string `json:"summary"`
	AccessRole string `json:"accessRole"`
	Primary    bool   `json:"primary"`
}
type Interval struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}
type EventTime struct {
	DateTime time.Time `json:"dateTime"`
	TimeZone string    `json:"timeZone,omitempty"`
}
type Attendee struct {
	Email string `json:"email"`
}
type Event struct {
	ID                 string     `json:"id"`
	Status             string     `json:"status,omitempty"`
	Summary            string     `json:"summary"`
	Description        string     `json:"description"`
	Start              EventTime  `json:"start"`
	End                EventTime  `json:"end"`
	Attendees          []Attendee `json:"attendees"`
	ExtendedProperties struct {
		Private map[string]string `json:"private"`
	} `json:"extendedProperties"`
}

type Provider interface {
	AuthorizationURL(state, verifier string) string
	Exchange(context.Context, string, string) (Token, error)
	Refresh(context.Context, string) (Token, error)
	Account(context.Context, string) (Account, error)
	Calendars(context.Context, string) ([]Calendar, error)
	Busy(context.Context, string, []string, time.Time, time.Time) ([]Interval, error)
	Insert(context.Context, string, string, Event) (Event, error)
	Get(context.Context, string, string, string) (Event, error)
	Revoke(context.Context, string) error
}
type Client struct {
	ClientID     string
	ClientSecret string
	HTTP         *http.Client
}

func (c *Client) Configured() bool { return c != nil && c.ClientID != "" && c.ClientSecret != "" }
func (c *Client) AuthorizationURL(state, verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{"client_id": {c.ClientID}, "redirect_uri": {RedirectURI}, "response_type": {"code"}, "scope": {strings.Join(Scopes, " ")}, "state": {state}, "access_type": {"offline"}, "prompt": {"consent"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
	return "https://accounts.google.com/o/oauth2/v2/auth?" + q.Encode()
}
func HasScopes(scope string) bool {
	have := map[string]bool{}
	for _, s := range strings.Fields(scope) {
		have[s] = true
	}
	for _, s := range Scopes[2:] {
		if !have[s] {
			return false
		}
	}
	return true
}
func (c *Client) token(ctx context.Context, q url.Values) (Token, error) {
	q.Set("client_id", c.ClientID)
	q.Set("client_secret", c.ClientSecret)
	var t Token
	err := c.request(ctx, "POST", "https://oauth2.googleapis.com/token", "", strings.NewReader(q.Encode()), "application/x-www-form-urlencoded", &t)
	if err == nil && (t.AccessToken == "" || t.TokenType != "Bearer" || t.ExpiresIn <= 0) {
		err = ErrUnavailable
	}
	return t, err
}
func (c *Client) Exchange(ctx context.Context, code, verifier string) (Token, error) {
	t, e := c.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {RedirectURI}})
	if e == nil && !HasScopes(t.Scope) {
		e = ErrUnavailable
	}
	return t, e
}
func (c *Client) Refresh(ctx context.Context, refresh string) (Token, error) {
	return c.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
}
func (c *Client) Account(ctx context.Context, access string) (Account, error) {
	var a Account
	e := c.request(ctx, "GET", "https://openidconnect.googleapis.com/v1/userinfo", access, nil, "", &a)
	if e == nil && (a.Subject == "" || a.Email == "" || !a.EmailVerified) {
		e = ErrUnavailable
	}
	return a, e
}
func (c *Client) Calendars(ctx context.Context, access string) ([]Calendar, error) {
	var result []Calendar
	page := ""
	seen := map[string]bool{}
	for {
		var data struct {
			Items         []Calendar `json:"items"`
			NextPageToken string     `json:"nextPageToken"`
		}
		q := url.Values{"maxResults": {"50"}, "showHidden": {"false"}}
		if page != "" {
			q.Set("pageToken", page)
		}
		if e := c.request(ctx, "GET", "https://www.googleapis.com/calendar/v3/users/me/calendarList?"+q.Encode(), access, nil, "", &data); e != nil {
			return nil, e
		}
		result = append(result, data.Items...)
		if len(result) > 50 {
			return nil, ErrUnavailable
		}
		if data.NextPageToken == "" {
			return result, nil
		}
		if seen[data.NextPageToken] {
			return nil, ErrUnavailable
		}
		seen[data.NextPageToken] = true
		page = data.NextPageToken
	}
}
func (c *Client) Busy(ctx context.Context, access string, ids []string, from, to time.Time) ([]Interval, error) {
	if len(ids) == 0 || len(ids) > 50 || !to.After(from) || to.Sub(from) > 366*24*time.Hour {
		return nil, ErrUnavailable
	}
	items := make([]map[string]string, len(ids))
	for i, id := range ids {
		items[i] = map[string]string{"id": id}
	}
	body, _ := json.Marshal(map[string]any{"timeMin": from, "timeMax": to, "items": items, "calendarExpansionMax": 50})
	var data struct {
		Calendars map[string]struct {
			Busy   []Interval        `json:"busy"`
			Errors []json.RawMessage `json:"errors"`
		} `json:"calendars"`
	}
	if e := c.request(ctx, "POST", "https://www.googleapis.com/calendar/v3/freeBusy", access, bytes.NewReader(body), "application/json", &data); e != nil {
		return nil, e
	}
	var result []Interval
	for _, id := range ids {
		v, ok := data.Calendars[id]
		if !ok || len(v.Errors) > 0 {
			return nil, ErrUnavailable
		}
		for _, b := range v.Busy {
			if b.Start.IsZero() || !b.End.After(b.Start) {
				return nil, ErrUnavailable
			}
		}
		result = append(result, v.Busy...)
	}
	return result, nil
}
func eventURL(calendar string) string {
	return "https://www.googleapis.com/calendar/v3/calendars/" + url.PathEscape(calendar) + "/events"
}
func (c *Client) Insert(ctx context.Context, access, calendar string, event Event) (Event, error) {
	b, _ := json.Marshal(event)
	var result Event
	e := c.request(ctx, "POST", eventURL(calendar)+"?sendUpdates=all", access, bytes.NewReader(b), "application/json", &result)
	return result, e
}
func (c *Client) Get(ctx context.Context, access, calendar, id string) (Event, error) {
	var result Event
	e := c.request(ctx, "GET", eventURL(calendar)+"/"+url.PathEscape(id), access, nil, "", &result)
	return result, e
}
func (c *Client) Revoke(ctx context.Context, refresh string) error {
	return c.request(ctx, "POST", "https://oauth2.googleapis.com/revoke", "", strings.NewReader(url.Values{"token": {refresh}}.Encode()), "application/x-www-form-urlencoded", nil)
}

// Never propagate provider response bodies, URLs, codes or credentials into errors/logs.
func (c *Client) request(ctx context.Context, method, endpoint, access string, body io.Reader, content string, out any) (resultErr error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, method, endpoint, body)
	if e != nil {
		return ErrUnavailable
	}
	if access != "" {
		req.Header.Set("Authorization", "Bearer "+access)
	}
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	res, e := client.Do(req)
	if e != nil {
		return ErrUnavailable
	}
	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil && resultErr == nil {
			resultErr = ErrUnavailable
		}
	}()
	if endpoint == "https://oauth2.googleapis.com/revoke" && res.StatusCode == 400 {
		return nil
	}
	if method == http.MethodPost && strings.HasPrefix(endpoint, "https://www.googleapis.com/calendar/v3/calendars/") {
		switch res.StatusCode {
		case 400, 401, 403, 404, 410, 422:
			return ErrRejected
		}
	}
	if res.StatusCode == 400 {
		return ErrRejected
	}
	if res.StatusCode == 404 {
		return ErrNotFound
	}
	if res.StatusCode == 409 {
		return ErrConflict
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return ErrUnavailable
	}
	if out == nil {
		return nil
	}
	if e = json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(out); e != nil {
		return fmt.Errorf("%w: invalid provider response", ErrUnavailable)
	}
	return nil
}

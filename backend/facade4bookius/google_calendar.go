// Copyright (c) Sneat Co.
package facade4bookius

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/googlecalendar"
)

var ErrCalendarPending = errors.New("calendar bookings are pending; retry them before changing calendars or disconnecting")
var ErrCalendarAuth = errors.New("calendar connection authorization failed; reconnect from booking settings")

// CredentialCipher is implemented by the host's shared authenticated encryption service.
// Associated data binds encrypted bytes to a space, provider account and purpose.
type CredentialCipher interface {
	Seal(plaintext, associatedData []byte) ([]byte, error)
	Open(ciphertext, associatedData []byte) ([]byte, error)
}
type GoogleCalendarOptions struct {
	Provider googlecalendar.Provider
	Cipher   CredentialCipher
}
type calendarConnection struct {
	Disconnecting     bool      `firestore:"disconnecting"`
	Subject           string    `firestore:"subject"`
	Email             string    `firestore:"email"`
	EncryptedToken    []byte    `firestore:"encryptedToken"`
	ExpiresAt         time.Time `firestore:"expiresAt"`
	Generation        string    `firestore:"generation"`
	WriteCalendar     string    `firestore:"writeCalendar"`
	ConflictCalendars []string  `firestore:"conflictCalendars"`
	Pending           int       `firestore:"pending"`
	Reconnect         bool      `firestore:"reconnect"`
}
type googleOAuthState struct {
	ConnectionGeneration string    `firestore:"connectionGeneration"`
	SpaceID              string    `firestore:"spaceID"`
	Owner                string    `firestore:"owner"`
	Handle               string    `firestore:"handle"`
	SpaceType            string    `firestore:"spaceType"`
	BindingHash          string    `firestore:"bindingHash"`
	Verifier             string    `firestore:"verifier"`
	ExpiresAt            time.Time `firestore:"expiresAt"`
	Consumed             bool      `firestore:"consumed"`
	Finished             bool      `firestore:"finished"`
	Subject              string    `firestore:"subject"`
	Email                string    `firestore:"email"`
	EncryptedToken       []byte    `firestore:"encryptedToken"`
	TokenExpiresAt       time.Time `firestore:"tokenExpiresAt"`
}
type CalendarStatus struct {
	Configured        bool                      `json:"configured"`
	Connected         bool                      `json:"connected"`
	Reconnect         bool                      `json:"reconnect"`
	Email             string                    `json:"email,omitempty"`
	WriteCalendar     string                    `json:"writeCalendar,omitempty"`
	ConflictCalendars []string                  `json:"conflictCalendars"`
	Calendars         []googlecalendar.Calendar `json:"calendars"`
	Pending           int                       `json:"pending"`
}

func digest(s string) string { v := sha256.Sum256([]byte(s)); return hex.EncodeToString(v[:]) }
func capability() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic("secure randomness unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func connectionRecord(space, owner string) record.Record {
	return record.NewRecordWithData(record.NewKeyWithParentAndID(dal4bookius.BookingRootKey(space), "googleCalendars", owner), &calendarConnection{})
}

// OAuth state is an ephemeral global routing index because Google's callback has
// only the opaque state, before any space can safely be selected. It contains no
// plaintext token and expires in ten minutes. All durable credentials are space-owned.
func oauthRecord(state string) record.Record {
	return record.NewRecordWithData(record.NewKeyWithParentAndID(record.NewKeyWithID("ext", "bookius"), "googleOAuthStates", digest(state)), &googleOAuthState{})
}
func (f *Facade) calendarConfigured() bool {
	return f.googleCalendar.Provider != nil && f.googleCalendar.Cipher != nil
}
func (f *Facade) ownedType(ctx context.Context, owner, handle string) (BookingType, error) {
	typ, e := f.publicType(ctx, handle)
	if e != nil {
		return typ, e
	}
	if owner == "" || typ.OwnerUserID != owner {
		return typ, ErrHandleTaken
	}
	return typ, nil
}
func (f *Facade) loadConnection(ctx context.Context, space, owner string) (*calendarConnection, error) {
	r := connectionRecord(space, owner)
	if e := f.db.Get(ctx, r); e != nil {
		if record.IsNotFound(e) {
			return &calendarConnection{}, nil
		}
		return nil, e
	}
	return r.Data().(*calendarConnection), nil
}
func credentialAAD(space, subject string) []byte {
	return []byte("bookius/google-calendar/v1/" + space + "/" + subject)
}
func (f *Facade) sealToken(space, subject string, t googlecalendar.Token) ([]byte, error) {
	b, e := json.Marshal(t)
	if e != nil {
		return nil, ErrCalendarAuth
	}
	return f.googleCalendar.Cipher.Seal(b, credentialAAD(space, subject))
}
func (f *Facade) openToken(space string, c *calendarConnection) (googlecalendar.Token, error) {
	var t googlecalendar.Token
	if !f.calendarConfigured() {
		return t, googlecalendar.ErrUnavailable
	}
	b, e := f.googleCalendar.Cipher.Open(c.EncryptedToken, credentialAAD(space, c.Subject))
	if e != nil {
		return t, ErrCalendarAuth
	}
	if json.Unmarshal(b, &t) != nil {
		return t, ErrCalendarAuth
	}
	return t, nil
}
func (f *Facade) accessToken(ctx context.Context, space, owner string, c *calendarConnection) (string, error) {
	if c.Disconnecting {
		return "", ErrCalendarAuth
	}
	t, e := f.openToken(space, c)
	if e != nil {
		return "", e
	}
	if c.ExpiresAt.After(f.now().Add(time.Minute)) {
		return t.AccessToken, nil
	}
	next, e := f.googleCalendar.Provider.Refresh(ctx, t.RefreshToken)
	if e != nil {
		return "", googlecalendar.ErrUnavailable
	}
	if next.Scope != "" && !googlecalendar.HasScopes(next.Scope) {
		return "", ErrCalendarAuth
	}
	if next.RefreshToken == "" {
		next.RefreshToken = t.RefreshToken
	}
	encrypted, e := f.sealToken(space, c.Subject, next)
	if e != nil {
		return "", ErrCalendarAuth
	}
	e = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		r := connectionRecord(space, owner)
		if e := tx.Get(ctx, r); e != nil {
			return e
		}
		v := r.Data().(*calendarConnection)
		if v.Generation != c.Generation || v.Subject != c.Subject {
			return ErrCalendarAuth
		}
		v.EncryptedToken = encrypted
		v.ExpiresAt = f.now().Add(time.Duration(next.ExpiresIn) * time.Second)
		return tx.Set(ctx, r)
	})
	if e != nil {
		return "", e
	}
	return next.AccessToken, nil
}
func (f *Facade) StartGoogleCalendar(ctx context.Context, owner, handle, binding, spaceType string) (string, error) {
	if !f.calendarConfigured() {
		return "", googlecalendar.ErrUnavailable
	}
	if spaceType != "personal" && spaceType != "family" && spaceType != "company" {
		return "", ErrCalendarAuth
	}
	if len(binding) < 32 || len(binding) > 200 {
		return "", ErrCalendarAuth
	}
	typ, e := f.ownedType(ctx, owner, handle)
	if e != nil {
		return "", e
	}
	connection, e := f.loadConnection(ctx, typ.SpaceID, owner)
	if e != nil {
		return "", e
	}
	state, verifier := capability(), capability()
	r := oauthRecord(state)
	*r.Data().(*googleOAuthState) = googleOAuthState{ConnectionGeneration: connection.Generation, SpaceID: typ.SpaceID, Owner: owner, Handle: handle, SpaceType: spaceType, BindingHash: digest(binding), Verifier: verifier, ExpiresAt: f.now().Add(10 * time.Minute)}
	if e = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error { return tx.Insert(ctx, r) }); e != nil {
		return "", e
	}
	return f.googleCalendar.Provider.AuthorizationURL(state, verifier), nil
}

// Callback consumes the one-use state before any provider request. Credentials
// remain unattached until Finish verifies the original user and browser binding.
func (f *Facade) GoogleCalendarCallback(ctx context.Context, state, code string) (string, error) {
	if !f.calendarConfigured() || len(state) != 43 {
		return "", ErrCalendarAuth
	}
	var saved googleOAuthState
	e := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		r := oauthRecord(state)
		if e := tx.Get(ctx, r); e != nil {
			return ErrCalendarAuth
		}
		v := r.Data().(*googleOAuthState)
		if v.Consumed || !v.ExpiresAt.After(f.now()) {
			return ErrCalendarAuth
		}
		saved = *v
		v.Consumed = true
		v.Verifier = ""
		return tx.Set(ctx, r)
	})
	if e != nil {
		return "", ErrCalendarAuth
	}
	failure := googleCalendarReturn(saved, "", true)
	if code == "" || len(code) > 8192 {
		return failure, nil
	}
	t, e := f.googleCalendar.Provider.Exchange(ctx, code, saved.Verifier)
	if e != nil || t.RefreshToken == "" {
		return failure, nil
	}
	a, e := f.googleCalendar.Provider.Account(ctx, t.AccessToken)
	if e != nil {
		return failure, nil
	}
	encrypted, e := f.sealToken(saved.SpaceID, a.Subject, t)
	if e != nil {
		return failure, nil
	}
	e = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		r := oauthRecord(state)
		if e := tx.Get(ctx, r); e != nil {
			return e
		}
		v := r.Data().(*googleOAuthState)
		if !v.ExpiresAt.After(f.now()) || v.Finished || len(v.EncryptedToken) > 0 {
			return ErrCalendarAuth
		}
		v.Subject = a.Subject
		v.Email = a.Email
		v.EncryptedToken = encrypted
		v.TokenExpiresAt = f.now().Add(time.Duration(t.ExpiresIn) * time.Second)
		return tx.Set(ctx, r)
	})
	if e != nil {
		return failure, nil
	}
	return googleCalendarReturn(saved, state, false), nil
}
func googleCalendarReturn(saved googleOAuthState, state string, failed bool) string {
	target := "https://book-online.app/space/" + url.PathEscape(saved.SpaceType) + "/" + url.PathEscape(saved.SpaceID) + "/personal-booking?handle=" + url.QueryEscape(saved.Handle)
	if failed {
		return target + "&googleError=1"
	}
	return target + "&googleState=" + url.QueryEscape(state)
}

func (f *Facade) FinishGoogleCalendar(ctx context.Context, owner, expectedHandle, expectedSpace, state, binding string) error {
	if !f.calendarConfigured() || len(state) != 43 {
		return ErrCalendarAuth
	}
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		r := oauthRecord(state)
		if e := tx.Get(ctx, r); e != nil {
			return ErrCalendarAuth
		}
		v := r.Data().(*googleOAuthState)
		if v.Owner != owner || v.Handle != expectedHandle || v.SpaceID != expectedSpace || subtle.ConstantTimeCompare([]byte(v.BindingHash), []byte(digest(binding))) != 1 || !v.Consumed || v.Finished || !v.ExpiresAt.After(f.now()) || len(v.EncryptedToken) == 0 {
			return ErrCalendarAuth
		}
		cr := connectionRecord(v.SpaceID, owner)
		if e := tx.Get(ctx, cr); e != nil && !record.IsNotFound(e) {
			return e
		}
		c := cr.Data().(*calendarConnection)
		if c.Disconnecting || c.Generation != v.ConnectionGeneration {
			return ErrCalendarAuth
		}
		if c.Pending > 0 && c.Subject != v.Subject {
			return ErrCalendarPending
		}
		if c.Pending == 0 {
			c.Generation = capability()
			c.WriteCalendar = ""
			c.ConflictCalendars = nil
		}
		c.Subject = v.Subject
		c.Email = v.Email
		c.EncryptedToken = v.EncryptedToken
		c.ExpiresAt = v.TokenExpiresAt
		c.Reconnect = false
		v.EncryptedToken = nil
		v.Finished = true
		if e := tx.Set(ctx, r); e != nil {
			return e
		}
		return tx.Set(ctx, cr)
	})
}
func (f *Facade) GoogleCalendarStatus(ctx context.Context, owner, handle string) (CalendarStatus, error) {
	typ, e := f.ownedType(ctx, owner, handle)
	if e != nil {
		return CalendarStatus{}, e
	}
	status := CalendarStatus{Configured: f.calendarConfigured(), ConflictCalendars: []string{}, Calendars: []googlecalendar.Calendar{}}
	c, e := f.loadConnection(ctx, typ.SpaceID, owner)
	if e != nil {
		return status, e
	}
	if c.Subject == "" {
		return status, nil
	}
	status.Connected = true
	status.Email = c.Email
	status.WriteCalendar = c.WriteCalendar
	status.ConflictCalendars = c.ConflictCalendars
	status.Pending = c.Pending
	access, e := f.accessToken(ctx, typ.SpaceID, owner, c)
	if e != nil {
		status.Reconnect = true
		return status, nil
	}
	calendars, e := f.googleCalendar.Provider.Calendars(ctx, access)
	if e != nil {
		status.Reconnect = true
		return status, nil
	}
	status.Calendars = calendars
	return status, nil
}
func (f *Facade) SelectGoogleCalendars(ctx context.Context, owner, handle, write string, conflicts []string) error {
	typ, e := f.ownedType(ctx, owner, handle)
	if e != nil {
		return e
	}
	if write == "" || len(conflicts) == 0 || len(conflicts) > 50 {
		return ErrCalendarAuth
	}
	c, e := f.loadConnection(ctx, typ.SpaceID, owner)
	if e != nil {
		return e
	}
	access, e := f.accessToken(ctx, typ.SpaceID, owner, c)
	if e != nil {
		return e
	}
	list, e := f.googleCalendar.Provider.Calendars(ctx, access)
	if e != nil {
		return e
	}
	allowed := map[string]bool{}
	owned := false
	for _, cal := range list {
		allowed[cal.ID] = true
		if cal.ID == write && cal.AccessRole == "owner" {
			owned = true
		}
	}
	if !owned {
		return ErrCalendarAuth
	}
	selected := map[string]bool{}
	for _, id := range conflicts {
		if !allowed[id] || selected[id] {
			return ErrCalendarAuth
		}
		selected[id] = true
	}
	if !selected[write] {
		conflicts = append(conflicts, write)
	}
	if len(conflicts) > 50 {
		return ErrCalendarAuth
	}
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		r := connectionRecord(typ.SpaceID, owner)
		if e := tx.Get(ctx, r); e != nil {
			return e
		}
		v := r.Data().(*calendarConnection)
		if v.Generation != c.Generation || v.Disconnecting {
			return ErrCalendarAuth
		}
		if v.Pending > 0 {
			return ErrCalendarPending
		}
		v.WriteCalendar = write
		v.ConflictCalendars = conflicts
		v.Generation = capability()
		return tx.Set(ctx, r)
	})
}
func (f *Facade) DisconnectGoogleCalendar(ctx context.Context, owner, handle string) error {
	typ, e := f.ownedType(ctx, owner, handle)
	if e != nil {
		return e
	}
	c, e := f.loadConnection(ctx, typ.SpaceID, owner)
	if e != nil {
		return e
	}
	if c.Subject == "" {
		return nil
	}
	if c.Pending > 0 {
		return ErrCalendarPending
	}
	t, e := f.openToken(typ.SpaceID, c)
	if e != nil {
		return e
	}
	// Freeze new reservations before revocation; retain encrypted tokens on
	// provider failure so Disconnect can safely be retried after a restart.
	e = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		r := connectionRecord(typ.SpaceID, owner)
		if e := tx.Get(ctx, r); e != nil {
			return e
		}
		v := r.Data().(*calendarConnection)
		if v.Generation != c.Generation || v.Pending > 0 {
			return ErrCalendarPending
		}
		v.Disconnecting = true
		return tx.Set(ctx, r)
	})
	if e != nil {
		return e
	}
	if e = f.googleCalendar.Provider.Revoke(ctx, t.RefreshToken); e != nil {
		return e
	}
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		r := connectionRecord(typ.SpaceID, owner)
		if e := tx.Get(ctx, r); e != nil {
			return e
		}
		v := r.Data().(*calendarConnection)
		if v.Generation != c.Generation || !v.Disconnecting || v.Pending > 0 {
			return ErrCalendarPending
		}
		*v = calendarConnection{Generation: capability()}
		return tx.Set(ctx, r)
	})
}
func validCalendarEmail(value string) bool {
	if len(value) > 254 || strings.ContainsAny(value, "\r\n<>,; ") {
		return false
	}
	parsed, e := mail.ParseAddress(value)
	if e != nil || parsed.Address != value {
		return false
	}
	parts := strings.Split(value, "@")
	if len(parts) != 2 || len(parts[0]) == 0 || len(parts[0]) > 64 || len(parts[1]) == 0 || len(parts[1]) > 253 || !strings.Contains(parts[1], ".") {
		return false
	}
	for _, label := range strings.Split(parts[1], ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

func (f *Facade) OwnerPublicPageType(ctx context.Context, owner, handle string) (BookingType, error) {
	return f.ownedType(ctx, owner, handle)
}

// OwnerPublicPageConfig returns published windows, never the public free/busy projection.
func (f *Facade) OwnerPublicPageConfig(ctx context.Context, owner, handle string) (PublicPage, error) {
	t, e := f.ownedType(ctx, owner, handle)
	if e != nil {
		return PublicPage{}, e
	}
	return PublicPage{Handle: handle, DisplayName: t.Title, DurationMinutes: t.DurationMinutes, DurationOptions: publicDurationOptions(t.BookingTypeDbo), Timezone: t.Timezone, Slots: t.AllowedSlots}, nil
}

// RetryOwnerCalendarBookings recovers pending work even when a visitor loses
// their private retry capability. It never repeats invitations for verified events.
func (f *Facade) RetryOwnerCalendarBookings(ctx context.Context, owner, handle string) error {
	t, e := f.ownedType(ctx, owner, handle)
	if e != nil {
		return e
	}
	c, e := f.loadConnection(ctx, t.SpaceID, owner)
	if e != nil {
		return e
	}
	bookings, e := f.OwnerBookings(ctx, owner, handle)
	if e != nil {
		return e
	}
	count := 0
	for _, b := range bookings {
		if b.State != "pending-calendar" {
			continue
		}
		if count >= 10 {
			break
		}
		count++
		if _, e = f.reconcileCalendarBooking(ctx, b, c); e != nil {
			return e
		}
	}
	return nil
}

// GoogleOAuthContext exposes only authenticated routing metadata, never tokens,
// codes or the verifier. It binds the original owner and browser before exchange.
type GoogleOAuthContext struct {
	Handle    string `json:"handle"`
	SpaceID   string `json:"spaceID"`
	SpaceType string `json:"spaceType"`
	Failed    bool   `json:"failed"`
	Consumed  bool   `json:"-"`
	Finished  bool   `json:"-"`
	Ready     bool   `json:"-"`
}

func (f *Facade) GoogleOAuthContext(ctx context.Context, owner, state, binding string) (GoogleOAuthContext, error) {
	if len(state) != 43 || len(binding) < 32 {
		return GoogleOAuthContext{}, ErrCalendarAuth
	}
	r := oauthRecord(state)
	if e := f.db.Get(ctx, r); e != nil {
		return GoogleOAuthContext{}, ErrCalendarAuth
	}
	v := r.Data().(*googleOAuthState)
	if v.Owner != owner || subtle.ConstantTimeCompare([]byte(v.BindingHash), []byte(digest(binding))) != 1 || !v.ExpiresAt.After(f.now()) {
		return GoogleOAuthContext{}, ErrCalendarAuth
	}
	t, e := f.ownedType(ctx, owner, v.Handle)
	if e != nil || t.SpaceID != v.SpaceID {
		return GoogleOAuthContext{}, ErrCalendarAuth
	}
	return GoogleOAuthContext{Handle: v.Handle, SpaceID: v.SpaceID, SpaceType: v.SpaceType, Consumed: v.Consumed, Finished: v.Finished, Ready: len(v.EncryptedToken) > 0}, nil
}

// CompleteGoogleCalendar handles UI-return retries without ever exchanging the
// same code twice. Membership is checked by the HTTP boundary on this context.
func (f *Facade) CompleteGoogleCalendar(ctx context.Context, owner, state, binding, code string) (GoogleOAuthContext, error) {
	info, e := f.GoogleOAuthContext(ctx, owner, state, binding)
	if e != nil {
		return info, e
	}
	if info.Finished {
		return info, nil
	}
	if !info.Consumed {
		if _, e = f.GoogleCalendarCallback(ctx, state, code); e != nil {
			return info, e
		}
		info, e = f.GoogleOAuthContext(ctx, owner, state, binding)
		if e != nil {
			return info, e
		}
	}
	if !info.Ready {
		info.Failed = true
		return info, nil
	}
	e = f.FinishGoogleCalendar(ctx, owner, info.Handle, info.SpaceID, state, binding)
	return info, e
}

package models4bookius

import (
	"strings"
	"time"

	"github.com/strongo/validation"
)

// BookingTargetKind names what a BookingType makes bookable. Bookius is
// game-agnostic: a venue like GameTable books "table", a consultant books
// "appointment" — the kind is an open string, not a closed enum, so callers
// never need a Bookius release to introduce a new kind of bookable thing.
type BookingTargetKind string

// BookingConfirmationMode controls whether CreateBooking confirms a booking
// immediately (subject to capacity) or leaves it pending. Only "automatic" is
// implemented by CreateBooking today; "manual" and "request" are accepted and
// persisted on the BookingType for forward compatibility with an approval
// workflow, but CreateBooking treats every mode as automatic in this MVP —
// see facade4bookius.CreateBooking's doc comment.
type BookingConfirmationMode string

const (
	BookingConfirmationAutomatic BookingConfirmationMode = "automatic"
	BookingConfirmationManual    BookingConfirmationMode = "manual"
	BookingConfirmationRequest   BookingConfirmationMode = "request"
)

// BookingVisibility mirrors the frontend contract's visibility union.
type BookingVisibility string

const (
	BookingVisibilityPublic   BookingVisibility = "public"
	BookingVisibilityHidden   BookingVisibility = "hidden"
	BookingVisibilityDisabled BookingVisibility = "disabled"
)

// BookingTypeDbo is the durable record for a bookable offering (e.g. "Table
// for 4, Monday board games night"). SpaceID+Slug is the human-facing
// identity; ID is the opaque record key.
type BookingTypeDbo struct {
	PublicHandle     string                  `json:"publicHandle,omitempty" firestore:"publicHandle,omitempty"`
	OwnerUserID      string                  `json:"ownerUserID,omitempty" firestore:"ownerUserID,omitempty"`
	Timezone         string                  `json:"timezone,omitempty" firestore:"timezone,omitempty"`
	AllowedSlots     []BookingSlot           `json:"allowedSlots,omitempty" firestore:"allowedSlots,omitempty"`
	SpaceID          string                  `json:"spaceID" firestore:"spaceID"`
	Title            string                  `json:"title" firestore:"title"`
	Slug             string                  `json:"slug" firestore:"slug"`
	Description      string                  `json:"description,omitempty" firestore:"description,omitempty"`
	DurationMinutes  int                     `json:"durationMinutes" firestore:"durationMinutes"`
	TargetKind       BookingTargetKind       `json:"targetKind" firestore:"targetKind"`
	ConfirmationMode BookingConfirmationMode `json:"confirmationMode" firestore:"confirmationMode"`
	Visibility       BookingVisibility       `json:"visibility,omitempty" firestore:"visibility,omitempty"`
	// Capacity is how many concurrent bookings the SAME exact requested slot
	// (identical start+end) may hold before CreateBooking refuses further
	// requests. Defaults to 1 (a single table/slot) when zero on create.
	Capacity int `json:"capacity" firestore:"capacity"`
	// EnforceSlotDuration makes CreateBooking refuse a requested window whose
	// length is not exactly DurationMinutes.
	//
	// Off by default, because DurationMinutes has always been advisory
	// metadata for the booking page and turning it into a hard rule would
	// break every caller that books a window of its own choosing.
	EnforceSlotDuration bool `json:"enforceSlotDuration,omitempty" firestore:"enforceSlotDuration,omitempty"`
	// EnforceNoOverlap makes CreateBooking refuse a requested window that
	// overlaps a live booking already held against this booking type.
	//
	// Capacity alone does not give this. It is keyed on the EXACT window, so
	// 18:00-21:00 and 19:00-22:00 hash to two different capacity targets and
	// both succeed — which is correct for a booking type representing N
	// interchangeable seats, and catastrophic for one representing a single
	// physical thing. A venue holding one table would seat two parties at it
	// and neither the backend nor the browser would object.
	//
	// Off by default: the existing HTTP booking path and every consumer that
	// predates this field keep the old behaviour untouched. A caller that
	// models one bookable object as one capacity-1 booking type should turn it
	// on.
	EnforceNoOverlap bool      `json:"enforceNoOverlap,omitempty" firestore:"enforceNoOverlap,omitempty"`
	CreatedAt        time.Time `json:"createdAt" firestore:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt" firestore:"updatedAt"`
}

// Validate checks structural invariants of the booking-type record.
func (b *BookingTypeDbo) Validate() error {
	if strings.TrimSpace(b.SpaceID) == "" {
		return validation.NewErrRecordIsMissingRequiredField("spaceID")
	}
	if strings.TrimSpace(b.Title) == "" {
		return validation.NewErrRecordIsMissingRequiredField("title")
	}
	if strings.TrimSpace(b.Slug) == "" {
		return validation.NewErrRecordIsMissingRequiredField("slug")
	}
	if b.DurationMinutes <= 0 {
		return validation.NewErrBadRecordFieldValue("durationMinutes", "must be greater than 0")
	}
	if strings.TrimSpace(string(b.TargetKind)) == "" {
		return validation.NewErrRecordIsMissingRequiredField("targetKind")
	}
	switch b.ConfirmationMode {
	case BookingConfirmationAutomatic, BookingConfirmationManual, BookingConfirmationRequest:
	default:
		return validation.NewErrBadRecordFieldValue("confirmationMode", "must be one of automatic, manual, request")
	}
	if b.Capacity <= 0 {
		return validation.NewErrBadRecordFieldValue("capacity", "must be greater than 0")
	}
	// EnforceNoOverlap means "this booking type stands for ONE physical thing",
	// which is a statement about capacity 1. Accepting it alongside a larger
	// capacity would silently downgrade the type to capacity 1 — the overlap
	// guard refuses the second booking whatever Capacity says — so a caller who
	// asked for six concurrent seats would get one and no explanation.
	if b.EnforceNoOverlap && b.Capacity > 1 {
		return validation.NewErrBadRecordFieldValue("enforceNoOverlap",
			"cannot be combined with a capacity above 1: the overlap guard already limits the slot to one booking")
	}
	return nil
}

// BookingState mirrors the frontend contract's booking-state union. This MVP
// only ever produces StateConfirmed (capacity available) — CreateBooking
// refuses the write outright rather than parking a booking in another state
// when the slot is full. The remaining states are declared for forward
// compatibility with cancellation/approval work that is out of this task's
// scope.
type BookingState string

const (
	BookingStateAwaitingConfirmation BookingState = "awaiting-confirmation"
	BookingStateConfirmed            BookingState = "confirmed"
	BookingStatePendingCalendar      BookingState = "pending-calendar"
	BookingStateCancelled            BookingState = "cancelled"
)

// BookingSlot is a concrete time window a booking is requested/confirmed for.
type BookingSlot struct {
	Start    time.Time `json:"start" firestore:"start"`
	End      time.Time `json:"end" firestore:"end"`
	Timezone string    `json:"timezone,omitempty" firestore:"timezone,omitempty"`
}

func (s BookingSlot) Validate() error {
	if s.Start.IsZero() {
		return validation.NewErrRequestIsMissingRequiredField("requestedSlot.start")
	}
	if s.End.IsZero() {
		return validation.NewErrRequestIsMissingRequiredField("requestedSlot.end")
	}
	if !s.End.After(s.Start) {
		return validation.NewErrBadRequestFieldValue("requestedSlot.end", "must be after start")
	}
	return nil
}

// BookingDbo is the durable record for a single booking made against a
// BookingType.
type ConfirmationEmailDelivery struct {
	State      string    `json:"state" firestore:"state"`
	Attempt    string    `json:"attempt" firestore:"attempt"`
	StartedAt  time.Time `json:"startedAt" firestore:"startedAt"`
	ProviderID string    `json:"providerID,omitempty" firestore:"providerID,omitempty"`
}

type BookingDbo struct {
	VerificationChannel string                               `json:"verificationChannel,omitempty" firestore:"verificationChannel,omitempty"`
	HoldUntil           time.Time                            `json:"holdUntil,omitempty" firestore:"holdUntil,omitempty"`
	ConfirmationEmails  map[string]ConfirmationEmailDelivery `json:"confirmationEmails,omitempty" firestore:"confirmationEmails,omitempty"`
	CalendarLease       string                               `json:"calendarLease,omitempty" firestore:"calendarLease,omitempty"`
	CalendarLeaseUntil  time.Time                            `json:"calendarLeaseUntil,omitempty" firestore:"calendarLeaseUntil,omitempty"`
	CalendarAttempted   bool                                 `json:"calendarAttempted,omitempty" firestore:"calendarAttempted,omitempty"`
	CalendarEventID     string                               `json:"calendarEventID,omitempty" firestore:"calendarEventID,omitempty"`
	CalendarGeneration  string                               `json:"calendarGeneration,omitempty" firestore:"calendarGeneration,omitempty"`
	CalendarID          string                               `json:"calendarID,omitempty" firestore:"calendarID,omitempty"`
	CalendarOwner       string                               `json:"calendarOwner,omitempty" firestore:"calendarOwner,omitempty"`
	RequestFingerprint  string                               `json:"requestFingerprint,omitempty" firestore:"requestFingerprint,omitempty"`
	SpaceID             string                               `json:"spaceID" firestore:"spaceID"`
	BookingTypeID       string                               `json:"bookingTypeID" firestore:"bookingTypeID"`
	BookingPageID       string                               `json:"bookingPageID,omitempty" firestore:"bookingPageID,omitempty"`
	State               BookingState                         `json:"state" firestore:"state"`
	RequestedSlot       BookingSlot                          `json:"requestedSlot" firestore:"requestedSlot"`
	// UserID is the signed-in Sneat user responsible for the booking, when
	// there is one. Optional: Bookius' original case is an anonymous visitor
	// booking a slot on a public page, and that must keep working.
	UserID string `json:"userID,omitempty" firestore:"userID,omitempty"`
	// PartySize is how many people the booking is for. Optional: 0 means
	// unspecified, which is the right answer for the bookings Bookius started
	// with (one visitor booking one consultation slot). A venue booking a table
	// needs it — a table hold without a party size tells the venue how long the
	// table is gone for but not whether the guests fit around it — so it is
	// carried on the booking itself rather than buried in the free-text Message.
	PartySize    int       `json:"partySize,omitempty" firestore:"partySize,omitempty"`
	VisitorName  string    `json:"visitorName" firestore:"visitorName"`
	VisitorEmail string    `json:"visitorEmail" firestore:"visitorEmail"`
	VisitorPhone string    `json:"visitorPhone,omitempty" firestore:"visitorPhone,omitempty"`
	Subject      string    `json:"subject,omitempty" firestore:"subject,omitempty"`
	Message      string    `json:"message,omitempty" firestore:"message,omitempty"`
	CreatedAt    time.Time `json:"createdAt" firestore:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt" firestore:"updatedAt"`
}

// BookingTypeLockDbo is the contention document for one booking type. It
// carries no meaning of its own — Seq exists purely so every writer performs a
// REAL mutation and therefore genuinely conflicts with a concurrent one.
//
// Firestore aborts a transaction whose read set changed before commit. A write
// that set a field to the value it already held would still count, but a
// monotonically increasing counter makes the contention obvious to anyone
// reading the document in the console, and makes "who last took this lock"
// answerable.
type BookingTypeLockDbo struct {
	BookingTypeID string    `json:"bookingTypeID" firestore:"bookingTypeID"`
	Seq           int64     `json:"seq" firestore:"seq"`
	UpdatedAt     time.Time `json:"updatedAt" firestore:"updatedAt"`
}

// BookingSlotTargetDbo is Bookius' capacity authority for a single (booking
// type, exact requested slot) pair. It is the atomic uniqueness/occupancy
// index CreateBooking reads and writes inside one dalgo transaction — the
// same pattern facade4bookius uses for CompetitionEntryTargetDbo. A second
// concurrent booking against a full target is refused by the transaction,
// not by client-side coordination.
type BookingSlotTargetDbo struct {
	BookingTypeID string `json:"bookingTypeID" firestore:"bookingTypeID"`
	Capacity      int    `json:"capacity" firestore:"capacity"`
	// OccupiedBookings holds the IDs of bookings currently consuming this
	// slot's capacity. Its length is the live occupancy count.
	OccupiedBookings map[string]bool `json:"occupiedBookings" firestore:"occupiedBookings"`
}

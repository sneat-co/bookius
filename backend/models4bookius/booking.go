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
	Capacity  int       `json:"capacity" firestore:"capacity"`
	CreatedAt time.Time `json:"createdAt" firestore:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt" firestore:"updatedAt"`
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
	BookingStateConfirmed BookingState = "confirmed"
	BookingStateCancelled BookingState = "cancelled"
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
type BookingDbo struct {
	SpaceID       string       `json:"spaceID,omitempty" firestore:"spaceID,omitempty"`
	BookingTypeID string       `json:"bookingTypeID" firestore:"bookingTypeID"`
	BookingPageID string       `json:"bookingPageID,omitempty" firestore:"bookingPageID,omitempty"`
	State         BookingState `json:"state" firestore:"state"`
	RequestedSlot BookingSlot  `json:"requestedSlot" firestore:"requestedSlot"`
	VisitorName   string       `json:"visitorName" firestore:"visitorName"`
	VisitorEmail  string       `json:"visitorEmail" firestore:"visitorEmail"`
	VisitorPhone  string       `json:"visitorPhone,omitempty" firestore:"visitorPhone,omitempty"`
	Subject       string       `json:"subject,omitempty" firestore:"subject,omitempty"`
	Message       string       `json:"message,omitempty" firestore:"message,omitempty"`
	CreatedAt     time.Time    `json:"createdAt" firestore:"createdAt"`
	UpdatedAt     time.Time    `json:"updatedAt" firestore:"updatedAt"`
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

// BookingTypeSlugDbo is the atomic (spaceID, slug) uniqueness claim for a
// booking type. It is never queried — CreateBookingType inserts it in the
// same transaction as the type itself, so a duplicate slug conflicts on
// insert rather than racing a query.
type BookingTypeSlugDbo struct {
	BookingTypeID string `json:"bookingTypeID" firestore:"bookingTypeID"`
}

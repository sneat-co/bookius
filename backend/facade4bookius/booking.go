package facade4bookius

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/sneat-co/sneat-go-core/slugs"
	"github.com/strongo/validation"
)

// Sentinel errors for the booking lifecycle.
var (
	ErrBookingTypeNotFound  = errors.New("booking type not found")
	ErrBookingTypeSlugTaken = errors.New("booking type slug already exists for this space")
	ErrBookingNotFound      = errors.New("booking not found")
	// ErrBookingSlotFull is the capacity-authority refusal: it is returned when
	// a requested slot already holds as many bookings as its BookingType's
	// Capacity allows. This is the backend enforcement the scope floor
	// requires — a second booking against a full slot is refused here, inside
	// the same dalgo transaction that reads and writes the slot's occupancy,
	// never left to a browser-side check.
	ErrBookingSlotFull = errors.New("booking slot is fully booked")
)

// CreateBookingTypeRequest defines a new bookable offering.
type CreateBookingTypeRequest struct {
	SpaceID          string
	Title            string
	Slug             string
	Description      string
	DurationMinutes  int
	TargetKind       models4bookius.BookingTargetKind
	ConfirmationMode models4bookius.BookingConfirmationMode
	Visibility       models4bookius.BookingVisibility
	// Capacity is how many concurrent bookings the same exact slot may hold.
	// Zero defaults to 1.
	Capacity int
}

func (r CreateBookingTypeRequest) validate() error {
	if strings.TrimSpace(r.SpaceID) == "" {
		return validation.NewErrRequestIsMissingRequiredField("spaceID")
	}
	if strings.TrimSpace(r.Title) == "" {
		return validation.NewErrRequestIsMissingRequiredField("title")
	}
	if strings.TrimSpace(r.Slug) == "" {
		return validation.NewErrRequestIsMissingRequiredField("slug")
	}
	if r.DurationMinutes <= 0 {
		return validation.NewErrBadRequestFieldValue("durationMinutes", "must be greater than 0")
	}
	if strings.TrimSpace(string(r.TargetKind)) == "" {
		return validation.NewErrRequestIsMissingRequiredField("targetKind")
	}
	if r.Capacity < 0 {
		return validation.NewErrBadRequestFieldValue("capacity", "must not be negative")
	}
	return nil
}

// BookingType is the delivery-safe view of a created booking type.
type BookingType struct {
	ID string
	models4bookius.BookingTypeDbo
}

// bookingTypeSlugTargetKind is the slugs.TargetKind every booking-type claim
// is made under. It has no meaning to the slugs package itself — see
// slugs.TargetKind's doc comment — it just lets Resolve/Enumerate report
// back what kind of thing a claim in this namespace shape names.
const bookingTypeSlugTargetKind slugs.TargetKind = "bookingType"

// bookingTypeSlugNamespace scopes booking-type slug uniqueness to one space.
// "bookius:bookingType:<spaceID>" is the exact namespace Decision 0001 in
// sneat-go-core (spec/decisions/0001-slug-claims.md) records for this case.
func bookingTypeSlugNamespace(spaceID string) slugs.Namespace {
	return slugs.Namespace("bookius:bookingType:" + spaceID)
}

// CreateBookingType persists a new bookable offering. The (SpaceID, Slug)
// pair is claimed atomically — via the shared sneat-go-core slugs package,
// namespaced per space — in the same transaction as the type record, so two
// concurrent creates with the same slug never both succeed, and a claim that
// gets made never survives a transaction that then fails for any other
// reason: slugs.Claim takes this call's own tx rather than opening one of
// its own.
func (f *Facade) CreateBookingType(ctx context.Context, req CreateBookingTypeRequest) (BookingType, error) {
	if err := req.validate(); err != nil {
		return BookingType{}, err
	}
	confirmationMode := req.ConfirmationMode
	if confirmationMode == "" {
		confirmationMode = models4bookius.BookingConfirmationAutomatic
	}
	capacity := req.Capacity
	if capacity == 0 {
		capacity = 1
	}
	now := f.now()
	id := f.newID()
	var result BookingType
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		claimedSlug, err := slugs.Claim(ctx, tx, bookingTypeSlugNamespace(req.SpaceID), req.Slug, id, bookingTypeSlugTargetKind)
		if err != nil {
			switch {
			case slugs.IsSlugTaken(err):
				// Preserve the external contract: api4bookius still maps
				// this sentinel to HTTP 409, unchanged by the migration onto
				// the shared package.
				return ErrBookingTypeSlugTaken
			case slugs.IsSlugReserved(err):
				// New failure mode the hand-rolled index never had: the base
				// reserved-word list (new, edit, admin, api, ...) now refuses
				// a handful of slugs bookius previously allowed. Reported as
				// a validation error (HTTP 400 via writeBookingTypeError),
				// distinct from "taken", per the slugs package's own
				// contract.
				return validation.NewErrBadRequestFieldValue("slug", "this slug is reserved and cannot be used")
			default:
				return fmt.Errorf("claim booking type slug: %w", err)
			}
		}
		entry := dal4bookius.NewBookingTypeEntry(id)
		entry.Data.SpaceID = req.SpaceID
		entry.Data.Title = req.Title
		// claimedSlug is the normalised form slugs.Claim actually claimed
		// (see slugs.Normalize) — storing it, rather than req.Slug verbatim,
		// keeps the record's slug field and the claim's document ID the same
		// string, which is what lets the record answer targetID -> slug for
		// canonical URLs without a second normalisation step.
		entry.Data.Slug = string(claimedSlug)
		entry.Data.Description = req.Description
		entry.Data.DurationMinutes = req.DurationMinutes
		entry.Data.TargetKind = req.TargetKind
		entry.Data.ConfirmationMode = confirmationMode
		entry.Data.Visibility = req.Visibility
		entry.Data.Capacity = capacity
		entry.Data.CreatedAt = now
		entry.Data.UpdatedAt = now
		if err := entry.Data.Validate(); err != nil {
			return fmt.Errorf("booking type invalid: %w", err)
		}
		if err := tx.Insert(ctx, entry.Record); err != nil {
			return fmt.Errorf("insert booking type: %w", err)
		}
		result = BookingType{ID: id, BookingTypeDbo: *entry.Data}
		return nil
	})
	return result, err
}

// GetBookingType loads a booking type by ID.
func (f *Facade) GetBookingType(ctx context.Context, id string) (BookingType, error) {
	entry := dal4bookius.NewBookingTypeEntry(id)
	if err := f.db.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return BookingType{}, ErrBookingTypeNotFound
		}
		return BookingType{}, err
	}
	return BookingType{ID: id, BookingTypeDbo: *entry.Data}, nil
}

// CreateBookingRequest is a customer's request to book against a BookingType.
type CreateBookingRequest struct {
	SpaceID       string
	BookingTypeID string
	BookingPageID string
	RequestedSlot models4bookius.BookingSlot
	VisitorName   string
	VisitorEmail  string
	VisitorPhone  string
	Subject       string
	Message       string
}

func (r CreateBookingRequest) validate() error {
	if strings.TrimSpace(r.BookingTypeID) == "" {
		return validation.NewErrRequestIsMissingRequiredField("bookingTypeID")
	}
	if err := r.RequestedSlot.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(r.VisitorName) == "" {
		return validation.NewErrRequestIsMissingRequiredField("visitorName")
	}
	if strings.TrimSpace(r.VisitorEmail) == "" || !strings.Contains(r.VisitorEmail, "@") {
		return validation.NewErrBadRequestFieldValue("visitorEmail", "must be a valid email address")
	}
	return nil
}

// Booking is the delivery-safe view of a created booking.
type Booking struct {
	ID string
	models4bookius.BookingDbo
}

// CreateBooking creates a booking against a BookingType's requested slot.
//
// Capacity is enforced atomically: within a single dalgo transaction, this
// reads the slot's BookingSlotTargetDbo occupancy, and if it is already at
// the BookingType's Capacity, returns ErrBookingSlotFull instead of writing
// anything. Two callers racing for the last unit of capacity on the same
// slot will serialize through the transaction — exactly one succeeds.
//
// This MVP always confirms a booking immediately when capacity allows,
// regardless of the BookingType's ConfirmationMode; a manual-approval
// workflow (state "requested" not consuming capacity until approved) is
// forward-compatible with the persisted model but out of this task's scope.
func (f *Facade) CreateBooking(ctx context.Context, req CreateBookingRequest) (Booking, error) {
	if err := req.validate(); err != nil {
		return Booking{}, err
	}
	now := f.now()
	id := f.newID()
	targetKey := bookingSlotTargetKey(req.BookingTypeID, req.RequestedSlot)
	var result Booking
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		bookingType := dal4bookius.NewBookingTypeEntry(req.BookingTypeID)
		if err := tx.Get(ctx, bookingType.Record); err != nil {
			if record.IsNotFound(err) {
				return ErrBookingTypeNotFound
			}
			return fmt.Errorf("get booking type: %w", err)
		}
		target := dal4bookius.NewBookingSlotTargetEntry(targetKey)
		newTarget := false
		if err := tx.Get(ctx, target.Record); err != nil {
			if !record.IsNotFound(err) {
				return fmt.Errorf("get booking slot target: %w", err)
			}
			newTarget = true
			target.Data.BookingTypeID = req.BookingTypeID
			target.Data.Capacity = bookingType.Data.Capacity
			target.Data.OccupiedBookings = map[string]bool{}
		}
		if target.Data.OccupiedBookings == nil {
			target.Data.OccupiedBookings = map[string]bool{}
		}
		if len(target.Data.OccupiedBookings) >= target.Data.Capacity {
			return ErrBookingSlotFull
		}
		spaceID := req.SpaceID
		if spaceID == "" {
			spaceID = bookingType.Data.SpaceID
		}
		entry := dal4bookius.NewBookingEntry(id)
		entry.Data.SpaceID = spaceID
		entry.Data.BookingTypeID = req.BookingTypeID
		entry.Data.BookingPageID = req.BookingPageID
		entry.Data.State = models4bookius.BookingStateConfirmed
		entry.Data.RequestedSlot = req.RequestedSlot
		entry.Data.VisitorName = req.VisitorName
		entry.Data.VisitorEmail = req.VisitorEmail
		entry.Data.VisitorPhone = req.VisitorPhone
		entry.Data.Subject = req.Subject
		entry.Data.Message = req.Message
		entry.Data.CreatedAt = now
		entry.Data.UpdatedAt = now
		if err := tx.Insert(ctx, entry.Record); err != nil {
			return fmt.Errorf("insert booking: %w", err)
		}
		target.Data.OccupiedBookings[id] = true
		if newTarget {
			if err := tx.Insert(ctx, target.Record); err != nil {
				return fmt.Errorf("insert booking slot target: %w", err)
			}
		} else if err := tx.Set(ctx, target.Record); err != nil {
			return fmt.Errorf("update booking slot target: %w", err)
		}
		result = Booking{ID: id, BookingDbo: *entry.Data}
		return nil
	})
	return result, err
}

// GetBooking loads a booking by ID.
func (f *Facade) GetBooking(ctx context.Context, id string) (Booking, error) {
	entry := dal4bookius.NewBookingEntry(id)
	if err := f.db.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return Booking{}, ErrBookingNotFound
		}
		return Booking{}, err
	}
	return Booking{ID: id, BookingDbo: *entry.Data}, nil
}

func bookingSlotTargetKey(bookingTypeID string, slot models4bookius.BookingSlot) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		bookingTypeID,
		slot.Start.UTC().Format(timeKeyLayout),
		slot.End.UTC().Format(timeKeyLayout),
	}, "\x00")))
	return hex.EncodeToString(sum[:])
}

const timeKeyLayout = "2006-01-02T15:04:05.000000000Z"

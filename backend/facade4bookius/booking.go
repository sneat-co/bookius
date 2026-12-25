package facade4bookius

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/const4bookius"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/slugs"
	"github.com/strongo/logus"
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
	// EnforceSlotDuration and EnforceNoOverlap are opt-in booking-time guards.
	// See their doc comments on models4bookius.BookingTypeDbo — in particular
	// why a capacity-1 booking type for a single physical resource wants
	// EnforceNoOverlap on.
	EnforceSlotDuration bool
	EnforceNoOverlap    bool
}

func (r CreateBookingTypeRequest) validate() error {
	if err := ValidateBookingSpaceID(r.SpaceID); err != nil {
		return err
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
	// Rejected here as well as on the record, so a caller is told before any
	// transaction is opened. See BookingTypeDbo.Validate for why the pair is
	// contradictory rather than merely redundant.
	if r.EnforceNoOverlap && r.Capacity > 1 {
		return validation.NewErrBadRequestFieldValue("enforceNoOverlap",
			"cannot be combined with a capacity above 1: the overlap guard already limits the slot to one booking")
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
// The owning space and extension are explicit; no legacy namespace is parsed.
func bookingTypeSlugNamespace(spaceID string) slugs.Namespace {
	return slugs.Namespace{ExtensionID: const4bookius.ExtensionID, Kind: "bookingType", SpaceID: coretypes.SpaceID(spaceID)}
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
		entry := dal4bookius.NewBookingTypeEntry(req.SpaceID, id)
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
		entry.Data.EnforceSlotDuration = req.EnforceSlotDuration
		entry.Data.EnforceNoOverlap = req.EnforceNoOverlap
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

// GetBookingType loads a booking type within its owning space.
func (f *Facade) GetBookingType(ctx context.Context, spaceID, id string) (BookingType, error) {
	if err := ValidateBookingSpaceID(spaceID); err != nil {
		return BookingType{}, err
	}
	entry := dal4bookius.NewBookingTypeEntry(spaceID, id)
	if err := f.db.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return BookingType{}, ErrBookingTypeNotFound
		}
		return BookingType{}, err
	}
	if entry.Data.SpaceID != spaceID {
		return BookingType{}, ErrBookingTypeNotFound
	}
	return BookingType{ID: id, BookingTypeDbo: *entry.Data}, nil
}

// ResolveBookingTypeIDBySlug returns the booking type a (space, slug) pair
// names, checking the loaded target still belongs to the requested space.
//
// This is the way back from ErrBookingTypeSlugTaken. Without it, a caller that
// claimed a slug and then lost the returned id — a crash between the claim and
// recording it, a dropped write, a redeploy mid-provision — could never
// recover: CreateBookingType would refuse the slug forever and the resource
// became permanently unbookable. The claim already stores the target id, so
// the fix is to read it rather than to weaken the uniqueness guarantee.
//
// A released or renamed slug (a tombstone) reports ErrBookingTypeNotFound: the
// slug no longer names a live booking type, and a caller that treated a
// tombstone as provisioned would attach bookings to a type nothing points at.
func (f *Facade) ResolveBookingTypeIDBySlug(ctx context.Context, spaceID, slug string) (string, error) {
	if err := ValidateBookingSpaceID(spaceID); err != nil {
		return "", err
	}
	if strings.TrimSpace(slug) == "" {
		return "", validation.NewErrRequestIsMissingRequiredField("slug")
	}
	info, err := slugs.Resolve(ctx, f.db, bookingTypeSlugNamespace(spaceID), slug)
	if err != nil {
		if slugs.IsSlugNotFound(err) {
			return "", ErrBookingTypeNotFound
		}
		return "", fmt.Errorf("resolve booking type slug: %w", err)
	}
	if info.Tombstoned || info.TargetKind != bookingTypeSlugTargetKind {
		return "", ErrBookingTypeNotFound
	}
	if _, err = f.GetBookingType(ctx, spaceID, info.TargetID); err != nil {
		return "", err
	}
	return info.TargetID, nil
}

// CreateBookingRequest is a customer's request to book against a BookingType.
type VerifiedContact struct {
	UID      string
	Email    string
	Verified bool
}

type CreateBookingRequest struct {
	VerifiedContact *VerifiedContact `json:"-"`
	personalContact bool
	emailHold       bool
	RequestID       string
	calendar        *calendarConnection
	calendarOwner   string
	fingerprint     string
	SpaceID         string
	BookingTypeID   string
	BookingPageID   string
	RequestedSlot   models4bookius.BookingSlot
	// UserID is the signed-in Sneat user making the booking, when there is
	// one. Optional — anonymous visitor bookings remain valid.
	UserID string
	// PartySize is how many people the booking is for. Optional — 0 means
	// unspecified — and must not be negative.
	PartySize    int
	VisitorName  string
	VisitorEmail string
	VisitorPhone string
	Subject      string
	Message      string
}

func (r CreateBookingRequest) validate() error {
	if err := ValidateBookingSpaceID(r.SpaceID); err != nil {
		return err
	}
	if strings.TrimSpace(r.BookingTypeID) == "" {
		return validation.NewErrRequestIsMissingRequiredField("bookingTypeID")
	}
	if err := r.RequestedSlot.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(r.VisitorName) == "" {
		return validation.NewErrRequestIsMissingRequiredField("visitorName")
	}
	// A signed-in booker is identified by UserID, so the visitor email is
	// optional for them — the account already carries their contact details,
	// and demanding it again forces every calling product to collect a detail
	// it does not have. For an anonymous visitor the email is the only way to
	// reach the booker, so it stays required. A supplied email is validated
	// either way.
	if strings.TrimSpace(r.UserID) == "" && strings.TrimSpace(r.VisitorEmail) == "" {
		return validation.NewErrRequestIsMissingRequiredField("visitorEmail")
	}
	if r.VisitorEmail != "" && !strings.Contains(r.VisitorEmail, "@") {
		return validation.NewErrBadRequestFieldValue("visitorEmail", "must be a valid email address")
	}
	if r.PartySize < 0 {
		return validation.NewErrBadRequestFieldValue("partySize", "must not be negative")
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
// The request must have been validated by the caller.
//
// This MVP always confirms a booking immediately when capacity allows,
// regardless of the BookingType's ConfirmationMode; a manual-approval
// workflow (state "requested" not consuming capacity until approved) is
// forward-compatible with the persisted model but out of this task's scope.
func (f *Facade) reserveBooking(ctx context.Context, req CreateBookingRequest) (Booking, error) {
	now := f.now()
	id := f.newID()
	if isPrivateRequestID(req.RequestID) {
		id = calendarBookingID(req)
		if req.fingerprint == "" {
			req.fingerprint = bookingFingerprint(req)
		}
	}
	spaceID := req.SpaceID
	targetKey := bookingSlotTargetKey(req.BookingTypeID, req.RequestedSlot)
	var result Booking
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		// Reset per attempt: RunReadwriteTransaction may invoke this callback
		// more than once, and a lock write left over from an aborted attempt
		// would be applied twice.
		var locks []lockWrite
		bookingType := dal4bookius.NewBookingTypeEntry(req.SpaceID, req.BookingTypeID)
		if err := tx.Get(ctx, bookingType.Record); err != nil {
			if record.IsNotFound(err) {
				return ErrBookingTypeNotFound
			}
			return fmt.Errorf("get booking type: %w", err)
		}
		if bookingType.Data.SpaceID != req.SpaceID {
			return ErrBookingTypeNotFound
		}
		if req.fingerprint != "" {
			existing := dal4bookius.NewBookingEntry(spaceID, id)
			if err := tx.Get(ctx, existing.Record); err == nil {
				if existing.Data.RequestFingerprint != req.fingerprint {
					return ErrCalendarAuth
				}
				result = Booking{ID: id, BookingDbo: *existing.Data}
				return nil
			} else if !record.IsNotFound(err) {
				return err
			}
		}
		var rateRecord record.Record
		if req.emailHold {
			rate := dal4bookius.NewBookingTypeLockEntry(spaceID, "confirmation-"+digest(strings.ToLower(req.VisitorEmail)))
			if err := tx.Get(ctx, rate.Record); err != nil && !record.IsNotFound(err) {
				return err
			}
			if !rate.Data.UpdatedAt.Add(15 * time.Minute).After(now) {
				rate.Data.Seq = 0
				rate.Data.UpdatedAt = now
			}
			if rate.Data.Seq >= 3 {
				return validation.NewErrBadRequestFieldValue("booking", "too many booking requests for this contact; try again later")
			}
			rate.Data.Seq++
			rateRecord = rate.Record
		}
		if bookingType.Data.PublicHandle != "" {
			if !isPublishedSlot(*bookingType.Data, req.RequestedSlot, now) {
				return validation.NewErrBadRequestFieldValue("requestedSlot", "select a published future slot")
			}
			req.RequestedSlot.Timezone = bookingType.Data.Timezone
		}
		var calendarRecord record.Record
		if req.calendar == nil && bookingType.Data.OwnerUserID != "" && !req.emailHold {
			cr := connectionRecord(req.SpaceID, bookingType.Data.OwnerUserID)
			if err := tx.Get(ctx, cr); err != nil && !record.IsNotFound(err) {
				return err
			}
			if cr.Data().(*calendarConnection).Subject != "" {
				return ErrCalendarAuth
			}
		}
		if req.calendar != nil {
			calendarRecord = connectionRecord(req.SpaceID, req.calendarOwner)
			if err := tx.Get(ctx, calendarRecord); err != nil {
				return err
			}
			current := calendarRecord.Data().(*calendarConnection)
			if current.Generation != req.calendar.Generation || current.WriteCalendar != req.calendar.WriteCalendar || current.Disconnecting {
				return ErrCalendarAuth
			}

		}
		// Every read must precede every write (Firestore's rule), so both
		// opt-in guards run here, before anything is inserted.
		if bookingType.Data.EnforceSlotDuration && bookingType.Data.PublicHandle == "" {
			want := time.Duration(bookingType.Data.DurationMinutes) * time.Minute
			if got := req.RequestedSlot.End.Sub(req.RequestedSlot.Start); got != want {
				return validation.NewErrBadRequestFieldValue("requestedSlot",
					fmt.Sprintf("must be exactly %d minutes, got %d", bookingType.Data.DurationMinutes, int(got/time.Minute)))
			}
		}
		if bookingType.Data.EnforceNoOverlap || bookingType.Data.PublicHandle != "" {
			// Read the contention document BEFORE the overlap scan, so this
			// transaction's read set includes it. See takeBookingTypeLock for
			// why the scan alone cannot protect anything.
			lock := dal4bookius.NewBookingTypeLockEntry(req.SpaceID, req.BookingTypeID)
			newLock := false
			if err := tx.Get(ctx, lock.Record); err != nil {
				if !record.IsNotFound(err) {
					return fmt.Errorf("get booking type lock: %w", err)
				}
				newLock = true
				lock.Data.BookingTypeID = req.BookingTypeID
			}
			locks = append(locks, lockWrite{entry: lock, isNew: newLock})

			clash, err := overlappingBooking(ctx, tx, req.SpaceID, req.BookingTypeID, id, req.RequestedSlot, now)
			if err != nil {
				return err
			}
			if clash {
				return ErrBookingSlotFull
			}
		}

		target := dal4bookius.NewBookingSlotTargetEntry(spaceID, targetKey)
		newTarget := false
		if err := tx.Get(ctx, target.Record); err != nil {
			if !record.IsNotFound(err) {
				return fmt.Errorf("get booking slot target: %w", err)
			}
			newTarget = true
			target.Data.BookingTypeID = req.BookingTypeID
			target.Data.Capacity = bookingType.Data.Capacity
		}
		if err := releaseExpiredHolds(ctx, tx, spaceID, target.Data, now); err != nil {
			return err
		}
		if len(target.Data.OccupiedBookings) >= target.Data.Capacity {
			return ErrBookingSlotFull
		}

		entry := dal4bookius.NewBookingEntry(spaceID, id)
		entry.Data.SpaceID = spaceID
		entry.Data.RequestFingerprint = req.fingerprint
		entry.Data.BookingTypeID = req.BookingTypeID
		entry.Data.BookingPageID = req.BookingPageID
		entry.Data.State = models4bookius.BookingStateConfirmed
		if req.calendar != nil && !req.emailHold {
			entry.Data.State = models4bookius.BookingStatePendingCalendar
			entry.Data.CalendarEventID = id
			entry.Data.CalendarGeneration = req.calendar.Generation
			entry.Data.CalendarID = req.calendar.WriteCalendar
			entry.Data.CalendarOwner = req.calendarOwner
			entry.Data.RequestFingerprint = req.fingerprint
			calendarRecord.Data().(*calendarConnection).Pending++
			if err := tx.Set(ctx, calendarRecord); err != nil {
				return err
			}
		}
		if req.emailHold {
			entry.Data.State = models4bookius.BookingStateAwaitingConfirmation
			entry.Data.HoldUntil = now.Add(15 * time.Minute)
			entry.Data.VerificationChannel = "email"
		}
		entry.Data.RequestedSlot = req.RequestedSlot
		entry.Data.UserID = req.UserID
		entry.Data.PartySize = req.PartySize
		entry.Data.VisitorName = req.VisitorName
		entry.Data.VisitorEmail = req.VisitorEmail
		entry.Data.VisitorPhone = req.VisitorPhone
		entry.Data.Subject = req.Subject
		entry.Data.Message = req.Message
		entry.Data.CreatedAt = now
		entry.Data.UpdatedAt = now
		if rateRecord != nil {
			if err := tx.Set(ctx, rateRecord); err != nil {
				return err
			}
		}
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
		// Bump the contention document LAST, after every other write has been
		// queued, so an attempt that fails for any other reason never touches
		// it. The bump is what turns a concurrent overlapping booking into a
		// commit-time abort.
		if err := writeBookingTypeLocks(ctx, tx, locks, now); err != nil {
			return err
		}
		result = Booking{ID: id, BookingDbo: *entry.Data}
		return nil
	})
	return result, err
}

// isPrivateRequestID reports whether a retry identifier is long enough to be
// unguessable, so that it may name a booking.
func isPrivateRequestID(id string) bool { return len(id) >= 32 && len(id) <= 200 }

// isExpiredHold reports whether a booking waited for its email confirmation too
// long to keep occupying its slot.
func isExpiredHold(b *models4bookius.BookingDbo, now time.Time) bool {
	return b.State == models4bookius.BookingStateAwaitingConfirmation && !b.HoldUntil.After(now)
}

// releaseExpiredHolds frees the capacity of holds nobody confirmed in time.
func releaseExpiredHolds(ctx context.Context, tx dal.ReadwriteTransaction, spaceID string, target *models4bookius.BookingSlotTargetDbo, now time.Time) error {
	if target.OccupiedBookings == nil {
		target.OccupiedBookings = map[string]bool{}
	}
	for id := range target.OccupiedBookings {
		held := dal4bookius.NewBookingEntry(spaceID, id)
		if err := tx.Get(ctx, held.Record); err != nil {
			return fmt.Errorf("get booking holding the slot: %w", err)
		}
		if isExpiredHold(held.Data, now) {
			delete(target.OccupiedBookings, id)
		}
	}
	return nil
}

// GetBooking loads a booking within its owning space.
func (f *Facade) GetBooking(ctx context.Context, spaceID, id string) (Booking, error) {
	if err := ValidateBookingSpaceID(spaceID); err != nil {
		return Booking{}, err
	}
	entry := dal4bookius.NewBookingEntry(spaceID, id)
	if err := f.db.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return Booking{}, ErrBookingNotFound
		}
		return Booking{}, err
	}
	if entry.Data.SpaceID != spaceID {
		return Booking{}, ErrBookingNotFound
	}
	return Booking{ID: id, BookingDbo: *entry.Data}, nil
}

func bookingSlotTargetKey(bookingTypeID string, slot models4bookius.BookingSlot) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		bookingTypeID,
		slotKeyTime(slot.Start),
		slotKeyTime(slot.End),
	}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// slotKeyTime truncates to microseconds before formatting: stores keep at
// most microsecond precision, so a slot read back from the database must hash
// to the same key as the in-memory value it was written from. Whole-second
// times (every real slot) format exactly as before, so existing keys stand.
func slotKeyTime(t time.Time) string {
	return t.UTC().Truncate(time.Microsecond).Format(timeKeyLayout)
}

const timeKeyLayout = "2006-01-02T15:04:05.000000000Z"

// CancelBooking cancels a booking and hands its slot back to the capacity
// authority in the same transaction.
//
// Releasing capacity is the point: a cancellation that only flipped State
// would keep the slot occupied forever, and the venue would silently lose
// inventory until someone was turned away from a visibly empty table.
//
// Idempotent. Cancelling an already-cancelled booking is a no-op — it must not
// release the slot a second time, because by then another booking may
// legitimately hold it and a blind release would evict them.
func (f *Facade) CancelBooking(ctx context.Context, spaceID, id string) error {
	if err := ValidateBookingSpaceID(spaceID); err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" {
		return validation.NewErrRequestIsMissingRequiredField("id")
	}
	now := f.now()
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		// Firestore requires every read in a transaction to precede every
		// write, so both records are loaded before anything is written.
		entry := dal4bookius.NewBookingEntry(spaceID, id)
		if err := tx.Get(ctx, entry.Record); err != nil {
			if record.IsNotFound(err) {
				return ErrBookingNotFound
			}
			return fmt.Errorf("get booking: %w", err)
		}
		if entry.Data.SpaceID != spaceID {
			return ErrBookingNotFound
		}
		if entry.Data.State == models4bookius.BookingStateCancelled {
			return nil
		}
		if entry.Data.CalendarEventID != "" {
			return ErrCalendarPending
		}

		targetKey := bookingSlotTargetKey(entry.Data.BookingTypeID, entry.Data.RequestedSlot)
		target := dal4bookius.NewBookingSlotTargetEntry(spaceID, targetKey)
		releaseSlot := true
		if err := tx.Get(ctx, target.Record); err != nil {
			if !record.IsNotFound(err) {
				return fmt.Errorf("get booking slot target: %w", err)
			}
			// A CONFIRMED booking whose capacity target has vanished is a bug
			// state, not a routine one: CreateBooking writes the two records in
			// one transaction, so the only ways here are a lost write, a bad
			// migration, or a deletion behind the facade's back. The
			// cancellation still succeeds — the caller asked for this booking to
			// be cancelled and it is — but it must not pass silently, because
			// the same corruption means capacity is being counted wrong for
			// every other booking on this slot.
			logus.Errorf(ctx, "bookius: booking %s is confirmed but its slot target %s is missing; capacity accounting for booking type %s is corrupt",
				id, targetKey, entry.Data.BookingTypeID)
			releaseSlot = false
		}
		if releaseSlot {
			if _, held := target.Data.OccupiedBookings[id]; !held {
				// Same bug state, one level in: the target exists but has
				// forgotten a booking that is still confirmed, so its occupancy
				// count is short and the slot will oversell.
				logus.Errorf(ctx, "bookius: slot target %s does not hold confirmed booking %s; occupancy for booking type %s is undercounted",
					targetKey, id, entry.Data.BookingTypeID)
				releaseSlot = false
			}
		}

		entry.Data.State = models4bookius.BookingStateCancelled
		entry.Data.UpdatedAt = now
		if err := tx.Set(ctx, entry.Record); err != nil {
			return fmt.Errorf("update booking: %w", err)
		}
		if !releaseSlot {
			return nil
		}
		delete(target.Data.OccupiedBookings, id)
		if err := tx.Set(ctx, target.Record); err != nil {
			return fmt.Errorf("release booking slot target: %w", err)
		}
		return nil
	})
}

// ListBookingsByUser returns the live bookings a signed-in user is responsible
// for, across booking types, ordered by slot start.
//
// Cancelled bookings are excluded: this answers "my reservations", and a
// cancelled booking is not one. An empty userID matches nothing — it must
// never collect the anonymous visitor bookings that carry no user at all.
func (f *Facade) ListBookingsByUser(ctx context.Context, spaceID, userID string) ([]Booking, error) {
	if err := ValidateBookingSpaceID(spaceID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(userID) == "" {
		return nil, nil
	}
	return f.listBookings(ctx, spaceID, func(b *models4bookius.BookingDbo) bool {
		return b.UserID == userID
	})
}

// ListBookingsForSlotRange returns the live bookings against one booking type
// whose slot starts within [from, to), ordered by slot start. This is the
// availability read: with one booking type per bookable resource, it answers
// "what is already booked on this table today".
//
// Cancelled bookings are excluded because they no longer occupy the resource.
func (f *Facade) ListBookingsForSlotRange(ctx context.Context, spaceID, bookingTypeID string, from, to time.Time) ([]Booking, error) {
	if err := ValidateBookingSpaceID(spaceID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(bookingTypeID) == "" {
		return nil, validation.NewErrRequestIsMissingRequiredField("bookingTypeID")
	}
	return f.listBookings(ctx, spaceID, func(b *models4bookius.BookingDbo) bool {
		if b.BookingTypeID != bookingTypeID {
			return false
		}
		start := b.RequestedSlot.Start
		return !start.Before(from) && start.Before(to)
	})
}

// ListBookingsForSlotRangeByTypes is ListBookingsForSlotRange for a set of
// booking types at once, ordered by slot start.
//
// It exists because the single-type call costs a full collection scan (see
// listBookings), so a caller asking "what is booked across my twelve tables
// today" paid for twelve scans of the same collection to build one view. One
// scan answers all of them. An empty or nil set matches nothing rather than
// everything — "no resources" must never silently mean "every resource".
func (f *Facade) ListBookingsForSlotRangeByTypes(
	ctx context.Context, spaceID string, bookingTypeIDs []string, from, to time.Time,
) ([]Booking, error) {
	if err := ValidateBookingSpaceID(spaceID); err != nil {
		return nil, err
	}
	if len(bookingTypeIDs) == 0 {
		return nil, nil
	}
	wanted := make(map[string]bool, len(bookingTypeIDs))
	for _, id := range bookingTypeIDs {
		if strings.TrimSpace(id) != "" {
			wanted[id] = true
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	return f.listBookings(ctx, spaceID, func(b *models4bookius.BookingDbo) bool {
		if !wanted[b.BookingTypeID] {
			return false
		}
		start := b.RequestedSlot.Start
		return !start.Before(from) && start.Before(to)
	})
}

// listBookings reads the bookings collection and returns the live ones matching
// keep, ordered by slot start.
//
// It filters in Go rather than issuing field queries, matching
// ListEnabledVendorBots: it needs no composite Firestore index deployed ahead
// of it, which the fleet does not reliably do. That trade is fine at venue
// scale and should be revisited with a real index if the collection grows.
func (f *Facade) listBookings(ctx context.Context, spaceID string, keep func(*models4bookius.BookingDbo) bool) ([]Booking, error) {
	return listBookingsWith(ctx, f.db, spaceID, keep)
}

// lockWrite is a contention document this attempt has read and must bump.
type lockWrite struct {
	entry dal4bookius.BookingTypeLockEntry
	isNew bool
}

// writeBookingTypeLocks performs the real mutation that makes concurrent
// overlapping bookings collide.
//
// # Why a lock document exists at all
//
// The obvious reading of CreateBooking is that the overlap scan runs "inside
// the transaction" and therefore serializes racing writers. That is NOT true on
// Firestore, and the code used to claim it. dalgo's Firestore adapter builds
// its transaction as transaction{db, tx, QueryExecutor: db.QueryExecutor},
// where db.QueryExecutor closes over the plain *firestore.Client
// (dalgo2firestore database.go NewDatabase → reader.go newFirestoreReader).
// No transaction is ever threaded into a query, so ExecuteQuery inside a
// transaction is an ordinary non-transactional read and contributes NOTHING to
// the transaction's read set.
//
// The consequence is a classic phantom: two callers booking DIFFERENT but
// overlapping windows on the same booking type write different booking
// documents and different slot-target documents. They share no written
// document, so neither aborts, and both commit — exactly the double booking
// the guard exists to prevent. (Two callers on the IDENTICAL window are safe
// without this, because they contend on the same BookingSlotTargetDbo.)
//
// Reading and then really mutating one document per booking type gives every
// writer on that booking type something to collide over. The loser's commit is
// rejected, the SDK re-runs the callback against a fresh snapshot, the overlap
// scan then sees the winner's committed booking, and the retry refuses with
// ErrBookingSlotFull.
//
// Note this is deliberately NOT an attempt to make the scan transactional. The
// scan is an unfiltered space-local collection read; enrolling it in a transaction
// would put every booking in that space into one read set and make the whole
// space contend on a single hot path.
func writeBookingTypeLocks(ctx context.Context, tx dal.ReadwriteTransaction, locks []lockWrite, now time.Time) error {
	for _, l := range locks {
		l.entry.Data.Seq++
		l.entry.Data.UpdatedAt = now
		if l.isNew {
			if err := tx.Insert(ctx, l.entry.Record); err != nil {
				return fmt.Errorf("insert booking type lock: %w", err)
			}
			continue
		}
		if err := tx.Set(ctx, l.entry.Record); err != nil {
			return fmt.Errorf("update booking type lock: %w", err)
		}
	}
	return nil
}

// overlappingBooking reports whether any live booking on this booking type
// other than ownID already covers part of the requested window.
//
// This read does NOT join the transaction's read set on Firestore — see
// writeBookingTypeLocks for why, and for the contention document that makes the
// guard safe anyway. It is passed the transaction regardless, so that a backend
// which does route transactional queries (dalgo2memory does) gets the stronger
// guarantee for free.
//
// COST: like every other read in this package it filters in Go over a full
// collection scan rather than by field query, so no composite index has to be
// deployed ahead of it — the trade recorded on listBookings. That is fine at
// venue scale and gets worse linearly with total bookings across all booking
// types. FOLLOW-UP: narrow this to a bookingTypeID + slot-range query once the
// fleet can reliably deploy the composite index it needs; that is a known gap
// today, which is why it is not done here.
func overlappingBooking(
	ctx context.Context, tx dal.ReadwriteTransaction, spaceID, bookingTypeID, ownID string, slot models4bookius.BookingSlot, now time.Time,
) (bool, error) {
	clashes, err := listBookingsWith(ctx, tx, spaceID, func(b *models4bookius.BookingDbo) bool {
		if b.BookingTypeID != bookingTypeID {
			return false
		}
		// Half-open [start, end): windows that merely touch do not overlap, so
		// an 18:00-21:00 hold leaves 21:00 free.
		return !isExpiredHold(b, now) && b.RequestedSlot.Start.Before(slot.End) && slot.Start.Before(b.RequestedSlot.End)
	})
	if err != nil {
		return false, fmt.Errorf("check overlapping bookings: %w", err)
	}
	return slices.ContainsFunc(clashes, func(b Booking) bool { return b.ID != ownID }), nil
}

func listBookingsWith(
	ctx context.Context, executor dal.QueryExecutor, spaceID string, keep func(*models4bookius.BookingDbo) bool,
) ([]Booking, error) {
	q := dal.From(dal.NewCollectionRef(const4bookius.BookingsCollection, "", dal4bookius.BookingRootKey(spaceID))).
		NewQuery().
		SelectIntoRecord(func() record.Record {
			return record.NewRecordWithData(
				record.NewIncompleteKey(const4bookius.BookingsCollection, reflect.String, dal4bookius.BookingRootKey(spaceID)),
				new(models4bookius.BookingDbo),
			).SetError(nil)
		})
	records, err := dal.ExecuteQueryAndReadAllToRecords(ctx, q, executor)
	if err != nil {
		return nil, err
	}
	var out []Booking
	for _, rec := range records {
		dbo, _ := rec.Data().(*models4bookius.BookingDbo)
		if dbo != nil && dbo.SpaceID != spaceID {
			return nil, fmt.Errorf("booking owner does not match collection scope")
		}
		if dbo == nil || dbo.State == models4bookius.BookingStateCancelled || !keep(dbo) {
			continue
		}
		id, _ := rec.Key().ID.(string)
		out = append(out, Booking{ID: id, BookingDbo: *dbo})
	}
	slices.SortStableFunc(out, func(a, b Booking) int {
		return a.RequestedSlot.Start.Compare(b.RequestedSlot.Start)
	})
	return out, nil
}

// ValidateBookingSpaceID rejects malformed ownership selectors before any storage access.
func ValidateBookingSpaceID(spaceID string) error {
	if strings.TrimSpace(spaceID) == "" {
		return validation.NewErrRequestIsMissingRequiredField("spaceID")
	}
	if err := dal4bookius.ValidateBookingSpaceID(spaceID); err != nil {
		return validation.NewErrBadRequestFieldValue("spaceID", err.Error())
	}
	return nil
}

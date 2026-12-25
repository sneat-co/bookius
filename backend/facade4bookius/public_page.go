package facade4bookius

import (
	"context"
	"errors"
	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/googlecalendar"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/strongo/validation"
	"regexp"
	"slices"
	"strings"
	"time"
)

var ErrPublicPageNotFound = errors.New("booking page not found")
var ErrHandleTaken = errors.New("handle belongs to another owner")
var handlePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{2,39}$`)

type publicHandle struct {
	SpaceID     string `firestore:"spaceID"`
	OwnerUserID string `firestore:"ownerUserID"`
}

// Global routing index only; availability and bookings stay under the owning space.
func handleRecord(handle string) record.Record {
	return record.NewRecordWithData(record.NewKeyWithParentAndID(record.NewKeyWithID("ext", "bookius"), "handles", handle), &publicHandle{})
}
func personalTypeID(handle string) string { return "personal-" + handle }

type PublishPublicPageRequest struct {
	SpaceID         string                       `json:"spaceID"`
	Handle          string                       `json:"handle"`
	DisplayName     string                       `json:"displayName"`
	DurationMinutes int                          `json:"durationMinutes"`
	Timezone        string                       `json:"timezone"`
	Slots           []models4bookius.BookingSlot `json:"slots"`
}

type PublicPage struct {
	CalendarConnected        bool                         `json:"calendarConnected"`
	EmailConfirmationEnabled bool                         `json:"emailConfirmationEnabled"`
	DurationOptions          []int                        `json:"durationOptions"`
	Handle                   string                       `json:"handle"`
	DisplayName              string                       `json:"displayName"`
	DurationMinutes          int                          `json:"durationMinutes"`
	Timezone                 string                       `json:"timezone"`
	Slots                    []models4bookius.BookingSlot `json:"slots"`
}

func (f *Facade) PublishPublicPage(ctx context.Context, owner string, req PublishPublicPageRequest) error {
	req.Handle = strings.ToLower(strings.TrimSpace(req.Handle))
	if err := ValidateBookingSpaceID(req.SpaceID); err != nil {
		return err
	}
	if owner == "" || !handlePattern.MatchString(req.Handle) || strings.TrimSpace(req.DisplayName) == "" || len(req.DisplayName) > 120 || req.DurationMinutes < 5 || req.DurationMinutes > 480 || len(req.Slots) > 100 {
		return validation.NewErrBadRequestFieldValue("page", "invalid owner, handle, name, duration or number of slots")
	}
	if _, err := time.LoadLocation(req.Timezone); err != nil {
		return validation.NewErrBadRequestFieldValue("timezone", "use an IANA timezone")
	}
	for i, slot := range req.Slots {
		if !slot.Start.After(f.now()) || slot.End.Sub(slot.Start) != time.Duration(req.DurationMinutes)*time.Minute {
			return validation.NewErrBadRequestFieldValue("slots", "slots must be future times with the selected duration")
		}
		for _, previous := range req.Slots[:i] {
			if slot.Start.Before(previous.End) && previous.Start.Before(slot.End) {
				return validation.NewErrBadRequestFieldValue("slots", "slots must not overlap")
			}
		}
		req.Slots[i].Timezone = req.Timezone
	}
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		ownerRecord := record.NewRecordWithData(record.NewKeyWithParentAndID(record.NewKeyWithID("ext", "bookius"), "owners", owner), &struct {
			Handle string `firestore:"handle"`
		}{})
		if err := tx.Get(ctx, ownerRecord); err != nil && !record.IsNotFound(err) {
			return err
		}
		ownerPage := ownerRecord.Data().(*struct {
			Handle string `firestore:"handle"`
		})
		if ownerPage.Handle != "" && ownerPage.Handle != req.Handle {
			return ErrHandleTaken
		}
		h := handleRecord(req.Handle)
		if err := tx.Get(ctx, h); err != nil && !record.IsNotFound(err) {
			return err
		}
		existing := h.Data().(*publicHandle)
		if existing.OwnerUserID != "" && (existing.OwnerUserID != owner || existing.SpaceID != req.SpaceID) {
			return ErrHandleTaken
		}
		typ := dal4bookius.NewBookingTypeEntry(req.SpaceID, personalTypeID(req.Handle))
		if err := tx.Get(ctx, typ.Record); err != nil && !record.IsNotFound(err) {
			return err
		}
		if typ.Data.OwnerUserID != "" && typ.Data.OwnerUserID != owner {
			return ErrHandleTaken
		}
		created := typ.Data.CreatedAt
		if created.IsZero() {
			created = f.now()
		}
		*typ.Data = models4bookius.BookingTypeDbo{SpaceID: req.SpaceID, Title: strings.TrimSpace(req.DisplayName), Slug: personalTypeID(req.Handle), PublicHandle: req.Handle, OwnerUserID: owner, Timezone: req.Timezone, AllowedSlots: req.Slots, DurationMinutes: req.DurationMinutes, TargetKind: "person", ConfirmationMode: models4bookius.BookingConfirmationAutomatic, Visibility: models4bookius.BookingVisibilityPublic, Capacity: 1, EnforceSlotDuration: true, EnforceNoOverlap: true, CreatedAt: created, UpdatedAt: f.now()}
		ownerPage.Handle = req.Handle
		if err := tx.Set(ctx, ownerRecord); err != nil {
			return err
		}
		*existing = publicHandle{SpaceID: req.SpaceID, OwnerUserID: owner}
		if err := tx.Set(ctx, h); err != nil {
			return err
		}
		return tx.Set(ctx, typ.Record)
	})
}

func (f *Facade) publicType(ctx context.Context, handle string) (BookingType, error) {
	if !handlePattern.MatchString(handle) {
		return BookingType{}, ErrPublicPageNotFound
	}
	h := handleRecord(handle)
	if err := f.db.Get(ctx, h); err != nil {
		if record.IsNotFound(err) {
			return BookingType{}, ErrPublicPageNotFound
		}
		return BookingType{}, err
	}
	p := h.Data().(*publicHandle)
	typ, err := f.GetBookingType(ctx, p.SpaceID, personalTypeID(handle))
	if err != nil {
		return BookingType{}, err
	}
	if typ.PublicHandle != handle || typ.OwnerUserID != p.OwnerUserID {
		return BookingType{}, ErrPublicPageNotFound
	}
	return typ, nil
}
func (f *Facade) GetPublicPage(ctx context.Context, handle string, requestedDuration ...int) (PublicPage, error) {
	typ, err := f.publicType(ctx, handle)
	if err != nil {
		return PublicPage{}, err
	}
	duration := typ.DurationMinutes
	if len(requestedDuration) > 0 && requestedDuration[0] != 0 {
		duration = requestedDuration[0]
	}
	if !publicDurationAllowed(typ.BookingTypeDbo, duration) {
		return PublicPage{}, validation.NewErrBadRequestFieldValue("durationMinutes", "select a supported duration")
	}
	page := PublicPage{EmailConfirmationEnabled: f.confirmationEmail != nil, Handle: handle, DisplayName: typ.Title, DurationMinutes: duration, DurationOptions: publicDurationOptions(typ.BookingTypeDbo), Timezone: typ.Timezone, Slots: []models4bookius.BookingSlot{}}
	now := f.now()
	bookings, err := f.listBookings(ctx, typ.SpaceID, func(b *models4bookius.BookingDbo) bool {
		return b.BookingTypeID == typ.ID && !isExpiredHold(b, now)
	})
	if err != nil {
		return PublicPage{}, err
	}
	allSlots := publicSlots(typ.BookingTypeDbo, duration)
	slots := make([]models4bookius.BookingSlot, 0, len(allSlots))
	for _, slot := range allSlots {
		if slot.Start.After(now) {
			slots = append(slots, slot)
		}
	}
	var busy []googlecalendar.Interval
	if len(slots) > 0 && typ.OwnerUserID != "" {
		c, e := f.loadConnection(ctx, typ.SpaceID, typ.OwnerUserID)
		if e != nil {
			return PublicPage{}, e
		}
		page.CalendarConnected = c.Subject != ""
		busy, e = f.calendarBusy(ctx, typ, c, slots[0].Start, slots[len(slots)-1].End)
		if e != nil {
			return PublicPage{}, e
		}
	}
	for _, slot := range slots {
		occupied := conflictsCalendar(slot, busy) || slices.ContainsFunc(bookings, func(b Booking) bool {
			return b.RequestedSlot.Start.Before(slot.End) && slot.Start.Before(b.RequestedSlot.End)
		})
		if !occupied {
			page.Slots = append(page.Slots, slot)
		}
	}
	return page, nil
}
func (f *Facade) CreatePublicBooking(ctx context.Context, handle string, req CreateBookingRequest) (Booking, error) {
	typ, err := f.publicType(ctx, handle)
	if err != nil {
		return Booking{}, err
	}
	req.SpaceID = typ.SpaceID
	req.BookingTypeID = typ.ID
	req.BookingPageID = handle
	return f.CreateBooking(ctx, req)
}
func (f *Facade) OwnerBookings(ctx context.Context, owner, handle string) ([]Booking, error) {
	typ, err := f.publicType(ctx, handle)
	if err != nil {
		return nil, err
	}
	if owner == "" || typ.OwnerUserID != owner {
		return nil, ErrHandleTaken
	}
	return f.listBookings(ctx, typ.SpaceID, func(b *models4bookius.BookingDbo) bool { return b.BookingTypeID == typ.ID })
}

// Public personal pages offer these meeting lengths. Retain a legacy published
// default as well so existing clients and profiles keep their original contract.
func publicDurationOptions(typ models4bookius.BookingTypeDbo) []int {
	options := []int{10, 15, 20, 30, 60}
	if slices.Contains(options, typ.DurationMinutes) {
		return options
	}
	return append(options, typ.DurationMinutes)
}
func publicDurationAllowed(typ models4bookius.BookingTypeDbo, duration int) bool {
	return duration > 0 && slices.Contains(publicDurationOptions(typ), duration)
}

// isPublishedSlot reports whether slot is one the page offers and has not begun.
func isPublishedSlot(typ models4bookius.BookingTypeDbo, slot models4bookius.BookingSlot, now time.Time) bool {
	return slot.Start.After(now) && slices.ContainsFunc(
		publicSlots(typ, int(slot.End.Sub(slot.Start)/time.Minute)),
		func(published models4bookius.BookingSlot) bool {
			return published.Start.Equal(slot.Start) && published.End.Equal(slot.End)
		})
}

// Adjacent legacy slots describe continuous published availability. Generate
// starts at duration-sized steps anchored to each window, never across gaps.
func publicSlots(typ models4bookius.BookingTypeDbo, duration int) []models4bookius.BookingSlot {
	if !publicDurationAllowed(typ, duration) {
		return nil
	}
	slots := slices.SortedFunc(slices.Values(typ.AllowedSlots), func(a, b models4bookius.BookingSlot) int { return a.Start.Compare(b.Start) })
	var windows []models4bookius.BookingSlot
	for _, slot := range slots {
		if len(windows) > 0 && !slot.Start.After(windows[len(windows)-1].End) {
			if slot.End.After(windows[len(windows)-1].End) {
				windows[len(windows)-1].End = slot.End
			}
		} else {
			windows = append(windows, slot)
		}
	}
	var result []models4bookius.BookingSlot
	step := time.Duration(duration) * time.Minute
	for _, window := range windows {
		for start := window.Start; !start.Add(step).After(window.End); start = start.Add(step) {
			result = append(result, models4bookius.BookingSlot{Start: start, End: start.Add(step), Timezone: typ.Timezone})
		}
	}
	return result
}

package dal4bookius

import (
	"errors"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/const4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/slugs"
)

// BookingTypeEntry is a booking-type record with its ID and dalgo key.
type BookingTypeEntry = record.DataWithID[string, *models4bookius.BookingTypeDbo]

// BookingEntry is a single booking record with its ID and dalgo key.
type BookingEntry = record.DataWithID[string, *models4bookius.BookingDbo]

// BookingSlotTargetEntry is the capacity-authority entry for one
// (bookingTypeID, exact requested slot) pair.
type BookingSlotTargetEntry = record.DataWithID[string, *models4bookius.BookingSlotTargetDbo]

// NewBookingTypeEntry builds an empty booking-type entry for the given ID.
func NewBookingTypeEntry(spaceID, id string) BookingTypeEntry {
	return newEntry(id, spaceID+":"+id, record.NewKeyWithParentAndID(BookingRootKey(spaceID), const4bookius.BookingTypesCollection, id), new(models4bookius.BookingTypeDbo))
}

// NewBookingEntry builds an empty booking entry for the given ID.
func NewBookingEntry(spaceID, id string) BookingEntry {
	return newEntry(id, spaceID+":"+id, record.NewKeyWithParentAndID(BookingRootKey(spaceID), const4bookius.BookingsCollection, id), new(models4bookius.BookingDbo))
}

// NewBookingSlotTargetEntry builds an empty slot-target entry for the given
// composite key (see BookingSlotTargetKey).
func NewBookingSlotTargetEntry(spaceID, compositeKey string) BookingSlotTargetEntry {
	return newEntry(compositeKey, spaceID+":"+compositeKey, record.NewKeyWithParentAndID(BookingRootKey(spaceID), const4bookius.BookingSlotTargetsCollection, compositeKey), new(models4bookius.BookingSlotTargetDbo))
}

// BookingTypeLockEntry is the per-booking-type contention entry.
type BookingTypeLockEntry = record.DataWithID[string, *models4bookius.BookingTypeLockDbo]

// NewBookingTypeLockEntry builds the contention entry for one booking type.
func NewBookingTypeLockEntry(spaceID, bookingTypeID string) BookingTypeLockEntry {
	return newEntry(bookingTypeID, spaceID+":"+bookingTypeID, record.NewKeyWithParentAndID(BookingRootKey(spaceID), const4bookius.BookingTypeLocksCollection, bookingTypeID), new(models4bookius.BookingTypeLockDbo))
}

// BookingRootKey owns business bookings, occupancy and locks within one space.
func BookingRootKey(spaceID string) *record.Key {
	if err := ValidateBookingSpaceID(spaceID); err != nil {
		panic(err)
	}
	return record.NewKeyWithParentAndID(record.NewKeyWithID("spaces", spaceID), "ext", const4bookius.ExtensionID)
}

// ValidateBookingSpaceID applies the platform's existing space-segment rules,
// while retaining older safe identifiers such as space-1.
func ValidateBookingSpaceID(spaceID string) error {
	if spaceID == "" {
		return errors.New("spaceID is required")
	}
	return slugs.ValidateNamespace(slugs.Namespace{ExtensionID: const4bookius.ExtensionID, Kind: "bookingType", SpaceID: coretypes.SpaceID(spaceID)})
}

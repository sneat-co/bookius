package dal4bookius

import (
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/const4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
)

// BookingTypeEntry is a booking-type record with its ID and dalgo key.
type BookingTypeEntry = record.DataWithID[string, *models4bookius.BookingTypeDbo]

// BookingTypeSlugEntry is the (spaceID, slug) uniqueness claim entry.
type BookingTypeSlugEntry = record.DataWithID[string, *models4bookius.BookingTypeSlugDbo]

// BookingEntry is a single booking record with its ID and dalgo key.
type BookingEntry = record.DataWithID[string, *models4bookius.BookingDbo]

// BookingSlotTargetEntry is the capacity-authority entry for one
// (bookingTypeID, exact requested slot) pair.
type BookingSlotTargetEntry = record.DataWithID[string, *models4bookius.BookingSlotTargetDbo]

// NewBookingTypeEntry builds an empty booking-type entry for the given ID.
func NewBookingTypeEntry(id string) (entry BookingTypeEntry) {
	key := record.NewKeyWithID(const4bookius.BookingTypesCollection, id)
	entry.ID, entry.FullID, entry.Key = id, id, key
	entry.Data = new(models4bookius.BookingTypeDbo)
	entry.Record = record.NewRecordWithData(key, entry.Data)
	return
}

// NewBookingTypeSlugEntry builds an empty slug-claim entry for the given
// composite key (see BookingTypeSlugKey).
func NewBookingTypeSlugEntry(compositeKey string) (entry BookingTypeSlugEntry) {
	key := record.NewKeyWithID(const4bookius.BookingTypeSlugsCollection, compositeKey)
	entry.ID, entry.FullID, entry.Key = compositeKey, compositeKey, key
	entry.Data = new(models4bookius.BookingTypeSlugDbo)
	entry.Record = record.NewRecordWithData(key, entry.Data)
	return
}

// NewBookingEntry builds an empty booking entry for the given ID.
func NewBookingEntry(id string) (entry BookingEntry) {
	key := record.NewKeyWithID(const4bookius.BookingsCollection, id)
	entry.ID, entry.FullID, entry.Key = id, id, key
	entry.Data = new(models4bookius.BookingDbo)
	entry.Record = record.NewRecordWithData(key, entry.Data)
	return
}

// NewBookingSlotTargetEntry builds an empty slot-target entry for the given
// composite key (see BookingSlotTargetKey).
func NewBookingSlotTargetEntry(compositeKey string) (entry BookingSlotTargetEntry) {
	key := record.NewKeyWithID(const4bookius.BookingSlotTargetsCollection, compositeKey)
	entry.ID, entry.FullID, entry.Key = compositeKey, compositeKey, key
	entry.Data = new(models4bookius.BookingSlotTargetDbo)
	entry.Record = record.NewRecordWithData(key, entry.Data)
	return
}

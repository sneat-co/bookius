package const4bookius

// ExtensionID is the Bookius extension/module ID.
const ExtensionID = "bookius"

// Top-level dalgo collections.
const (
	// VendorBotsCollection holds vendor bot registration records.
	// Records are keyed by the bot's Code (Telegram username without @).
	VendorBotsCollection = "bookiusVendorBots"
	// CompetitionEntryTargetsCollection is Bookius' single capacity authority
	// for Book Online competition entries.
	CompetitionEntryTargetsCollection      = "bookiusCompetitionEntryTargets"
	CompetitionEntryReservationsCollection = "bookiusCompetitionEntryReservations"
	CompetitionEntryRequestsCollection     = "bookiusCompetitionEntryRequests"
	CompetitionEntryCommandsCollection     = "bookiusCompetitionEntryCommands"
	CompetitionEntrySettlementsCollection  = "bookiusCompetitionEntrySettlements"

	// BookingTypesCollection holds bookable-offering definitions
	// (e.g. "Table for 4, Monday board games night").
	//
	// The (spaceID, slug) uniqueness index that used to live here as a
	// dedicated BookingTypeSlugsCollection has been migrated onto the shared
	// github.com/sneat-co/sneat-go-core/slugs package, namespaced
	// "bookius:bookingType:<spaceID>" — see facade4bookius.CreateBookingType.
	BookingTypesCollection = "bookiusBookingTypes"
	// BookingsCollection holds individual booking records.
	BookingsCollection = "bookiusBookings"
	// BookingSlotTargetsCollection is Bookius' capacity authority for booking
	// slots: one document per (bookingTypeID, exact requested slot), holding
	// the live occupancy that CreateBooking checks and updates atomically.
	BookingSlotTargetsCollection = "bookiusBookingSlotTargets"
)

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
	BookingTypesCollection = "bookiusBookingTypes"
	// BookingTypeSlugsCollection is the atomic (spaceID, slug) uniqueness index
	// for booking types: a composite-key document, never queried, only
	// inserted-or-conflicts inside the same transaction as the type itself.
	BookingTypeSlugsCollection = "bookiusBookingTypeSlugs"
	// BookingsCollection holds individual booking records.
	BookingsCollection = "bookiusBookings"
	// BookingSlotTargetsCollection is Bookius' capacity authority for booking
	// slots: one document per (bookingTypeID, exact requested slot), holding
	// the live occupancy that CreateBooking checks and updates atomically.
	BookingSlotTargetsCollection = "bookiusBookingSlotTargets"
)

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
)

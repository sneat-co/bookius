package models4bookius

import (
	"time"

	bookiusdto "github.com/sneat-co/sneat-ext-contracts/bookius/dto4bookius"
)

// CompetitionEntryTargetDbo is Bookius' sole durable capacity counter. The
// map is the atomic one-booking-per-target-and-entry uniqueness index.
type CompetitionEntryTargetDbo struct {
	Capacity          int               `json:"capacity" firestore:"capacity"`
	ActiveReservation map[string]string `json:"activeReservation" firestore:"activeReservation"`
	// OccupiedReservation counts held, checkout-ready and confirmed bookings.
	OccupiedReservation map[string]string `json:"occupiedReservation" firestore:"occupiedReservation"`
	// HeldReservation is retained while commands transition incrementally to
	// OccupiedReservation; it is removed once all command tests use occupancy.
	HeldReservation map[string]string `json:"heldReservation,omitempty" firestore:"heldReservation,omitempty"`
}

type CompetitionEntryRequestDbo struct {
	ReservationID string `json:"reservationID" firestore:"reservationID"`
	Fingerprint   string `json:"fingerprint" firestore:"fingerprint"`
}

// CompetitionEntrySettlementReceiptDbo records a processed settlement. It stays
// incomplete while the payment it reports still has to be refunded.
type CompetitionEntrySettlementReceiptDbo struct {
	Fingerprint string `json:"fingerprint" firestore:"fingerprint"`
	Completed   bool   `json:"completed" firestore:"completed"`
	// RefundReference is set for an extra payment: one that did not confirm the
	// entry and is refunded on its own. Receipts of extra payments stored before
	// this field existed lack it: theirs was written over the RefundReference of
	// the reservation, the latest one winning.
	RefundReference string `json:"refundReference,omitempty" firestore:"refundReference,omitempty"`
}

type CompetitionEntryCancellationAuditDbo struct {
	CommandID                string    `json:"commandID" firestore:"commandID"`
	Origin                   string    `json:"origin" firestore:"origin"`
	ActorReference           string    `json:"actorReference" firestore:"actorReference"`
	ActorAuthorityEvidence   string    `json:"actorAuthorityEvidence" firestore:"actorAuthorityEvidence"`
	Reason                   string    `json:"reason" firestore:"reason"`
	CurrentTournamentVersion uint32    `json:"currentTournamentVersion" firestore:"currentTournamentVersion"`
	RegistrationLocked       bool      `json:"registrationLocked" firestore:"registrationLocked"`
	RefundAuthorized         bool      `json:"refundAuthorized" firestore:"refundAuthorized"`
	AuthoriserReference      string    `json:"authoriserReference,omitempty" firestore:"authoriserReference,omitempty"`
	AuthorityEvidence        string    `json:"authorityEvidence" firestore:"authorityEvidence"`
	ValidatedAt              time.Time `json:"validatedAt" firestore:"validatedAt"`
}

// CompetitionEntryReservationDbo persists only opaque provider references,
// never payment credentials. Settlement and command IDs make delivery replay
// safe without relying on browser state.
type CompetitionEntryReservationDbo struct {
	Reservation        bookiusdto.CompetitionEntryReservation `json:"reservation" firestore:"reservation"`
	PayerReference     string                                 `json:"payerReference" firestore:"payerReference"`
	TargetID           string                                 `json:"targetID" firestore:"targetID"`
	RequiresApproval   bool                                   `json:"requiresApproval" firestore:"requiresApproval"`
	RegistrationLocked bool                                   `json:"registrationLocked" firestore:"registrationLocked"`
	CheckoutAttemptID  string                                 `json:"checkoutAttemptID,omitempty" firestore:"checkoutAttemptID,omitempty"`
	ChargeReference    string                                 `json:"chargeReference,omitempty" firestore:"chargeReference,omitempty"`
	CheckoutURL        string                                 `json:"checkoutURL,omitempty" firestore:"checkoutURL,omitempty"`
	// RefundReference refunds the payment that confirmed the entry. In records
	// stored before receipts had their own it may be that of an extra payment.
	RefundReference       string                                          `json:"refundReference,omitempty" firestore:"refundReference,omitempty"`
	CheckoutLastError     string                                          `json:"checkoutLastError,omitempty" firestore:"checkoutLastError,omitempty"`
	ConfirmationLastError string                                          `json:"confirmationLastError,omitempty" firestore:"confirmationLastError,omitempty"`
	RefundLastError       string                                          `json:"refundLastError,omitempty" firestore:"refundLastError,omitempty"`
	SettlementReceipts    map[string]CompetitionEntrySettlementReceiptDbo `json:"settlementReceipts,omitempty" firestore:"settlementReceipts,omitempty"`
	SettlementIDs         map[string]bool                                 `json:"settlementIDs,omitempty" firestore:"settlementIDs,omitempty"`
	CommandIDs            map[string]bool                                 `json:"commandIDs,omitempty" firestore:"commandIDs,omitempty"`
	CancellationAudit     *CompetitionEntryCancellationAuditDbo           `json:"cancellationAudit,omitempty" firestore:"cancellationAudit,omitempty"`
	CreatedAt             time.Time                                       `json:"createdAt" firestore:"createdAt"`
	UpdatedAt             time.Time                                       `json:"updatedAt" firestore:"updatedAt"`
}

package models4bookius

import (
	"time"

	bookiusdto "github.com/sneat-co/ext-bookius/backend/dto4bookius"
)

// CompetitionEntryTargetDbo is Bookius' sole durable capacity counter. The
// map is the atomic one-booking-per-target-and-entry uniqueness index.
type CompetitionEntryTargetDbo struct {
	Capacity          int               `json:"capacity" firestore:"capacity"`
	ActiveReservation map[string]string `json:"activeReservation" firestore:"activeReservation"`
	HeldReservation   map[string]string `json:"heldReservation" firestore:"heldReservation"`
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
	ChargeReference    string                                 `json:"chargeReference,omitempty" firestore:"chargeReference,omitempty"`
	CheckoutURL        string                                 `json:"checkoutURL,omitempty" firestore:"checkoutURL,omitempty"`
	RefundReference    string                                 `json:"refundReference,omitempty" firestore:"refundReference,omitempty"`
	SettlementIDs      map[string]bool                        `json:"settlementIDs,omitempty" firestore:"settlementIDs,omitempty"`
	CommandIDs         map[string]bool                        `json:"commandIDs,omitempty" firestore:"commandIDs,omitempty"`
	CreatedAt          time.Time                              `json:"createdAt" firestore:"createdAt"`
	UpdatedAt          time.Time                              `json:"updatedAt" firestore:"updatedAt"`
}

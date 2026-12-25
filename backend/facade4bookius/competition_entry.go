package facade4bookius

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	bookiusdto "github.com/sneat-co/sneat-ext-contracts/bookius/dto4bookius"
	"github.com/strongo/logus"
)

var (
	ErrCompetitionEntryUnavailable = errors.New("competition entry booking unavailable")
	ErrCompetitionEntryNotFound    = errors.New("competition entry reservation not found")
	ErrCompetitionEntryConflict    = errors.New("competition entry reservation conflict")
	ErrCompetitionEntryLocked      = errors.New("competition entry registration is locked")
)

// CompetitionEntryAdmission is supplied server-to-server by the external
// competition owner. It deliberately contains the money and eligibility facts
// that a browser must never supply.
type CompetitionEntryAdmission struct {
	Offer              CompetitionEntryOffer
	PayerReference     string
	Capacity           int
	RequiresApproval   bool
	RegistrationLocked bool
}

type CompetitionEntryOffer struct {
	AmountMinor    int64
	Currency       string
	OfferReference string
	OfferVersion   uint32
	OfferChecksum  string
}

type CompetitionEntryAdmissionResolver interface {
	ResolveCompetitionEntryAdmission(context.Context, bookiusdto.CompetitionEntryReservationRequest) (CompetitionEntryAdmission, error)
}

// CompetitionEntryPaymentPort is Bookius' small outbound money port. sneat-go
// adapts it to Paymentus payrail; no provider SDK or merchant secret enters
// Bookius.
type CompetitionEntryPaymentPort interface {
	OpenCompetitionEntryCheckout(ctx context.Context, attemptID string, reservation bookiusdto.CompetitionEntryReservation, payerReference string) (chargeReference, checkoutURL string, err error)
	RefundCompetitionEntry(ctx context.Context, attemptID, refundReference string) error
}

// CompetitionEntryConfirmationSink writes the externally-owned Entry
// confirmation after Bookius has atomically accepted a free/settled booking.
type CompetitionEntryConfirmationSink interface {
	ConfirmCompetitionEntry(context.Context, bookiusdto.CompetitionEntryReservation) error
}

// CompetitionEntryOptions are optional Facade dependencies; a missing resolver
// or payment port is intentionally a fail-closed production configuration.
type CompetitionEntryOptions struct {
	AdmissionResolver     CompetitionEntryAdmissionResolver
	CancellationValidator bookiusdto.CompetitionEntryCancellationValidator
	Payments              CompetitionEntryPaymentPort
	ConfirmationSink      CompetitionEntryConfirmationSink
	// ReleaseOnFullRefund lets a full provider refund release a confirmed
	// entry (founder rule 2026-11-14: a full refund cancels the service).
	// OFF by default: Competios has no way yet to remove the Entry it created
	// on confirmation, so releasing the place in Bookius alone would let the
	// freed place be sold again while the refunded Entry stays (over-booking).
	// Switch it on once Competios handles a release.
	ReleaseOnFullRefund bool
}

func (f *Facade) SetCompetitionEntryOptions(options CompetitionEntryOptions) {
	f.competitionEntry = options
}

// ReserveCompetitionEntry implements the public contract. It creates a
// requested reservation for approval flows, a held reservation for immediate
// admission, or a waitlist record without consuming capacity.
func (f *Facade) ReserveCompetitionEntry(ctx context.Context, req bookiusdto.CompetitionEntryReservationRequest) (bookiusdto.CompetitionEntryReservation, error) {
	if err := bookiusdto.ValidateCompetitionEntryReservationRequest(req); err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	if f.competitionEntry.AdmissionResolver == nil {
		return bookiusdto.CompetitionEntryReservation{}, ErrCompetitionEntryUnavailable
	}
	admission, err := f.competitionEntry.AdmissionResolver.ResolveCompetitionEntryAdmission(ctx, req)
	if err != nil {
		return bookiusdto.CompetitionEntryReservation{}, fmt.Errorf("resolve admission: %w", err)
	}
	if err = validateAdmission(admission); err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	if admission.RegistrationLocked {
		return bookiusdto.CompetitionEntryReservation{}, ErrCompetitionEntryLocked
	}
	key := competitionEntryTargetKey(req.Target)
	requestFingerprint := competitionEntryRequestFingerprint(req)
	now := f.now()
	reservationID := bookiusdto.CompetitionEntryReservationID(f.newID())
	var result bookiusdto.CompetitionEntryReservation
	err = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		requestIndex := dal4bookius.NewCompetitionEntryRequestEntry(req.RequestID)
		if err := tx.Get(ctx, requestIndex.Record); err == nil {
			if requestIndex.Data.Fingerprint != requestFingerprint {
				return fmt.Errorf("%w: requestID reused with different payload", ErrCompetitionEntryConflict)
			}
			existing, err := getCompetitionEntry(ctx, tx, bookiusdto.CompetitionEntryReservationID(requestIndex.Data.ReservationID))
			if err != nil {
				return err
			}
			result = existing.Data.Reservation
			return nil
		} else if !record.IsNotFound(err) {
			return err
		}
		target := dal4bookius.NewCompetitionEntryTargetEntry(key)
		newTarget := false
		if err := tx.Get(ctx, target.Record); err != nil {
			if !record.IsNotFound(err) {
				return err
			}
			newTarget = true
			target.Data.Capacity = admission.Capacity
		}
		initCompetitionEntryTargetMaps(target.Data)
		entryKey := req.EntryReference
		if existingID := target.Data.ActiveReservation[entryKey]; existingID != "" {
			existing := dal4bookius.NewCompetitionEntryReservationEntry(existingID)
			if err := tx.Get(ctx, existing.Record); err != nil {
				return fmt.Errorf("load active reservation: %w", err)
			}
			if existing.Data.Reservation.RequestID != req.RequestID {
				return fmt.Errorf("%w: entry already has reservation", ErrCompetitionEntryConflict)
			}
			result = existing.Data.Reservation
			return nil
		}
		state := bookiusdto.ReservationRequested
		if !admission.RequiresApproval {
			state = bookiusdto.ReservationHeld
		}
		if !admission.RequiresApproval && len(target.Data.OccupiedReservation) >= target.Data.Capacity {
			state = bookiusdto.ReservationWaitlisted
		}
		reservation := bookiusdto.CompetitionEntryReservation{ID: reservationID, RequestID: req.RequestID, Target: req.Target, ParticipantReference: req.ParticipantReference, EntryReference: req.EntryReference, BookingRevision: 1, State: state, AmountMinor: admission.Offer.AmountMinor, Currency: admission.Offer.Currency, OfferReference: admission.Offer.OfferReference, OfferVersion: admission.Offer.OfferVersion, OfferChecksum: admission.Offer.OfferChecksum, PaymentState: bookiusdto.CompetitionEntryPaymentNotStarted}
		reservation.CheckoutOperation = bookiusdto.CompetitionEntryCheckoutNone
		reservation.ConfirmationDelivery = bookiusdto.CompetitionEntryDeliveryNone
		reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryNone
		if state == bookiusdto.ReservationHeld {
			expiry := now.Add(15 * time.Minute)
			reservation.ExpiresAt = &expiry
			target.Data.HeldReservation[entryKey] = string(reservationID)
			target.Data.OccupiedReservation[entryKey] = string(reservationID)
		}
		entry := dal4bookius.NewCompetitionEntryReservationEntry(string(reservationID))
		entry.Data.Reservation, entry.Data.PayerReference, entry.Data.TargetID, entry.Data.RequiresApproval, entry.Data.RegistrationLocked = reservation, admission.PayerReference, key, admission.RequiresApproval, admission.RegistrationLocked
		entry.Data.SettlementIDs, entry.Data.CommandIDs, entry.Data.CreatedAt, entry.Data.UpdatedAt = map[string]bool{}, map[string]bool{}, now, now
		entry.Data.SettlementReceipts = map[string]models4bookius.CompetitionEntrySettlementReceiptDbo{}
		requestIndex.Data.ReservationID, requestIndex.Data.Fingerprint = string(reservationID), requestFingerprint
		target.Data.ActiveReservation[entryKey] = string(reservationID)
		if newTarget {
			if err := tx.Insert(ctx, target.Record); err != nil {
				return err
			}
		} else if err := tx.Set(ctx, target.Record); err != nil {
			return err
		}
		if err := tx.Insert(ctx, entry.Record); err != nil {
			return err
		}
		if err := tx.Insert(ctx, requestIndex.Record); err != nil {
			return err
		}
		result = reservation
		return nil
	})
	return result, err
}

func (f *Facade) ApproveCompetitionEntryReservation(ctx context.Context, req bookiusdto.ApproveCompetitionEntryReservationRequest) (bookiusdto.CompetitionEntryReservation, error) {
	if err := bookiusdto.ValidateApproveCompetitionEntryReservationRequest(req); err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	return f.holdCompetitionEntry(ctx, req.CommandID, req.ReservationID, false)
}

func (f *Facade) PromoteCompetitionEntryWaitlist(ctx context.Context, req bookiusdto.PromoteCompetitionEntryWaitlistRequest) (bookiusdto.CompetitionEntryReservation, error) {
	if err := bookiusdto.ValidatePromoteCompetitionEntryWaitlistRequest(req); err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	return f.holdCompetitionEntry(ctx, req.CommandID, req.ReservationID, true)
}

func (f *Facade) holdCompetitionEntry(ctx context.Context, commandID string, id bookiusdto.CompetitionEntryReservationID, waitlistOnly bool) (bookiusdto.CompetitionEntryReservation, error) {
	now := f.now()
	var result bookiusdto.CompetitionEntryReservation
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry, err := getCompetitionEntry(ctx, tx, id)
		if err != nil {
			return err
		}
		if entry.Data.CommandIDs[commandID] {
			result = entry.Data.Reservation
			return nil
		}
		if waitlistOnly && entry.Data.Reservation.State != bookiusdto.ReservationWaitlisted {
			return ErrCompetitionEntryConflict
		}
		if !waitlistOnly && entry.Data.Reservation.State != bookiusdto.ReservationRequested {
			return ErrCompetitionEntryConflict
		}
		target := dal4bookius.NewCompetitionEntryTargetEntry(entry.Data.TargetID)
		if err := tx.Get(ctx, target.Record); err != nil {
			return err
		}
		initCompetitionEntryTargetMaps(target.Data)
		if len(target.Data.OccupiedReservation) >= target.Data.Capacity {
			return ErrCompetitionEntryConflict
		}
		expiresAt := now.Add(15 * time.Minute)
		entry.Data.Reservation.State, entry.Data.Reservation.ExpiresAt = bookiusdto.ReservationHeld, &expiresAt
		entry.Data.Reservation.BookingRevision++
		entry.Data.CommandIDs[commandID] = true
		entry.Data.UpdatedAt = now
		target.Data.HeldReservation[entry.Data.Reservation.EntryReference] = string(id)
		target.Data.OccupiedReservation[entry.Data.Reservation.EntryReference] = string(id)
		if err := tx.Set(ctx, target.Record); err != nil {
			return err
		}
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		result = entry.Data.Reservation
		return nil
	})
	return result, err
}

func (f *Facade) BeginCompetitionEntryCheckout(ctx context.Context, id bookiusdto.CompetitionEntryReservationID) (bookiusdto.CheckoutProjection, error) {
	var dbo *models4bookius.CompetitionEntryReservationDbo
	if err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry, err := getCompetitionEntry(ctx, tx, id)
		if err != nil {
			return err
		}
		state := entry.Data.Reservation.State
		if state == bookiusdto.ReservationConfirmed {
			dbo = entry.Data
			return nil
		}
		if (state != bookiusdto.ReservationHeld && state != bookiusdto.ReservationCheckout) || entry.Data.Reservation.ExpiresAt == nil || !entry.Data.Reservation.ExpiresAt.After(f.now()) {
			return ErrCompetitionEntryConflict
		}
		if entry.Data.Reservation.AmountMinor == 0 {
			entry.Data.Reservation.State, entry.Data.Reservation.PaymentState = bookiusdto.ReservationConfirmed, bookiusdto.CompetitionEntryPaymentFree
			entry.Data.Reservation.ConfirmationEvidence = bookiusdto.CompetitionEntryConfirmationEvidence{Kind: bookiusdto.CompetitionEntryConfirmationEvidenceFree}
			entry.Data.Reservation.ConfirmationDelivery = bookiusdto.CompetitionEntryDeliveryPending
			entry.Data.Reservation.BookingRevision++
			entry.Data.UpdatedAt = f.now()
			if err := deleteHeld(tx, ctx, entry.Data); err != nil {
				return err
			}
			if err := tx.Set(ctx, entry.Record); err != nil {
				return err
			}
			dbo = entry.Data
			return nil
		}
		if entry.Data.Reservation.CheckoutOperation == bookiusdto.CompetitionEntryCheckoutReady && entry.Data.ChargeReference != "" {
			dbo = entry.Data
			return nil
		}
		if state == bookiusdto.ReservationHeld {
			entry.Data.Reservation.State, entry.Data.Reservation.PaymentState = bookiusdto.ReservationCheckout, bookiusdto.CompetitionEntryPaymentCheckoutOpen
			entry.Data.CheckoutAttemptID = "bookius-checkout:" + string(id)
		}
		entry.Data.Reservation.CheckoutOperation = bookiusdto.CompetitionEntryCheckoutPending
		entry.Data.CheckoutLastError = ""
		entry.Data.Reservation.BookingRevision++
		entry.Data.UpdatedAt = f.now()
		if err := tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		dbo = entry.Data
		return nil
	}); err != nil {
		return bookiusdto.CheckoutProjection{}, err
	}
	if dbo.Reservation.AmountMinor == 0 {
		return checkoutProjection(dbo), f.deliverCompetitionEntryConfirmation(ctx, id)
	}
	if dbo.ChargeReference == "" {
		if f.competitionEntry.Payments == nil {
			return bookiusdto.CheckoutProjection{}, ErrCompetitionEntryUnavailable
		}
		chargeRef, url, err := f.competitionEntry.Payments.OpenCompetitionEntryCheckout(ctx, dbo.CheckoutAttemptID, dbo.Reservation, dbo.PayerReference)
		if err != nil {
			_ = f.markCheckoutFailed(ctx, id, dbo.CheckoutAttemptID, err)
			return bookiusdto.CheckoutProjection{}, err
		}
		if err = f.storeCheckout(ctx, id, chargeRef, url); err != nil {
			return bookiusdto.CheckoutProjection{}, err
		}
		dbo.ChargeReference, dbo.CheckoutURL = chargeRef, url
	}
	return checkoutProjection(dbo), nil
}

func (f *Facade) RecordCompetitionEntrySettlement(ctx context.Context, note bookiusdto.SettlementNotification) (bookiusdto.CompetitionEntryReservation, error) {
	if err := bookiusdto.ValidateSettlementNotification(note); err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	now := f.now()
	var result bookiusdto.CompetitionEntryReservation
	needsRefund := false
	fingerprint := competitionEntrySettlementFingerprint(note)
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		needsRefund = false
		entry, err := getCompetitionEntry(ctx, tx, note.ReservationID)
		if err != nil {
			return err
		}
		if receipt, ok := entry.Data.SettlementReceipts[string(note.SettlementID)]; ok {
			if receipt.Fingerprint != fingerprint {
				return fmt.Errorf("%w: settlement ID payload changed", ErrCompetitionEntryConflict)
			}
			result = entry.Data.Reservation
			if receipt.Completed {
				return nil
			}
			needsRefund = true
			if receipt.RefundReference == note.RefundReference {
				return nil
			}
			// A receipt from before it kept the reference: the notification,
			// proven the same by its fingerprint, brings it back.
			receipt.RefundReference = note.RefundReference
			if entry.Data.RefundReference == note.RefundReference && entry.Data.Reservation.RefundDelivery == bookiusdto.CompetitionEntryDeliveryDelivered {
				receipt.Completed, needsRefund = true, false
			}
			entry.Data.SettlementReceipts[string(note.SettlementID)] = receipt
			return tx.Set(ctx, entry.Record)
		}
		receipt := models4bookius.CompetitionEntrySettlementReceiptDbo{Fingerprint: fingerprint, Completed: true}
		entry.Data.UpdatedAt = now
		if note.Status == bookiusdto.SettlementFailed {
			// A failed attempt says nothing about a payment that already
			// succeeded: overwriting its state would leave a paid entry that a
			// later cancellation no longer refunds.
			if !isPaymentResolved(entry.Data.Reservation.PaymentState) {
				entry.Data.Reservation.PaymentState = bookiusdto.CompetitionEntryPaymentFailed
			}
			entry.Data.Reservation.BookingRevision++
			entry.Data.SettlementReceipts[string(note.SettlementID)] = receipt
			result = entry.Data.Reservation
			return tx.Set(ctx, entry.Record)
		}
		if note.Status == bookiusdto.SettlementRefunded {
			entry.Data.SettlementReceipts[string(note.SettlementID)] = receipt
			if err := applyCompetitionEntryRefundTx(ctx, tx, entry.Data, note, f.competitionEntry.ReleaseOnFullRefund); err != nil {
				return err
			}
			result = entry.Data.Reservation
			return tx.Set(ctx, entry.Record)
		}
		if isKnownPayment(entry.Data, note) {
			// SettlementID identifies the delivery, not the payment. A payment
			// that confirmed this entry, or whose refund is already tracked, is
			// reported again under another ID: it is not one more to refund.
			entry.Data.SettlementReceipts[string(note.SettlementID)] = receipt
			result = entry.Data.Reservation
			return tx.Set(ctx, entry.Record)
		}
		if entry.Data.ChargeReference != note.SettlementReference || entry.Data.Reservation.AmountMinor != note.AmountMinor || entry.Data.Reservation.Currency != note.Currency || entry.Data.Reservation.State != bookiusdto.ReservationCheckout || entry.Data.Reservation.ExpiresAt == nil || !entry.Data.Reservation.ExpiresAt.After(now) {
			// An extra payment is refunded from its receipt. The entry's own
			// payment, if any, stands and remains refundable by a cancellation.
			if !tracksOwnPayment(entry.Data) {
				entry.Data.Reservation.PaymentState = bookiusdto.CompetitionEntryPaymentRefundPending
				entry.Data.Reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryPending
			}
			entry.Data.Reservation.BookingRevision++
			needsRefund = true
			receipt.Completed, receipt.RefundReference = false, note.RefundReference
			entry.Data.SettlementReceipts[string(note.SettlementID)] = receipt
			result = entry.Data.Reservation
			return tx.Set(ctx, entry.Record)
		}
		// From here the refund state is that of this payment. Refunds of earlier
		// extra ones continue from their receipts.
		for _, refund := range outstandingRefunds(entry.Data) {
			earlier := entry.Data.SettlementReceipts[refund.settlementID]
			earlier.RefundReference = refund.reference
			entry.Data.SettlementReceipts[refund.settlementID] = earlier
		}
		forgetUnknownRefunds(ctx, entry.Data)
		entry.Data.Reservation.State, entry.Data.Reservation.PaymentState = bookiusdto.ReservationConfirmed, bookiusdto.CompetitionEntryPaymentPaid
		entry.Data.Reservation.ConfirmationEvidence = bookiusdto.CompetitionEntryConfirmationEvidence{Kind: bookiusdto.CompetitionEntryConfirmationEvidenceSettled, SettlementReference: note.SettlementReference}
		entry.Data.Reservation.ConfirmationDelivery = bookiusdto.CompetitionEntryDeliveryPending
		entry.Data.Reservation.BookingRevision++
		entry.Data.Reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryNone
		entry.Data.RefundReference = note.RefundReference
		entry.Data.SettlementReceipts[string(note.SettlementID)] = receipt
		if err := deleteHeld(tx, ctx, entry.Data); err != nil {
			return err
		}
		result = entry.Data.Reservation
		return tx.Set(ctx, entry.Record)
	})
	if err != nil {
		return result, err
	}
	if needsRefund {
		if err := f.deliverCompetitionEntryRefund(ctx, note.ReservationID, settlementRefundAttemptID(string(note.SettlementID))); err != nil {
			return result, err
		}
		if result, err = f.GetCompetitionEntryReservation(ctx, note.ReservationID); err != nil {
			return result, err
		}
	}
	if result.State == bookiusdto.ReservationConfirmed {
		if err := f.deliverCompetitionEntryConfirmation(ctx, note.ReservationID); err != nil {
			return result, err
		}
	}
	return result, nil
}

// isPaymentResolved reports whether the entry needed no payment or its payment
// has succeeded, whatever happened to it since.
func isPaymentResolved(state bookiusdto.CompetitionEntryPaymentState) bool {
	switch state {
	case bookiusdto.CompetitionEntryPaymentFree, bookiusdto.CompetitionEntryPaymentPaid, bookiusdto.CompetitionEntryPaymentRefundPending, bookiusdto.CompetitionEntryPaymentRefunded:
		return true
	}
	return false
}

// isKnownPayment reports whether note is about the very payment that confirmed
// the reservation, or an extra one whose refund is already tracked.
func isKnownPayment(dbo *models4bookius.CompetitionEntryReservationDbo, note bookiusdto.SettlementNotification) bool {
	reservation := &dbo.Reservation
	return dbo.RefundReference == note.RefundReference || hasExtraPayment(dbo, note.RefundReference) ||
		reservation.ConfirmationEvidence.SettlementReference == note.SettlementReference &&
			reservation.AmountMinor == note.AmountMinor && reservation.Currency == note.Currency
}

// applyCompetitionEntryRefundTx applies a verified provider refund to the
// reservation. Founder rule (2026-11-14): a FULL refund cancels the service, a
// PARTIAL refund is goodwill and the service stays (logged, nothing changed).
//
// A full refund of a confirmed, paid entry that Bookius did not refund itself
// (no refund delivery recorded: for example a refund in the provider
// dashboard) releases the entry: state refunded, its place and uniqueness
// claim freed. A full refund Bookius delivered itself (cancellation, or the
// refund of an extra payment on a confirmed entry) only records the payment as
// refunded, as before. It uses existing fields only.
//
// The host reports the charge's CUMULATIVE refunded amount in AmountMinor when
// the provider gives one, so several partials that add up to the fee count as
// full. Known limits, as the note does not identify the refunded payment: a
// dashboard refund of an EXTRA charge on the same reservation, processed before
// that charge's "paid" event, cannot be told apart from a refund of the entry's
// own charge; and once an extra payment is known, a full refund is taken for
// that of the extra one and only logged. Recording it against the entry would
// stop a later cancellation from refunding the entry's own payment.
//
// release=false (CompetitionEntryOptions.ReleaseOnFullRefund off) records the
// refund and keeps the entry, logged, until Competios can remove its Entry.
func applyCompetitionEntryRefundTx(ctx context.Context, tx dal.ReadwriteTransaction, dbo *models4bookius.CompetitionEntryReservationDbo, note bookiusdto.SettlementNotification, releaseEnabled bool) error {
	reservation := &dbo.Reservation
	if note.Currency != reservation.Currency || note.AmountMinor < reservation.AmountMinor {
		logus.Warningf(ctx, "%s: %s", msgCompetitionEntryPartialRefundKept, competitionEntryRefundFacts(note, reservation))
		return nil
	}
	if hasExtraPayment(dbo, "") {
		logus.Warningf(ctx, "%s: %s", msgCompetitionEntryAmbiguousRefundKept, competitionEntryRefundFacts(note, reservation))
		return nil
	}
	release := reservation.State == bookiusdto.ReservationConfirmed &&
		reservation.PaymentState == bookiusdto.CompetitionEntryPaymentPaid &&
		reservation.RefundDelivery == bookiusdto.CompetitionEntryDeliveryNone
	reservation.PaymentState = bookiusdto.CompetitionEntryPaymentRefunded
	reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryDelivered
	reservation.BookingRevision++
	if !release {
		return nil
	}
	if !releaseEnabled {
		logus.Warningf(ctx, "%s: %s", msgCompetitionEntryReleaseOff, competitionEntryRefundFacts(note, reservation))
		return nil
	}
	reservation.State = bookiusdto.ReservationRefunded
	if err := deleteHeld(tx, ctx, dbo); err != nil {
		return err
	}
	logus.Infof(ctx, "%s: %s", msgCompetitionEntryReleasedOnRefund, competitionEntryRefundFacts(note, reservation))
	return nil
}

// Stable log messages, so operators can search and alert on them.
const (
	msgCompetitionEntryPartialRefundKept   = "bookius competition entry: partial refund is goodwill, entry kept"
	msgCompetitionEntryAmbiguousRefundKept = "bookius competition entry: full refund with extra payments, entry kept"
	msgCompetitionEntryRefundUnknown       = "bookius competition entry: refund reference of an extra payment is unknown, its notification has to be delivered again"
	msgCompetitionEntryReleasedOnRefund    = "bookius competition entry: full refund, entry released"
	msgCompetitionEntryReleaseOff          = "bookius competition entry: full refund, entry NOT released (release off until Competios can remove the Entry)"
)

// competitionEntryRefundFacts are the facts an operator needs, quoted so event
// values cannot forge log text. No participant or payer identifiers.
func competitionEntryRefundFacts(note bookiusdto.SettlementNotification, reservation *bookiusdto.CompetitionEntryReservation) string {
	return fmt.Sprintf("reservationID=%q settlementID=%q settlementRef=%q amount=%d currency=%q entryAmount=%d entryCurrency=%q",
		note.ReservationID, note.SettlementID, note.SettlementReference, note.AmountMinor, note.Currency, reservation.AmountMinor, reservation.Currency)
}

func (f *Facade) GetCompetitionEntryReservation(ctx context.Context, id bookiusdto.CompetitionEntryReservationID) (bookiusdto.CompetitionEntryReservation, error) {
	entry, err := getCompetitionEntry(ctx, f.db, id)
	if err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	return entry.Data.Reservation, nil
}

// RetryCompetitionEntryActions drains durable external actions after a prior
// crash or delivery failure. It is safe for an operator/scheduler to replay.
// Every action is attempted; the failures are returned together.
func (f *Facade) RetryCompetitionEntryActions(ctx context.Context, id bookiusdto.CompetitionEntryReservationID) error {
	entry, err := getCompetitionEntry(ctx, f.db, id)
	if err != nil {
		return err
	}
	var errs []error
	if isDeliveryOutstanding(entry.Data.Reservation.ConfirmationDelivery) {
		errs = append(errs, f.deliverCompetitionEntryConfirmation(ctx, id))
	}
	for _, refund := range outstandingRefunds(entry.Data) {
		errs = append(errs, f.deliverCompetitionEntryRefund(ctx, id, refund.attemptID))
	}
	return errors.Join(errs...)
}

// competitionEntryRefund is a refund that still has to be delivered.
type competitionEntryRefund struct {
	// attemptID is the idempotency key at the provider: every retry of the same
	// refund repeats it.
	attemptID string
	// reference identifies the payment to refund. It is empty when unknown.
	reference string
	// settlementID is the receipt of the extra payment to refund, empty for the
	// entry's own payment.
	settlementID string
}

func settlementRefundAttemptID(settlementID string) string { return "settlement:" + settlementID }

// outstandingRefunds lists the refunds of extra payments, in a stable order, and
// of the entry's own payment.
func outstandingRefunds(dbo *models4bookius.CompetitionEntryReservationDbo) (refunds []competitionEntryRefund) {
	reservation := &dbo.Reservation
	due := isDeliveryOutstanding(reservation.RefundDelivery) && reservation.PaymentState != bookiusdto.CompetitionEntryPaymentPaid
	// The only receipt without its own reference uses the reservation's. Of
	// several it is unknown whose that is, and a wrong guess would leave one
	// payment without its refund for good.
	fallback := ""
	if countMissingRefundReferences(dbo) == 1 && !hasExtraPayment(dbo, dbo.RefundReference) {
		fallback = dbo.RefundReference
	}
	for _, id := range slices.Sorted(maps.Keys(dbo.SettlementReceipts)) {
		receipt := dbo.SettlementReceipts[id]
		if receipt.Completed || receipt.RefundReference == "" && !due {
			continue
		}
		reference := receipt.RefundReference
		if reference == "" {
			reference = fallback
		}
		refunds = append(refunds, competitionEntryRefund{attemptID: settlementRefundAttemptID(id), reference: reference, settlementID: id})
	}
	if due && tracksOwnPayment(dbo) {
		attemptID := "refund:" + string(reservation.ID)
		if dbo.CancellationAudit != nil {
			attemptID = "cancel:" + dbo.CancellationAudit.CommandID
		}
		refunds = append(refunds, competitionEntryRefund{attemptID: attemptID, reference: dbo.RefundReference})
	}
	return refunds
}

func findOutstandingRefund(dbo *models4bookius.CompetitionEntryReservationDbo, attemptID string) (refund competitionEntryRefund, ok bool) {
	refunds := outstandingRefunds(dbo)
	i := slices.IndexFunc(refunds, func(r competitionEntryRefund) bool { return r.attemptID == attemptID })
	if i < 0 {
		return refund, false
	}
	return refunds[i], true
}

// hasExtraPayment reports whether a receipt tracks the refund of the given extra
// payment, or of any if reference is empty.
func hasExtraPayment(dbo *models4bookius.CompetitionEntryReservationDbo, reference string) bool {
	for _, receipt := range dbo.SettlementReceipts {
		if receipt.RefundReference != "" && (reference == "" || receipt.RefundReference == reference) {
			return true
		}
	}
	return false
}

// tracksOwnPayment reports whether the payment and refund state of the
// reservation are those of the entry's own payment, or of a free entry. Else
// they follow the refunds of extra payments: the entry was never paid for, or
// an extra payment overwrote them before receipts had their own reference.
func tracksOwnPayment(dbo *models4bookius.CompetitionEntryReservationDbo) bool {
	reservation := &dbo.Reservation
	if dbo.RefundReference == "" {
		return reservation.ConfirmationEvidence.Kind != ""
	}
	if hasExtraPayment(dbo, dbo.RefundReference) {
		return false
	}
	return countMissingRefundReferences(dbo) == 0 || reservation.PaymentState == bookiusdto.CompetitionEntryPaymentPaid ||
		reservation.RefundDelivery == bookiusdto.CompetitionEntryDeliveryDelivered
}

// countMissingRefundReferences counts the extra payments that await their refund
// under a receipt that has no reference of its own.
func countMissingRefundReferences(dbo *models4bookius.CompetitionEntryReservationDbo) (count int) {
	for _, receipt := range dbo.SettlementReceipts {
		if !receipt.Completed && receipt.RefundReference == "" {
			count++
		}
	}
	return count
}

// forgetUnknownRefunds removes receipts whose refund reference is unknown before
// the reservation's stands for the entry's own payment. Delivered again, their
// notifications are processed anew, with the reference and the same attempt ID.
func forgetUnknownRefunds(ctx context.Context, dbo *models4bookius.CompetitionEntryReservationDbo) {
	maps.DeleteFunc(dbo.SettlementReceipts, func(id string, receipt models4bookius.CompetitionEntrySettlementReceiptDbo) bool {
		lost := !receipt.Completed && receipt.RefundReference == ""
		if lost {
			logus.Errorf(ctx, "%s: reservationID=%q settlementID=%q reservationRefundReference=%q", msgCompetitionEntryRefundUnknown, dbo.Reservation.ID, id, dbo.RefundReference)
		}
		return lost
	})
}

func (f *Facade) ExpireCompetitionEntryReservation(ctx context.Context, req bookiusdto.ExpireCompetitionEntryReservationRequest) (bookiusdto.CompetitionEntryReservation, error) {
	if err := bookiusdto.ValidateExpireCompetitionEntryReservationRequest(req); err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	now := f.now()
	var result bookiusdto.CompetitionEntryReservation
	needsRefund := false
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		needsRefund = false
		entry, err := getCompetitionEntry(ctx, tx, req.ReservationID)
		if err != nil {
			return err
		}
		reservation := &entry.Data.Reservation
		if entry.Data.CommandIDs[req.CommandID] {
			result = *reservation
			return nil
		}
		if reservation.State != bookiusdto.ReservationHeld && reservation.State != bookiusdto.ReservationCheckout {
			return ErrCompetitionEntryConflict
		}
		if reservation.ExpiresAt == nil || reservation.ExpiresAt.After(now) {
			return ErrCompetitionEntryConflict
		}
		entry.Data.CommandIDs[req.CommandID] = true
		reservation.State = bookiusdto.ReservationExpired
		reservation.BookingRevision++
		entry.Data.UpdatedAt = now
		needsRefund = requestCompetitionEntryRefund(ctx, entry.Data)
		if err := deleteHeld(tx, ctx, entry.Data); err != nil {
			return err
		}
		result = *reservation
		return tx.Set(ctx, entry.Record)
	})
	if err != nil || !needsRefund {
		return result, err
	}
	return f.refundCompetitionEntry(ctx, result, "refund:"+string(req.ReservationID))
}

// requestCompetitionEntryRefund queues a refund of the entry's own payment and
// reports whether there is one to refund.
func requestCompetitionEntryRefund(ctx context.Context, dbo *models4bookius.CompetitionEntryReservationDbo) bool {
	reservation := &dbo.Reservation
	if reservation.PaymentState != bookiusdto.CompetitionEntryPaymentPaid {
		return false
	}
	forgetUnknownRefunds(ctx, dbo)
	reservation.PaymentState = bookiusdto.CompetitionEntryPaymentRefundPending
	reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryPending
	return true
}

// refundCompetitionEntry delivers the queued refund of an already committed
// reservation. A failed delivery stays recorded for RetryCompetitionEntryActions.
func (f *Facade) refundCompetitionEntry(ctx context.Context, committed bookiusdto.CompetitionEntryReservation, attemptID string) (bookiusdto.CompetitionEntryReservation, error) {
	if err := f.deliverCompetitionEntryRefund(ctx, committed.ID, attemptID); err != nil {
		return committed, err
	}
	return f.GetCompetitionEntryReservation(ctx, committed.ID)
}

func (f *Facade) CancelCompetitionEntryReservation(ctx context.Context, req bookiusdto.CancelCompetitionEntryReservationRequest) (bookiusdto.CompetitionEntryReservation, error) {
	if err := bookiusdto.ValidateCancelCompetitionEntryReservationRequest(req); err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	if f.competitionEntry.CancellationValidator == nil {
		return bookiusdto.CompetitionEntryReservation{}, ErrCompetitionEntryUnavailable
	}
	currentEntry, err := getCompetitionEntry(ctx, f.db, req.ReservationID)
	if err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	if currentEntry.Data.CommandIDs[req.CommandID] {
		if isDeliveryOutstanding(currentEntry.Data.Reservation.RefundDelivery) {
			return f.refundCompetitionEntry(ctx, currentEntry.Data.Reservation, "cancel:"+req.CommandID)
		}
		return currentEntry.Data.Reservation, nil
	}
	validation, err := f.competitionEntry.CancellationValidator.ValidateCompetitionEntryCancellation(ctx, currentEntry.Data.Reservation, req)
	if err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	if err = bookiusdto.ValidateCompetitionEntryCancellationValidation(validation, req.Origin); err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	return f.cancelCompetitionEntry(ctx, req, validation)
}

func (f *Facade) cancelCompetitionEntry(ctx context.Context, req bookiusdto.CancelCompetitionEntryReservationRequest, validation bookiusdto.CompetitionEntryCancellationValidation) (bookiusdto.CompetitionEntryReservation, error) {
	var result bookiusdto.CompetitionEntryReservation
	needsRefund := false
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		needsRefund = false
		entry, err := getCompetitionEntry(ctx, tx, req.ReservationID)
		if err != nil {
			return err
		}
		if entry.Data.CommandIDs[req.CommandID] {
			result = entry.Data.Reservation
			return nil
		}
		switch entry.Data.Reservation.State {
		case bookiusdto.ReservationRequested, bookiusdto.ReservationWaitlisted, bookiusdto.ReservationHeld, bookiusdto.ReservationCheckout, bookiusdto.ReservationConfirmed:
		default:
			return ErrCompetitionEntryConflict
		}
		entry.Data.Reservation.State = bookiusdto.ReservationCancelled
		entry.Data.Reservation.BookingRevision++
		entry.Data.CommandIDs[req.CommandID] = true
		entry.Data.UpdatedAt = f.now()
		entry.Data.CancellationAudit = &models4bookius.CompetitionEntryCancellationAuditDbo{CommandID: req.CommandID, Origin: string(req.Origin), ActorReference: req.ActorReference, ActorAuthorityEvidence: req.AuthorityEvidence, Reason: req.Reason, CurrentTournamentVersion: validation.CurrentTournamentVersion, RegistrationLocked: validation.RegistrationLocked, RefundAuthorized: validation.RefundAuthorized, AuthoriserReference: validation.AuthoriserReference, AuthorityEvidence: validation.AuthorityEvidence, ValidatedAt: validation.ValidatedAt}
		needsRefund = validation.RefundAuthorized && requestCompetitionEntryRefund(ctx, entry.Data)
		if err = deleteHeld(tx, ctx, entry.Data); err != nil {
			return err
		}
		if err = tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		result = entry.Data.Reservation
		return nil
	})
	if err != nil || !needsRefund {
		return result, err
	}
	return f.refundCompetitionEntry(ctx, result, "cancel:"+req.CommandID)
}

// deliverCompetitionEntryRefund asks the provider for one outstanding refund. It
// does nothing if another request has delivered it.
func (f *Facade) deliverCompetitionEntryRefund(ctx context.Context, id bookiusdto.CompetitionEntryReservationID, attemptID string) error {
	if f.competitionEntry.Payments == nil {
		return ErrCompetitionEntryUnavailable
	}
	entry, err := getCompetitionEntry(ctx, f.db, id)
	if err != nil {
		return err
	}
	refund, ok := findOutstandingRefund(entry.Data, attemptID)
	if !ok {
		return nil
	}
	if refund.reference == "" {
		return fmt.Errorf("%s: settlementID=%q", msgCompetitionEntryRefundUnknown, refund.settlementID)
	}
	if err := f.competitionEntry.Payments.RefundCompetitionEntry(ctx, attemptID, refund.reference); err != nil {
		_ = f.updateCompetitionEntry(ctx, id, func(dbo *models4bookius.CompetitionEntryReservationDbo) error {
			if _, ok := findOutstandingRefund(dbo, attemptID); !ok {
				return nil // Delivered by a concurrent request.
			}
			if refund.settlementID == "" || !tracksOwnPayment(dbo) {
				dbo.Reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryFailed
			}
			dbo.RefundLastError = err.Error()
			return nil
		})
		return err
	}
	return f.updateCompetitionEntry(ctx, id, func(dbo *models4bookius.CompetitionEntryReservationDbo) error {
		refunded := refund.settlementID == "" || !tracksOwnPayment(dbo)
		if refund.settlementID != "" {
			receipt := dbo.SettlementReceipts[refund.settlementID]
			receipt.Completed, receipt.RefundReference = true, refund.reference
			dbo.SettlementReceipts[refund.settlementID] = receipt
			// While the state follows extra payments, it waits for all of them.
			refunded = refunded && len(outstandingRefunds(dbo)) == 0
		}
		if refunded {
			dbo.Reservation.PaymentState = bookiusdto.CompetitionEntryPaymentRefunded
			dbo.Reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryDelivered
		}
		if len(outstandingRefunds(dbo)) == 0 {
			dbo.RefundLastError = ""
		}
		return nil
	})
}

// updateCompetitionEntry applies change to a stored reservation as its next
// revision.
func (f *Facade) updateCompetitionEntry(ctx context.Context, id bookiusdto.CompetitionEntryReservationID, change func(*models4bookius.CompetitionEntryReservationDbo) error) error {
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry, err := getCompetitionEntry(ctx, tx, id)
		if err != nil {
			return err
		}
		if err = change(entry.Data); err != nil {
			return err
		}
		entry.Data.Reservation.BookingRevision++
		entry.Data.UpdatedAt = f.now()
		return tx.Set(ctx, entry.Record)
	})
}

// isDeliveryOutstanding reports whether an external action still has to happen.
func isDeliveryOutstanding(state bookiusdto.CompetitionEntryDeliveryState) bool {
	return state == bookiusdto.CompetitionEntryDeliveryPending || state == bookiusdto.CompetitionEntryDeliveryFailed
}

func getCompetitionEntry(ctx context.Context, db dal.Getter, id bookiusdto.CompetitionEntryReservationID) (dal4bookius.CompetitionEntryReservationEntry, error) {
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(id))
	if err := db.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return entry, ErrCompetitionEntryNotFound
		}
		return entry, err
	}
	if entry.Data.SettlementIDs == nil {
		entry.Data.SettlementIDs = map[string]bool{}
	}
	if entry.Data.SettlementReceipts == nil {
		entry.Data.SettlementReceipts = map[string]models4bookius.CompetitionEntrySettlementReceiptDbo{}
	}
	if entry.Data.CommandIDs == nil {
		entry.Data.CommandIDs = map[string]bool{}
	}
	return entry, nil
}
func (f *Facade) storeCheckout(ctx context.Context, id bookiusdto.CompetitionEntryReservationID, ref, url string) error {
	return f.updateCompetitionEntry(ctx, id, func(dbo *models4bookius.CompetitionEntryReservationDbo) error {
		if dbo.ChargeReference != "" && dbo.ChargeReference != ref {
			return ErrCompetitionEntryConflict
		}
		dbo.ChargeReference, dbo.CheckoutURL, dbo.CheckoutLastError = ref, url, ""
		dbo.Reservation.CheckoutOperation = bookiusdto.CompetitionEntryCheckoutReady
		return nil
	})
}

func (f *Facade) markCheckoutFailed(ctx context.Context, id bookiusdto.CompetitionEntryReservationID, attemptID string, checkoutErr error) error {
	return f.updateCompetitionEntry(ctx, id, func(dbo *models4bookius.CompetitionEntryReservationDbo) error {
		if dbo.CheckoutAttemptID != attemptID {
			return ErrCompetitionEntryConflict
		}
		dbo.Reservation.CheckoutOperation = bookiusdto.CompetitionEntryCheckoutFailed
		dbo.CheckoutLastError = checkoutErr.Error()
		return nil
	})
}

func (f *Facade) deliverCompetitionEntryConfirmation(ctx context.Context, id bookiusdto.CompetitionEntryReservationID) error {
	if f.competitionEntry.ConfirmationSink == nil {
		return ErrCompetitionEntryUnavailable
	}
	entry, err := getCompetitionEntry(ctx, f.db, id)
	if err != nil {
		return err
	}
	// An entry cancelled or refunded before its confirmation got through must
	// not be confirmed to its owner afterwards.
	if entry.Data.Reservation.State != bookiusdto.ReservationConfirmed || entry.Data.Reservation.ConfirmationDelivery == bookiusdto.CompetitionEntryDeliveryDelivered {
		return nil
	}
	if err := f.competitionEntry.ConfirmationSink.ConfirmCompetitionEntry(ctx, entry.Data.Reservation); err != nil {
		_ = f.markCompetitionEntryConfirmationDelivery(ctx, id, bookiusdto.CompetitionEntryDeliveryFailed, err)
		return err
	}
	return f.markCompetitionEntryConfirmationDelivery(ctx, id, bookiusdto.CompetitionEntryDeliveryDelivered, nil)
}

func (f *Facade) markCompetitionEntryConfirmationDelivery(ctx context.Context, id bookiusdto.CompetitionEntryReservationID, state bookiusdto.CompetitionEntryDeliveryState, deliveryErr error) error {
	return f.updateCompetitionEntry(ctx, id, func(dbo *models4bookius.CompetitionEntryReservationDbo) error {
		dbo.Reservation.ConfirmationDelivery = state
		dbo.ConfirmationLastError = ""
		if deliveryErr != nil {
			dbo.ConfirmationLastError = deliveryErr.Error()
		}
		return nil
	})
}

func deleteHeld(tx dal.ReadwriteTransaction, ctx context.Context, dbo *models4bookius.CompetitionEntryReservationDbo) error {
	target := dal4bookius.NewCompetitionEntryTargetEntry(dbo.TargetID)
	if err := tx.Get(ctx, target.Record); err != nil {
		return err
	}
	// Delete only claims that still belong to THIS reservation: after a
	// cancellation the same entry may have booked again, and its new claim
	// must survive a late action on the old reservation.
	key, id := dbo.Reservation.EntryReference, string(dbo.Reservation.ID)
	deleteOwnedClaim(target.Data.HeldReservation, key, id)
	if isTerminal(dbo.Reservation.State) {
		deleteOwnedClaim(target.Data.OccupiedReservation, key, id)
		deleteOwnedClaim(target.Data.ActiveReservation, key, id)
	}
	return tx.Set(ctx, target.Record)
}

// initCompetitionEntryTargetMaps restores maps a stored target may lack: the
// held map is omitempty, so it is absent once its last hold is released (for
// example after a confirmation or a released refund), and writing to a nil map
// would panic on the next booking.
func initCompetitionEntryTargetMaps(target *models4bookius.CompetitionEntryTargetDbo) {
	if target.ActiveReservation == nil {
		target.ActiveReservation = map[string]string{}
	}
	if target.HeldReservation == nil {
		target.HeldReservation = map[string]string{}
	}
	if target.OccupiedReservation == nil {
		target.OccupiedReservation = map[string]string{}
	}
}

func deleteOwnedClaim(claims map[string]string, key, reservationID string) {
	if claims[key] == reservationID {
		delete(claims, key)
	}
}

func isTerminal(state bookiusdto.ReservationState) bool {
	// A confirmed entry remains the durable one-booking-per-target-and-entry
	// claim. It frees only its temporary hold, not the uniqueness index.
	return state == bookiusdto.ReservationExpired || state == bookiusdto.ReservationCancelled || state == bookiusdto.ReservationRefunded || state == bookiusdto.ReservationFailed
}
func checkoutProjection(dbo *models4bookius.CompetitionEntryReservationDbo) bookiusdto.CheckoutProjection {
	expiry := time.Time{}
	if dbo.Reservation.ExpiresAt != nil {
		expiry = *dbo.Reservation.ExpiresAt
	}
	return bookiusdto.CheckoutProjection{CheckoutID: bookiusdto.CheckoutID(dbo.ChargeReference), ReservationID: dbo.Reservation.ID, State: dbo.Reservation.State, CheckoutURL: dbo.CheckoutURL, ExpiresAt: expiry}
}
func competitionEntryTargetKey(target bookiusdto.CompetitionEntryTarget) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{target.ExtensionID, target.EventID, target.TournamentID, target.CompetitionID, fmt.Sprint(target.TargetVersion)}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func competitionEntryRequestFingerprint(req bookiusdto.CompetitionEntryReservationRequest) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{competitionEntryTargetKey(req.Target), req.ParticipantReference, req.EntryReference}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func competitionEntrySettlementFingerprint(note bookiusdto.SettlementNotification) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{string(note.ReservationID), string(note.Status), note.SettlementReference, note.RefundReference, fmt.Sprint(note.AmountMinor), note.Currency, note.OccurredAt.UTC().Format(time.RFC3339Nano)}, "\x00")))
	return hex.EncodeToString(sum[:])
}
func validateAdmission(a CompetitionEntryAdmission) error {
	if strings.TrimSpace(a.PayerReference) == "" || a.Capacity < 1 || a.Offer.AmountMinor < 0 || len(a.Offer.Currency) != 3 || strings.TrimSpace(a.Offer.OfferReference) == "" || a.Offer.OfferVersion == 0 || !strings.HasPrefix(a.Offer.OfferChecksum, "sha256:") {
		return ErrCompetitionEntryUnavailable
	}
	return nil
}

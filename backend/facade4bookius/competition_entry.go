package facade4bookius

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
			existing, err := f.getCompetitionEntryTx(ctx, tx, bookiusdto.CompetitionEntryReservationID(requestIndex.Data.ReservationID))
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
		entry, err := f.getCompetitionEntryTx(ctx, tx, id)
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
		entry, err := f.getCompetitionEntryTx(ctx, tx, id)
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
	var refundRef string
	fingerprint := competitionEntrySettlementFingerprint(note)
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		refundRef = ""
		entry, err := f.getCompetitionEntryTx(ctx, tx, note.ReservationID)
		if err != nil {
			return err
		}
		if receipt, ok := entry.Data.SettlementReceipts[string(note.SettlementID)]; ok {
			if receipt.Fingerprint != fingerprint {
				return fmt.Errorf("%w: settlement ID payload changed", ErrCompetitionEntryConflict)
			}
			result = entry.Data.Reservation
			if !receipt.Completed {
				refundRef = entry.Data.RefundReference
			}
			return nil
		}
		receipt := models4bookius.CompetitionEntrySettlementReceiptDbo{Fingerprint: fingerprint, Completed: true}
		entry.Data.UpdatedAt = now
		if note.Status == bookiusdto.SettlementFailed {
			entry.Data.Reservation.PaymentState = bookiusdto.CompetitionEntryPaymentFailed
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
		if entry.Data.ChargeReference != note.SettlementReference || entry.Data.Reservation.AmountMinor != note.AmountMinor || entry.Data.Reservation.Currency != note.Currency || entry.Data.Reservation.State != bookiusdto.ReservationCheckout || entry.Data.Reservation.ExpiresAt == nil || !entry.Data.Reservation.ExpiresAt.After(now) {
			entry.Data.Reservation.PaymentState = bookiusdto.CompetitionEntryPaymentRefundPending
			entry.Data.Reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryPending
			entry.Data.Reservation.BookingRevision++
			entry.Data.RefundReference, refundRef = note.RefundReference, note.RefundReference
			receipt.Completed = false
			entry.Data.SettlementReceipts[string(note.SettlementID)] = receipt
			result = entry.Data.Reservation
			return tx.Set(ctx, entry.Record)
		}
		entry.Data.Reservation.State, entry.Data.Reservation.PaymentState = bookiusdto.ReservationConfirmed, bookiusdto.CompetitionEntryPaymentPaid
		entry.Data.Reservation.ConfirmationEvidence = bookiusdto.CompetitionEntryConfirmationEvidence{Kind: bookiusdto.CompetitionEntryConfirmationEvidenceSettled, SettlementReference: note.SettlementReference}
		entry.Data.Reservation.ConfirmationDelivery = bookiusdto.CompetitionEntryDeliveryPending
		entry.Data.Reservation.BookingRevision++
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
	if refundRef != "" {
		if err := f.deliverCompetitionEntryRefund(ctx, note.ReservationID, "settlement:"+string(note.SettlementID), string(note.SettlementID)); err != nil {
			return result, err
		}
		result, _ = f.GetCompetitionEntryReservation(ctx, note.ReservationID)
	}
	if result.State == bookiusdto.ReservationConfirmed {
		if err := f.deliverCompetitionEntryConfirmation(ctx, note.ReservationID); err != nil {
			return result, err
		}
	}
	return result, nil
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
// full. Known limits: a dashboard refund of an EXTRA charge on the same
// reservation, processed before that charge's "paid" event, cannot be told
// apart from a refund of the entry's own charge (the note does not identify
// the refunded payment); and once Bookius has delivered any refund for a
// confirmed entry (for example of a stale checkout), a later full refund of
// the entry's own payment is recorded but does not release it (it fails
// toward keeping the place).
//
// release=false (CompetitionEntryOptions.ReleaseOnFullRefund off) records the
// refund and keeps the entry, logged, until Competios can remove its Entry.
func applyCompetitionEntryRefundTx(ctx context.Context, tx dal.ReadwriteTransaction, dbo *models4bookius.CompetitionEntryReservationDbo, note bookiusdto.SettlementNotification, releaseEnabled bool) error {
	reservation := &dbo.Reservation
	if note.Currency != reservation.Currency || note.AmountMinor < reservation.AmountMinor {
		logus.Warningf(ctx, "%s: %s", msgCompetitionEntryPartialRefundKept, competitionEntryRefundFacts(note, reservation))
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
	msgCompetitionEntryPartialRefundKept = "bookius competition entry: partial refund is goodwill, entry kept"
	msgCompetitionEntryReleasedOnRefund  = "bookius competition entry: full refund, entry released"
	msgCompetitionEntryReleaseOff        = "bookius competition entry: full refund, entry NOT released (release off until Competios can remove the Entry)"
)

// competitionEntryRefundFacts are the facts an operator needs, quoted so event
// values cannot forge log text. No participant or payer identifiers.
func competitionEntryRefundFacts(note bookiusdto.SettlementNotification, reservation *bookiusdto.CompetitionEntryReservation) string {
	return fmt.Sprintf("reservationID=%q settlementID=%q settlementRef=%q amount=%d currency=%q entryAmount=%d entryCurrency=%q",
		note.ReservationID, note.SettlementID, note.SettlementReference, note.AmountMinor, note.Currency, reservation.AmountMinor, reservation.Currency)
}

func (f *Facade) GetCompetitionEntryReservation(ctx context.Context, id bookiusdto.CompetitionEntryReservationID) (bookiusdto.CompetitionEntryReservation, error) {
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(id))
	if err := f.db.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return bookiusdto.CompetitionEntryReservation{}, ErrCompetitionEntryNotFound
		}
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	return entry.Data.Reservation, nil
}

// RetryCompetitionEntryActions drains durable external actions after a prior
// crash or delivery failure. It is safe for an operator/scheduler to replay.
func (f *Facade) RetryCompetitionEntryActions(ctx context.Context, id bookiusdto.CompetitionEntryReservationID) error {
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(id))
	if err := f.db.Get(ctx, entry.Record); err != nil {
		return err
	}
	if entry.Data.Reservation.ConfirmationDelivery == bookiusdto.CompetitionEntryDeliveryPending || entry.Data.Reservation.ConfirmationDelivery == bookiusdto.CompetitionEntryDeliveryFailed {
		if err := f.deliverCompetitionEntryConfirmation(ctx, id); err != nil {
			return err
		}
	}
	if entry.Data.Reservation.RefundDelivery == bookiusdto.CompetitionEntryDeliveryPending || entry.Data.Reservation.RefundDelivery == bookiusdto.CompetitionEntryDeliveryFailed {
		settlementID, attemptID := "", "refund:"+string(id)
		for id, receipt := range entry.Data.SettlementReceipts {
			if !receipt.Completed {
				settlementID, attemptID = id, "settlement:"+id
				break
			}
		}
		if entry.Data.CancellationAudit != nil && settlementID == "" {
			attemptID = "cancel:" + entry.Data.CancellationAudit.CommandID
		}
		if err := f.deliverCompetitionEntryRefund(ctx, id, attemptID, settlementID); err != nil {
			return err
		}
	}
	return nil
}

func (f *Facade) ExpireCompetitionEntryReservation(ctx context.Context, req bookiusdto.ExpireCompetitionEntryReservationRequest) (bookiusdto.CompetitionEntryReservation, error) {
	if err := bookiusdto.ValidateExpireCompetitionEntryReservationRequest(req); err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	return f.closeCompetitionEntry(ctx, req.CommandID, req.ReservationID, false, "")
}
func (f *Facade) CancelCompetitionEntryReservation(ctx context.Context, req bookiusdto.CancelCompetitionEntryReservationRequest) (bookiusdto.CompetitionEntryReservation, error) {
	if err := bookiusdto.ValidateCancelCompetitionEntryReservationRequest(req); err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	if f.competitionEntry.CancellationValidator == nil {
		return bookiusdto.CompetitionEntryReservation{}, ErrCompetitionEntryUnavailable
	}
	currentEntry := dal4bookius.NewCompetitionEntryReservationEntry(string(req.ReservationID))
	if err := f.db.Get(ctx, currentEntry.Record); err != nil {
		return bookiusdto.CompetitionEntryReservation{}, err
	}
	if currentEntry.Data.CommandIDs[req.CommandID] {
		if currentEntry.Data.Reservation.RefundDelivery == bookiusdto.CompetitionEntryDeliveryPending || currentEntry.Data.Reservation.RefundDelivery == bookiusdto.CompetitionEntryDeliveryFailed {
			if err := f.deliverCompetitionEntryRefund(ctx, req.ReservationID, "cancel:"+req.CommandID, ""); err != nil {
				return currentEntry.Data.Reservation, err
			}
			return f.GetCompetitionEntryReservation(ctx, req.ReservationID)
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
		entry, err := f.getCompetitionEntryTx(ctx, tx, req.ReservationID)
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
		if validation.RefundAuthorized && entry.Data.Reservation.PaymentState == bookiusdto.CompetitionEntryPaymentPaid {
			entry.Data.Reservation.PaymentState = bookiusdto.CompetitionEntryPaymentRefundPending
			entry.Data.Reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryPending
			needsRefund = true
		}
		if err = deleteHeld(tx, ctx, entry.Data); err != nil {
			return err
		}
		if err = tx.Set(ctx, entry.Record); err != nil {
			return err
		}
		result = entry.Data.Reservation
		return nil
	})
	if err != nil {
		return result, err
	}
	if needsRefund {
		if err = f.deliverCompetitionEntryRefund(ctx, req.ReservationID, "cancel:"+req.CommandID, ""); err != nil {
			return result, err
		}
		return f.GetCompetitionEntryReservation(ctx, req.ReservationID)
	}
	return result, nil
}

func (f *Facade) closeCompetitionEntry(ctx context.Context, commandID string, id bookiusdto.CompetitionEntryReservationID, cancel bool, refundOverrideReason string) (bookiusdto.CompetitionEntryReservation, error) {
	now := f.now()
	var result bookiusdto.CompetitionEntryReservation
	var refundRef string
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		refundRef = ""
		entry, err := f.getCompetitionEntryTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if entry.Data.CommandIDs[commandID] {
			result = entry.Data.Reservation
			return nil
		}
		if !cancel && entry.Data.Reservation.State != bookiusdto.ReservationHeld && entry.Data.Reservation.State != bookiusdto.ReservationCheckout {
			return ErrCompetitionEntryConflict
		}
		if !cancel && (entry.Data.Reservation.ExpiresAt == nil || entry.Data.Reservation.ExpiresAt.After(now)) {
			return ErrCompetitionEntryConflict
		}
		if cancel && entry.Data.RegistrationLocked && strings.TrimSpace(refundOverrideReason) == "" {
			return ErrCompetitionEntryLocked
		}
		entry.Data.CommandIDs[commandID] = true
		entry.Data.Reservation.State = map[bool]bookiusdto.ReservationState{true: bookiusdto.ReservationCancelled, false: bookiusdto.ReservationExpired}[cancel]
		entry.Data.Reservation.BookingRevision++
		entry.Data.UpdatedAt = now
		if entry.Data.Reservation.PaymentState == bookiusdto.CompetitionEntryPaymentPaid {
			entry.Data.Reservation.PaymentState = bookiusdto.CompetitionEntryPaymentRefundPending
			refundRef = entry.Data.RefundReference
		}
		if err := deleteHeld(tx, ctx, entry.Data); err != nil {
			return err
		}
		result = entry.Data.Reservation
		return tx.Set(ctx, entry.Record)
	})
	if err != nil {
		return result, err
	}
	if refundRef != "" {
		if f.competitionEntry.Payments == nil {
			return result, ErrCompetitionEntryUnavailable
		}
		if err := f.competitionEntry.Payments.RefundCompetitionEntry(ctx, "cancel:"+commandID, refundRef); err != nil {
			return result, err
		}
		if result, err = f.completeCompetitionEntryRefund(ctx, id); err != nil {
			return result, err
		}
	}
	return result, nil
}

func (f *Facade) completeCompetitionEntryRefund(ctx context.Context, id bookiusdto.CompetitionEntryReservationID) (bookiusdto.CompetitionEntryReservation, error) {
	var result bookiusdto.CompetitionEntryReservation
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry, err := f.getCompetitionEntryTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if entry.Data.Reservation.PaymentState == bookiusdto.CompetitionEntryPaymentRefundPending {
			entry.Data.Reservation.PaymentState = bookiusdto.CompetitionEntryPaymentRefunded
			entry.Data.Reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryDelivered
			entry.Data.Reservation.BookingRevision++
			entry.Data.UpdatedAt = f.now()
			if err := tx.Set(ctx, entry.Record); err != nil {
				return err
			}
		}
		result = entry.Data.Reservation
		return nil
	})
	return result, err
}

func (f *Facade) deliverCompetitionEntryRefund(ctx context.Context, id bookiusdto.CompetitionEntryReservationID, attemptID, settlementID string) error {
	if f.competitionEntry.Payments == nil {
		return ErrCompetitionEntryUnavailable
	}
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(id))
	if err := f.db.Get(ctx, entry.Record); err != nil {
		return err
	}
	if entry.Data.Reservation.RefundDelivery == bookiusdto.CompetitionEntryDeliveryDelivered {
		return nil
	}
	if err := f.competitionEntry.Payments.RefundCompetitionEntry(ctx, attemptID, entry.Data.RefundReference); err != nil {
		_ = f.markCompetitionEntryRefundFailed(ctx, id, err)
		return err
	}
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		current, err := f.getCompetitionEntryTx(ctx, tx, id)
		if err != nil {
			return err
		}
		current.Data.Reservation.PaymentState = bookiusdto.CompetitionEntryPaymentRefunded
		current.Data.Reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryDelivered
		current.Data.RefundLastError = ""
		current.Data.Reservation.BookingRevision++
		current.Data.UpdatedAt = f.now()
		if settlementID != "" {
			receipt := current.Data.SettlementReceipts[settlementID]
			receipt.Completed = true
			current.Data.SettlementReceipts[settlementID] = receipt
		}
		return tx.Set(ctx, current.Record)
	})
}

func (f *Facade) markCompetitionEntryRefundFailed(ctx context.Context, id bookiusdto.CompetitionEntryReservationID, refundErr error) error {
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry, err := f.getCompetitionEntryTx(ctx, tx, id)
		if err != nil {
			return err
		}
		entry.Data.Reservation.RefundDelivery = bookiusdto.CompetitionEntryDeliveryFailed
		entry.Data.RefundLastError = refundErr.Error()
		entry.Data.Reservation.BookingRevision++
		entry.Data.UpdatedAt = f.now()
		return tx.Set(ctx, entry.Record)
	})
}

func (f *Facade) getCompetitionEntryTx(ctx context.Context, tx dal.ReadwriteTransaction, id bookiusdto.CompetitionEntryReservationID) (dal4bookius.CompetitionEntryReservationEntry, error) {
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(id))
	if err := tx.Get(ctx, entry.Record); err != nil {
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
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry, err := f.getCompetitionEntryTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if entry.Data.ChargeReference != "" && entry.Data.ChargeReference != ref {
			return ErrCompetitionEntryConflict
		}
		entry.Data.ChargeReference, entry.Data.CheckoutURL, entry.Data.UpdatedAt = ref, url, f.now()
		entry.Data.Reservation.CheckoutOperation = bookiusdto.CompetitionEntryCheckoutReady
		entry.Data.CheckoutLastError = ""
		entry.Data.Reservation.BookingRevision++
		return tx.Set(ctx, entry.Record)
	})
}

func (f *Facade) markCheckoutFailed(ctx context.Context, id bookiusdto.CompetitionEntryReservationID, attemptID string, checkoutErr error) error {
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry, err := f.getCompetitionEntryTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if entry.Data.CheckoutAttemptID != attemptID {
			return ErrCompetitionEntryConflict
		}
		entry.Data.Reservation.CheckoutOperation = bookiusdto.CompetitionEntryCheckoutFailed
		entry.Data.CheckoutLastError = checkoutErr.Error()
		entry.Data.Reservation.BookingRevision++
		entry.Data.UpdatedAt = f.now()
		return tx.Set(ctx, entry.Record)
	})
}

func (f *Facade) deliverCompetitionEntryConfirmation(ctx context.Context, id bookiusdto.CompetitionEntryReservationID) error {
	if f.competitionEntry.ConfirmationSink == nil {
		return ErrCompetitionEntryUnavailable
	}
	entry := dal4bookius.NewCompetitionEntryReservationEntry(string(id))
	if err := f.db.Get(ctx, entry.Record); err != nil {
		return err
	}
	if entry.Data.Reservation.ConfirmationDelivery == bookiusdto.CompetitionEntryDeliveryDelivered {
		return nil
	}
	if err := f.competitionEntry.ConfirmationSink.ConfirmCompetitionEntry(ctx, entry.Data.Reservation); err != nil {
		_ = f.markCompetitionEntryConfirmationDelivery(ctx, id, bookiusdto.CompetitionEntryDeliveryFailed, err)
		return err
	}
	return f.markCompetitionEntryConfirmationDelivery(ctx, id, bookiusdto.CompetitionEntryDeliveryDelivered, nil)
}

func (f *Facade) markCompetitionEntryConfirmationDelivery(ctx context.Context, id bookiusdto.CompetitionEntryReservationID, state bookiusdto.CompetitionEntryDeliveryState, deliveryErr error) error {
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry, err := f.getCompetitionEntryTx(ctx, tx, id)
		if err != nil {
			return err
		}
		entry.Data.Reservation.ConfirmationDelivery = state
		entry.Data.ConfirmationLastError = ""
		if deliveryErr != nil {
			entry.Data.ConfirmationLastError = deliveryErr.Error()
		}
		entry.Data.Reservation.BookingRevision++
		entry.Data.UpdatedAt = f.now()
		return tx.Set(ctx, entry.Record)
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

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
	bookiusdto "github.com/sneat-co/ext-bookius/backend/dto4bookius"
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
	OpenCompetitionEntryCheckout(ctx context.Context, reservation bookiusdto.CompetitionEntryReservation, payerReference string) (chargeReference, checkoutURL string, err error)
	RefundCompetitionEntry(ctx context.Context, refundReference string) error
}

// CompetitionEntryConfirmationSink writes the externally-owned Entry
// confirmation after Bookius has atomically accepted a free/settled booking.
type CompetitionEntryConfirmationSink interface {
	ConfirmCompetitionEntry(context.Context, bookiusdto.CompetitionEntryReservation) error
}

// CompetitionEntryOptions are optional Facade dependencies; a missing resolver
// or payment port is intentionally a fail-closed production configuration.
type CompetitionEntryOptions struct {
	AdmissionResolver CompetitionEntryAdmissionResolver
	Payments          CompetitionEntryPaymentPort
	ConfirmationSink  CompetitionEntryConfirmationSink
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
	now := f.now()
	reservationID := bookiusdto.CompetitionEntryReservationID(f.newID())
	var result bookiusdto.CompetitionEntryReservation
	err = f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		target := dal4bookius.NewCompetitionEntryTargetEntry(key)
		newTarget := false
		if err := tx.Get(ctx, target.Record); err != nil {
			if !record.IsNotFound(err) {
				return err
			}
			newTarget = true
			target.Data.Capacity = admission.Capacity
			target.Data.ActiveReservation = map[string]string{}
			target.Data.HeldReservation = map[string]string{}
		}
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
		if !admission.RequiresApproval && len(target.Data.HeldReservation) >= target.Data.Capacity {
			state = bookiusdto.ReservationWaitlisted
		}
		reservation := bookiusdto.CompetitionEntryReservation{ID: reservationID, RequestID: req.RequestID, Target: req.Target, ParticipantReference: req.ParticipantReference, EntryReference: req.EntryReference, BookingRevision: 1, State: state, AmountMinor: admission.Offer.AmountMinor, Currency: admission.Offer.Currency, OfferReference: admission.Offer.OfferReference, OfferVersion: admission.Offer.OfferVersion, OfferChecksum: admission.Offer.OfferChecksum, PaymentState: bookiusdto.CompetitionEntryPaymentNotStarted}
		if state == bookiusdto.ReservationHeld {
			expiry := now.Add(15 * time.Minute)
			reservation.ExpiresAt = &expiry
			target.Data.HeldReservation[entryKey] = string(reservationID)
		}
		entry := dal4bookius.NewCompetitionEntryReservationEntry(string(reservationID))
		entry.Data.Reservation, entry.Data.PayerReference, entry.Data.TargetID, entry.Data.RequiresApproval, entry.Data.RegistrationLocked = reservation, admission.PayerReference, key, admission.RequiresApproval, admission.RegistrationLocked
		entry.Data.SettlementIDs, entry.Data.CommandIDs, entry.Data.CreatedAt, entry.Data.UpdatedAt = map[string]bool{}, map[string]bool{}, now, now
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
		if len(target.Data.HeldReservation) >= target.Data.Capacity {
			return ErrCompetitionEntryConflict
		}
		expiresAt := now.Add(15 * time.Minute)
		entry.Data.Reservation.State, entry.Data.Reservation.ExpiresAt = bookiusdto.ReservationHeld, &expiresAt
		entry.Data.Reservation.BookingRevision++
		entry.Data.CommandIDs[commandID] = true
		entry.Data.UpdatedAt = now
		target.Data.HeldReservation[entry.Data.Reservation.EntryReference] = string(id)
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
		if entry.Data.Reservation.State != bookiusdto.ReservationHeld || entry.Data.Reservation.ExpiresAt == nil || !entry.Data.Reservation.ExpiresAt.After(f.now()) {
			return ErrCompetitionEntryConflict
		}
		if entry.Data.Reservation.AmountMinor == 0 {
			entry.Data.Reservation.State, entry.Data.Reservation.PaymentState = bookiusdto.ReservationConfirmed, bookiusdto.CompetitionEntryPaymentFree
			entry.Data.Reservation.ConfirmationEvidence = bookiusdto.CompetitionEntryConfirmationEvidence{Kind: bookiusdto.CompetitionEntryConfirmationEvidenceFree}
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
		if entry.Data.ChargeReference != "" {
			dbo = entry.Data
			return nil
		}
		entry.Data.Reservation.State, entry.Data.Reservation.PaymentState = bookiusdto.ReservationCheckout, bookiusdto.CompetitionEntryPaymentCheckoutOpen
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
		f.confirmCompetitionEntry(ctx, dbo.Reservation)
		return checkoutProjection(dbo), nil
	}
	if dbo.ChargeReference == "" {
		if f.competitionEntry.Payments == nil {
			return bookiusdto.CheckoutProjection{}, ErrCompetitionEntryUnavailable
		}
		chargeRef, url, err := f.competitionEntry.Payments.OpenCompetitionEntryCheckout(ctx, dbo.Reservation, dbo.PayerReference)
		if err != nil {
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
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry, err := f.getCompetitionEntryTx(ctx, tx, note.ReservationID)
		if err != nil {
			return err
		}
		if entry.Data.SettlementIDs[string(note.SettlementID)] {
			result = entry.Data.Reservation
			return nil
		}
		entry.Data.SettlementIDs[string(note.SettlementID)] = true
		entry.Data.UpdatedAt = now
		if note.Status != bookiusdto.SettlementPaid {
			entry.Data.Reservation.PaymentState = bookiusdto.CompetitionEntryPaymentFailed
			entry.Data.Reservation.State = bookiusdto.ReservationFailed
			entry.Data.Reservation.BookingRevision++
			result = entry.Data.Reservation
			return tx.Set(ctx, entry.Record)
		}
		if entry.Data.ChargeReference != note.SettlementReference || entry.Data.Reservation.AmountMinor != note.AmountMinor || entry.Data.Reservation.Currency != note.Currency || entry.Data.Reservation.State != bookiusdto.ReservationCheckout || entry.Data.Reservation.ExpiresAt == nil || !entry.Data.Reservation.ExpiresAt.After(now) {
			entry.Data.Reservation.State, entry.Data.Reservation.PaymentState = bookiusdto.ReservationRefunded, bookiusdto.CompetitionEntryPaymentRefundPending
			entry.Data.Reservation.BookingRevision++
			entry.Data.RefundReference, refundRef = note.RefundReference, note.RefundReference
			result = entry.Data.Reservation
			return tx.Set(ctx, entry.Record)
		}
		entry.Data.Reservation.State, entry.Data.Reservation.PaymentState = bookiusdto.ReservationConfirmed, bookiusdto.CompetitionEntryPaymentPaid
		entry.Data.Reservation.ConfirmationEvidence = bookiusdto.CompetitionEntryConfirmationEvidence{Kind: bookiusdto.CompetitionEntryConfirmationEvidenceSettled, SettlementReference: note.SettlementReference}
		entry.Data.Reservation.BookingRevision++
		entry.Data.RefundReference = note.RefundReference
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
		if err := f.competitionEntry.Payments.RefundCompetitionEntry(ctx, refundRef); err != nil {
			return result, err
		}
		if result, err = f.completeCompetitionEntryRefund(ctx, note.ReservationID); err != nil {
			return result, err
		}
	}
	if result.State == bookiusdto.ReservationConfirmed {
		if err := f.confirmCompetitionEntry(ctx, result); err != nil {
			return result, err
		}
	}
	return result, nil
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
	return f.closeCompetitionEntry(ctx, req.CommandID, req.ReservationID, true, req.RefundOverrideReason)
}

func (f *Facade) closeCompetitionEntry(ctx context.Context, commandID string, id bookiusdto.CompetitionEntryReservationID, cancel bool, refundOverrideReason string) (bookiusdto.CompetitionEntryReservation, error) {
	now := f.now()
	var result bookiusdto.CompetitionEntryReservation
	var refundRef string
	err := f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry, err := f.getCompetitionEntryTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if entry.Data.CommandIDs[commandID] {
			result = entry.Data.Reservation
			return nil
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
		if err := f.competitionEntry.Payments.RefundCompetitionEntry(ctx, refundRef); err != nil {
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
		return tx.Set(ctx, entry.Record)
	})
}
func (f *Facade) confirmCompetitionEntry(ctx context.Context, reservation bookiusdto.CompetitionEntryReservation) error {
	if f.competitionEntry.ConfirmationSink == nil {
		return ErrCompetitionEntryUnavailable
	}
	return f.competitionEntry.ConfirmationSink.ConfirmCompetitionEntry(ctx, reservation)
}
func deleteHeld(tx dal.ReadwriteTransaction, ctx context.Context, dbo *models4bookius.CompetitionEntryReservationDbo) error {
	target := dal4bookius.NewCompetitionEntryTargetEntry(dbo.TargetID)
	if err := tx.Get(ctx, target.Record); err != nil {
		return err
	}
	delete(target.Data.HeldReservation, dbo.Reservation.EntryReference)
	if isTerminal(dbo.Reservation.State) {
		delete(target.Data.ActiveReservation, dbo.Reservation.EntryReference)
	}
	return tx.Set(ctx, target.Record)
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
func validateAdmission(a CompetitionEntryAdmission) error {
	if strings.TrimSpace(a.PayerReference) == "" || a.Capacity < 1 || a.Offer.AmountMinor < 0 || len(a.Offer.Currency) != 3 || strings.TrimSpace(a.Offer.OfferReference) == "" || a.Offer.OfferVersion == 0 || !strings.HasPrefix(a.Offer.OfferChecksum, "sha256:") {
		return ErrCompetitionEntryUnavailable
	}
	return nil
}

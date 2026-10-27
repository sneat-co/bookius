// Package facade4bookius holds Bookius's application commands.
//
// It is dalgo-only: no framework imports, no cloud SDK imports. Every platform
// capability (secret resolution, webhook calls, etc.) is expressed as a port
// satisfied by an adapter in the host composition root (sneat-go).
package facade4bookius

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/dal-go/dalgo/dal"
	"github.com/dal-go/record"
	"github.com/sneat-co/bookius/backend/const4bookius"
	"github.com/sneat-co/bookius/backend/dal4bookius"
	"github.com/sneat-co/bookius/backend/models4bookius"
	bookiuscontract "github.com/sneat-co/sneat-ext-contracts/bookius/facade4bookius"
	"github.com/strongo/random"
	"github.com/strongo/validation"
)

// Sentinel errors.
var (
	// ErrVendorBotNotFound is returned when a vendor bot record does not exist.
	ErrVendorBotNotFound = errors.New("vendor bot not found")
)

// Options configure a Facade beyond its database.
type Options struct {
	// Now overrides the clock (tests); nil = time.Now.
	Now func() time.Time
	// NewID overrides webhook secret generation (tests); nil = random 32-char IDs.
	NewID func() string
	// CompetitionEntry composes the optional paid Competition Entry ports. A
	// missing dependency leaves the path fail-closed rather than using test data.
	CompetitionEntry  CompetitionEntryOptions
	GoogleCalendar    GoogleCalendarOptions
	ConfirmationEmail ConfirmationEmailSender
	VerificationLinks VerificationLinkIssuer
}

// Facade is the Bookius application service. Construct with NewFacade; the
// zero-value is not usable.
type Facade struct {
	db                dal.DB
	now               func() time.Time
	newID             func() string
	competitionEntry  CompetitionEntryOptions
	googleCalendar    GoogleCalendarOptions
	confirmationEmail ConfirmationEmailSender
	verificationLinks VerificationLinkIssuer
}

// NewFacade constructs the Bookius application facade.
func NewFacade(db dal.DB, o Options) *Facade {
	f := &Facade{
		db:                db,
		now:               o.Now,
		newID:             o.NewID,
		competitionEntry:  o.CompetitionEntry,
		googleCalendar:    o.GoogleCalendar,
		confirmationEmail: o.ConfirmationEmail,
		verificationLinks: o.VerificationLinks,
	}
	if f.now == nil {
		f.now = time.Now
	}
	if f.newID == nil {
		f.newID = func() string { return random.ID(32) }
	}
	return f
}

// RegisterVendorBotRequest carries the data needed to register or update a
// vendor bot.
type RegisterVendorBotRequest struct {
	// Code is the Telegram bot username without @, e.g. "AcmeEscapeBot".
	// Used as the record key; re-registering the same Code updates the record.
	Code string
	// Title is the human-readable display name.
	Title string
	// BotTokenRef is an opaque reference to where the Telegram bot token
	// secret lives. NEVER the raw token.
	BotTokenRef string
	// ProviderTokenRef is an opaque reference to the vendor's Stripe provider
	// token secret. NEVER the raw token. OPTIONAL — connect payments later via
	// SetProviderToken.
	ProviderTokenRef string
	// VendorSpaceID is the vendor's Sneat space ID (optional).
	VendorSpaceID string
	// OwnerUserID is the Sneat user who manages this vendor bot (optional;
	// gates the management surface).
	OwnerUserID string
}

func (r RegisterVendorBotRequest) validate() error {
	if strings.TrimSpace(r.Code) == "" {
		return validation.NewErrRequestIsMissingRequiredField("code")
	}
	if strings.HasPrefix(r.Code, "@") {
		return validation.NewErrBadRequestFieldValue("code", "must not start with @")
	}
	if strings.TrimSpace(r.Title) == "" {
		return validation.NewErrRequestIsMissingRequiredField("title")
	}
	if strings.TrimSpace(r.BotTokenRef) == "" {
		return validation.NewErrRequestIsMissingRequiredField("botTokenRef")
	}
	// ProviderTokenRef is optional — payments can be connected after
	// registration via SetProviderToken (the management surface's setup step).
	return nil
}

// RegisterVendorBot creates or updates the vendor bot record identified by
// req.Code.
//
// On first registration: sets Enabled=true, generates a WebhookSecret, and
// records CreatedAt and UpdatedAt.
//
// On re-registration (same Code): updates Title, BotTokenRef, ProviderTokenRef
// and VendorSpaceID; preserves CreatedAt and WebhookSecret; sets UpdatedAt.
func (f *Facade) RegisterVendorBot(ctx context.Context, req RegisterVendorBotRequest) error {
	if err := req.validate(); err != nil {
		return err
	}
	now := f.now()
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := dal4bookius.NewVendorBotEntry(req.Code)
		err := tx.Get(ctx, entry.Record)
		isNew := false
		if err != nil {
			if !record.IsNotFound(err) {
				return fmt.Errorf("get vendor bot: %w", err)
			}
			isNew = true
		}

		if isNew {
			entry.Data.Code = req.Code
			entry.Data.CreatedAt = now
			entry.Data.Enabled = true
			entry.Data.WebhookSecret = f.newID()
		}

		entry.Data.Title = req.Title
		entry.Data.BotTokenRef = req.BotTokenRef
		entry.Data.ProviderTokenRef = req.ProviderTokenRef
		entry.Data.VendorSpaceID = req.VendorSpaceID
		entry.Data.OwnerUserID = req.OwnerUserID
		entry.Data.UpdatedAt = now

		if err2 := entry.Data.Validate(); err2 != nil {
			return fmt.Errorf("vendor bot invalid: %w", err2)
		}

		if isNew {
			return tx.Insert(ctx, entry.Record)
		}
		return tx.Set(ctx, entry.Record)
	})
}

// GetVendorBot loads a vendor bot record by its code.
// Returns ErrVendorBotNotFound if the record does not exist.
func (f *Facade) GetVendorBot(ctx context.Context, code string) (*models4bookius.VendorBotDbo, error) {
	entry := dal4bookius.NewVendorBotEntry(code)
	if err := f.db.Get(ctx, entry.Record); err != nil {
		if record.IsNotFound(err) {
			return nil, fmt.Errorf("%w: %s", ErrVendorBotNotFound, code)
		}
		return nil, err
	}
	return entry.Data, nil
}

// VendorBotView is the delivery-safe representation of a hosted vendor bot.
// It deliberately hides persistence details and secret references.
type VendorBotView struct {
	Code               string
	Title              string
	Enabled            bool
	OwnerUserID        string
	PaymentsConfigured bool
}

// GetVendorBotView returns the management data required by bot delivery.
func (f *Facade) GetVendorBotView(ctx context.Context, code string) (VendorBotView, error) {
	v, err := f.GetVendorBot(ctx, code)
	if err != nil {
		return VendorBotView{}, err
	}
	return VendorBotView{Code: v.Code, Title: v.Title, Enabled: v.Enabled, OwnerUserID: v.OwnerUserID, PaymentsConfigured: v.PaymentsConfigured()}, nil
}

// GetVendorBotBySpace returns the ENABLED vendor bot linked to the given
// business/vendor Sneat space (VendorBotDbo.VendorSpaceID). This is the seam a
// consuming product (e.g. ToGethered) uses to resolve which vendor bot serves
// an occasion's business, so it can deep-link the payer there. Returns
// ErrVendorBotNotFound when no enabled vendor bot is linked to the space (the
// caller then omits the pay deep-link gracefully). An empty vendorSpaceID
// never matches.
func (f *Facade) GetVendorBotBySpace(ctx context.Context, vendorSpaceID string) (*models4bookius.VendorBotDbo, error) {
	if vendorSpaceID == "" {
		return nil, fmt.Errorf("%w: empty vendor space", ErrVendorBotNotFound)
	}
	entries, err := f.ListEnabledVendorBots(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Data.VendorSpaceID == vendorSpaceID {
			return e.Data, nil
		}
	}
	return nil, fmt.Errorf("%w: for space %s", ErrVendorBotNotFound, vendorSpaceID)
}

// ResolveVendorBotBySpace implements the public Bookius contract without
// exposing Bookius persistence models or sentinel errors to consumers.
func (f *Facade) ResolveVendorBotBySpace(ctx context.Context, vendorSpaceID string) (bot bookiuscontract.VendorBot, ok bool, err error) {
	vendorBot, err := f.GetVendorBotBySpace(ctx, vendorSpaceID)
	if errors.Is(err, ErrVendorBotNotFound) {
		return bookiuscontract.VendorBot{}, false, nil
	}
	if err != nil {
		return bookiuscontract.VendorBot{}, false, err
	}
	return bookiuscontract.VendorBot{Code: vendorBot.Code}, true, nil
}

// ListEnabledVendorBots returns all vendor bot records where Enabled == true.
// The scan is index-free; filtering is done in Go. This is appropriate for
// the expected (human-scale) number of vendor bots.
func (f *Facade) ListEnabledVendorBots(ctx context.Context) ([]dal4bookius.VendorBotEntry, error) {
	q := dal.From(dal.NewCollectionRef(const4bookius.VendorBotsCollection, "", dal4bookius.VendorBotRootKey())).
		NewQuery().
		SelectIntoRecord(func() record.Record {
			return record.NewRecordWithData(
				record.NewIncompleteKey(const4bookius.VendorBotsCollection, reflect.String, dal4bookius.VendorBotRootKey()),
				new(models4bookius.VendorBotDbo),
			).SetError(nil)
		})
	records, err := dal.ExecuteQueryAndReadAllToRecords(ctx, q, f.db)
	if err != nil {
		return nil, err
	}
	var out []dal4bookius.VendorBotEntry
	for _, rec := range records {
		dbo, _ := rec.Data().(*models4bookius.VendorBotDbo)
		if dbo == nil || !dbo.Enabled {
			continue
		}
		code, _ := rec.Key().ID.(string)
		entry := dal4bookius.NewVendorBotEntry(code)
		*entry.Data = *dbo
		out = append(out, entry)
	}
	return out, nil
}

// SetProviderToken connects (or updates) the vendor's Stripe payment provider
// token reference — the "connect payments" step of the management surface.
// providerTokenRef is an OPAQUE reference (Secret Manager resource name / env
// var name), never the raw token. Returns ErrVendorBotNotFound if the record
// does not exist. An empty ref disconnects payments.
func (f *Facade) SetProviderToken(ctx context.Context, code, providerTokenRef string) error {
	now := f.now()
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := dal4bookius.NewVendorBotEntry(code)
		if err := tx.Get(ctx, entry.Record); err != nil {
			if record.IsNotFound(err) {
				return fmt.Errorf("%w: %s", ErrVendorBotNotFound, code)
			}
			return err
		}
		entry.Data.ProviderTokenRef = providerTokenRef
		entry.Data.UpdatedAt = now
		if err := entry.Data.Validate(); err != nil {
			return fmt.Errorf("vendor bot invalid: %w", err)
		}
		return tx.Set(ctx, entry.Record)
	})
}

// SetVendorBotEnabled enables or disables the vendor bot identified by code.
// Returns ErrVendorBotNotFound if the record does not exist.
func (f *Facade) SetVendorBotEnabled(ctx context.Context, code string, enabled bool) error {
	now := f.now()
	return f.db.RunReadwriteTransaction(ctx, func(ctx context.Context, tx dal.ReadwriteTransaction) error {
		entry := dal4bookius.NewVendorBotEntry(code)
		if err := tx.Get(ctx, entry.Record); err != nil {
			if record.IsNotFound(err) {
				return fmt.Errorf("%w: %s", ErrVendorBotNotFound, code)
			}
			return err
		}
		entry.Data.Enabled = enabled
		entry.Data.UpdatedAt = now
		return tx.Set(ctx, entry.Record)
	})
}

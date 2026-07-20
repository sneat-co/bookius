package vendorhosting

import (
	"context"

	"github.com/sneat-co/bookius/backend/facade4bookius"
	"github.com/strongo/logus"
)

// ResolvedVendorBot is a vendor bot with its secret refs hydrated into real
// tokens, ready for the host to build a telegram BotSettings from.
type ResolvedVendorBot struct {
	Code          string
	Title         string
	BotToken      string // the Telegram bot token (hydrated)
	ProviderToken string // the Stripe payment provider token (hydrated)
	WebhookSecret string // verifies inbound webhooks (X-Telegram-Bot-Api-Secret-Token)
	VendorSpaceID string // the business's Sneat space, if any
}

// ResolveEnabled loads all enabled vendor bots and hydrates their tokens. A
// vendor whose secrets fail to resolve is SKIPPED (logged), never fatal — one
// misconfigured vendor must not take down hosting for the others or the
// platform bots.
func ResolveEnabled(ctx context.Context, facade *facade4bookius.Facade, resolver SecretResolver) ([]ResolvedVendorBot, error) {
	entries, err := facade.ListEnabledVendorBots(ctx)
	if err != nil {
		return nil, err
	}
	resolved := make([]ResolvedVendorBot, 0, len(entries))
	for _, e := range entries {
		v := e.Data
		botToken, err := resolver.Resolve(ctx, v.BotTokenRef)
		if err != nil {
			// The bot token is required to host the bot at all — skip if missing.
			logus.Warningf(ctx, "vendorhosting: skipping vendor bot %q: bot token: %v", v.Code, err)
			continue
		}
		// The provider (Stripe) token is OPTIONAL: a vendor may host their bot
		// before connecting payments, so the owner can reach the setup card. An
		// empty ref → no payments yet; a set-but-unresolvable ref is a
		// misconfiguration but we still host the bot (invoicing just fails
		// closed) so the owner can fix it via the management surface.
		var providerToken string
		if v.ProviderTokenRef != "" {
			if providerToken, err = resolver.Resolve(ctx, v.ProviderTokenRef); err != nil {
				logus.Warningf(ctx, "vendorhosting: vendor bot %q hosted without payments: provider token: %v", v.Code, err)
				providerToken = ""
			}
		}
		resolved = append(resolved, ResolvedVendorBot{
			Code:          v.Code,
			Title:         v.Title,
			BotToken:      botToken,
			ProviderToken: providerToken,
			WebhookSecret: v.WebhookSecret,
			VendorSpaceID: v.VendorSpaceID,
		})
	}
	return resolved, nil
}

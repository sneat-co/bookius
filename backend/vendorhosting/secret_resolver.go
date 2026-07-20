// Package vendorhosting is the sneat-go host layer that serves registered
// vendor payment bots (bookius/backend VendorBotDbo) alongside the platform
// bots — the multi-tenant hosting half of the vendor-payment-bots capability
// (ADR 0010). It resolves the vendor's secret refs to real tokens via a
// SecretResolver and merges the vendor bot settings into the framework's
// BotSettingsBy.
package vendorhosting

import (
	"context"
	"fmt"
	"os"
)

// SecretResolver turns an opaque secret reference (stored on a VendorBotDbo,
// e.g. a Secret Manager resource name or a dev/test env-var name) into the
// real secret value. Raw tokens are NEVER stored in the vendor record — they
// are resolved here at hosting time.
type SecretResolver interface {
	Resolve(ctx context.Context, ref string) (string, error)
}

// EnvSecretResolver resolves a ref as the name of an environment variable.
// This is the MVP/test-mode resolver; a Secret Manager resolver replaces it in
// production without touching the vendor record model.
type EnvSecretResolver struct{}

// Resolve returns the value of the env var named by ref.
func (EnvSecretResolver) Resolve(_ context.Context, ref string) (string, error) {
	if ref == "" {
		return "", fmt.Errorf("vendorhosting: empty secret ref")
	}
	v := os.Getenv(ref)
	if v == "" {
		return "", fmt.Errorf("vendorhosting: secret ref %q resolved empty", ref)
	}
	return v, nil
}

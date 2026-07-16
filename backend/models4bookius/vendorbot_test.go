package models4bookius

import (
	"strings"
	"testing"
	"time"
)

func TestVendorBotDbo_Validate(t *testing.T) {
	valid := VendorBotDbo{
		Code:             "AcmeEscapeBot",
		Title:            "Acme Escape Room Bot",
		BotTokenRef:      "projects/proj/secrets/acme-bot-token/versions/latest",
		ProviderTokenRef: "projects/proj/secrets/acme-provider-token/versions/latest",
		CreatedAt:        time.Now(),
		UpdatedAt:        time.Now(),
	}

	t.Run("valid", func(t *testing.T) {
		v := valid
		if err := v.Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	tests := []struct {
		name    string
		mutate  func(*VendorBotDbo)
		wantErr string
	}{
		{
			name:    "missing code",
			mutate:  func(v *VendorBotDbo) { v.Code = "" },
			wantErr: "code",
		},
		{
			name:    "whitespace-only code",
			mutate:  func(v *VendorBotDbo) { v.Code = "   " },
			wantErr: "code",
		},
		{
			name:    "leading @ in code",
			mutate:  func(v *VendorBotDbo) { v.Code = "@AcmeBot" },
			wantErr: "code",
		},
		{
			name:    "invalid chars in code (space)",
			mutate:  func(v *VendorBotDbo) { v.Code = "Acme Bot" },
			wantErr: "code",
		},
		{
			name:    "invalid chars in code (hyphen)",
			mutate:  func(v *VendorBotDbo) { v.Code = "Acme-Bot" },
			wantErr: "code",
		},
		{
			name:    "missing title",
			mutate:  func(v *VendorBotDbo) { v.Title = "" },
			wantErr: "title",
		},
		{
			name:    "missing botTokenRef",
			mutate:  func(v *VendorBotDbo) { v.BotTokenRef = "" },
			wantErr: "botTokenRef",
		},
		// Note: ProviderTokenRef is optional now (payments connected later via the
		// management surface), so a missing provider token is NOT a failure case.
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := valid
			tc.mutate(&v)
			err := v.Validate()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

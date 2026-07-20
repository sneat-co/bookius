package facade4bookius

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

// testEnv bundles a facade over dalgo2memory with test helpers.
type testEnv struct {
	f   *Facade
	ctx context.Context
	seq int
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	fixedTime := time.Date(2026, 7, 16, 12, 0, 0, 0, time.UTC)
	env := &testEnv{ctx: context.Background()}
	env.f = NewFacade(sneatcoretesting.NewMemoryDB(), Options{
		Now: func() time.Time { return fixedTime },
		NewID: func() string {
			env.seq++
			return fmt.Sprintf("webhooksecret%03d", env.seq)
		},
	})
	return env
}

// validRequest returns a minimal valid RegisterVendorBotRequest.
func validRequest(code string) RegisterVendorBotRequest {
	return RegisterVendorBotRequest{
		Code:             code,
		Title:            "Acme Escape Room Bot",
		BotTokenRef:      "projects/proj/secrets/" + code + "-bot/versions/latest",
		ProviderTokenRef: "projects/proj/secrets/" + code + "-provider/versions/latest",
	}
}

// TestRegisterVendorBot_Creates verifies that a new bot is created with
// Enabled=true and a non-empty WebhookSecret.
func TestRegisterVendorBot_Creates(t *testing.T) {
	env := newTestEnv(t)
	req := validRequest("AcmeEscapeBot")
	if err := env.f.RegisterVendorBot(env.ctx, req); err != nil {
		t.Fatalf("RegisterVendorBot: %v", err)
	}
	got, err := env.f.GetVendorBot(env.ctx, req.Code)
	if err != nil {
		t.Fatalf("GetVendorBot: %v", err)
	}
	if got.Code != req.Code {
		t.Errorf("Code = %q, want %q", got.Code, req.Code)
	}
	if got.Title != req.Title {
		t.Errorf("Title = %q, want %q", got.Title, req.Title)
	}
	if !got.Enabled {
		t.Error("Enabled = false, want true")
	}
	if got.WebhookSecret == "" {
		t.Error("WebhookSecret is empty, want non-empty")
	}
	if got.CreatedAt.IsZero() {
		t.Error("CreatedAt is zero")
	}
}

// TestRegisterVendorBot_ReRegister verifies that re-registering the same Code
// updates the title but preserves CreatedAt and WebhookSecret.
func TestRegisterVendorBot_ReRegister(t *testing.T) {
	env := newTestEnv(t)
	req := validRequest("ReBot")

	if err := env.f.RegisterVendorBot(env.ctx, req); err != nil {
		t.Fatalf("first RegisterVendorBot: %v", err)
	}
	original, err := env.f.GetVendorBot(env.ctx, req.Code)
	if err != nil {
		t.Fatalf("GetVendorBot after first register: %v", err)
	}
	originalCreatedAt := original.CreatedAt
	originalWebhookSecret := original.WebhookSecret

	// Re-register with a new title.
	req.Title = "Updated Title"
	if err := env.f.RegisterVendorBot(env.ctx, req); err != nil {
		t.Fatalf("second RegisterVendorBot: %v", err)
	}
	updated, err := env.f.GetVendorBot(env.ctx, req.Code)
	if err != nil {
		t.Fatalf("GetVendorBot after second register: %v", err)
	}
	if updated.Title != "Updated Title" {
		t.Errorf("Title = %q, want %q", updated.Title, "Updated Title")
	}
	if !updated.CreatedAt.Equal(originalCreatedAt) {
		t.Errorf("CreatedAt changed: got %v, want %v", updated.CreatedAt, originalCreatedAt)
	}
	if updated.WebhookSecret != originalWebhookSecret {
		t.Errorf("WebhookSecret changed on re-register: got %q, want %q",
			updated.WebhookSecret, originalWebhookSecret)
	}
}

// TestGetVendorBot_NotFound verifies ErrVendorBotNotFound for a missing record.
func TestGetVendorBot_NotFound(t *testing.T) {
	env := newTestEnv(t)
	_, err := env.f.GetVendorBot(env.ctx, "NoSuchBot")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, ErrVendorBotNotFound) {
		t.Errorf("expected ErrVendorBotNotFound, got: %v", err)
	}
}

// TestListEnabledVendorBots returns only enabled bots.
func TestListEnabledVendorBots(t *testing.T) {
	env := newTestEnv(t)

	// Register two bots.
	if err := env.f.RegisterVendorBot(env.ctx, validRequest("BotAlpha")); err != nil {
		t.Fatalf("register BotAlpha: %v", err)
	}
	if err := env.f.RegisterVendorBot(env.ctx, validRequest("BotBeta")); err != nil {
		t.Fatalf("register BotBeta: %v", err)
	}

	// Disable BotBeta.
	if err := env.f.SetVendorBotEnabled(env.ctx, "BotBeta", false); err != nil {
		t.Fatalf("SetVendorBotEnabled BotBeta: %v", err)
	}

	list, err := env.f.ListEnabledVendorBots(env.ctx)
	if err != nil {
		t.Fatalf("ListEnabledVendorBots: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("len(list) = %d, want 1", len(list))
	}
	if list[0].Data.Code != "BotAlpha" {
		t.Errorf("list[0].Code = %q, want BotAlpha", list[0].Data.Code)
	}
}

// TestSetVendorBotEnabled_Toggle verifies enable/disable toggling.
func TestSetVendorBotEnabled_Toggle(t *testing.T) {
	env := newTestEnv(t)
	req := validRequest("ToggleBot")
	if err := env.f.RegisterVendorBot(env.ctx, req); err != nil {
		t.Fatalf("RegisterVendorBot: %v", err)
	}

	// Disable.
	if err := env.f.SetVendorBotEnabled(env.ctx, req.Code, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	got, _ := env.f.GetVendorBot(env.ctx, req.Code)
	if got.Enabled {
		t.Error("Enabled = true after disable, want false")
	}

	// Re-enable.
	if err := env.f.SetVendorBotEnabled(env.ctx, req.Code, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	got, _ = env.f.GetVendorBot(env.ctx, req.Code)
	if !got.Enabled {
		t.Error("Enabled = false after re-enable, want true")
	}

	// Disable again and confirm it drops out of ListEnabled.
	if err := env.f.SetVendorBotEnabled(env.ctx, req.Code, false); err != nil {
		t.Fatalf("disable again: %v", err)
	}
	list, err := env.f.ListEnabledVendorBots(env.ctx)
	if err != nil {
		t.Fatalf("ListEnabledVendorBots: %v", err)
	}
	for _, entry := range list {
		if entry.Data.Code == req.Code {
			t.Errorf("disabled bot %q still appears in ListEnabledVendorBots", req.Code)
		}
	}
}

// TestSetVendorBotEnabled_NotFound verifies ErrVendorBotNotFound.
func TestSetVendorBotEnabled_NotFound(t *testing.T) {
	env := newTestEnv(t)
	err := env.f.SetVendorBotEnabled(env.ctx, "GhostBot", true)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, ErrVendorBotNotFound) {
		t.Errorf("expected ErrVendorBotNotFound, got: %v", err)
	}
}

// TestRegisterVendorBot_Validation verifies request-level validation.
func TestRegisterVendorBot_Validation(t *testing.T) {
	env := newTestEnv(t)

	tests := []struct {
		name    string
		req     RegisterVendorBotRequest
		wantErr string
	}{
		{
			name:    "missing code",
			req:     RegisterVendorBotRequest{Title: "T", BotTokenRef: "r", ProviderTokenRef: "r"},
			wantErr: "code",
		},
		{
			name:    "leading @ in code",
			req:     RegisterVendorBotRequest{Code: "@Bot", Title: "T", BotTokenRef: "r", ProviderTokenRef: "r"},
			wantErr: "code",
		},
		{
			name:    "missing title",
			req:     RegisterVendorBotRequest{Code: "Bot", BotTokenRef: "r", ProviderTokenRef: "r"},
			wantErr: "title",
		},
		{
			name:    "missing botTokenRef",
			req:     RegisterVendorBotRequest{Code: "Bot", Title: "T", ProviderTokenRef: "r"},
			wantErr: "botTokenRef",
		},
		// ProviderTokenRef is optional now (connected later via SetProviderToken),
		// so a missing provider token is no longer a registration failure.
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := env.f.RegisterVendorBot(env.ctx, tc.req)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if tc.wantErr != "" {
				errStr := err.Error()
				found := false
				for _, seg := range []string{tc.wantErr} {
					if len(errStr) > 0 && containsIgnoreCase(errStr, seg) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
				}
			}
		})
	}
}

func containsIgnoreCase(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub ||
		len(sub) == 0 ||
		indexByte(s, sub[0]) >= 0 && containsStr(s, sub))
}

func indexByte(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b || s[i] == b^0x20 {
			return i
		}
	}
	return -1
}

func containsStr(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

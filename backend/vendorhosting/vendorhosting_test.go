package vendorhosting

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/dal-go/dalgo/dal"
	"github.com/sneat-co/bookius/backend/facade4bookius"
	"github.com/sneat-co/sneat-go-core/sneatcoretesting"
)

var ctx = context.Background()

func resolverWithKey(t *testing.T, digit string) *Resolver {
	t.Helper()
	t.Setenv("BOOKIUS_SECRET_KEY", " "+strings.Repeat(digit, 64)+"\n")
	return NewResolver()
}

func encrypt(t *testing.T, r *Resolver, secret string) string {
	t.Helper()
	ref, err := r.Encrypt(secret)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func TestSecretsRoundTripEncrypted(t *testing.T) {
	r := resolverWithKey(t, "a")
	ref := encrypt(t, r, "stripe-token")
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(ref, "enc:"))
	if err != nil || !strings.HasPrefix(ref, "enc:") || strings.Contains(string(raw), "stripe") {
		t.Fatalf("ref = %q, %v", ref, err)
	}
	if again := encrypt(t, r, "stripe-token"); again == ref {
		t.Fatal("the same nonce was used twice")
	}
	if got, err := r.Resolve(ctx, ref); err != nil || got != "stripe-token" {
		t.Fatalf("resolved %q, %v", got, err)
	}
	if ref, err := r.Encrypt(""); err == nil || ref != "" {
		t.Fatalf("empty secret encrypted to %q, %v", ref, err)
	}
}

func TestUnreadableRefsAreRefused(t *testing.T) {
	foreign := encrypt(t, resolverWithKey(t, "b"), "stripe-token")
	r := resolverWithKey(t, "a")
	t.Setenv("EMPTY_TOKEN", "")
	for ref, want := range map[string]string{
		foreign:                   "decrypt failed",
		"enc:?":                   "bad encrypted ref",
		"enc:AAAA":                "encrypted ref too short",
		encrypt(t, r, "x")[:20+4]: "decrypt failed",
		"":                        "empty secret ref",
		"env:":                    "empty secret ref",
		"EMPTY_TOKEN":             `"EMPTY_TOKEN" resolved empty`,
	} {
		if got, err := r.Resolve(ctx, ref); err == nil || !strings.Contains(err.Error(), want) || got != "" {
			t.Errorf("%q: %q, %v; want %q", ref, got, err, want)
		}
	}
}

func TestWithoutAKeyOnlyEnvironmentRefsWork(t *testing.T) {
	ref := encrypt(t, resolverWithKey(t, "a"), "stripe-token")
	t.Setenv("BOT_TOKEN", "bot-token")
	for name, key := range map[string]string{"unset": "", "short": "abcd", "not hex": strings.Repeat("z", 64)} {
		t.Setenv("BOOKIUS_SECRET_KEY", key)
		if _, err := newAESSecretBox(); !errors.Is(err, ErrNoSecretKey) {
			t.Errorf("%s key: %v", name, err)
		}
		r := NewResolver()
		if _, err := r.Resolve(ctx, ref); !errors.Is(err, ErrNoSecretKey) {
			t.Errorf("%s key: decryption error = %v", name, err)
		}
		if _, err := r.Encrypt("secret"); !errors.Is(err, ErrNoSecretKey) {
			t.Errorf("%s key: encryption error = %v", name, err)
		}
		for _, ref := range []string{"BOT_TOKEN", "env:BOT_TOKEN"} {
			if got, err := r.Resolve(ctx, ref); err != nil || got != "bot-token" {
				t.Errorf("%s key: %s = %q, %v", name, ref, got, err)
			}
		}
	}
}

type secrets map[string]string

func (s secrets) Resolve(_ context.Context, ref string) (string, error) {
	if v, ok := s[ref]; ok {
		return v, nil
	}
	return "", errors.New("unknown secret")
}

// brokenDB fails every query.
type brokenDB struct {
	dal.DB
	err error
}

func (db brokenDB) ExecuteQueryToRecordsReader(context.Context, dal.Query) (dal.RecordsReader, error) {
	return nil, db.err
}

// One misconfigured vendor must not take down the others.
func TestResolveEnabledSkipsOnlyBotsWithoutABotToken(t *testing.T) {
	db := sneatcoretesting.NewMemoryDB()
	facade := facade4bookius.NewFacade(db, facade4bookius.Options{})
	for _, req := range []facade4bookius.RegisterVendorBotRequest{
		{Code: "Paid", Title: "Paid", BotTokenRef: "BOT", ProviderTokenRef: "STRIPE", VendorSpaceID: "space1"},
		{Code: "NoPayments", Title: "No payments yet", BotTokenRef: "BOT"},
		{Code: "LostPayments", Title: "Lost payments", BotTokenRef: "BOT", ProviderTokenRef: "missing"},
		{Code: "LostBot", Title: "Lost bot", BotTokenRef: "missing"},
		{Code: "Disabled", Title: "Disabled", BotTokenRef: "BOT"},
	} {
		if err := facade.RegisterVendorBot(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	if err := facade.SetVendorBotEnabled(ctx, "Disabled", false); err != nil {
		t.Fatal(err)
	}
	bots, err := ResolveEnabled(ctx, facade, secrets{"BOT": "bot-token", "STRIPE": "stripe-token"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ResolvedVendorBot{}
	for _, bot := range bots {
		if bot.WebhookSecret == "" {
			t.Errorf("%s has no webhook secret", bot.Code)
		}
		bot.WebhookSecret = ""
		got[bot.Code] = bot
	}
	want := map[string]ResolvedVendorBot{
		"Paid":         {Code: "Paid", Title: "Paid", BotToken: "bot-token", ProviderToken: "stripe-token", VendorSpaceID: "space1"},
		"NoPayments":   {Code: "NoPayments", Title: "No payments yet", BotToken: "bot-token"},
		"LostPayments": {Code: "LostPayments", Title: "Lost payments", BotToken: "bot-token"},
	}
	if len(bots) != len(want) || !reflect.DeepEqual(got, want) {
		t.Fatalf("resolved %+v, want %+v", got, want)
	}

	broken := brokenDB{db, errors.New("query failed")}
	if bots, err = ResolveEnabled(ctx, facade4bookius.NewFacade(broken, facade4bookius.Options{}), secrets{}); !errors.Is(err, broken.err) || bots != nil {
		t.Fatalf("%+v, %v", bots, err)
	}
}

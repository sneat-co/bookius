package models4bookius

import (
	"strings"
	"testing"
	"time"

	"github.com/strongo/validation"
)

func TestBookingTypeDbo_Validate(t *testing.T) {
	valid := BookingTypeDbo{SpaceID: "space1", Title: "Table 4", Slug: "table-4", DurationMinutes: 60, TargetKind: "table", ConfirmationMode: BookingConfirmationAutomatic, Capacity: 1, EnforceNoOverlap: true}
	for field, mutate := range map[string]func(*BookingTypeDbo){
		"":                 func(*BookingTypeDbo) {},
		"spaceID":          func(b *BookingTypeDbo) { b.SpaceID = " " },
		"title":            func(b *BookingTypeDbo) { b.Title = "" },
		"slug":             func(b *BookingTypeDbo) { b.Slug = "\t" },
		"durationMinutes":  func(b *BookingTypeDbo) { b.DurationMinutes = 0 },
		"targetKind":       func(b *BookingTypeDbo) { b.TargetKind = "" },
		"confirmationMode": func(b *BookingTypeDbo) { b.ConfirmationMode = "sometimes" },
		"capacity":         func(b *BookingTypeDbo) { b.Capacity = 0 },
		"enforceNoOverlap": func(b *BookingTypeDbo) { b.Capacity = 2 },
	} {
		b := valid
		mutate(&b)
		checkField(t, b.Validate(), field)
	}
}

func TestBookingSlot_Validate(t *testing.T) {
	start := time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)
	checkField(t, BookingSlot{Start: start, End: start.Add(1)}.Validate(), "")
	checkField(t, BookingSlot{End: start}.Validate(), "requestedSlot.start")
	checkField(t, BookingSlot{Start: start}.Validate(), "requestedSlot.end")
	checkField(t, BookingSlot{Start: start, End: start}.Validate(), "requestedSlot.end")
}

func TestVendorBotDbo_PaymentsConfigured(t *testing.T) {
	for ref, want := range map[string]bool{"": false, " ": false, "STRIPE": true} {
		if got := (&VendorBotDbo{ProviderTokenRef: ref}).PaymentsConfigured(); got != want {
			t.Errorf("%q: configured = %v", ref, got)
		}
	}
}

// checkField fails unless err blames field, or is nil when there is none.
func checkField(t *testing.T, err error, field string) {
	t.Helper()
	if field == "" {
		if err != nil {
			t.Errorf("valid data rejected: %v", err)
		}
	} else if !validation.IsValidationError(err) || !strings.Contains(err.Error(), "["+field+"]") {
		t.Errorf("error = %v, want one about %s", err, field)
	}
}

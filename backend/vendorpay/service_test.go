package vendorpay

import (
	"errors"
	"testing"
)

func TestCommitmentStartRef_RoundTripsAllowedIdentifiers(t *testing.T) {
	for _, id := range []string{"outing:123", "option_user:1", "ABC"} {
		ref, ok := StartRef(id)
		if !ok {
			t.Fatalf("StartRef(%q) rejected a valid identifier", id)
		}
		got, err := CommitmentIDFromStartRef(ref)
		if err != nil || got != id {
			t.Fatalf("CommitmentIDFromStartRef(%q) = %q, %v; want %q, nil", ref, got, err, id)
		}
	}
}

func TestCommitmentIDFromStartRef_RejectsUnsafePayloads(t *testing.T) {
	for _, ref := range []string{"", "with space", "with/slash", "with\\slash", "colon:in-ref", "emoji🙂"} {
		if _, err := CommitmentIDFromStartRef(ref); !errors.Is(err, ErrMalformedRef) {
			t.Errorf("CommitmentIDFromStartRef(%q) error = %v; want ErrMalformedRef", ref, err)
		}
	}
}

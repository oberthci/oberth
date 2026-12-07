package publicerr

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestPublicFailureNamesItsOwnerClass(t *testing.T) {
	for _, tc := range []struct {
		code  Code
		owner string
	}{
		{InvalidInput, "author"}, {Forbidden, "operator"}, {Unavailable, "infrastructure"}, {Invariant, "invariant"},
	} {
		t.Run(tc.owner, func(t *testing.T) {
			e := Classify(New(tc.code, "Named policy refused", "Correct the named policy before trying again.", errors.New("secret-SENTINEL")))
			body, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err := json.Unmarshal(body, &wire); err != nil {
				t.Fatal(err)
			}
			if wire["owner"] != tc.owner || strings.Contains(string(body), "SENTINEL") {
				t.Fatalf("failure owner missing or cause disclosed: %s", body)
			}
		})
	}
}

func TestUnknownFailureDoesNotAdviseRetry(t *testing.T) {
	e := Classify(errors.New("unexpected store failure: secret-SENTINEL"))
	if e.Code() != Invariant || strings.Contains(strings.ToLower(e.Remedy()), "retry") || strings.Contains(e.Error(), "SENTINEL") {
		t.Fatal("unknown bug became retry advice", e)
	}
}

func TestOwnerSurvivesRelabelingAndMixedOutagesDoNotBecomeRetryAdvice(t *testing.T) {
	operator := New(Unavailable, "Store needs repair", "Restore store permissions.", nil).WithOwner(OwnerOperator)
	transient := New(Unavailable, "Store is busy", "Retry when its writer finishes.", nil)
	for _, e := range []error{operator, errors.Join(operator, transient), errors.Join(transient, operator)} {
		got := Classify(e)
		if got.Owner() != OwnerOperator || got.Retryable() {
			t.Fatal("operator failure became retryable", got)
		}
	}
	wrapped := New(Unavailable, "Operation did not finish", "Inspect its recorded state.", errors.Join(transient, operator))
	if wrapped.Owner() != OwnerOperator || wrapped.Retryable() {
		t.Fatal("constructor hid a nontransient sibling", wrapped)
	}
}

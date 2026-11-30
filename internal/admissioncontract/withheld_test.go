package admissioncontract

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestWithheldMessagesAreBoundedAndDistinct(t *testing.T) {
	if CredentialWithheldReason == CredentialUnverifiedReason {
		t.Fatal("unknown proof became a negative proof")
	}
	for _, reason := range []string{CredentialWithheldReason, CredentialUnverifiedReason} {
		if err := publicerr.CheckMessage(reason, 40); err != nil {
			t.Fatal(err)
		}
	}
	if CredentialUnverifiedRemedy == "" || publicerr.CheckMessage(CredentialUnverifiedRemedy, 120) != nil {
		t.Fatal("unverified proof has no bounded remedy")
	}
}

package gitport

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type diagnosticExit struct{ detail string }

func (e diagnosticExit) Error() string { return e.detail }
func (diagnosticExit) ExitCode() int   { return 128 }

func TestNativeFailureCauseRetainsFactsWithoutCredentials(t *testing.T) {
	credential := "https://fixture-user:credential-SENTINEL@forge.example/repo; token=token-SENTINEL"
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{nil, "cause unavailable"},
		{errors.New(credential), "unclassified native failure"},
		{errors.New("permission denied; " + credential), "permission denied"},
		{diagnosticExit{"non-directory in the way; " + credential}, "non-directory in the way; exit_status=128"},
		{errors.Join(context.Canceled, errors.New(credential)), "operation cancelled"},
		{errors.Join(context.DeadlineExceeded, errors.New(credential)), "operation deadline exceeded"},
		{errors.New("the forge evidence was superseded; " + credential), "the forge evidence was superseded"},
	} {
		if got := (&UnavailableError{Cause: tc.cause}).NativeFailureCause(); got != tc.want || strings.Contains(got, "SENTINEL") {
			t.Fatal("native diagnostic lost safe facts or copied credential material")
		}
	}
}

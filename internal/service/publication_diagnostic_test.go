package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestPublicationDiagnosticKeepsOnlyPublicContext(t *testing.T) {
	cause := errors.New("private-native-SENTINEL")
	public := publicerr.New(publicerr.Forbidden, "Publication was refused.", "Repair repository access.", cause)
	public.Context = []string{"Public key fingerprint: SHA256:fixture"}
	public.Detail = "Selected ref: refs/heads/main"
	interruption := publicerr.New(publicerr.Unavailable, "Publication receipt is unconfirmed.", "Inspect publication_list before retrying.", context.DeadlineExceeded)
	for _, tc := range []struct {
		name   string
		err    error
		want   string
		logged bool
	}{
		{"local git", &gitport.UnavailableError{Op: "git", Cause: cause}, "The Git operation could not finish.", true},
		{"forge", &gitport.UnavailableError{Op: "forge", Cause: cause, DeniedKey: "SHA256:fixture"}, "Public key fingerprint: SHA256:fixture", false},
		{"public context", public, "Public key fingerprint: SHA256:fixture", false},
		{"public interruption", interruption, interruption.Reason(), false},
		{"unknown", cause, "Operation failed.", true},
		{"cancel", context.Canceled, context.Canceled.Error(), false},
		{"deadline", context.DeadlineExceeded, context.DeadlineExceeded.Error(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logged error
			s := &Service{c: Config{OnError: func(err error) { logged = err }}}
			detail := s.publicationFailureDetail(tc.err)
			if strings.Contains(detail, "SENTINEL") || !strings.Contains(detail, tc.want) {
				t.Fatal("unsafe or missing public diagnosis", detail)
			}
			if tc.logged != (logged != nil) || tc.logged && !errors.Is(logged, cause) {
				t.Fatal("operator lost original private cause", logged)
			}
			if errors.Is(tc.err, public) && !strings.Contains(detail, public.Detail) {
				t.Fatal("permitted public detail lost", detail)
			}
		})
	}
}

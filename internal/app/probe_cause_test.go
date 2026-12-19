package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/gitport"
)

// identityRefused is the git-ssh shim's fixed headline, gitssh.ReasonIdentityRefused;
// app may not import gitssh.
const identityRefused = "Git SSH identity was refused."

// The probe's log cause is a fixed class; native Git text stays in Detail,
// which only selects fixed public shim headlines.
func TestProbeCauseCarriesNoNativeGitText(t *testing.T) {
	t.Parallel()
	const native = "remote: Repository not found.\nfatal: unable to access 'https://user:sentinel-secret@forge.invalid/x.git/'"
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&gitport.UnavailableError{Op: "forge", Command: "ls-remote", Cause: errors.New(native)}, "repository not found"},
		{&gitport.UnavailableError{Op: "forge", Command: "ls-remote", NativeReason: identityRefused, Cause: errors.New(native + "\n" + identityRefused)}, "git ssh identity was refused"},
		{errors.Join(errors.New("output limit"), &gitport.UnavailableError{Op: "git", Command: "ls-remote", Cause: errors.New(native)}), "repository not found"},
		{errors.New(native), ""},
	} {
		git := fake.Git{Remote: func(context.Context, string, string) (gitport.Ref, error) { return gitport.Ref{}, tc.err }}
		c := app.Checks{Git: git, Deadline: context.WithTimeout}
		result := c.CheckRepository(t.Context(), app.ProbeKey{Repository: request().Repository})
		if result.Cause == "" || strings.Contains(result.Cause, "sentinel-secret") || strings.Contains(result.Cause, "remote:") {
			t.Fatalf("probe log cause carries native Git text: %q", result.Cause)
		}
		if tc.want != "" && result.Cause != tc.want {
			t.Fatalf("probe log cause = %q, want %q", result.Cause, tc.want)
		}
		if result.Detail == "" {
			t.Fatal("probe detail lost the shim headlines it is read for", result)
		}
	}
}

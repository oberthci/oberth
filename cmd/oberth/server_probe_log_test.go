package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/gitport"
)

// A failed repository check logs its fixed class, never Git's own text.
func TestRepositoryCheckLogCarriesNoNativeGitText(t *testing.T) {
	t.Parallel()
	const native = "remote: Repository not found.\nfatal: unable to access 'https://user:sentinel-secret@forge.invalid/x.git/'"
	git := fake.Git{Remote: func(context.Context, string, string) (gitport.Ref, error) {
		return gitport.Ref{}, &gitport.UnavailableError{Op: "forge", Command: "ls-remote", Cause: errors.New(native)}
	}}
	checks := app.Checks{Git: git, Deadline: context.WithTimeout}
	var log bytes.Buffer
	admin := serverAdministration{&serverOwners{c: &composition{diagnostic: &log}}}
	if err := admin.repositoryProbeError(t.Context(), "team/x", checks.CheckRepository(t.Context(), app.ProbeKey{Repository: "team/x"})); err == nil {
		t.Fatal("a failed repository check returned no refusal")
	}
	line := log.String()
	if !strings.Contains(line, `cause="repository not found"`) || strings.Contains(line, "sentinel-secret") || strings.Contains(line, "remote:") || strings.Count(line, "\n") != 1 {
		t.Fatalf("repository check log line = %q", line)
	}
}

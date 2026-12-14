package client

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestNamedOutputDirectoryRemedyKeepsProfileRemedy(t *testing.T) {
	for _, missing := range []bool{false, true} {
		namedOutputDirectoryCase(t, missing)
	}
}

func namedOutputDirectoryCase(t *testing.T, missing bool) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "output")
	if !missing {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "handoff")
	called := false
	bearerErr := ActivateBearer(t.Context(), path, func(context.Context, string) error { called = true; return nil })
	_, inviteErr := (&Client{}).Invite(t.Context(), apicontract.UplinkInviteArgs{}, path, fixtureHostKeys)
	for _, err := range []error{bearerErr, inviteErr} {
		var problem *publicerr.Error
		if !errors.As(err, &problem) || problem.Remedy() != "Create a private directory with mkdir -m 700 and use a path inside it." {
			t.Fatal("named output lacks private-directory remedy", err)
		}
	}
	if called {
		t.Fatal("refused bearer reached activation")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("refusal wrote output", err)
	}
	if !missing {
		assertManagedDirectoryRemedy(t, dir, path)
	}
}

func assertManagedDirectoryRemedy(t *testing.T, dir, path string) {
	t.Helper()
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0755 {
		t.Fatal("refusal changed folder permissions", err)
	}
	_, err = directory(dir, true)
	var problem *publicerr.Error
	if !errors.As(err, &problem) || problem.Remedy() != "Use an owned directory and run chmod 700 on the path shown below." {
		t.Fatal("profile directory remedy changed", err)
	}
	err = ReservePrivate(path)
	if !errors.As(err, &problem) || problem.Remedy() != fileMessages()["directory"][1] {
		t.Fatal("managed credential reservation remedy changed", err)
	}
}

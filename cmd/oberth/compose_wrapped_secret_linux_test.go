package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestComposedPatchOnlySecretOutageExitsBeforeHold(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	backend := f.secretBackend(t)
	backend.Fail = "/auth/" + f.config.SecretStore.AuthMount + "/login"
	f.prepareSecretCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	if err := f.administratorClient(t).Invoke(t.Context(), "access_allow", apicontract.AccessAllowArgs{Repo: gittest.Repository, Workflow: ".oberth/build.yaml", Step: "build", Secret: "registry/key"}, nil); err != nil {
		t.Fatal(err)
	}
	f.bindClient(t)
	f.git.Git(t, f.git.Work, "push", "-o", "oberth.run=1", "oberth", "HEAD:refs/heads/secret")
	run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
	f.executeSecretStep(t, run, f.deliverSource(t, run), true)
}

// Use the hold runtime's existing private-directory test seam. A native Pod
// supplies these directories; the command under test never creates namespaces.
func (f *composedFixture) composedSecretCommand(t *testing.T, ctx context.Context, argv []string, env map[string]string) *exec.Cmd {
	t.Helper()
	root := composedSecretRoot(t, f.binary)
	argv = slices.Clone(argv)
	if argv[0] == "/run/oberth/bin/oberth" {
		argv[0] = filepath.Join(root, "run/oberth/bin/oberth")
		return exec.CommandContext(ctx, argv[0], argv[1:]...)
	}
	argv[3] = filepath.Join(root, "run/oberth/bin/oberth")
	args, err := json.Marshal(argv[1:])
	if err != nil {
		t.Fatal(err)
	}
	env["OBERTH_COMPOSE_HOLD_ROOT"] = filepath.Join(root, "oberth-hold/state")
	env["OBERTH_COMPOSE_HOLD_ARGV"] = string(args)
	return exec.CommandContext(ctx, composedHoldBinary(t, ctx), "-test.run=^TestComposedWrappedSecretProcess$")
}

func composedHoldBinary(t *testing.T, ctx context.Context) string {
	t.Helper()
	if binary := sharedTestProgram(t, "OBERTH_ARGOJOB_TEST"); binary != "" {
		return binary
	}
	_ = composeBinary(t)
	cliBinary.holdOnce.Do(func() {
		cliBinary.holdPath = filepath.Join(cliBinary.directory, "argojob.test")
		command := exec.CommandContext(ctx, "go", "test", "-c", "-race", "-o", cliBinary.holdPath, "../../internal/argojob")
		if output, err := command.CombinedOutput(); err != nil {
			cliBinary.holdErr = fmt.Errorf("compile composed hold fixture: %w: %s", err, output)
		}
	})
	if cliBinary.holdErr != nil {
		t.Fatal(cliBinary.holdErr)
	}
	return cliBinary.holdPath
}

func TestComposedHoldUsesSharedProgram(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBERTH_ARGOJOB_TEST", binary)
	t.Setenv("PATH", "")
	if got := composedHoldBinary(t, t.Context()); got != binary {
		t.Fatal("shared hold program was not used", got)
	}
}

func TestComposedSecretCommandNeedsNoNamespaces(t *testing.T) {
	f := &composedFixture{binary: composeBinary(t)}
	for _, argv := range [][]string{
		{"/run/oberth/bin/oberth", "secretstore", "exec", "--", "true"},
		{"/oberth-hold/bin/oberth-hold", "run", "--", "/run/oberth/bin/oberth", "secretstore", "exec", "--", "true"},
	} {
		command := f.composedSecretCommand(t, t.Context(), argv, map[string]string{})
		if command.SysProcAttr != nil {
			t.Fatal("composed delivery must not require process privileges", command.SysProcAttr)
		}
	}
}

func TestComposedSecretRootPreservesSharedExecutable(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "oberth")
	if err := testwait.WriteExecutable(binary, []byte("fixture executable"), 0700); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(binary)
	if err != nil {
		t.Fatal(err)
	}
	root := composedSecretRoot(t, binary)
	for _, path := range []string{"oberth-hold/bin/oberth-hold", "run/oberth/bin/oberth"} {
		info, err := os.Stat(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		if os.SameFile(before, info) {
			t.Fatal("private helper reused shared executable inode")
		}
	}
	after, err := os.Stat(binary)
	if err != nil {
		t.Fatal(err)
	}
	if before.Sys().(*syscall.Stat_t).Ctim != after.Sys().(*syscall.Stat_t).Ctim {
		t.Fatal("private helper changed shared executable metadata")
	}
}

func composedSecretRoot(t *testing.T, binary string) string {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"oberth-hold/bin", "run/oberth/bin", "oberth-hold/state"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	private := filepath.Join(root, "oberth-hold/bin/oberth-hold")
	copyComposedExecutable(t, binary, private)
	if err := os.Link(private, filepath.Join(root, "run/oberth/bin/oberth")); err != nil {
		t.Fatal(err)
	}
	return root
}

func copyComposedExecutable(t *testing.T, source, target string) {
	t.Helper()
	body, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := testwait.WriteExecutable(target, body, 0555); err != nil {
		t.Fatal(err)
	}
}

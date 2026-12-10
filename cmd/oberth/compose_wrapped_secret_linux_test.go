package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/stateport"
)

// Give the admitted helper its private state mount without changing the host.
func TestComposedWrappedSecretProcess(t *testing.T) {
	root := os.Getenv("OBERTH_COMPOSE_HOLD_ROOT")
	if root == "" {
		return
	}
	var argv []string
	if err := json.Unmarshal([]byte(os.Getenv("OBERTH_COMPOSE_HOLD_ARGV")), &argv); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mount("/", filepath.Join(root, "host"), "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Chroot(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	env := slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "OBERTH_COMPOSE_HOLD_") })
	if err := syscall.Exec(argv[0], argv, env); err != nil {
		t.Fatal(err)
	}
}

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

func (f *composedFixture) composedSecretCommand(t *testing.T, ctx context.Context, argv []string, env map[string]string) *exec.Cmd {
	t.Helper()
	root := composedSecretRoot(t, f.binary)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(argv)
	env["OBERTH_COMPOSE_HOLD_ROOT"], env["OBERTH_COMPOSE_HOLD_ARGV"] = root, string(args)
	command := exec.CommandContext(ctx, self, "-test.run=^TestComposedWrappedSecretProcess$")
	command.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}, GidMappingsEnableSetgroups: false}

	return command
}

func composedSecretRoot(t *testing.T, binary string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "host"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"oberth-hold/bin/oberth-hold", "run/oberth/bin/oberth"} {
		target := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(binary, target); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "oberth-hold/state"), 0700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("/")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "host" && e.Name() != "run" && e.Name() != "oberth-hold" {
			if err := os.Symlink("host/"+e.Name(), filepath.Join(root, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

//go:build linux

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
)

func TestComposedNativeSecretProcess(t *testing.T) {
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
	if err := syscall.Mount(cwd, filepath.Join(root, "work/src"), "", syscall.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Chroot(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir("/work/src"); err != nil {
		t.Fatal(err)
	}
	env := slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "OBERTH_COMPOSE_HOLD_") })
	if err := syscall.Exec(argv[0], argv, env); err != nil {
		t.Fatal(err)
	}
}

func (f *composedFixture) composedNativeSecretCommand(t *testing.T, ctx context.Context, argv []string, env map[string]string) *exec.Cmd {
	t.Helper()
	root := composedNativeSecretRoot(t, f.binary)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(argv)
	env["OBERTH_COMPOSE_HOLD_ROOT"], env["OBERTH_COMPOSE_HOLD_ARGV"] = root, string(args)
	command := exec.CommandContext(ctx, self, "-test.run=^TestComposedNativeSecretProcess$")
	command.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}, GidMappingsEnableSetgroups: false}

	return command
}

func composedNativeSecretRoot(t *testing.T, binary string) string {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"host", "oberth-hold/bin", "run/oberth/bin", "oberth-hold/state", "work/src"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	private := filepath.Join(root, "oberth-hold/bin/oberth-hold")
	copyComposedExecutable(t, binary, private)
	if err := os.Link(private, filepath.Join(root, "run/oberth/bin/oberth")); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("/")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "host" && e.Name() != "run" && e.Name() != "oberth-hold" && e.Name() != "work" {
			if err := os.Symlink("host/"+e.Name(), filepath.Join(root, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

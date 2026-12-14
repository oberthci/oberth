package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallDocsNameRunCap(t *testing.T) {
	section := installDocSection(t, "## Review and install")
	if !strings.Contains(section, "`--parallel N|auto`") {
		t.Fatal("install docs omit run cap flag")
	}
}

func TestInstallDocsRemoveCheckoutBinding(t *testing.T) {
	section := installDocSection(t, "## Remove an installation")
	for _, command := range []string{"git remote remove oberth", "git config --local --remove-section oberth"} {
		if !strings.Contains(section, "`"+command+"`") {
			t.Fatal("local cleanup omits", command)
		}
	}
	dir := filepath.Join(t.TempDir(), "checkout")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return string(out)
	}
	run("init", "-q")
	run("remote", "add", "oberth", "ssh://git@example.invalid/project")
	run("config", "--local", "oberth.profile", "retired")
	run("config", "--local", "other.keep", "yes")
	for _, command := range []string{"git remote remove oberth", "git config --local --remove-section oberth"} {
		words := strings.Fields(command)
		run(words[1:]...)
	}
	if got := run("config", "--local", "--list"); strings.Contains(got, "oberth.") || !strings.Contains(got, "other.keep=yes") {
		t.Fatal("cleanup scope differs", got)
	}
}

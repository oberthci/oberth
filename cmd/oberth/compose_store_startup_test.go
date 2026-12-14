//go:build linux || darwin

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/testwait"
)

func TestConditionStoreStartupFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, script string
		want         []string
	}{
		{"missing executable", "", []string{"local store did not start", "executable file not found"}},
		{"exit", "echo store-stdout; echo store-stderr >&2; exit 23", []string{"exit status 23", "store-stdout", "store-stderr"}},
		{"clean exit", "echo stopped-before-ready; exit 0", []string{"exit status 0", "stopped-before-ready"}},
		{"workspace", `
[ "$HOME" != "$OBERTH_STORE_PARENT_HOME" ] || exit 31
[ "$PWD" = "$HOME" ] || exit 32
touch "$HOME/workspace-probe" || exit 33
case " $* " in *" -dev-no-store-token "*) ;; *) exit 34;; esac
echo writable-workspace; exit 23`, []string{"exit status 23", "writable-workspace"}},
		{"output tail", `
echo discarded-first-line
head -c 131072 /dev/zero | tr '\000' x
printf '\n'
i=0; while [ "$i" -lt 30 ]; do echo "old-line-$i"; i=$((i+1)); done
echo last-stdout; echo last-stderr >&2; exit 23`, []string{"exit status 23", "old-line-29", "last-stdout", "last-stderr"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := conditionStoreFailure(t, tc.script)
			for _, want := range tc.want {
				if !strings.Contains(string(out), want) {
					t.Errorf("missing %q in failure:\n%s", want, out)
				}
			}
			if len(out) > conditionStoreOutputLimit || strings.Contains(string(out), "discarded-first-line") || strings.Contains(string(out), "old-line-0\n") {
				t.Fatalf("startup output was not bounded to its tail: %d bytes", len(out))
			}
		})
	}
}

func TestConditionStoreStartupChild(t *testing.T) {
	if os.Getenv("OBERTH_STORE_STARTUP_CHILD") == "1" {
		startConditionStore(t)
	}
}

func TestConditionStoreOutputDropsOversizedLines(t *testing.T) {
	var output conditionStoreOutput
	for _, part := range []string{strings.Repeat("a", conditionStoreOutputLimit+1), "discarded-suffix\n", "last"} {
		if _, err := output.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
		if len(output.line) > conditionStoreOutputLimit || len(output.data) > conditionStoreOutputLimit {
			t.Fatal("store output exceeded its line or tail bound")
		}
	}
	if output.String() != "last" {
		t.Fatal("oversized line was not discarded through the next newline")
	}
}

func conditionStoreFailure(t *testing.T, script string) []byte {
	t.Helper()
	bin := t.TempDir()
	searchPath := bin
	if script != "" {
		searchPath += ":/usr/bin:/bin"
		if err := testwait.WriteExecutable(filepath.Join(bin, "bao"), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := testwait.Context(t)
	defer cancel()
	deadline, _ := ctx.Deadline()
	remaining := time.Until(deadline) //nolint:forbidigo // Bound the child by this fixture watchdog.
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConditionStoreStartupChild$", "-test.timeout="+remaining.String())
	command.Env = append(os.Environ(), "OBERTH_STORE_STARTUP_CHILD=1", "HOME=/dev/null", "OBERTH_STORE_PARENT_HOME=/dev/null", "PATH="+searchPath)
	out, err := command.CombinedOutput()
	if err == nil || ctx.Err() != nil {
		t.Fatalf("startup failure was not prompt: %v; %v\n%s", err, ctx.Err(), out)
	}
	return out
}

package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/sshserver"
	"k8s.io/utils/clock"
)

func TestComposedGitLeaseIsAbsentFromNativeTraces(t *testing.T) {
	f := leaseFixtureGit(t, leaseFixtureStore(t), composeBinary(t))
	sshCommand := "ssh -F /dev/null -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o GlobalKnownHostsFile=/dev/null -o UserKnownHostsFile=" + shellArgument(f.pins) + " -i " + shellArgument(f.identity)
	trace := append(leaseGitEnv(), "GIT_TRACE=1", "GIT_TRACE_PACKET=1", "GIT_SSH_COMMAND="+sshCommand)
	git := func(args ...string) (string, error) {
		command := exec.CommandContext(t.Context(), f.Binary, args...)
		command.Dir, command.Env = f.Work, trace
		out, err := command.CombinedOutput()
		return string(out), err
	}
	leased, err := git("fetch", "oberth")
	if err != nil {
		t.Fatalf("leased file remote fetch: %v: %s", err, leased)
	}
	handle := f.leaseID.Load()
	if handle == nil || *handle == "" {
		t.Fatal("pack did not receive lease attribution")
	}
	if strings.Contains(leased, *handle) {
		t.Fatal("lease handle in file transport trace")
	}
	url := "ssh://git@" + f.address + "/" + gittest.Repository + ".git"
	for _, args := range [][]string{
		{"clone", url, filepath.Join(t.TempDir(), "clone")},
		{"fetch", url},
		{"push", url, "HEAD:refs/heads/lease-fixture"},
	} {
		output, err := git(args...)
		if err == nil || strings.Count(output, gitport.AgentLeaseRequired) != 1 || strings.Contains(output, *handle) {
			t.Fatalf("unleased %s did not print exactly one safe remedy: %v", args[0], err)
		}
	}
	if f.packs.Load() != 1 {
		t.Fatalf("unleased command reached %d pack invocations", f.packs.Load())
	}
}

func TestComposedAcceptedGitPushSurvivesLeaseEnd(t *testing.T) {
	state := leaseFixtureStore(t)
	result := make(chan error, 1)
	f := leaseFixtureGit(t, state, composeBinary(t), func(f *leaseGitFixture, _ sshserver.Session) {
		end := f.endLease.Load()
		if end == nil {
			t.Error("receive had no lease")
			return
		}
		(*end)()
		rows, err := state.LiveAgentLeases(t.Context(), clock.RealClock{}.Now())
		if len(rows) != 0 {
			t.Error("lease still live after explicit end")
		}
		result <- err
	})
	f.Git(t, f.Work, "push", "oberth", "HEAD:refs/heads/accepted")
	if got := f.Git(t, f.Bare, "rev-parse", "refs/heads/accepted"); got != f.Commit {
		t.Fatalf("accepted push was lost: %s", got)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("lease end did not occur before status reply")
	}
}

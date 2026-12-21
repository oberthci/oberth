package main

import (
	"bytes"
	"context"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/sshserver"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"k8s.io/utils/clock"
)

func TestComposedCommandSignalsEndLease(t *testing.T) {
	binary := composeBinary(t)
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGKILL} {
		t.Run(signal.String(), func(t *testing.T) {
			state := leaseFixtureStore(t)
			started := make(chan struct{}, 1)
			bindings := fake.Bindings()
			bindings.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(ctx context.Context) (apicontract.RunRecord, error) {
				started <- struct{}{}
				<-ctx.Done()
				return apicontract.RunRecord{}, ctx.Err()
			}}
			environment, _, _, _ := leaseFixtureAPI(t, state, bindings)
			cmd := leaseRunGet(t.Context(), binary, environment)
			signalLeasedProcess(t, cmd, started, signal)
			rows, err := state.LiveAgentLeases(t.Context(), clock.RealClock{}.Now())
			if err != nil {
				t.Fatal(err)
			}
			if signal != syscall.SIGKILL {
				assertNoInterruptLeases(t, state)
				return
			}
			if len(rows) != 1 {
				t.Fatalf("killed command should await expiry: %d rows", len(rows))
			}
			expiry := rows[0].Action.At.Add(stateport.AgentLeaseTTL)
			for _, check := range []struct {
				at   time.Time
				want int
			}{{expiry.Add(-time.Nanosecond), 1}, {expiry, 0}} {
				live, err := state.LiveAgentLeases(t.Context(), check.at)
				if err != nil || len(live) != check.want {
					t.Fatalf("killed command at %v: %d rows, want %d: %v", check.at, len(live), check.want, err)
				}
			}
		})
	}
}

func TestComposedGitPushSignalsEndLease(t *testing.T) {
	binary := composeBinary(t)
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGKILL} {
		t.Run(signal.String(), func(t *testing.T) {
			state := leaseFixtureStore(t)
			started := make(chan struct{}, 1)
			release := make(chan struct{})
			defer close(release)
			git := leaseFixtureGitRun(t, state, binary, func(ctx context.Context, _ *leaseGitFixture, session sshserver.Session) error {
				if session.Command.Service != "git-receive-pack" || stateport.AgentLeaseAttribution(ctx, session.Identity.Actor).ID == "" {
					t.Error("push did not reach lease admission")
				}
				started <- struct{}{}
				<-ctx.Done()
				// Accepted server work may finish after the client disconnects.
				<-release
				return ctx.Err()
			})
			cmd := exec.CommandContext(t.Context(), git.Binary, "push", "oberth", "HEAD:refs/heads/interrupted")
			cmd.Dir, cmd.Env = git.Work, leaseGitEnv()
			signalLeasedProcess(t, cmd, started, signal)
			// The SSH server owns cleanup; wait for its completion after the client exits.
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			select {
			case <-git.ended:
				assertNoInterruptLeases(t, state)
			case <-ctx.Done():
				t.Fatal("disconnected push kept its server lease")
			}
		})
	}
}

func signalLeasedProcess(t *testing.T, cmd *exec.Cmd, started <-chan struct{}, signal syscall.Signal) {
	t.Helper()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("command exited before booking: %v: %s", err, output.String())
	case <-t.Context().Done():
		t.Fatal("command never booked")
	}
	if err := syscall.Kill(-cmd.Process.Pid, signal); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		t.Fatal("interrupted command reported success")
	}
}

func assertNoInterruptLeases(t *testing.T, state *store.Store) {
	t.Helper()
	rows, err := state.LiveAgentLeases(t.Context(), clock.RealClock{}.Now())
	if err != nil || len(rows) != 0 {
		t.Fatalf("interrupted command left %d live leases: %v", len(rows), err)
	}
}

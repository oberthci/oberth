package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

// #2655: a commit resume admits the fix, builds two source archives and streams
// one to the hold helper. The service's 10-second read budget ended that work
// while the tool's own deadline still had time, as "assist source unavailable".
// Other resumes keep the read budget that their dispatch recovery is sized to.
func TestCommitResumeKeepsToolDeadline(t *testing.T) {
	for _, commit := range []string{head, ""} {
		t.Run(map[bool]string{true: "commit", false: "rerun"}[commit != ""], func(t *testing.T) {
			f, r, _ := liveCommitFixture(t, true)
			parkFixtureCommit(t, f, r)
			deadline := time.Unix(4102444800, 0) // Fixed and far ahead; only compared.
			ctx, cancel := context.WithDeadline(t.Context(), deadline)
			defer cancel()
			var got time.Time
			f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
				got, _ = ctx.Deadline()
				if commit == "" {
					return nil
				}
				return dispatchFixtureCommit(ctx, q)
			}
			h := fixtureHold(runID)
			call, err := f.s.PrepareRunResume(ctx, workerCaller(), apicontract.RunResumeArgs{ID: runID, Commit: commit, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = call(ctx); err != nil {
				t.Fatal(err)
			}
			if got.Equal(deadline) != (commit != "") {
				t.Fatalf("resume deadline %v with tool deadline %v", got, deadline)
			}
		})
	}
}

// expiringContext reports its deadline as passed once its done channel closes.
type expiringContext struct {
	context.Context
	done chan struct{}
}

func (c *expiringContext) Done() <-chan struct{} { return c.done }
func (c *expiringContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// The server's deadline ended the action, not the caller: the refusal counts.
func TestToolDeadlineResumeCountsRefusal(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(map[bool]string{false: "before-accept", true: "after-accept"}[accepted], func(t *testing.T) {
			checkToolDeadlineRefusal(t, accepted)
		})
	}
}

func checkToolDeadlineRefusal(t *testing.T, accepted bool) {
	t.Helper()
	f := heldFixture(t)
	expiring := &expiringContext{Context: t.Context(), done: make(chan struct{})}
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if accepted {
			if _, err := q.BeforeResume(ctx); err != nil {
				return err
			}
		}
		close(expiring.done)
		<-ctx.Done() // The service's own budget context follows its parent.
		return publicerr.New(publicerr.InvalidTransition, "assist source unavailable", "Read the server log.", ctx.Err())
	}
	h := fixtureHold(runID)
	call, err := f.s.PrepareRunResume(expiring, workerCaller(), apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = call(expiring); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	for _, row := range f.store.native.Audits() {
		var audit stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &audit) == nil && audit.RefusalReason == "assist source unavailable" {
			return
		}
	}
	t.Fatal("deadline refusal not recorded")
}

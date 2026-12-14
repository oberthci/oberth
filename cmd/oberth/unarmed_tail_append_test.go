package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestUnarmedTailFollowsAppendedCaptureExactlyOnce(t *testing.T) {
	t.Parallel()
	for _, ending := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		t.Run(string(ending), func(t *testing.T) {
			output := unarmedTailAppend(t, ending, true)
			if strings.Count(output, "finished attempt\n") != 1 {
				t.Fatal("tail omitted or replayed appended capture", output)
			}
		})
	}
}

func TestUnarmedLogFollowsAppendedCaptureExactlyOnce(t *testing.T) {
	t.Parallel()
	for _, ending := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		t.Run(string(ending), func(t *testing.T) {
			output := unarmedTailAppend(t, ending, false)
			if strings.Count(output, "finished attempt\n") != 1 {
				t.Fatal("forward log omitted appended capture", output)
			}
		})
	}
}

func TestRetainedTailEndTracksRunCompletion(t *testing.T) {
	t.Parallel()
	for _, ending := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		t.Run(string(ending), func(t *testing.T) {
			reader, run, entry, _ := unassistedLogFixture(t)
			if err := captureUnassistedLog(t.Context(), reader, run.ID, entry); err != nil {
				t.Fatal(err)
			}
			request := apicontract.RunLogsArgs{ID: run.ID, Step: "build", Tail: new(true), Raw: true}
			page, err := reader.Read(t.Context(), run, request)
			if err != nil || page.Meta.EndByteOffset != 45 || page.Meta.Follow || page.Meta.Copying {
				t.Fatal("active run lost its completed capture end", page, err)
			}
			run.Status = ending
			if err := finishUnarmedTail(t.Context(), reader, run, unassistedLogStep(entry, stepmodel.StepRunning)); err != nil {
				t.Fatal(err)
			}
			page, err = reader.Read(t.Context(), run, request)
			if err != nil || page.Meta.EndByteOffset != 0 || !strings.Contains(page.Content, "unassisted final output\n") {
				t.Fatal("finished tail changed content or continuation metadata", page, err)
			}
		})
	}
}

func unarmedTailAppend(t *testing.T, ending stepmodel.RunStatus, tail bool) string {
	t.Helper()
	reader, run, entry, svc := unassistedLogFixture(t)
	if entry.Step == "" {
		t.Fatal("fixture needs an aggregate logical-step selector")
	}
	old, err := reader.owner.c.logs.Reserve(t.Context(), run.ID, entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("earlier attempt\n"))}); err != nil {
		t.Fatal(err)
	}
	next := entry
	next.NodeID, next.PodUID, next.PodName = "next-node", "next-uid", "next-pod"
	pending, err := reader.owner.c.logs.Reserve(t.Context(), run.ID, next)
	if err != nil {
		t.Fatal(err)
	}
	step := unassistedLogStep(next, stepmodel.StepRunning)
	step.AttemptCount = 2
	step.Attempts = append([]stepmodel.StepAttempt{{NodeID: entry.NodeID, PodName: entry.PodName, Status: stepmodel.StepFailed}}, step.Attempts...)
	saveReaderStep(t, reader, run, step)
	assertUnarmedCopyingTail(t, reader, run)
	app, out, diagnostic := fixture(t, svc.Bindings())
	waits := 0
	app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if waits > 3 {
			return context.DeadlineExceeded
		}
		if waits == 1 {
			assertNoPrematureRerun(t, out.String()+diagnostic.String())
			return pending.Capture(ctx, runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("finished attempt\n"))})
		}
		assertFirstCaptureRead(t, waits, out.String())
		if waits == 3 {
			run.Status = ending
			return finishUnarmedTail(ctx, reader, run, step)
		}
		return nil
	}
	args := []string{"log", run.ID, "build"}
	if tail {
		args = append(args, "--tail", "--follow")
	}
	code := app.run(t.Context(), args)
	if code != 0 || waits != 3 || strings.Count(out.String(), "earlier attempt\n") != 1 {
		t.Fatal("tail lost or replayed appended capture", code, waits, out.String(), diagnostic.String())
	}
	return out.String()
}

func assertNoPrematureRerun(t *testing.T, output string) {
	t.Helper()
	if strings.Contains(output, "run again") || strings.Contains(output, "container capture incomplete") {
		t.Fatal("follower advised a rerun while the copy was active", output)
	}
}

func assertFirstCaptureRead(t *testing.T, waits int, output string) {
	t.Helper()
	if waits == 2 && strings.Count(output, "finished attempt\n") != 1 {
		t.Error("the first read after capture lost or replayed output", output)
	}
}

func finishUnarmedTail(ctx context.Context, reader serverLogs, run stateport.Run, step stepmodel.RunStep) error {
	step.Status = stepmodel.StepPassed
	if run.Status != stepmodel.RunPassed {
		step.Status = stepmodel.StepFailed
	}
	step.Attempts[len(step.Attempts)-1].Status = step.Status
	if err := reader.owner.c.store.SaveProgress(ctx, run.ID, stateport.Progress{Steps: []stepmodel.RunStep{step}}); err != nil {
		return err
	}
	latest, err := reader.owner.c.store.Run(ctx, run.ID)
	if err != nil {
		return err
	}
	return reader.owner.c.store.Finish(ctx, stateport.Action{}, stateport.RunUpdate{ID: run.ID, Revision: latest.Revision, Status: run.Status})
}

func assertUnarmedCopyingTail(t *testing.T, reader serverLogs, run stateport.Run) {
	t.Helper()
	page, err := reader.Read(t.Context(), run, apicontract.RunLogsArgs{ID: run.ID, Step: "build", Tail: new(true), Raw: true})
	if err != nil || page.Content != "earlier attempt\n" || page.Meta.Bytes != 16 || page.Meta.NextByteOffset != 0 || !page.Meta.Copying || page.Meta.Follow || page.Meta.HasMore || len(page.Containers) != 0 {
		t.Fatal("fixture did not retain an aggregate tail beside an active copy", page, err)
	}
	if page.Meta.Reason != "" || page.Meta.Detail != "" || page.Meta.Truncated {
		t.Fatal("active copy was reported as incomplete", page.Meta)
	}
}

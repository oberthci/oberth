package main

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/runlog"
	"io"
	"strings"
	"testing"
	"time"
)

func TestTailAbsentWorkflowNativeCallsPerPoll(t *testing.T) {
	reader, run, _, svc := unassistedLogFixture(t)
	workflows := &argofake.Workflows{}
	reader.owner.native = newTestExecutor(t, argojob.Config{Runs: reader.owner.c.store, Workflows: workflows})
	app, _, diagnostic := fixture(t, svc.Bindings())
	waits, previous := 0, 0
	app.config.Wait = func(context.Context, time.Duration) error {
		waits++
		t.Logf("poll=%d workflow_gets=%d", waits, workflows.Gets-previous)
		if waits == 2 && workflows.Gets != previous {
			t.Error("pending retained log added native workflow calls per poll")
		}
		previous = workflows.Gets
		if waits == 2 {
			return context.Canceled
		}
		return nil
	}
	app.run(t.Context(), []string{"log", run.ID, "build", "--tail", "--follow", "--detail"})
	if waits != 2 {
		t.Fatal("did not reach steady polling", waits, diagnostic.String())
	}
}

func TestAbsentWorkflowRetainedCheckpointsContinueWithoutPrefixReplay(t *testing.T) {
	reader, run, entry, _ := unassistedLogFixture(t)
	t.Cleanup(func() { reader.owner.sources.closeRun("") })
	q := apicontract.RunLogsArgs{ID: run.ID, NodeID: entry.NodeID, Container: entry.Container, SourceOffset: new(int64(0))}
	var output strings.Builder
	text := ""
	for i, line := range []string{"first\n", "second\n", "third\n"} {
		text += line
		if err := reader.owner.c.logs.Assist(t.Context(), run.ID, entry, runlog.AssistCapture{Sequence: int64(i + 1), Source: io.NopCloser(strings.NewReader(text)), Banner: "##### Oberth assist cycle\n"}); err != nil {
			t.Fatal(err)
		}
		page, err := reader.Read(liveLogContext(t), run, q)
		if err != nil || page.Content != line || !page.Meta.Follow {
			t.Fatal("retained fallback replayed a prefix or stopped", page, err)
		}
		output.WriteString(page.Content)
		q.SourceUID, q.SourceOffset, q.SourceGeneration = page.Meta.SourceUID, new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
	}
	if output.String() != text {
		t.Fatal(output.String())
	}
}

func TestAbsentWorkflowStopsWithoutNativeReconnect(t *testing.T) {
	reader, run, entry, _ := unassistedLogFixture(t)
	t.Cleanup(func() { reader.owner.sources.closeRun("") })
	workflows := &argofake.Workflows{}
	reader.owner.native = newTestExecutor(t, argojob.Config{Runs: reader.owner.c.store, Workflows: workflows})
	active := 0
	ctx := apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) { active++; return func() { active-- }, nil })
	q := apicontract.RunLogsArgs{ID: run.ID, NodeID: entry.NodeID, Container: entry.Container, SourceOffset: new(int64(0))}
	first, err := reader.Read(ctx, run, q)
	if err != nil || !first.Meta.Follow || workflows.Gets != 1 || active != 0 {
		t.Fatal("missing workflow kept a native reservation", first, err, workflows.Gets, active)
	}
	q.SourceUID, q.SourceOffset, q.SourceStopped = first.Meta.SourceUID, new(first.Meta.SourceOffset), true
	last, err := reader.Read(ctx, run, q)
	if err != nil || last.Meta.Follow || workflows.Gets != 1 {
		t.Fatal("missing workflow completion reopened native source", last, err, workflows.Gets)
	}
}

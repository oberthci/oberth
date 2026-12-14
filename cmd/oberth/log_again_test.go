package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

type repeatedEOFLogPods struct {
	*liveLogPods
	end      error
	fragment string
}

func TestLogAgainCLIUnchangedEarlyStreams(t *testing.T) {
	for _, whole := range []bool{false, true} {
		t.Run(fmt.Sprint(whole), func(t *testing.T) {
			f, _ := newLogAgainFixture(t, io.EOF)
			synctest.Test(t, func(t *testing.T) { checkLogAgainCLI(t, f, whole) })
		})
	}
}

func (p *repeatedEOFLogPods) Logs(_ context.Context, _ string, options core.PodLogOptions) (io.ReadCloser, error) {
	body := p.text
	if options.Follow {
		body += p.fragment
	}
	return &shortLogStream{Reader: strings.NewReader(body), end: p.end}, nil
}

func TestLogAgainUnchangedEarlyStreams(t *testing.T) {
	for _, end := range []error{io.EOF, io.ErrUnexpectedEOF} {
		t.Run(end.Error(), func(t *testing.T) {
			f, _ := newLogAgainFixture(t, end)

			synctest.Test(t, func(t *testing.T) { checkLogAgainStreams(t, f) })
		})
	}
}

func newLogAgainFixture(t *testing.T, end error) (*runningTailFixture, *repeatedEOFLogPods) {
	t.Helper()
	held, transport, _ := heldLogReader(t)
	transport.Object.Status.ContainerStatuses[0].Ready = false
	transport.text = "first live line\n"
	pods := &repeatedEOFLogPods{liveLogPods: transport.liveLogPods, end: end, fragment: "failed to create fsnotify watcher: too many open files"}
	held.config.Pods = pods
	held.owner.native = argojob.New(held.config)
	entries, err := held.owner.c.logs.Containers(t.Context(), held.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := &runningTailFixture{reader: serverLogs{held.owner}, run: held.run, pods: transport.liveLogPods, entry: entries[0]}
	f.setStatus(t.Context(), t, stepmodel.StepRunning)
	return f, pods
}

func TestLogAgainArchiveReadsSnapshotWithoutLiveDiagnostic(t *testing.T) {
	f, pods := newLogAgainFixture(t, io.EOF)
	f.pods.text += "final fragment"
	binding, found, err := f.reader.owner.native.Find(t.Context(), f.run)
	if err != nil || !found {
		t.Fatal(found, err)
	}
	err = runlog.Archive(t.Context(), f.reader.owner.c.logs, runlog.SourceCapture{
		RunID: f.run.ID, Container: f.entry,
		Open: func(ctx context.Context) (io.ReadCloser, error) {
			return f.reader.owner.native.OpenLog(ctx, binding, f.entry, false)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := f.reader.owner.c.logs.Containers(t.Context(), f.run.ID)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	reader, err := f.reader.owner.c.logs.OpenSource(t.Context(), f.run.ID, entries[0])
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	if err != nil || string(body) != pods.text || strings.Contains(string(body), pods.fragment) {
		t.Fatal("archive retained live diagnostic or lost final fragment", string(body), err)
	}
}

func checkLogAgainCLI(t *testing.T, f *runningTailFixture, whole bool) {
	t.Helper()
	defer f.reader.owner.sources.closeRun("")
	f.bindApplication(t)
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		<-time.After(time.Second)
		waits++
		if waits > 12 {
			return context.DeadlineExceeded
		}
		if waits == 10 {
			f.run.Status = stepmodel.RunPassed
			f.setStatus(ctx, t, stepmodel.StepPassed)
		} else {
			f.pods.text += fmt.Sprintf("line %d\n", waits)
		}
		return nil
	}
	args := []string{"log", f.run.ID}
	if !whole {
		args = append(args, "build")
	}
	if code := f.app.run(t.Context(), args); code != 0 {
		t.Fatal(code, f.diagnostic.String(), f.out.String())
	}
	if strings.Contains(f.out.String(), "output starts again") {
		t.Fatal(f.out.String())
	}
	for _, line := range strings.SplitAfter(f.pods.text, "\n") {
		if line != "" {
			f.assertLine(t, line)
		}
	}
}

func checkLogAgainStreams(t *testing.T, f *runningTailFixture) {
	t.Helper()
	defer f.reader.owner.sources.closeRun("")
	queries := make([]apicontract.RunLogsArgs, 18)
	outputs := make([]strings.Builder, len(queries))
	for i := range queries {
		queries[i] = apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, ReaderIdentity: fmt.Sprint(i / 6), SourceOffset: new(int64(0))}
	}
	for poll := range 12 {
		f.pods.text += fmt.Sprintf("line %d\n", poll)
		for i, q := range queries {
			page, err := f.reader.Read(liveLogContext(t), f.run, q)
			if err != nil {
				t.Fatalf("poll %d reader %d: %v", poll, i, err)
			}
			outputs[i].WriteString(page.Content)
			queries[i].SourceUID, queries[i].SourceOffset, queries[i].SourceGeneration = page.Meta.SourceUID, new(page.Meta.SourceOffset), new(page.Meta.FollowGeneration)
		}
		<-time.After(time.Second)
	}
	for i := range outputs {
		if outputs[i].String() != f.pods.text {
			t.Fatalf("reader %d: got %q want %q", i, outputs[i].String(), f.pods.text)
		}
	}
}

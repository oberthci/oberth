package argojob

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/runlog"
	"k8s.io/utils/clock"
)

func TestAssistHelperRerunOutputAndFinalExit(t *testing.T) {
	for _, cycles := range []int{1, 3} {
		t.Run(fmt.Sprint(cycles), func(t *testing.T) { checkHelperLog(t, cycles) })
	}
}

func checkHelperLog(t *testing.T, cycles int) {
	t.Helper()
	f, sink, ctx := loggingFixLoop(t, cycles)
	logs, err := runlog.Open(ctx, t.TempDir(), 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	entry := runlog.ContainerLog{NodeID: "step", Step: "vet", PodUID: "uid", PodName: "pod", Namespace: "runs", Container: "main", Main: true}
	for generation := int64(1); generation <= int64(cycles); generation++ {
		loopGeneration(t, f, generation)
		banner := fmt.Sprintf("##### Oberth assist cycle %d (operator operator) #####\nresuming step\n", generation)
		if err := logs.Assist(ctx, "run", entry, runlog.AssistCapture{Source: io.NopCloser(strings.NewReader(holdDiagnosticText(sink))), Sequence: generation, Banner: banner}); err != nil {
			t.Fatal(err)
		}
		writeFix(t, f, int(generation))
		if frame := loopFrame(t, f, fixRequest(generation, fmt.Sprintf("cycle-%d", generation))); frame.Type != "rerunning" {
			t.Fatal(frame)
		}
	}
	select {
	case <-f.done:
	case <-ctx.Done():
		t.Fatal("rerun did not end")
	}
	if f.code != 0 {
		t.Fatal(f.code)
	}
	entry.FinalExit = new(f.code)
	input := runlog.SourceCapture{RunID: "run", Container: entry, Open: func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(holdDiagnosticText(sink))), nil
	}}
	body := readHelperLog(t, logs, input)
	checkHelperOutput(t, body, cycles)
}

func loggingFixLoop(t *testing.T, cycles int) (*fixLoop, *holdReadyWriter, context.Context) {
	t.Helper()
	r, fakeClock := testHoldRuntime(t)
	// Socket deadlines need wall time across every real command generation.
	r.now = (clock.RealClock{}).Now
	dir := t.TempDir()
	f := &fixLoop{runtime: r, clock: fakeClock, edit: filepath.Join(dir, "fix"), executions: filepath.Join(dir, "commands"), socket: filepath.Join(r.root, "hold.sock"), done: make(chan struct{})}
	writeFix(t, f, 0)
	sink := &holdReadyWriter{ready: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	command := []string{"sh", "-c", `n=$(cat "$1"); printf 'stdout %s\n' "$n"; printf 'stderr %s\n' "$n" >&2; test "$n" = "$2"`, "sh", f.edit, fmt.Sprint(cycles)}
	go func() {
		f.code = r.run(ctx, command, HoldIO{In: strings.NewReader(""), Out: sink, Err: sink})
		close(f.done)
	}()
	t.Cleanup(func() { cancel(); <-f.done })
	select {
	case <-sink.ready:
	case <-ctx.Done():
		t.Fatal("original did not hold")
	}
	return f, sink, ctx
}

func readHelperLog(t *testing.T, logs *runlog.Store, input runlog.SourceCapture) string {
	t.Helper()
	if err := runlog.Archive(t.Context(), logs, input); err != nil {
		t.Fatal(err)
	}
	body, _, err := logs.Read(t.Context(), "run", runlog.ReadRequest{Selector: runlog.Selector{Step: "vet"}, Filter: runlog.Filter{Limit: 100}})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func checkHelperOutput(t *testing.T, body string, cycles int) {
	t.Helper()
	if strings.Count(body, "##### Oberth step exited") != 1 || strings.Contains(body, "oberth-hold: step exited") {
		t.Fatal("final exit was duplicated or used helper provenance", body)
	}
	cursor := strings.Index(body, "stderr 0\n")
	for cycle := 1; cycle <= cycles; cycle++ {
		banner := strings.Index(body, fmt.Sprintf("##### Oberth assist cycle %d", cycle))
		out := strings.Index(body, fmt.Sprintf("stdout %d\n", cycle))
		detail := strings.Index(body, fmt.Sprintf("stderr %d\n", cycle))
		if cursor < 0 || banner <= cursor || out <= banner || detail <= banner {
			t.Fatal("rerun streams lost or reordered", body)
		}
		cursor = max(out, detail)
	}
	if strings.LastIndex(body, "##### Oberth step exited 0\n") <= cursor {
		t.Fatal("silent success has no final exit", body)
	}
}

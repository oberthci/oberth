package argojob

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type cpuWrapperCase struct {
	name, before, after string
	code                int
	known               bool
	seconds             float64
}

func TestCPUWrapperReadsFakeStatAroundCommand(t *testing.T) {
	for _, tc := range []cpuWrapperCase{
		{"measured", "usage_usec 100\n", "usage_usec 1600100\n", 0, true, 1.6},
		{"failed command", "usage_usec 100\n", "usage_usec 800100\n", 7, true, .8},
		{"authored exit 127", "usage_usec 100\n", "usage_usec 800100\n", 127, true, .8},
		{"idle", "usage_usec 100\n", "usage_usec 100\n", 0, true, 0},
		{"v1", "nr_periods 1\n", "nr_periods 2\n", 0, false, 0},
		{"malformed", "usage_usec invalid\n", "usage_usec 2\n", 0, false, 0},
		{"decreased", "usage_usec 100\n", "usage_usec 2\n", 0, false, 0},
		{"missing end", "usage_usec 100\n", "", 0, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkCPUWrapper(t, tc)
		})
	}
	if _, known := readCPUStat(filepath.Join(t.TempDir(), "unreadable")); known {
		t.Fatal("missing stat became zero")
	}
}

func checkCPUWrapper(t *testing.T, tc cpuWrapperCase) {
	t.Helper()

	r, clock := testHoldCommandRuntime(t)
	r.cpuStatPath = filepath.Join(r.root, "cpu.stat")
	if err := os.WriteFile(r.cpuStatPath, []byte(tc.before), 0600); err != nil {
		t.Fatal(err)
	}

	env := r.env
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_ATTEMPT" {
			return "1"
		}
		return env(key)
	}
	command := []string{"sh", "-c", "printf '%s' \"$2\" > \"$1\"; printf measured; exit \"$3\"", "sh", r.cpuStatPath, tc.after, strconv.Itoa(tc.code)}
	if code := r.run(t.Context(), command, HoldIO{Out: &cpuElapsedWriter{clock: clock}, Err: io.Discard}); code != tc.code {
		t.Fatal("authored exit changed", code)
	}
	checkWrapperCPUResult(t, r.root, tc)
}

type cpuElapsedWriter struct {
	clock *holdTestClock
	once  sync.Once
}

func (w *cpuElapsedWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { w.clock.advance(10 * time.Second) })
	return len(p), nil
}

func TestCPULaunchFailureHasNoSample(t *testing.T) {
	for _, kind := range []string{"missing", "permission", "interpreter"} {
		t.Run(kind, func(t *testing.T) {
			r, clock := testHoldRuntime(t)
			r.cpuStatPath = filepath.Join(r.root, "cpu.stat")
			if err := os.WriteFile(r.cpuStatPath, []byte("usage_usec 100\n"), 0600); err != nil {
				t.Fatal(err)
			}
			r.now = func() time.Time { now := clock.Now(); clock.advance(time.Second); return now }
			env := r.env
			r.env = func(key string) string {
				if key == "OBERTH_HOLD_ATTEMPT" {
					return "1"
				}
				return env(key)
			}
			if code := r.run(t.Context(), []string{brokenLaunchCommand(t, kind)}, HoldIO{Err: io.Discard}); code != 127 {
				t.Fatal("launch failure lost exit", code)
			}
			checkWrapperCPUResult(t, r.root, cpuWrapperCase{known: false})
		})
	}
}

func checkWrapperCPUResult(t *testing.T, root string, tc cpuWrapperCase) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(root, "result.json"))
	if !tc.known {
		if !os.IsNotExist(err) {
			t.Fatal("missing counter was reported", string(body), err)
		}
		return
	}
	var result holdTerminalResult
	if err != nil || json.Unmarshal(body, &result) != nil || result.CPU == nil || result.CPU.CPUSeconds != tc.seconds || result.CPU.WallSeconds != 10 || result.PodUID != "uid" {
		t.Fatal(string(body), err)
	}
}

// A fast child can emit output before the parent starts its wait loop.
func TestCommandDurationIncludesOutputBeforeWaiter(t *testing.T) {
	r, clock := testHoldCommandRuntime(t)
	cmd, receipt, err := r.authoredCommand([]string{"sh", "-c", "printf x"})
	if err != nil {
		t.Fatal(err)
	}
	defer receipt.close()
	log := &timeoutHoldLog{lines: make(chan string, 1)}
	cmd.Stdout = log
	if err := receipt.start(cmd, r.now()); err != nil {
		t.Fatal(err)
	}
	log.await(t, "x")
	clock.advance(10 * time.Second)
	result := <-r.commandResult(t.Context(), cmd, receipt)
	if result.code != 0 || result.duration != 10*time.Second {
		t.Fatal("lost early command time", result.code, result.duration)
	}
}

func TestCPUWrapperCountsOriginalAndResumedCommands(t *testing.T) {
	for _, resumeStat := range []string{"usage_usec 460000000", "unavailable"} {
		t.Run(resumeStat, func(t *testing.T) { checkResumedCPU(t, resumeStat) })
	}
}

func checkResumedCPU(t *testing.T, resumeStat string) {
	t.Helper()
	r, clock := testHoldCommandRuntime(t)
	r.cpuStatPath = filepath.Join(r.root, "cpu.stat")
	writeCPUCounter(t, r.cpuStatPath, "usage_usec 100")
	start, known := readCPUStat(r.cpuStatPath)
	started := clock.Now()
	original := []string{"sh", "-c", `printf 'usage_usec 48000100' > "$1"; printf x; exit 7`, "sh", r.cpuStatPath}
	result, canceled, launched := r.runOriginal(t.Context(), original, HoldIO{Out: &cpuElapsedWriter{clock: clock}, Err: io.Discard})
	if result.code != 7 || !launched || canceled {
		t.Fatal("original command did not fail as expected", result)
	}
	r.commandDuration = clock.Now().Sub(started)
	r.finishCPUUsage(start, known, canceled, "uid")
	// CPU consumed by the container during the hold must stay out of the total.
	writeCPUCounter(t, r.cpuStatPath, "usage_usec 60000000")
	r.command = []string{"sh", "-c", `printf '%s' "$2" > "$1"; printf x`, "sh", r.cpuStatPath, resumeStat}
	r.streams = HoldIO{Out: &cpuElapsedWriter{clock: clock}, Err: io.Discard}
	config, err := r.configuration()
	if err != nil {
		t.Fatal(err)
	}
	owner := newHoldOwner(t.Context(), r, config, result.code)
	request := fixRequest(1, "resume")
	owner.rerun = &request
	owner.startAuthored(t.Context(), request)
	if !owner.finishAuthored(t.Context(), <-owner.completed) || owner.authoredExit() != 0 {
		t.Fatal("resumed command did not pass")
	}
	owner.saveResult()
	body, err := os.ReadFile(filepath.Join(r.root, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	got := projectCPUReceipt(t, body)
	if resumeStat == "unavailable" {
		if got != nil {
			t.Fatalf("partial CPU was reported as a total: %+v", got)
		}
	} else if want := (stepmodel.CPUUsage{CPUSeconds: 448, WallSeconds: 20}); got == nil || *got != want {
		t.Fatalf("stored attempt CPU = %+v, want %+v", got, want)
	}
}

// A release can stop a resumed command. The receipt counts what it used, so the
// first attempt never stands alone as the total.
func TestCPUReceiptCountsReleasedRerun(t *testing.T) {
	r, clock := testHoldRuntime(t)
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	r.cpuStatPath = filepath.Join(r.root, "cpu.stat")
	writeCPUCounter(t, r.cpuStatPath, "usage_usec 60000000")
	r.cpu = &stepmodel.CPUUsage{CPUSeconds: 48, WallSeconds: 10}
	r.command = []string{"sh", "-c", `printf 'usage_usec 460000000' > "$1"; printf 'started\n'; kill -STOP $$`, "sh", r.cpuStatPath}
	r.commandEnv = controllertest.Environment()
	r.streams = HoldIO{Out: writer, Err: io.Discard}
	o, socket := startTestHoldOwner(t, r)
	_, next := sendHold(t, socket, fixRequest(1, "cycle-1"))
	if f := next(); f.Type != "rerunning" {
		t.Fatal(f)
	}
	o.startAuthored(t.Context(), <-o.dispatch)
	if line, err := bufio.NewReader(reader).ReadString('\n'); err != nil || line != "started\n" {
		t.Fatal("resumed command did not start", line, err)
	}
	clock.advance(10 * time.Second)
	_, next = sendHold(t, socket, releaseRequest(1))
	assertReleaseFrame(t, next())
	if !o.finishAuthored(t.Context(), <-o.completed) {
		t.Fatal("released command stayed held")
	}
	o.saveResult()
	body, err := os.ReadFile(filepath.Join(r.root, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := projectCPUReceipt(t, body), (stepmodel.CPUUsage{CPUSeconds: 448, WallSeconds: 20}); got == nil || *got != want {
		t.Fatalf("released rerun CPU = %+v, want %+v", got, want)
	}
}

func writeCPUCounter(t *testing.T, path, counter string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(counter), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCPUTimingSnapshotJoinsOutputBeforePod(t *testing.T) {
	body, err := json.Marshal(holdTerminalResult{PodUID: "uid", CPU: &stepmodel.CPUUsage{CPUSeconds: .8, WallSeconds: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if got := projectCPUReceipt(t, body); got == nil || got.CPUSeconds != .8 {
		t.Fatal("output/Pod reordering lost CPU sample", got)
	}
}

func projectCPUReceipt(t *testing.T, body []byte) *stepmodel.CPUUsage {
	t.Helper()
	e, tr, m, w := timingFixture(t)
	w.Spec.Templates[0].Container.Command = []string{"true"}
	if err := wrapHold(t.Context(), nativeLeaf{template: &w.Spec.Templates[0]}, nativebinding.Preparation{HelperImage: "helper", HoldTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	node := w.Status.Nodes["n"]
	node.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(string(body))}}}
	w.Status.Nodes["n"] = node
	e.timingSnapshot(tr, w, nil)
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pod", Namespace: "ci", UID: "uid", Annotations: map[string]string{"workflows.argoproj.io/node-id": "n", "workflows.argoproj.io/node-name": "workflow.build"}, OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}}, Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{Name: "main"}}}}
	e.timingSnapshot(tr, w, []*core.Pod{p})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	value := m.writes[len(m.writes)-1].Steps["build"]
	if len(value.Attempts) != 1 || len(value.Attempts[0].Containers) != 1 {
		t.Fatal("output/Pod reordering lost the attempt", value)
	}
	cpu := value.Attempts[0].Containers[0].CPU
	if cpu != nil {
		copy := value.Clone()
		copy.Attempts[0].Containers[0].CPU.CPUSeconds++
		if *copy.Attempts[0].Containers[0].CPU == *cpu {
			t.Fatal("timing clone mutated the stored CPU sample")
		}
	}
	return cpu
}

func TestCPUReceiptRequiresWrapperAndPodIdentity(t *testing.T) {
	for _, kind := range []string{"valid", "wrong pod", "unwrapped", "bad wall", "bad cpu", "replacement", "restart"} {
		t.Run(kind, func(t *testing.T) {
			w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "build", Container: &core.Container{Command: []string{"true"}}}}}}
			if err := wrapHold(t.Context(), nativeLeaf{template: &w.Spec.Templates[0]}, nativebinding.Preparation{HelperImage: "helper", HoldTTL: time.Minute}); err != nil {
				t.Fatal(err)
			}
			result := holdTerminalResult{PodUID: "pod", CPU: &stepmodel.CPUUsage{CPUSeconds: .8, WallSeconds: 10}}
			node := wf.NodeStatus{ID: "n", TemplateName: "build", Type: wf.NodeTypePod}
			attempt := stepmodel.NativeAttemptTiming{PodUID: "pod", Containers: []stepmodel.NativeContainerTiming{{Name: "main"}}}
			switch kind {
			case "wrong pod":
				result.PodUID = "other"
			case "unwrapped":
				w.Spec.Templates[0].Container.Command = []string{"true"}
			case "bad wall":
				result.CPU.WallSeconds = 0
			case "bad cpu":
				result.CPU.CPUSeconds = -1
			case "replacement":
				node.FailedPodRestarts = 1
			case "restart":
				attempt.Containers[0].Restart = 1
			}
			body, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			node.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(string(body))}}}
			w.Status.Nodes = wf.Nodes{"n": node}
			recordCPUUsage(wrapperCPUResult(w, node), &attempt)
			if (attempt.Containers[0].CPU != nil) != (kind == "valid") {
				t.Fatal("receipt fence failed", attempt)
			}
		})
	}
}

type cpuCommandReady struct {
	ready chan struct{}
	once  sync.Once
}

func (w *cpuCommandReady) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.ready) })
	return len(p), nil
}

func TestCPUWrapperCancellationHasNoSample(t *testing.T) {
	for _, mode := range []string{"context", "SIGTERM"} {
		t.Run(mode, func(t *testing.T) {
			r, clock := testHoldRuntime(t)
			r.cpuStatPath = filepath.Join(r.root, "cpu.stat")
			if err := os.WriteFile(r.cpuStatPath, []byte("usage_usec 100\n"), 0600); err != nil {
				t.Fatal(err)
			}
			r.now = func() time.Time { now := clock.Now(); clock.advance(time.Second); return now }
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			signals := make(chan os.Signal, 1)
			r.signals = signals
			ready := &cpuCommandReady{ready: make(chan struct{})}
			done := make(chan int, 1)
			go func() {
				// Publish readiness only after the measured command updates its counter.
				done <- r.run(ctx, []string{"sh", "-c", "printf 'usage_usec 800100\\n' > \"$1\"; printf ready; exec sleep 30", "sh", r.cpuStatPath}, HoldIO{Out: ready, Err: io.Discard})
			}()
			select {
			case <-ready.ready:
				if usage, known := readCPUStat(r.cpuStatPath); !known || usage != 800100 {
					t.Fatal("command did not update its CPU counter", usage, known)
				}
			case code := <-done:
				t.Fatal("command ended before cancellation", code)
			case <-ctx.Done():
				t.Fatal("command never became ready")
			}
			if mode == "context" {
				cancel()
			} else {
				signals <- syscall.SIGTERM
			}
			if code := <-done; code != 143 {
				t.Fatal("cancellation lost command exit", code)
			}
			checkWrapperCPUResult(t, r.root, cpuWrapperCase{known: false})
		})
	}
}

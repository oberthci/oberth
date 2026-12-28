package argojob

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestTimeoutHoldPodBudget(t *testing.T) {
	for _, window := range []time.Duration{time.Minute, 3 * time.Hour} {
		t.Run(window.String(), func(t *testing.T) {
			leaf := &wf.Template{ActiveDeadlineSeconds: new(intstr.FromInt(60)), Container: &core.Container{Command: []string{"true"}}}
			p := nativebinding.Preparation{Assist: true, HoldTTL: window, HoldNoticeTTL: window, HelperImage: "helper"}
			if err := armHold(t.Context(), nativeLeaf{workflow: &wf.Workflow{}, template: leaf}, p, admissioncontract.PlanEntry{HoldEligible: true}); err != nil {
				t.Fatal(err)
			}
			want := int64((time.Minute + min(window+window, admissioncontract.MaxHoldTTL)) / time.Second)
			got, err := strconv.ParseInt(leaf.ActiveDeadlineSeconds.String(), 10, 64)
			if err != nil || got != want {
				t.Fatalf("Pod deadline must be N+H: got %v, want %d", leaf.ActiveDeadlineSeconds, want)
			}
			if armedEnvironment(leaf.Container)["OBERTH_HOLD_DEADLINE_SECONDS"].Value != "60" {
				t.Fatal("command budget changed")
			}
		})
	}
}

func TestTimeoutHoldLateStartupNeverLaunches(t *testing.T) {
	for _, age := range []time.Duration{time.Minute, time.Minute + time.Nanosecond, 2 * time.Minute} {
		t.Run(age.String(), func(t *testing.T) {
			r, clock := portableTimeoutRuntime(t)
			start := clock.Now().Add(-age)
			writeTimeoutPodTime(t, r.timingRoot, "native-start", start)
			marker := filepath.Join(t.TempDir(), "launched")
			code := r.run(t.Context(), []string{"sh", "-c", `echo launched > "$1"`, "sh", marker}, HoldIO{Out: io.Discard, Err: io.Discard})
			if code != 124 {
				t.Errorf("late startup must return ordinary timeout, got %d", code)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Error("late startup ran the user command", err)
			}
			if _, err := os.Stat(filepath.Join(r.root, "result.json")); !os.IsNotExist(err) {
				t.Error("late startup opened a hold", err)
			}
			select {
			case <-clock.timers:
				t.Error("late startup armed command or hold timer")
			default:
			}
		})
	}
}

func TestTimeoutHoldUnarmedBytes(t *testing.T) {
	for _, assist := range []bool{false, true} {
		for _, eligible := range []bool{false, true} {
			if assist && eligible {
				continue
			}
			leaf := &wf.Template{Name: "plain", ActiveDeadlineSeconds: new(intstr.FromInt(60)), InitContainers: []wf.UserContainer{{Container: core.Container{Name: "init", Image: "helper", Command: []string{"true"}}}}, Container: &core.Container{Command: []string{"sh"}}}
			leaf.ArchiveLocation = &wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: "oberth", Configuration: "{{inputs.parameters.configuration}}", Key: "{{inputs.parameters.key}}"}}
			leaf.Outputs.Artifacts = []wf.Artifact{{Name: "result", ArtifactLocation: *leaf.ArchiveLocation.DeepCopy()}, {Name: "http", ArtifactLocation: wf.ArtifactLocation{HTTP: &wf.HTTPArtifact{URL: "{{workflow.parameters.url}}"}}}}
			leaf.Inputs.Artifacts = []wf.Artifact{{Name: "data", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "{{=sprig.toString(1)}}"}}}}
			before, err := json.Marshal(leaf)
			if err != nil {
				t.Fatal(err)
			}
			if err := armHold(t.Context(), nativeLeaf{workflow: &wf.Workflow{}, template: leaf}, nativebinding.Preparation{Assist: assist, HelperImage: "helper", HoldTTL: time.Minute, HoldNoticeTTL: time.Minute}, admissioncontract.PlanEntry{HoldEligible: eligible}); err != nil {
				t.Fatal(err)
			}
			after, err := json.Marshal(leaf)
			if err != nil {
				t.Fatal(err)
			}
			if string(before) != string(after) {
				t.Fatalf("unarmed template bytes changed: assist=%v eligible=%v", assist, eligible)
			}
		}
	}
}

func writeTimeoutPodTime(t *testing.T, root, name string, value time.Time) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value.Format(time.RFC3339Nano)), 0444); err != nil {
		t.Fatal(err)
	}
}

func TestTimeoutHoldOnTimeStartup(t *testing.T) {
	for _, age := range []time.Duration{0, time.Minute - time.Nanosecond} {
		t.Run(age.String(), func(t *testing.T) {
			r, clock := portableTimeoutRuntime(t)
			writeTimeoutPodTime(t, r.timingRoot, "native-start", clock.Now().Add(-age))
			marker := filepath.Join(t.TempDir(), "launched")
			if code := r.run(t.Context(), []string{"sh", "-c", `echo yes > "$1"`, "sh", marker}, HoldIO{Out: io.Discard, Err: io.Discard}); code != 0 {
				t.Fatal("on-time startup refused", code)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatal("on-time command did not start", err)
			}
		})
	}
}

func TestTimeoutHoldInvalidInlineDeadline(t *testing.T) {
	key := `spec.templates["main"].dag.tasks[compile]`
	leaf := nativeLeaf{key: key, template: &wf.Template{ActiveDeadlineSeconds: new(intstr.FromInt32(0)), Container: &core.Container{Command: []string{"true"}}}}
	err := wrapHold(t.Context(), leaf, nativebinding.Preparation{HelperImage: "helper"})
	if err == nil || !strings.Contains(err.Error(), key) {
		t.Fatal("invalid deadline must identify the inline task", err)
	}
}

func TestTimeoutHoldInvalidNativeBudget(t *testing.T) {
	for _, raw := range []string{"0", "-1", "bad", "1.5", "{{inputs.parameters.n}}", "2147483647", "9223372036854775807"} {
		t.Run(raw, func(t *testing.T) {
			leaf := &wf.Template{Name: "compile", ActiveDeadlineSeconds: new(intstr.FromString(raw)), Container: &core.Container{Command: []string{"true"}}}
			err := armHold(t.Context(), nativeLeaf{workflow: &wf.Workflow{}, template: leaf, key: leaf.Name}, nativebinding.Preparation{Assist: true, HelperImage: "helper", HoldTTL: time.Minute, HoldNoticeTTL: time.Minute}, admissioncontract.PlanEntry{HoldEligible: true})
			if err == nil {
				t.Fatal("malformed or overflowing native budget accepted", raw)
			}
			problem := publicerr.Classify(err)
			if !strings.Contains(problem.Reason(), "activeDeadlineSeconds") || !strings.Contains(strings.Join(problem.Context, " "), "compile") || strings.Contains(problem.Remedy(), "inspection") {
				t.Fatal("deadline refusal should identify the step and field", problem, problem.Context)
			}
			if leaf.Container.Command[0] != "true" {
				t.Fatal("invalid budget wrapped the command")
			}
		})
	}
}

func TestTimeoutHoldStartupReceiptRequired(t *testing.T) {
	for _, kind := range []string{"missing", "invalid", "zero", "future", "symlink", "large", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			r, clock := portableTimeoutRuntime(t)
			setInvalidStartupReceipt(t, r, clock, kind)
			marker := filepath.Join(t.TempDir(), "launched")
			code := r.run(t.Context(), []string{"sh", "-c", `echo yes > "$1"`, "sh", marker}, HoldIO{Out: io.Discard, Err: io.Discard})
			if code != 125 {
				t.Fatal("invalid startup receipt did not refuse", code)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("invalid startup receipt ran command", err)
			}
			if _, err := os.Stat(filepath.Join(r.root, "result.json")); !os.IsNotExist(err) {
				t.Fatal("invalid startup receipt opened hold", err)
			}
		})
	}
}

func TestTimeoutHoldCanceledStartupNeverLaunches(t *testing.T) {
	r, clock := portableTimeoutRuntime(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	marker := filepath.Join(t.TempDir(), "launched")
	if code := r.run(ctx, []string{"sh", "-c", `echo yes > "$1"`, "sh", marker}, HoldIO{Out: io.Discard, Err: io.Discard}); code != 143 {
		t.Fatal("startup cancellation lost", code)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("canceled startup ran command", err)
	}
	if _, err := os.Stat(filepath.Join(r.root, "result.json")); !os.IsNotExist(err) {
		t.Fatal("canceled startup opened hold", err)
	}
	select {
	case <-clock.timers:
		t.Fatal("canceled startup started the command timer")
	default:
	}
}

func setInvalidStartupReceipt(t *testing.T, r holdRuntime, clock *holdTestClock, kind string) {
	t.Helper()
	path := filepath.Join(r.timingRoot, "native-start")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	var err error
	switch kind {
	case "invalid":
		err = os.WriteFile(path, []byte("invalid"), 0444)
	case "zero":
		err = os.WriteFile(path, []byte(time.Time{}.Format(time.RFC3339Nano)), 0444)
	case "future":
		writeTimeoutPodTime(t, r.timingRoot, "native-start", clock.Now().Add(time.Second))
	case "symlink":
		target := filepath.Join(t.TempDir(), "start")
		if err := os.WriteFile(target, []byte(clock.Now().Format(time.RFC3339Nano)), 0444); err != nil {
			t.Fatal(err)
		}
		err = os.Symlink(target, path)
	case "large":
		err = os.WriteFile(path, []byte(strings.Repeat("x", 65)), 0444)
	case "fifo":
		err = syscall.Mkfifo(path, 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestTimeoutHoldMutableTimingCannotReplaceInput(t *testing.T) {
	r, clock := portableTimeoutRuntime(t)
	if err := os.Remove(filepath.Join(r.timingRoot, "native-start")); err != nil {
		t.Fatal(err)
	}
	writeTimeoutPodTime(t, r.root, "native-start", clock.Now())
	code := r.run(t.Context(), []string{"sh", "-c", "exit 0"}, HoldIO{Out: io.Discard, Err: io.Discard})
	if code != 125 {
		t.Fatal("mutable state substituted for missing immutable input", code)
	}
}

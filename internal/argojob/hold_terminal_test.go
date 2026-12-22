package argojob

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
)

func TestHoldReceiptMissingRootLeavesWorkingDirectoryUntouched(t *testing.T) {
	t.Chdir(t.TempDir())
	saveTerminalResult("", holdTerminalResult{OriginalExit: 7, PodUID: "uid", Generation: 1})
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("missing root wrote into working directory: %v", entries)
	}
}

func TestHoldReceiptOccupiedPathCannotDelayExpiry(t *testing.T) {
	f := fixLoopFixture(t)
	path := filepath.Join(f.runtime.root, "result.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Unblock a regressed writer before the fixture waits for its process.
		file, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		select {
		case <-f.done:
		case <-time.After(30 * time.Second):
			t.Error("receipt writer did not stop")
		}
	})
	timer := <-f.clock.timers
	if f.clock.duration(timer) != 4*time.Hour {
		t.Fatal("unoffered hold lost its hard cap", f.clock.duration(timer))
	}
	f.clock.advance(4 * time.Hour)
	timer <- f.clock.Now()
	select {
	case <-f.done:
	case <-time.After(30 * time.Second):
		t.Fatal("terminal receipt path delayed expiry")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatal("native receipt is not a regular file", info, err)
	}
}

func TestHoldTerminalReceiptSurvivesHelperExit(t *testing.T) {
	for _, outcome := range []string{"passed", "expired"} {
		t.Run(outcome, func(t *testing.T) {
			f := fixLoopFixture(t)
			if outcome == "passed" {
				writeFix(t, f, 3)
				if reply := loopFrame(t, f, fixRequest(1, "cycle-1")); reply.Type != "rerunning" {
					t.Fatal(reply)
				}
			} else {
				timer := <-f.clock.timers
				if f.clock.duration(timer) != 4*time.Hour {
					t.Fatal("unoffered hold lost its hard cap", f.clock.duration(timer))
				}
				f.clock.advance(4 * time.Hour)
				timer <- f.clock.Now()
			}
			select {
			case <-f.done:
			case <-time.After(30 * time.Second):
				t.Fatal("helper did not exit")
			}
			path := filepath.Join(f.runtime.root, "result.json")
			checkHoldReceiptCollectorAccess(t, path)
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal("terminal helper receipt missing", err)
			}
			var receipt struct {
				PodUID     string `json:"pod_uid"`
				Generation int64  `json:"generation"`
				Outcome    string `json:"outcome"`
			}
			if err = json.Unmarshal(body, &receipt); err != nil || receipt.PodUID != "uid" || receipt.Generation != 1 || receipt.Outcome != outcome {
				t.Fatal("wrong terminal receipt", string(body), err)
			}
		})
	}
}

func checkHoldReceiptCollectorAccess(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// The wait collector can use a different UID and the shared fsGroup.
	if mode := info.Mode().Perm(); mode&0040 == 0 || mode&0022 != 0 {
		t.Fatalf("receipt must be readable by the collector without granting write access: %04o", mode)
	}
}

func TestHoldReceiptOutputPreservesAuthoredOutputs(t *testing.T) {
	tmpl := &wf.Template{Container: &core.Container{Command: []string{"false"}, TerminationMessagePath: "/authored"}, Outputs: wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", ValueFrom: &wf.ValueFrom{Path: "/authored"}}}}}
	if err := wrapHold(t.Context(), nativeLeaf{template: tmpl}, nativebinding.Preparation{Assist: true, HelperImage: "helper:1"}); err != nil {
		t.Fatal(err)
	}
	if tmpl.Container.TerminationMessagePath != "/authored" || len(tmpl.Outputs.Parameters) != 2 || tmpl.Outputs.Parameters[0].ValueFrom.Path != "/authored" {
		t.Fatal("authored outputs changed", tmpl)
	}
	result := tmpl.Outputs.Parameters[1]
	if result.Name == tmpl.Outputs.Parameters[0].Name || result.ValueFrom.Path != "/oberth-hold/state/result.json" || result.ValueFrom.Default == nil {
		t.Fatal("receipt is not a distinct optional native output", result)
	}
}

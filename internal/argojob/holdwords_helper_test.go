package argojob

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHoldReceiptPreservesFailedCommand(t *testing.T) {
	o, _ := noticeOwner(t, 1800, 300)
	for _, reason := range []string{"", "hold expired", "hold released", "signal: terminated", "context canceled"} {
		o.endReason = reason
		if reason != "" {
			o.saveResult()
		}
		body, err := os.ReadFile(filepath.Join(o.runtime.root, "result.json"))
		if err != nil {
			t.Fatal("failure must be durable before hold is offered", err)
		}
		var result map[string]any
		if err = json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		if result["original_exit"] != float64(7) {
			t.Errorf("original exit absent: %s", body)
		}
	}
}

func TestHoldOfferSkipsShortNativeBudget(t *testing.T) {
	for _, remaining := range []time.Duration{59 * time.Second, 60 * time.Second} {
		t.Run(remaining.String(), func(t *testing.T) {
			r, clock := testHoldRuntime(t)
			env := r.env
			r.env = func(key string) string {
				if key == "ARGO_DEADLINE" {
					return clock.Now().Add(remaining).Format(time.RFC3339Nano)
				}
				return env(key)
			}
			c, err := r.configuration()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			r.server = &holdServer{}
			if code := r.hold(ctx, c, 2, io.Discard); code != 2 {
				t.Fatal(code)
			}
			offered := r.server.owner.Load() != nil
			if offered != (remaining >= time.Minute) {
				t.Errorf("remaining %s: offered=%t", remaining, offered)
			}
		})
	}
}

func TestHoldReceiptTracksRerunState(t *testing.T) {
	for _, code := range []int{0, 3} {
		t.Run(fmt.Sprint(code), func(t *testing.T) { checkHoldReceiptRerun(t, code) })
	}
}

func checkHoldReceiptRerun(t *testing.T, code int) {
	t.Helper()
	o, _ := noticeOwner(t, 1800, 300)
	o.runtime.command = []string{"sh", "-c", fmt.Sprintf("exit %d", code)}
	_, frame, _, _ := o.admit(t.Context(), fixRequest(1, "explicit"))
	if frame.Type != "rerunning" {
		t.Fatal(frame)
	}
	o.startAuthored(t.Context(), <-o.dispatch)
	_, during := readSavedHoldReceipt(t, o)
	if during["original_exit"] != nil {
		t.Fatal("in-flight rerun retained a stale failure", during)
	}
	done := o.finishAuthored(t.Context(), <-o.completed)
	if done != (code == 0) {
		t.Fatal("wrong rerun outcome", done)
	}
	if done {
		o.saveResult()
	}
	after, wire := readSavedHoldReceipt(t, o)
	originalOK := code == 0 && wire["original_exit"] == nil || wire["original_exit"] == float64(code)
	if !originalOK || after.Result == nil || after.Result.ExitCode != code {
		t.Fatal("rerun exit lost", wire)
	}
}

func readSavedHoldReceipt(t *testing.T, o *holdOwner) (holdTerminalResult, map[string]any) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(o.runtime.root, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result holdTerminalResult
	if err = json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err = json.Unmarshal(body, &wire); err != nil {
		t.Fatal(err)
	}
	return result, wire
}

package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestBlockingWaitDefaultAndExplicitLimit(t *testing.T) {
	for _, seconds := range []int{0, 60, 600, 86400} {
		t.Run(time.Duration(seconds).String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				want := seconds
				if want == 0 {
					want = 240
				}
				want = min(want, 600)
				handler := &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Run: func(ctx context.Context) (apicontract.WaitResult, error) {
					timer := time.NewTimer(time.Duration(want) * time.Second)
					defer timer.Stop()
					select {
					case <-timer.C:
						return apicontract.WaitResult{TimedOut: true}, nil
					case <-ctx.Done():
						return apicontract.WaitResult{}, ctx.Err()
					}
				}}
				f := setup(t, func(_ *api.Config, b *apicontract.Bindings) { b.RunWait.Handler = handler })
				start := time.Now() //nolint:forbidigo // synctest owns this clock.
				w := taskRequest(f, "tools/call", map[string]any{"name": "run_wait", "arguments": map[string]any{"id": "12345678", "timeout_s": seconds}}, false)
				assertSuccess(t, w)
				inputs, _, _ := handler.Observed()
				elapsed := time.Since(start) //nolint:forbidigo // synctest owns this clock.
				if len(inputs) != 1 || inputs[0].TimeoutS != want || elapsed > time.Duration(want+5)*time.Second || !strings.Contains(w.Body.String(), `"timed_out":true`) {
					t.Fatal("blocking contract", inputs, elapsed, w.Body.String())
				}
			})
		})
	}
}

func TestWaitToolDescriptionsAndSkillContinuation(t *testing.T) {
	f := setup(t, nil)
	w := request(f, "POST", "/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	if w.Code != 200 {
		t.Fatal("listing failed", w.Code)
	}
	var wire struct {
		Result struct{ Tools []apicontract.Metadata }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	rules := map[string]string{
		"run_wait":       apicontract.WaitTimeoutGuidance,
		"events_wait":    apicontract.WaitTimeoutGuidance,
		"commit_wait":    "timed_out:true: call again.",
		"promote_status": "timed_out:true: call again.",
	}
	// Blocking waits pass cursors back; Tasks continue with after_task.
	phrases := map[string][]string{
		"run_wait":    {"Pass back after_holds and hold_end_cursor.", "Tasks use after_task;"},
		"commit_wait": {"never reports holds"},
	}
	seen := 0
	for _, m := range wire.Result.Tools {
		want, ok := rules[m.Name]
		if !ok {
			continue
		}
		seen++
		if strings.Count(m.Description, "timed_out:") != 1 || !strings.HasSuffix(m.Description, want) {
			t.Errorf("%s needs one applicable timeout rule: %s", m.Name, m.Description)
		}
		for _, phrase := range phrases[m.Name] {
			if !strings.Contains(m.Description, phrase) {
				t.Errorf("%s description lacks %q", m.Name, phrase)
			}
		}
	}
	if seen != 4 {
		t.Fatal("wait tools absent", w.Body.String())
	}
}

func TestBlockingWaitSkillContinuation(t *testing.T) {
	f := setup(t, nil)
	text := servedSkillText(t, f)
	for _, phrase := range []string{"Blocking waits", "240", "600", "after_holds", "hold_end_cursor", "Tasks pass after_task instead.", "Held Tasks also accept hold_end_cursor from run_hold_list.", "follow the tool answer"} {
		if !strings.Contains(text, phrase) {
			t.Errorf("skill lacks %q", phrase)
		}
	}
	if strings.Contains(text, "never loop on a timeout") {
		t.Error("blocking rule contradicts continuation")
	}
}

func TestWaitTasksKeepDefaultAndExplicitTimeout(t *testing.T) {
	for _, name := range []string{"run_wait", "commit_wait", "promote_status", "events_wait"} {
		for _, seconds := range []int{0, 600} {
			spy := &observationSpy{}
			f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Observations = spy })
			args := map[string]any{"timeout_s": seconds}
			if name != "events_wait" {
				args["id"] = "12345678"
			}
			w := taskRequest(f, "tools/call", map[string]any{"name": name, "arguments": args}, true)
			var input struct {
				TimeoutS int `json:"timeout_s"`
			}
			want := seconds
			if want == 0 && name == "events_wait" {
				want = 600
			} else if want == 0 {
				want = 86400
			}
			if err := json.Unmarshal(spy.arguments, &input); err != nil || input.TimeoutS != want || spy.creates != 1 || !strings.Contains(w.Body.String(), `"resultType":"task"`) {
				t.Fatal(name, seconds, input, err)
			}
		}
	}
}

func TestBlockingCommitAndPromotionDefaults(t *testing.T) {
	for _, seconds := range []int{0, 600} {
		commit := &fake.Handler[apicontract.WaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{TimedOut: true}}
		promotion := &fake.Handler[apicontract.PromoteStatusArgs, apicontract.PromotionWaitResult]{Value: apicontract.PromotionWaitResult{TimedOut: true}}
		f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
			b.CommitWait.Handler = commit
			b.PromoteStatus.Handler = promotion
		})
		for _, name := range []string{"commit_wait", "promote_status"} {
			w := taskRequest(f, "tools/call", map[string]any{"name": name, "arguments": map[string]any{"id": "12345678", "timeout_s": seconds}}, false)
			assertSuccess(t, w)
			if !strings.Contains(w.Body.String(), `"timed_out":true`) {
				t.Fatal(name, w.Body.String())
			}
		}
		want := seconds
		if want == 0 {
			want = 240
		}
		commits, _, _ := commit.Observed()
		promotions, _, _ := promotion.Observed()
		if len(commits) != 1 || len(promotions) != 1 || commits[0].TimeoutS != want || promotions[0].TimeoutS != want {
			t.Fatal("blocking defaults differ", commits, promotions)
		}
	}
}

package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestServerSkillTeachesPushWaitLogsFixPromoteRelease(t *testing.T) {
	f := setup(t, nil)
	w := discover(f)
	assertSuccess(t, w)
	var wire struct {
		Result struct {
			Instructions string `json:"instructions"`
		} `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wire.Result.Instructions, "skill://oberth/") || strings.Contains(wire.Result.Instructions, "events_wait") {
		t.Fatal("discovery must point to the lazy skill")
	}
	instructions := strings.Join(strings.Fields(servedSkillText(t, f)), " ")

	for _, phrase := range []string{
		"Repeated not ready results never authorize an upgrade, rollback or restart.",
		"Inspect the reported component and remedy; keep observing runs in flight.",
		"Maintenance needs explicit authorization for its target and changes after reviewing active runs.",
		"Hosts retain handles, honor bridge pollIntervalMs, stop at terminal state and deliver results once.",
		"a passed test alone is not delivery.",
		"Never bypass it through a direct default-branch push.",
		"Observe R2's exact receipt.", "Carried caches/effects are not fresh evidence.",
		"parked and creates no run", "-o oberth.run=1", "keep exactly one standing watch per session",
		"Start the next watch only from returned next_after_id", "all retained notices",
		"Partial pages are never drained", "Hosts retain handles", "read `run_get",
		"run_rerun once per code change", "then stop and tell the person", "none: read run_logs",
		"retry_hint.detail", "if the logs show a code fault", "show the reason, detail and log lines to the person and stop",
		"If cancelled, show who cancelled and stop without fixing code or rerunning",
		"wait (with after), retry_publication, or an unknown hint", "do not take an automatic action",
		"run_hold_list for current availability", "Exec may fix eligible held branch runs", "last hold before final resume",
		"Use a passed unassisted run for the exact commit.", "keep run observers independent",
		"the server's resume advice",
		"only for the latest non-default branch failure with resume available and push allowed; otherwise",
		"Default, superseded, expired or unknown eligibility takes that full-run route.",
		"If R2 fails, fix and explicitly retry again.",
		"An assisted run is never promotion evidence.",
		"display block that oberth mcp adds after each run result verbatim", "object_sha", "commit_sha",
		"publication_list", "read durable state before repeating an action", "issue.updated", "refresh issue_list or issue_get",
	} {
		if !strings.Contains(instructions, phrase) {
			t.Fatal("agent loop instruction missing", phrase)
		}
	}
}
func TestRemovedToolsHaveNoAuthorityOrCatalogue(t *testing.T) {
	f := setup(t, nil)
	for _, name := range []string{"events_since", "events_subscribe", "release_wif_reset", "release_wif_grant", "release_wif_list", "release_wif_revoke"} {
		if _, ok := apicontract.Required(name); ok {
			t.Fatal("removed action retains authority", name)
		}
		if w := rpc(f, name, map[string]any{}); !strings.Contains(w.Body.String(), `"code":-32602`) {
			t.Fatal("removed tool is callable", name)
		}
	}
	r, err := api.Builtin(f.bindings)
	if err != nil {
		t.Fatal(err)
	}
	if len(listTools(t, r, admin())) != 81 {
		t.Fatal("removed tools changed the wrong tool count")
	}
}
func TestPromoteRequiresCommitBeforePreparing(t *testing.T) {
	f := setup(t, nil)
	for _, args := range []map[string]any{{"branch": "main"}, {"branch": "main", "sha": ""}} {
		if w := rpc(f, "promote", args); !strings.Contains(w.Body.String(), `"isError":true`) {
			t.Fatal("promotion without commit reached service", w.Body.String())
		}
	}
	assertSuccess(t, rpc(f, "promote", map[string]any{"branch": "main", "sha": "12345678"}))
	h := f.bindings.Promote.Handler.(*fake.Handler[apicontract.PromoteArgs, apicontract.PromoteResult])
	inputs, _, _ := h.Observed()
	if len(inputs) != 1 || inputs[0].SHA != "12345678" {
		t.Fatal("promotion commit was not required", inputs)
	}
}
func TestConstructorRequiresInjectedPrivateLogger(t *testing.T) {
	f := fake.NewClock()
	r, err := api.Builtin(fake.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	_, err = api.New(api.Config{Auth: fake.NewAuth(admin()), Registry: r, Classify: publicerr.Classify, Runtime: f.Runtime()})
	if err == nil {
		t.Fatal("missing private logger was accepted")
	}
}

func TestHTTPOnlyRowsInvokeExactReadHandlers(t *testing.T) {
	counts := &fake.Handler[apicontract.UpstreamViewArgs, apicontract.RunCounts]{Value: apicontract.RunCounts{Passed: 7}}
	containers := &fake.Handler[apicontract.IDArgs, apicontract.ContainerPage]{Value: apicontract.ContainerPage{Containers: []apicontract.Container{}}}
	logs := &fake.Handler[apicontract.ContainerArgs, apicontract.LogResult]{Value: apicontract.LogResult{Content: "selected native bytes"}}
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
		c.Views = apicontract.Views{Counts: apicontract.Binding[apicontract.UpstreamViewArgs, apicontract.RunCounts]{Handler: counts}, Containers: apicontract.Binding[apicontract.IDArgs, apicontract.ContainerPage]{Handler: containers}, ContainerLog: apicontract.Binding[apicontract.ContainerArgs, apicontract.LogResult]{Handler: logs}}
	})
	for _, tc := range []struct{ path, want string }{
		{"/api/runs/counts", `"passed":7`},
		{"/api/runs/12345678/containers", `"containers":[]`},
		{"/api/runs/12345678/containerlog?node_id=node&container=main", `"content":"selected native bytes"`},
	} {
		w := request(f, "GET", tc.path, nil)
		assertSuccess(t, w)
		if !strings.Contains(w.Body.String(), tc.want) {
			t.Fatal("HTTP view routed to a different read", tc.path, w.Body.String())
		}
	}
	countInputs, _, _ := counts.Observed()
	containerInputs, _, _ := containers.Observed()
	logInputs, _, _ := logs.Observed()
	if len(countInputs) != 1 || len(containerInputs) != 1 || len(logInputs) != 1 {
		t.Fatal("HTTP-only read preparation lost")
	}
	if containerInputs[0].ID != "12345678" || logInputs[0].ID != "12345678" || logInputs[0].NodeID != "node" || logInputs[0].Container != "main" {
		t.Fatal("HTTP-only selectors lost")
	}
}

func TestPromotionResultCarriesSourceAndResultEvidence(t *testing.T) {
	value := apicontract.PromoteResult{ID: "promotion-1", TestedRunID: "source-run", CommitSHA: "result-commit", RunID: "result-run", State: "testing"}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.Promote.Handler = &fake.Handler[apicontract.PromoteArgs, apicontract.PromoteResult]{Value: value}
		b.PromoteRetry.Handler = &fake.Handler[apicontract.PromoteRetryArgs, apicontract.PromoteResult]{Value: value}
	})
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"promote", map[string]any{"repo": "widget", "sha": "12345678"}},
		{"promote_retry", map[string]any{"id": "promotion-1"}},
	} {
		w := rpc(f, tc.name, tc.args)
		assertSuccess(t, w)
		for _, field := range []string{`"id":"promotion-1"`, `"tested_run_id":"source-run"`, `"commit_sha":"result-commit"`, `"run_id":"result-run"`, `"state":"testing"`} {
			if !strings.Contains(w.Body.String(), field) {
				t.Fatal("promotion lost evidence identity", tc.name, field, w.Body.String())
			}
		}
	}
}

func TestEntrySkillTeachesOnePushForTerminalFix(t *testing.T) {
	f := setup(t, nil)
	entry := skillManifest(t, f)
	text := readSkillText(t, f, entry.URI)
	if !strings.Contains(text, "only when the next line names run_resume or oberth.resume=1") {
		t.Fatal("entry point hides terminal retry")
	}
}

func TestEntrySkillTeachesBlockingHoldLoop(t *testing.T) {
	f := setup(t, nil)
	text := readSkillText(t, f, skillManifest(t, f).URI)
	for _, phrase := range []string{
		"If run_wait blocks",
		"`run_wait {\"id\":\"11111111\",\"until\":\"held\"}`",
		"Handle holds, resume, then wait with until=held again until terminal.",
		"At terminal read `run_get {\"id\":\"11111111\"}` once; reuse it.",
		"Background Tasks:",
		"keep exactly one standing watch per session",
		`"timeout_s":86400`,
	} {
		if !strings.Contains(text, phrase) {
			t.Fatal("blocking/background observation guidance missing", phrase)
		}
	}
}

func TestBlockingHoldLoopKeepsUnresumedObservation(t *testing.T) {
	f := setup(t, nil)
	uri := skillManifest(t, f).URI
	text := strings.Join(strings.Fields(readSkillText(t, f, uri)), " ")
	for _, phrase := range []string{
		"If you leave a hold, wait with until=finished.",
		"Reuse that action's consent.",
		"With consent:",
		"With exact-SHA/destination consent:",
		"Otherwise read failure.retry_hint.action:",
		"server's 26-character task ID, not host background ID",
		"Coverage includes all retained notices, even released holds; notices grant no inspection access.",
		"Decline, no answer, release and TTL never cancel finished observation.",
	} {
		if !strings.Contains(text, phrase) {
			t.Fatal("hold observation rule missing", phrase)
		}
	}
	repair := readSkillText(t, f, strings.TrimSuffix(uri, "SKILL.md")+"references/fix-resume.md")
	if !strings.Contains(repair, "Blocking MCP: `run_wait {\"id\":\"11111111\",\"until\":\"held\"}`") {
		t.Fatal("held repair omits blocking MCP form")
	}
	if !strings.Contains(strings.Join(strings.Fields(repair), " "), "Resolve uncertain resume by exact generation/operation receipt.") {
		t.Fatal("uncertain resume receipt rule missing")
	}
	recovery := readSkillText(t, f, strings.TrimSuffix(uri, "SKILL.md")+"references/observe.md")
	for _, phrase := range []string{
		`Only on "Observation Tasks are required.", use`,
		"Blocking waits: default 240 s, max 600 s; timed_out: call again.",
	} {
		if !strings.Contains(recovery, phrase) {
			t.Fatal("blocking recovery guidance missing", phrase)
		}
	}
}

func TestStandingWatchSkillContract(t *testing.T) {
	f := setup(t, nil)
	text := servedSkillText(t, f)
	phrases := []string{"Channel: no events_wait; cursor survives outages.", "Otherwise Background Tasks:", "keep exactly one standing watch per session", "Start the next watch only from returned next_after_id", "Tasks: never loop on a timeout", "within 4 minutes", "-o oberth.agent=lane or OBERTH_AGENT", "run.hold_ended"}
	for _, phrase := range append(phrases, model.StandingWatchKinds()...) {
		if !strings.Contains(text, phrase) {
			t.Fatal("standing watch rule missing", phrase)
		}
	}
	if strings.Contains(text, "No global event-ID sets or cursor loops for CI") {
		t.Fatal("old per-run observation restriction remains")
	}
}

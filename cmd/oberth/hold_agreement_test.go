package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"io"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
)

type agreementPods struct {
	*siblingStatusPods
	malformed bool
}

func (p agreementPods) Exec(ctx context.Context, q argojob.ExecRequest) error {
	if p.malformed && q.Pod == p.other.Name {
		_, err := fmt.Fprint(q.Err, "unreadable sibling receipt")
		return err
	}
	return p.siblingStatusPods.Exec(ctx, q)
}

func TestPublicHoldReadActionAgreement(t *testing.T) {
	t.Parallel()
	for _, malformed := range []bool{false, true} {
		t.Run(fmt.Sprint("malformed=", malformed), func(t *testing.T) {
			seed, pods, _ := newSiblingStatusFixture(t)
			config := seed.config
			config.Pods = agreementPods{siblingStatusPods: pods, malformed: malformed}
			f := heldStatusFor(t, seed.owner, config, seed.run.ID)
			f.observe(t)
			raw := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
			h := publicAgreementHold(t, raw, string(pods.Object.UID))
			if h.Generation == 0 || h.Actionable == malformed {
				t.Fatal("MCP hold list disagrees with helper state", h)
			}
			checkPublicAgreementViews(t, f, h)
			checkPublicAgreementActions(t, f, h)
			want := 0
			if h.Actionable {
				want = 1
			}
			if pods.execs != 1 || pods.reruns != want {
				t.Fatal("action dispatch disagrees with read", pods.execs, pods.reruns, h)
			}
		})
	}
}

func publicAgreementHold(t *testing.T, raw []byte, uid string) model.LiveHold {
	t.Helper()
	var page apicontract.HoldPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	for _, h := range page.Holds {
		if h.PodUID == uid {
			return h
		}
	}
	t.Fatal("hold page lost the selected hold", page)
	return model.LiveHold{}
}

func checkPublicAgreementViews(t *testing.T, f *heldStatusFixture, h model.LiveHold) {
	t.Helper()
	want := "held for a fix"
	if !h.Actionable {
		want = "run is still finishing"
		if !strings.HasPrefix(h.Detail, "Sibling step ") || !strings.HasSuffix(h.Detail, " hold status unavailable") {
			t.Fatal("hold detail lost refusal", h)
		}
	}
	server := liveLogAPI(t, f.svc.Bindings())
	raw := heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID})
	checkAgreementRunView(t, raw, want)
	request := httptest.NewRequest("GET", "/api/runs/"+f.run.ID+"?view=dashboard", nil)
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if reply.Code != 200 {
		t.Fatal("web run read failed", reply.Code, reply.Body.String())
	}
	checkAgreementRunView(t, reply.Body.Bytes(), want)
	for _, words := range [][]string{{"run", "hold", "list", f.run.ID, "--json"}, {"run", "get", f.run.ID, "--json"}} {
		out, diagnostic, code := runAgreementCLI(t, f, words)
		if code != 0 {
			t.Fatal("CLI hold read failed", words, code, diagnostic)
		}
		if words[1] == "get" {
			checkAgreementRunView(t, []byte(out), want)
		} else {
			row := publicAgreementHold(t, []byte(out), h.PodUID)
			if row.Actionable != h.Actionable || row.Reason != h.Reason {
				t.Fatal("CLI hold flag disagrees with MCP", row, h)
			}
		}
	}
}

func checkAgreementRunView(t *testing.T, raw []byte, want string) {
	t.Helper()
	var run apicontract.RunRecord
	if err := json.Unmarshal(raw, &run); err != nil {
		t.Fatal(err)
	}
	stepReason := want
	if want == "held for a fix" {
		stepReason = "held; not opened yet, 3 min left"
	}
	if run.DisplayReason != want || len(run.Steps) == 0 || run.Steps[0].DisplayReason != stepReason {
		t.Fatal("run view disagrees with hold list", string(raw))
	}
}

func runAgreementCLI(t *testing.T, f *heldStatusFixture, words []string) (string, string, int) {
	t.Helper()
	caller := f.caller()
	caller.CredentialID = "operator"
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	code := app.run(t.Context(), words)
	return out.String(), diagnostic.String(), code
}

func checkPublicAgreementActions(t *testing.T, f *heldStatusFixture, h model.LiveHold) {
	t.Helper()
	for i, words := range [][]string{
		{"run", "hold", "exec", "--id", f.run.ID, "--step", h.Step, "--argv", `["true"]`},
		{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1"},
	} {
		out, diagnostic, code := runAgreementCLI(t, f, words)
		ready := i == 0 || h.Actionable
		if (code == 0) != ready || !ready && !strings.Contains(diagnostic, h.Reason) {
			t.Fatal("CLI action disagrees with read", words, h.Actionable, code, out, diagnostic)
		}
	}
}

func TestPublicPendingHoldReleaseReadActionAgreement(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	server := liveLogAPI(t, f.svc.Bindings())
	raw := heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	var page apicontract.HoldPage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Holds) != 1 {
		t.Fatal(page, err)
	}
	h := page.Holds[0]
	pods := f.config.Pods.(*argofake.Pods)
	original := pods.ExecFunc
	releases := []string{}
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "release" {
			return original(ctx, q)
		}
		releases = append(releases, strings.Join(q.Command, " "))
		if len(releases) == 1 {
			return io.ErrUnexpectedEOF
		}
		_, err := fmt.Fprint(q.Err, `oberth-hold: {"t":"closed","generation":1,"operation_id":"abandon"}`)
		return err
	}
	release := []string{"run", "hold", "release", "--id", f.run.ID, "--step", h.Step, "--category", "other", "--reason", "source change"}
	if _, diagnostic, code := runAgreementCLI(t, f, release); code != 1 || len(releases) != 1 {
		t.Fatal("helper failure not exercised", code, releases, diagnostic)
	}
	retry := checkPendingPublicRelease(t, f, server, h)
	checkPublicReleaseRetry(t, f, retry, &releases)
	checkPublicReleasedHoldActions(t, f, h)

}

func checkPendingPublicRelease(t *testing.T, f *heldStatusFixture, server *api.Server, h model.LiveHold) []string {
	t.Helper()
	// An unacknowledged release stays visible with an explicit retry remedy.
	f.observe(t)
	raw := heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	h = publicAgreementHold(t, raw, h.PodUID)
	if h.Actionable || h.Reason != "hold release pending" || h.Remedy != "Retry run_hold_release for this step to finish releasing the hold." {
		t.Fatal("pending release advertised as actionable", h)
	}
	checkAgreementRunView(t, heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID}), "hold release pending")
	retry := checkPendingReleaseCLIList(t, f, h)
	checkHoldRefusalMCP(t, server, holdRefusalCase{"run_hold_exec", apicontract.RunHoldExecArgs{ID: f.run.ID, Step: h.Step, Argv: []string{"true"}}, h.Reason, h.Remedy})
	checkHoldRefusalMCP(t, server, holdRefusalCase{"run_resume", apicontract.RunResumeArgs{ID: f.run.ID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: 1}, h.Reason, h.Remedy})
	for _, words := range [][]string{
		{"run", "hold", "exec", "--id", f.run.ID, "--step", h.Step, "--argv", `["true"]`},
		{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1"},
	} {
		if got := checkPendingReleaseCLIRefusal(t, f, h, words); !slices.Equal(got, retry) {
			t.Fatal("list and refusal remedies select different retries", got, retry)
		}
	}

	return retry
}

func checkPendingReleaseCLIRefusal(t *testing.T, f *heldStatusFixture, h model.LiveHold, words []string) []string {
	t.Helper()
	out, diagnostic, code := runAgreementCLI(t, f, words)
	if code != 1 || !strings.Contains(diagnostic, h.Reason) || strings.Contains(diagnostic, "run_hold_release") {
		t.Error("pending release refusal lost its CLI remedy", words, code, out, diagnostic)
	}
	if strings.Contains(diagnostic, "<id>") || strings.Contains(diagnostic, "<step>") {
		t.Fatal("refusal remedy omitted submitted selectors", diagnostic)
	}
	retry := pendingReleaseRetry(t, diagnostic, f.run.ID, h.Step)
	out, diagnostic, code = runAgreementCLI(t, f, append(words, "--json"))
	if code != 1 || !strings.Contains(out, h.Remedy) || diagnostic != "" {
		t.Error("CLI JSON refusal changed the wire remedy", words, code, out, diagnostic)
	}
	return retry
}

func checkPendingReleaseCLIList(t *testing.T, f *heldStatusFixture, h model.LiveHold) []string {
	t.Helper()
	words := []string{"run", "hold", "list", f.run.ID}
	out, diagnostic, code := runAgreementCLI(t, f, words)
	if code != 0 || !strings.Contains(out, h.Reason) || strings.Contains(out, "run_hold_release") {
		t.Error("pending hold list lost its CLI remedy", code, out, diagnostic)
	}
	if strings.Contains(out, "<id>") || strings.Contains(out, "<step>") {
		t.Fatal("hold-list remedy omitted known selectors", out)
	}
	retry := pendingReleaseRetry(t, out, f.run.ID, h.Step)
	out, diagnostic, code = runAgreementCLI(t, f, append(words, "--json"))
	if code != 0 || diagnostic != "" {
		t.Fatal("CLI JSON hold list failed", code, out, diagnostic)
	}
	if row := publicAgreementHold(t, []byte(out), h.PodUID); row.Remedy != h.Remedy || row.Reason != h.Reason || row.Actionable != h.Actionable {
		t.Fatal("CLI JSON hold list changed the wire hold", row, h)
	}
	return retry
}

func checkPublicReleaseRetry(t *testing.T, f *heldStatusFixture, release []string, releases *[]string) {
	t.Helper()
	if out, diagnostic, code := runAgreementCLI(t, f, release); code != 0 || len(*releases) != 2 || (*releases)[0] != (*releases)[1] {
		t.Fatal("explicit retry did not release the same hold", code, releases, out, diagnostic)
	}
	if out, diagnostic, code := runAgreementCLI(t, f, release); code != 1 || len(*releases) != 2 || !strings.Contains(diagnostic, "hold already released") {
		t.Fatal("duplicate release lost acknowledgement", code, releases, out, diagnostic)
	}

}

func TestPublicClosedHoldCycleReadActionAgreement(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	server := liveLogAPI(t, f.svc.Bindings())
	raw := heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	var page apicontract.HoldPage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Holds) != 1 {
		t.Fatal(page, err)
	}
	h := page.Holds[0]
	checkPublicStaleHoldSelectors(t, f, h)
	current, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: current.ID, Revision: current.Revision, Step: current.Admission.Plan.StepPath(h.Step), NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "finish", Outcome: "abandoned", NativeUID: current.Origin.NativeUID(), Generation: h.Generation}}
	if err := f.owner.c.store.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
		t.Fatal(err)
	}
	// Native cycle completion without a release intent still fences the cached
	// held reply with the closed-cycle reason in every public read and action.
	f.observe(t)
	raw = heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	h = publicAgreementHold(t, raw, h.PodUID)
	if h.Actionable || h.Reason != "hold cycle closed" {
		t.Fatal("closed cycle advertised as actionable", h)
	}
	checkAgreementRunView(t, heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID}), "hold cycle closed")
	for _, stage := range []string{"cached", "gone", "failed"} {
		checkPublicClosedHoldStage(t, f, h, stage)
	}
}

func checkPublicStaleHoldSelectors(t *testing.T, f *heldStatusFixture, h model.LiveHold) {
	t.Helper()
	server := liveLogAPI(t, f.svc.Bindings())
	for _, change := range []struct{ uid, generation, want string }{{h.PodUID, "2", "hold generation changed"}, {"old-pod", "1", "hold pod changed"}} {
		words := []string{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", change.uid, "--hold-generation", change.generation}
		_, diagnostic, code := runAgreementCLI(t, f, words)
		if code != 1 || !strings.Contains(diagnostic, change.want) || !strings.Contains(diagnostic, model.HoldRetryRemedy) {
			t.Fatal("stale selector lost specific guidance", code, diagnostic)
		}
		generation := int64(1)
		if change.generation == "2" {
			generation = 2
		}
		checkHoldRefusalMCP(t, server, holdRefusalCase{"run_resume", apicontract.RunResumeArgs{ID: f.run.ID, Step: h.Step, PodUID: change.uid, HoldGeneration: generation}, change.want, model.HoldRetryRemedy})
	}
}

func checkPublicClosedHoldStage(t *testing.T, f *heldStatusFixture, h model.LiveHold, stage string) {
	t.Helper()
	server := liveLogAPI(t, f.svc.Bindings())

	if stage == "gone" {
		f.config.Pods.(*argofake.Pods).Object.Status.ContainerStatuses = nil
	}
	if stage == "failed" {
		checkPublicTerminalHoldView(t, f)
	}
	for i, words := range [][]string{
		{"run", "hold", "exec", "--id", f.run.ID, "--step", h.Step, "--argv", `["true"]`},
		{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1"},
		{"run", "hold", "release", "--id", f.run.ID, "--step", h.Step, "--category", "other", "--reason", "source change"},
	} {
		reason, remedy := closedStageRefusal(stage, i == 1)
		out, diagnostic, code := runAgreementCLI(t, f, words)
		if code != 1 || !strings.Contains(diagnostic, reason) || !strings.Contains(diagnostic, remedy) {
			t.Fatal("closed cycle refusal lost its cause", words, code, out, diagnostic)
		}
	}
	reason, remedy := closedStageRefusal(stage, false)
	checkHoldRefusalMCP(t, server, holdRefusalCase{"run_hold_exec", apicontract.RunHoldExecArgs{ID: f.run.ID, Step: h.Step, Argv: []string{"true"}}, reason, remedy})
	resumeReason, resumeRemedy := closedStageRefusal(stage, true)
	checkHoldRefusalMCP(t, server, holdRefusalCase{"run_resume", apicontract.RunResumeArgs{ID: f.run.ID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: 1}, resumeReason, resumeRemedy})
	checkHoldRefusalMCP(t, server, holdRefusalCase{"run_hold_release", apicontract.RunHoldReleaseArgs{ID: f.run.ID, Step: h.Step, Category: "other", Reason: "source change"}, reason, remedy})
}

func checkPublicTerminalHoldView(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	server := liveLogAPI(t, f.svc.Bindings())

	r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.owner.c.store.Finish(t.Context(), stateport.Action{Actor: "native"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}); err != nil {
		t.Fatal(err)
	}
	raw := heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: r.ID})
	var shown apicontract.RunRecord
	if err := json.Unmarshal(raw, &shown); err != nil || shown.AssistanceExclusion.Reason != model.AssistanceHeld || shown.AssistanceHeader.Reason != "" {
		t.Fatal("terminal view lost frozen evidence or retained held header", string(raw), err)
	}
	out, diagnostic, code := runAgreementCLI(t, f, []string{"run", "get", r.ID})
	if code != 0 || strings.Contains(out, "held · root") {
		t.Fatal("CLI terminal view retained held header", code, out, diagnostic)
	}

}

type holdRefusalCase struct {
	name           string
	args           any
	reason, remedy string
}

func checkHoldRefusalMCP(t *testing.T, server *api.Server, q holdRefusalCase) {
	t.Helper()
	params, err := json.Marshal(map[string]any{"name": q.name, "arguments": q.args})
	if err != nil {
		t.Fatal(err)
	}
	params, err = apicontract.WithClientMetadata(params)
	if err != nil {
		t.Fatal(err)
	}
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`"hold-refusal"`), Method: "tools/call", Params: params}
	body, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
	request.Header = wire.Headers()
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	payload, refused, _, err := apicontract.ToolPayloadForID(reply.Body.Bytes(), wire.ID)
	var problem struct{ Reason, Remedy string }
	if err != nil || !refused || json.Unmarshal(payload, &problem) != nil || problem.Reason != q.reason || problem.Remedy != q.remedy || len(problem.Reason) > 40 || len(problem.Remedy) > 120 {
		t.Fatal("MCP refusal differs", string(payload), err)
	}
}

func checkPublicReleasedHoldActions(t *testing.T, f *heldStatusFixture, h model.LiveHold) {
	t.Helper()
	server := liveLogAPI(t, f.svc.Bindings())
	raw := heldStatusTool(t, server, "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	var page apicontract.HoldPage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Holds) != 0 {
		t.Fatal("released hold remained listed", page, err)
	}
	row := model.LiveHold{HeldNotice: model.HeldNotice{Reason: model.HoldReleasedReason}, Remedy: "List holds again before choosing another action."}
	checkAgreementRunView(t, heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID}), model.HoldReleasedReason)
	for _, words := range [][]string{
		{"run", "hold", "exec", "--id", f.run.ID, "--step", h.Step, "--argv", `["true"]`},
		{"run", "resume", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1"},
		{"run", "hold", "release", "--id", f.run.ID, "--step", h.Step, "--category", "other", "--reason", "source change"},
	} {
		_, diagnostic, code := runAgreementCLI(t, f, words)
		if code != 1 || !strings.Contains(diagnostic, model.HoldReleasedReason) || !strings.Contains(diagnostic, row.Remedy) {
			t.Fatal("completed release lost CLI guidance", words, code, diagnostic)
		}
	}
	for _, q := range []holdRefusalCase{
		{"run_hold_exec", apicontract.RunHoldExecArgs{ID: f.run.ID, Step: h.Step, Argv: []string{"true"}}, row.Reason, row.Remedy},
		{"run_resume", apicontract.RunResumeArgs{ID: f.run.ID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: 1}, row.Reason, row.Remedy},
		{"run_hold_release", apicontract.RunHoldReleaseArgs{ID: f.run.ID, Step: h.Step, Category: "other", Reason: "source change"}, row.Reason, row.Remedy},
	} {
		checkHoldRefusalMCP(t, server, q)
	}
}

func closedStageRefusal(stage string, resume bool) (string, string) {
	if stage == "failed" && resume {
		return "failed run needs terminal resume", "Use the fix commit; omit step, from_step, pod UID, generation and note."
	}
	if stage != "cached" {
		return "no active hold", model.HoldGoneRemedy
	}
	return model.HoldClosedReason, model.HoldGoneRemedy
}

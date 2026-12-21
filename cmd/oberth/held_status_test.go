package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type heldStatusRunStore = argojob.Runs

// The executor's checkpoint sweep reads runs beside recovery, so the read
// count and the injected fault are shared between goroutines.
type countedHoldRuns struct {
	heldStatusRunStore
	mu    sync.Mutex
	reads int
	fault error
}

func (r *countedHoldRuns) Run(ctx context.Context, id string) (stateport.Run, error) {
	r.mu.Lock()
	r.reads++
	fault := r.fault
	r.mu.Unlock()
	if fault != nil {
		return stateport.Run{}, fault
	}
	return r.heldStatusRunStore.Run(ctx, id)
}

func (r *countedHoldRuns) fail(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fault = err
}

func (r *countedHoldRuns) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads
}

type heldStatusFixture struct {
	now                  func() time.Time
	owner                *serverOwners
	svc                  *service.Service
	cliMu                sync.Mutex       // Guards cli and cliFor.
	cliFor               *service.Service // The service cli is bound to.
	cli                  application
	run                  stateport.Run
	config               argojob.Config
	observed             *argojob.Executor
	patchUsesObservation bool
	viewMu               sync.Mutex // Guards observed while a server call reads it.
	runs                 *countedHoldRuns
	errors               bytes.Buffer
	// pushRefusal is the key policy's answer when this key may not push.
	pushRefusal error
}

func newHeldStatusFixture(t *testing.T) *heldStatusFixture {
	t.Helper()
	f := newDeliveryFixture(t)
	config, workflow := preparePatchChannel(t, f, io.Discard)
	configurePatchChannels(t, &config, workflow, f.o.c.clock.Now)
	return heldStatusFor(t, f.o, config, "abcdef1234567890abcdef1234567890")
}

func heldStatusFor(t *testing.T, o *serverOwners, config argojob.Config, id string) *heldStatusFixture {
	t.Helper()
	return heldStatusForStore(t, &heldStatusFixture{owner: o, config: config}, id, o.c.store)
}

func heldStatusForStore(t *testing.T, f *heldStatusFixture, id string, holds service.HoldStore) *heldStatusFixture {
	t.Helper()
	o := f.owner
	f.runs = &countedHoldRuns{heldStatusRunStore: f.config.Runs}
	f.config.Runs = f.runs
	o.native = newTestExecutor(t, f.config)
	db := o.c.store
	now := o.c.clock.Now
	if f.now != nil {
		now = f.now
	}
	var err error
	f.svc, err = service.New(t.Context(), service.Config{Publications: db, Promotions: db, MovingGit: o.cache,
		HoldStore: holds, Holds: heldRuns{heldStatusNative{holdNative: o.native, fixture: f}}, Runs: db, Authority: heldStatusAuthority{refusal: f.pushRefusal}, Catalog: db, Events: db,
		Git: o, Source: serviceSource{o.wiring, "refs/heads/main"}, Exec: o, Starter: o.wiring, Logs: serverLogs{o},
		Now: now, NewID: rand.Text, AfterFunc: func(d time.Duration, fn func()) service.Timer { return time.AfterFunc(d, fn) }, OnError: func(err error) { fmt.Fprintln(&f.errors, err) }})
	if err != nil {
		t.Fatal("create held status service", err)
	}
	t.Cleanup(func() { _ = f.svc.Shutdown(context.Background()) })
	f.run, err = db.Run(t.Context(), id)
	if err != nil {
		t.Fatal("read held status run", err)
	}
	pod := f.config.Cache.Pods(f.run.Origin.WorkflowName)[0]
	saveReaderStep(t, serverLogs{o}, f.run, stepmodel.RunStep{Path: f.run.Admission.Plan.Entries[0].Path, Name: "build", Status: stepmodel.StepRunning, AttemptCount: 1, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: f.run.Origin.NativeUID()},
		Attempts: []stepmodel.StepAttempt{{NodeID: "node", PodName: pod.Name, Status: stepmodel.StepRunning}}})
	return f
}

type heldStatusAuthority struct {
	patchChannelAuthority
	refusal error
}

func (a heldStatusAuthority) KeyPolicy(context.Context, actor.Actor) (service.KeyPolicy, error) {
	return service.KeyPolicy{Agent: true}, a.refusal
}

func TestRealStoreNativeHeldStatus(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.checkHeld(t)
	// Removing the live hold must remove the public projection and filter row.
	f.config.Pods.(*argofake.Pods).Object.Status.ContainerStatuses = nil
	call, err := f.svc.PrepareRunGet(t.Context(), f.caller(), apicontract.RunGetArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	got, err := call(t.Context())
	if err != nil || got.Steps[0].Status != stepmodel.StepRunning || got.DisplayReason == "held for a fix" {
		t.Fatal("removed hold still projects held", got, err)
	}
	var page apicontract.RunPage
	if err := json.Unmarshal(heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_list", apicontract.RunListArgs{Held: true}), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Runs) != 0 {
		t.Fatal("removed hold remains in held list", page)
	}
}

func TestRealStoreNativeHeldStatusWorkflowCacheMiss(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.config.Cache.(*argofake.Cache).WorkflowObject = nil
	f.checkHeld(t)
}

func TestRealStoreNativeHoldSpecDifferenceDetail(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.config.Workflows.(*patchWorkflows).Object.Spec.Entrypoint = "changed"
	f.observe(t)
	const detail = "live spec differs: spec.entrypoint"
	raw := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_hold_list", apicontract.RunHoldListArgs{ID: f.run.ID})
	var page apicontract.HoldPage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Holds) != 1 || page.Holds[0].Actionable || page.Holds[0].Reason != "pipeline changed" || page.Holds[0].Detail != detail {
		t.Fatal("MCP hold list lost the changed field", string(raw), err)
	}
	for _, asJSON := range []bool{false, true} {
		args := []string{"run", "hold", "list", f.run.ID}
		if asJSON {
			args = append(args, "--json")
		}
		app, out, diagnostic := fixture(t, f.svc.Bindings())
		if code := app.run(t.Context(), args); code != 0 || !strings.Contains(out.String(), detail) {
			t.Fatal("CLI hold list lost the changed field", code, out.String(), diagnostic.String())
		}
	}
}

func (f *heldStatusFixture) caller() apicontract.Caller {
	return apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}}
}

// pusher reads as the identity that pushed the run: its held log read is recorded as a look.
func (f *heldStatusFixture) pusher() apicontract.Caller {
	c := f.caller()
	c.Actor.Identity = f.run.Origin.Actor
	return c
}

func (f *heldStatusFixture) checkHeld(t *testing.T) {
	t.Helper()
	f.pickUp(t)
	server := liveLogAPI(t, f.svc.Bindings())
	raw := heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID})
	assertHeldGet(t, raw)
	raw = heldStatusTool(t, server, "run_list", apicontract.RunListArgs{Held: true, Repo: []string{f.run.Repo}, Limit: 1})
	f.assertHeldPage(t, raw)
	f.checkCLI(t)
}

func (f *heldStatusFixture) pickUp(t *testing.T) {
	t.Helper()
	f.observe(t)
	call, err := f.svc.PrepareRunHoldList(t.Context(), f.caller(), apicontract.RunHoldListArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	holds, err := call(t.Context())
	if err != nil || len(holds.Holds) != 1 || !holds.Holds[0].Actionable {
		t.Fatal("fixture has no actionable native hold", holds, err)
	}
	h := holds.Holds[0]
	pod := f.config.Cache.Pods(f.run.Origin.WorkflowName)[0]
	entry := runlog.ContainerLog{NodeID: h.NodeID, Step: f.run.Admission.Plan.StepPath(h.Step), PodUID: h.PodUID, PodName: h.PodName, Namespace: pod.Namespace, Container: "main", Main: true, State: runlog.Following}
	if err := f.owner.c.logs.Track(t.Context(), f.run.ID, []runlog.ContainerLog{entry}); err != nil {
		t.Fatal(err)
	}
	f.claimHeld(t, h)
	history, err := f.owner.c.store.AssistHistory(t.Context(), f.run.ID, 0, 50)
	if err != nil || len(history.Cycles) != 1 || history.Count != 1 || history.Cycles[0].Actor != f.pusher().Actor.Identity {
		t.Fatal("fixture did not establish an attributed pickup", history, err)
	}
}

func (f *heldStatusFixture) claimHeld(t *testing.T, h model.LiveHold) {
	t.Helper()
	claim, err := f.svc.PrepareRunHoldClaim(t.Context(), f.pusher(), apicontract.RunHoldClaimArgs{ID: f.run.ID, Step: h.Step, HoldGeneration: h.Generation})
	if err != nil {
		t.Fatal(err)
	}
	// The claim is recorded before the helper answers; some fixture Pods only answer status.
	if _, err = claim(t.Context()); err != nil && publicerr.Classify(err).Code() != publicerr.Unavailable {
		t.Fatal("fixture could not claim the held step", err)
	}
}

func (f *heldStatusFixture) assertHeldPage(t *testing.T, raw []byte) {
	t.Helper()
	var page apicontract.RunPage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Runs) != 1 || page.Runs[0].ID != f.run.ID || page.Runs[0].DisplayReason != "held for a fix" {
		t.Fatal("MCP run_list --held lost native hold", string(raw), err)
	}
}

func assertHeldGet(t *testing.T, raw []byte) {
	t.Helper()
	var got apicontract.RunRecord
	if err := json.Unmarshal(raw, &got); err != nil || len(got.Steps) != 1 || got.Steps[0].Status != stepmodel.StepHeld || got.Steps[0].AssistState != "opened" || got.DisplayReason != "held for a fix" {
		t.Fatal("MCP run_get lost native hold", string(raw), err)
	}

}

func (f *heldStatusFixture) checkCLI(t *testing.T) {
	t.Helper()
	for _, words := range [][]string{{"run", "get", f.run.ID}, {"run", "list", "--held", "--repo", f.run.Repo}} {
		for _, asJSON := range []bool{false, true} {
			args := append([]string{}, words...)
			if asJSON {
				args = append(args, "--json")
			}
			app, out, diagnostic := fixture(t, f.svc.Bindings())
			if code := app.run(t.Context(), args); code != 0 || !strings.Contains(out.String(), "held") {
				t.Fatal("CLI lost native held state", args, code, out.String(), diagnostic.String())
			}
			if asJSON {
				if words[1] == "get" {
					assertHeldGet(t, out.Bytes())
				} else {
					f.assertHeldPage(t, out.Bytes())
				}
			}
		}
	}
}

func heldStatusTool(t *testing.T, server *api.Server, name string, args any) json.RawMessage {
	t.Helper()
	payload, refused := heldStatusToolReply(t, server, name, args)
	if refused {
		t.Fatal("MCP call refused", name, string(payload))
	}
	return payload
}

func heldStatusToolReply(t *testing.T, server *api.Server, name string, args any) (json.RawMessage, bool) {
	t.Helper()
	params, err := json.Marshal(map[string]any{"name": name, "arguments": args})
	if err != nil {
		t.Fatal(err)
	}
	params, err = apicontract.WithClientMetadata(params)
	if err != nil {
		t.Fatal(err)
	}
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`"held-status"`), Method: "tools/call", Params: params}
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
	if err != nil {
		t.Fatal("invalid MCP reply", name, reply.Body.String(), err)
	}
	return payload, refused
}

func TestRealStoreNativeHoldLookupFailureIsUnknown(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"admission read", "native binding", "helper unavailable"} {
		t.Run(kind, func(t *testing.T) {
			f := newHeldStatusFixture(t)
			f.pickUp(t)
			switch kind {
			case "admission read":
				f.runs.fail(errors.New("sealed admission read failed"))
				f.observe(t)
			case "native binding":
				f.config.Workflows.(*patchWorkflows).Object.Annotations[nativebinding.IdentityAnnotation] = "changed"
			case "helper unavailable":
				f.config.Pods.(*argofake.Pods).ExecFunc = func(context.Context, argojob.ExecRequest) error { return io.ErrUnexpectedEOF }
				f.observe(t)
			}
			f.checkUnknown(t)
			if kind != "helper unavailable" && !strings.Contains(f.errors.String(), f.run.ID) {
				t.Fatal("hold lookup detail was not logged", f.errors.String())
			}
		})
	}
}

func (f *heldStatusFixture) checkUnknown(t *testing.T) {
	t.Helper()
	server := liveLogAPI(t, f.svc.Bindings())
	raw := heldStatusTool(t, server, "run_get", apicontract.RunGetArgs{ID: f.run.ID})
	var got apicontract.RunRecord
	if err := json.Unmarshal(raw, &got); err != nil || got.DisplayReason != "hold state unknown" || got.Steps[0].Status != stepmodel.StepUnknown || got.Steps[0].AssistState != "opened" {
		t.Fatal("failed hold lookup presented running", string(raw), err)
	}
	raw = heldStatusTool(t, server, "run_list", apicontract.RunListArgs{Held: true})
	var page apicontract.RunPage
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Runs) != 1 || page.Runs[0].DisplayReason != "hold state unknown" {
		t.Fatal("failed hold lookup vanished from held list", string(raw), err)
	}
}

func TestRealStoreNativeHoldNoncandidateSkipsAdmission(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.runs.fail(errors.New("noncandidate admission must not be read"))
	f.config.Pods.(*argofake.Pods).Object.Status.ContainerStatuses = nil
	var page apicontract.RunPage
	raw := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_list", apicontract.RunListArgs{Held: true})
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Runs) != 0 || f.runs.count() != 0 {
		t.Fatal("noncandidate needed full admission", string(raw), f.runs.count(), err)
	}
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestCloseAuditUnknownHoldStoredTail(t *testing.T) {
	f, _, caller := unknownHoldLogReader(t, true)
	q := apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(true)}
	entries, err := f.owner.c.logs.Containers(t.Context(), f.run.ID)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	request := logRequest(q)
	request.Selector.NodeID, request.Selector.Container = entries[0].NodeID, "main"
	if _, _, err := (serverLogs{f.owner}).readLiveLog(liveLogContext(t), f.run, request); err == nil {
		t.Fatal("fixture live read must fail")
	}
	call, err := f.svc.PrepareRunLogs(liveLogContext(t), caller, q)
	if err != nil {
		t.Fatal(err)
	}
	result, err := call(liveLogContext(t))
	if err != nil {
		t.Fatal(err)
	}
	checkUnknownHoldResult(t, result, true)
}

const unknownStoredOutput = "retained assertion output\n"
const unknownStoredBanner = "##### Oberth assist cycle\n"

func unknownHoldLogReader(t *testing.T, stored bool) (*heldStatusFixture, *heldReadPods, apicontract.Caller) {
	t.Helper()
	f, pods, caller := heldLogReader(t)
	if stored {
		entries, err := f.owner.c.logs.Containers(t.Context(), f.run.ID)
		if err != nil || len(entries) != 1 {
			t.Fatal(entries, err)
		}
		capture := runlog.AssistCapture{Sequence: 1, Source: io.NopCloser(strings.NewReader(unknownStoredOutput)), Banner: unknownStoredBanner}
		if err := f.owner.c.logs.Assist(t.Context(), f.run.ID, entries[0], capture); err != nil {
			t.Fatal(err)
		}
	}
	pods.fault = errors.New("private transport failure")
	pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return io.ErrUnexpectedEOF }
	f.observe(t)
	f.owner.native = f.observed
	holds, err := f.owner.native.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 || !holds[0].AvailabilityUnknown {
		t.Fatal("fixture hold must be unknown", holds, err)
	}
	return f, pods, caller
}

func TestUnknownHoldTailTransports(t *testing.T) {
	checkUnknownHoldTransports(t, false)
}

func TestUnknownHoldLookupFailureTransports(t *testing.T) {
	checkUnknownHoldTransports(t, true)
}

func failUnknownHoldLookup(t *testing.T, f *heldStatusFixture, caller apicontract.Caller) {
	t.Helper()
	f.config.Cache.(*argofake.Cache).WorkflowObject = nil
	f.config.Workflows.(*patchWorkflows).GetError = errors.New("private native API unavailable")
	holds, lookupErr := f.owner.native.LiveHolds(t.Context(), f.run)
	if lookupErr == nil || len(holds) != 0 {
		t.Fatal("fixture must fail hold lookup without rows", holds, lookupErr)
	}
	get, err := f.svc.PrepareRunGet(t.Context(), caller, apicontract.RunGetArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	record, err := get(t.Context())
	if err != nil || len(record.Steps) != 1 || record.Steps[0].Status != stepmodel.StepUnknown || record.Steps[0].DisplayReason != "hold state unknown" {
		t.Fatal("fixture must expose unknown hold state", record, err)
	}
}

func TestUnknownHoldLookupStaysWithSelectedTail(t *testing.T) {
	f, _, caller := unknownHoldLogReader(t, true)
	failUnknownHoldLookup(t, f, caller)
	entries, err := f.owner.c.logs.Containers(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"tail", "head", "other node", "other container"} {
		request := logRequest(apicontract.RunLogsArgs{NodeID: "node", Container: "main", Tail: new(mode != "head")})
		if mode == "other node" {
			request.Selector.NodeID = "other"
		}
		if mode == "other container" {
			request.Selector.Container = "wait"
		}
		held, unknown := (serverLogs{f.owner}).heldTailSource(t.Context(), f.run, request, entries)
		if held || unknown != (mode == "tail") {
			t.Fatal("hold lookup failure crossed the selected tail", mode, held, unknown)
		}
	}
}

func checkUnknownHoldTransports(t *testing.T, lookupFailure bool) {
	t.Helper()
	for _, stored := range []bool{false, true} {
		name := map[bool]string{false: "empty", true: "stored"}[stored]
		for _, transport := range []string{"CLI", "CLI whole run", "run_logs", "run_logs by SHA"} {
			t.Run(name+"/"+transport, func(t *testing.T) {
				f, _, caller := unknownHoldLogReader(t, stored)
				if lookupFailure {
					failUnknownHoldLookup(t, f, caller)
				}
				if strings.HasPrefix(transport, "CLI") {
					f.checkUnknownHoldCLI(t, caller, stored, transport == "CLI whole run")
					return
				}
				args := any(apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(true)})
				if transport == "run_logs by SHA" {
					args = apicontract.RunLogsArgs{Repo: f.run.Repo, SHA: *f.run.CommitSHA, Step: "build", Tail: new(true)}
				}
				payload := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_logs", args)
				var result apicontract.LogResult
				if err := json.Unmarshal(payload, &result); err != nil {
					t.Fatal(err)
				}
				checkUnknownHoldResult(t, result, stored)
			})
		}
	}
}

func (f *heldStatusFixture) checkUnknownHoldCLI(t *testing.T, caller apicontract.Caller, stored, whole bool) {
	t.Helper()
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	waits := 0
	app.config.Wait = func(context.Context, time.Duration) error { waits++; return context.DeadlineExceeded }
	args := []string{"log", f.run.ID, "build", "--tail"}
	if whole {
		args = []string{"log", f.run.ID, "--tail"}
	}
	code := app.run(t.Context(), args)
	text := out.String() + diagnostic.String()
	if code != 0 || waits != 0 || !strings.Contains(text, "Live log is unavailable.") || !strings.Contains(text, "Read the run status and retry the log;") || strings.Contains(text, "private") || strings.Contains(text, "Command failed") {
		t.Fatal("unknown-hold tail must finish with reason and remedy", code, waits, text)
	}
	if stored && strings.Count(out.String(), unknownStoredOutput+unknownStoredBanner) != 1 {
		t.Fatal("stored bytes changed or repeated", out.String())
	}
}

func checkUnknownHoldResult(t *testing.T, got apicontract.LogResult, stored bool) {
	t.Helper()
	want := ""
	if stored {
		want = unknownStoredOutput + unknownStoredBanner
	}
	if got.Content != want || got.Meta.Reason != "Live log is unavailable." || !strings.Contains(got.Meta.Detail, "retry the log") {
		t.Fatal("stored fallback lost bytes or safe diagnostics", got)
	}
	if len(got.Meta.Detail) > 120 || strings.Contains(got.Meta.Detail, "private") {
		t.Fatal("unsafe remedy", got.Meta)
	}
	if got.Meta.Follow || got.Meta.Copying || got.Meta.Waiting || got.Meta.LivePreview || !got.Meta.Tail {
		t.Fatal("stored fallback is not a finite retained snapshot", got.Meta)
	}
}

func TestUnknownHoldTailPreservesCapturedOffsets(t *testing.T) {
	f, _, caller := unknownHoldLogReader(t, true)
	q := apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(true), Limit: new(1)}
	request := logRequest(q)
	entries, err := f.owner.c.logs.Containers(t.Context(), f.run.ID)
	if err != nil {
		t.Fatal(err)
	}
	request.Selector.NodeID, request.Selector.Container = entries[0].NodeID, "main"
	request.Selector.Step = entries[0].Step
	request.RunActive = true
	request.PlannedSteps = []string{request.Selector.Step}
	body, meta, err := f.owner.c.logs.Read(t.Context(), f.run.ID, request)
	if err != nil || !meta.HasMore {
		t.Fatal("fixture needs a retained continuation", meta, err)
	}
	call, err := f.svc.PrepareRunLogs(liveLogContext(t), caller, q)
	if err != nil {
		t.Fatal(err)
	}
	got, err := call(liveLogContext(t))
	if err != nil || got.Content != string(body) {
		t.Fatal(got, err)
	}
	meta.Reason, meta.Detail, meta.Follow = got.Meta.Reason, got.Meta.Detail, false
	if !reflect.DeepEqual(got.Meta, meta) {
		t.Fatal("stored cursor metadata changed", got.Meta, meta)
	}
	q.ByteOffset = new(got.Meta.NextByteOffset)
	next, err := f.svc.PrepareRunLogs(liveLogContext(t), caller, q)
	if err != nil {
		t.Fatal(err)
	}
	page, err := next(liveLogContext(t))
	if err != nil || page.Content != unknownStoredOutput || page.Meta.NextByteOffset != 0 {
		t.Fatal("retained continuation lost output", page, err)
	}
}

type unknownLogFailure struct {
	name   string
	fault  error
	reason string
}

func TestUnknownHoldTailSafeFailures(t *testing.T) {
	for _, test := range []unknownLogFailure{
		{"deadline", context.DeadlineExceeded, "Live log read timed out."},
		{"canceled", context.Canceled, "Live log read was interrupted."},
		{"forbidden", apierrors.NewForbidden(schema.GroupResource{Resource: "pods/log"}, "private-pod", errors.New("private policy")), "Live log access denied."},
		{"unauthorized", apierrors.NewUnauthorized("private policy"), "Live log access denied."},
		{"public cause", publicerr.New(publicerr.Unavailable, "Private native transport is unavailable.", "Inspect the private cluster address and retry.", nil), "Live log is unavailable."},
		{"stalled", nil, "Live log read timed out."},
	} {
		t.Run(test.name, func(t *testing.T) { checkUnknownLogFailure(t, test) })
	}
}

func checkUnknownLogFailure(t *testing.T, test unknownLogFailure) {
	t.Helper()

	f, pods, caller := unknownHoldLogReader(t, true)
	pods.fault, pods.stalled = test.fault, test.name == "stalled"
	synctest.Test(t, func(t *testing.T) {
		read, err := f.svc.PrepareRunLogs(liveLogContext(t), caller, apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(true)})
		if err != nil {
			t.Fatal(err)
		}
		result, err := read(liveLogContext(t))
		if err != nil || result.Content != unknownStoredOutput+unknownStoredBanner {
			t.Fatal(result, err)
		}
		if result.Meta.Reason != test.reason || len(result.Meta.Reason) > 40 {
			t.Fatal("wrong bounded reason", result.Meta)
		}
		if len(result.Meta.Detail) > 120 || !strings.Contains(result.Meta.Detail, "retry") || strings.Contains(strings.ToLower(result.Meta.Detail), "private") {
			t.Fatal("unsafe remedy", result.Meta)
		}
		if pods.stalled && !pods.closed {
			t.Fatal("stalled source not closed")
		}
	})
}

func TestUnknownHoldOtherReadsUnchanged(t *testing.T) {
	checkUnknownHoldOtherReads(t, false)
}

func TestUnknownHoldLookupOtherReadsUnchanged(t *testing.T) {
	checkUnknownHoldOtherReads(t, true)
}

func checkUnknownHoldOtherReads(t *testing.T, lookupFailure bool) {
	t.Helper()
	for _, stored := range []bool{false, true} {
		for _, mode := range []string{"raw tail", "head", "captured cursor"} {
			t.Run(map[bool]string{false: "empty", true: "stored"}[stored]+"/"+mode, func(t *testing.T) {
				checkUnknownHoldOtherRead(t, stored, mode, lookupFailure)
			})
		}
	}
}

func checkUnknownHoldOtherRead(t *testing.T, stored bool, mode string, lookupFailure bool) {
	t.Helper()
	f, _, caller := unknownHoldLogReader(t, stored)
	if lookupFailure {
		failUnknownHoldLookup(t, f, caller)
	}
	q := apicontract.RunLogsArgs{ID: f.run.ID, Step: f.run.Admission.Plan.Entries[0].Path, NodeID: "node", Container: "main", Tail: new(mode != "head"), Raw: mode == "raw tail"}
	if mode == "captured cursor" {
		q.ByteOffset = new(int64(0))
	}
	request := logRequest(q)
	request.PlannedSteps = []string{q.Step}
	request.RunActive = true
	body, meta, wantErr := f.owner.c.logs.Read(t.Context(), f.run.ID, request)
	got, err := (serverLogs{f.owner}).Read(liveLogContext(t), f.run, q)
	if got.Content != string(body) || !reflect.DeepEqual(got.Meta, meta) {
		t.Fatal("non-fallback read changed", got, meta)
	}
	if (err == nil) != (wantErr == nil) {
		t.Fatal("read error changed", err, wantErr)
	}
	if err != nil && publicerr.Classify(err).Reason() != publicerr.Classify(wantErr).Reason() {
		t.Fatal("read diagnosis changed", err, wantErr)
	}
}

func TestUnknownHoldStoredLiveSuccessPreservesCheckpoint(t *testing.T) {
	f, pods, caller := unknownHoldLogReader(t, true)
	pods.fault = nil
	q := apicontract.RunLogsArgs{ID: f.run.ID, Step: "build", Tail: new(true)}
	read, err := f.svc.PrepareRunLogs(liveLogContext(t), caller, q)
	if err != nil {
		t.Fatal(err)
	}
	got, err := read(liveLogContext(t))
	if err != nil || got.Content != unknownStoredOutput+unknownStoredBanner || got.Meta.LivePreview || got.Meta.FollowSkipBytes != int64(len(unknownStoredOutput)) || got.Meta.Reason != "" {
		t.Fatal("successful live read replaced a trusted checkpoint", got, err)
	}
}

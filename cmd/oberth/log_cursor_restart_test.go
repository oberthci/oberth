package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestSourceFollowerReopensLostCursorAtSameOffset(t *testing.T) {
	for _, mode := range []string{"running", "ended during gap", "pod gone"} {
		t.Run(mode, func(t *testing.T) { checkSourceFollowerLostCursor(t, mode) })
	}
}

func checkSourceFollowerLostCursor(t *testing.T, mode string) {
	ended := mode != "running"

	f := newRunningTailFixture(t)
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		switch waits {
		case 1:
			f.assertLine(t, "first live line\n")
			f.reader.owner.sources.closeRun(f.run.ID)
			f.pods.text += "after restart\n"
			if ended {
				f.finish(ctx, t)
			}
			if mode == "pod gone" {
				f.pods.GetFunc = func() (*core.Pod, error) {
					return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, f.entry.PodName)
				}
			}
		case 2:
			f.assertLine(t, "after restart\n")
			f.finish(ctx, t)
		default:
			return context.DeadlineExceeded
		}
		return nil
	}
	want := 2
	if ended {
		want = 1
	}
	f.follow(t, &waits, want)
	f.assertLine(t, "first live line\n")
	f.assertLine(t, "after restart\n")
	if strings.Contains(f.diagnostic.String(), "expired") {
		t.Fatal(f.diagnostic.String())
	}
}

func TestLostSourceCursorHasDistinctRefusal(t *testing.T) {
	f := newRunningTailFixture(t)
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(0))}
	first, err := f.reader.Read(liveLogContext(t), f.run, q)
	if err != nil {
		t.Fatal(err)
	}
	f.reader.owner.sources.closeRun(f.run.ID)
	q.SourceUID, q.SourceOffset = first.Meta.SourceUID, new(first.Meta.SourceOffset)
	_, err = f.reader.Read(liveLogContext(t), f.run, q)
	p := publicerr.Classify(err)
	if p.Code() != publicerr.Conflict || p.ID != "log_source_expired" || len(p.Reason()) > 40 || len(p.Remedy()) > 120 {
		t.Fatal("lost cursor needs an actionable typed refusal", p)
	}
}

func TestExpiredFollowReopensOnlyAnExistingCursor(t *testing.T) {
	b := fake.Bindings()
	calls := 0
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Run: func(context.Context) (apicontract.LogResult, error) {
		calls++
		p := publicerr.New(publicerr.Conflict, "Log source cursor expired.", "Read again with a fresh source cursor.", nil)
		p.ID = "log_source_expired"
		return apicontract.LogResult{}, p
	}}
	app, _, _ := fixture(t, b)
	session := &flowSession{ctx: t.Context(), app: app}
	defer session.close()
	q := apicontract.RunLogsArgs{ID: "run", NodeID: "node", Container: "main", SourceUID: "pod~lost", SourceOffset: new(int64(37)), SourceGeneration: new(int64(4))}
	cursor := logCursor{}
	logs, err := session.currentFollowPage(&q, &cursor)
	if err != nil || logs != nil || q.SourceUID != "" || *q.SourceOffset != 37 || *q.SourceGeneration != 4 {
		t.Fatal("reopen changed source position", q, logs, err)
	}
	if _, err = session.currentFollowPage(&q, &cursor); err == nil || calls != 2 {
		t.Fatal("expired fresh cursor looped", calls, err)
	}
}

func TestExpiredSourceCursorMCPAndHTTPAgree(t *testing.T) {
	f := newRunningTailFixture(t)
	server := sourceCursorAPI(t, f)
	q := apicontract.RunLogsArgs{ID: f.run.ID, NodeID: f.entry.NodeID, Container: f.entry.Container, SourceOffset: new(int64(0))}
	var first apicontract.LogResult
	if err := json.Unmarshal(heldStatusTool(t, server, "run_logs", q), &first); err != nil {
		t.Fatal(err)
	}
	f.reader.owner.sources.closeRun(f.run.ID)
	q.SourceUID, q.SourceOffset = first.Meta.SourceUID, new(first.Meta.SourceOffset)
	payload, refused := heldStatusToolReply(t, server, "run_logs", q)
	if !refused || !strings.Contains(string(payload), `"id":"log_source_expired"`) || !strings.Contains(string(payload), "same source_offset and source_generation") {
		t.Fatal(string(payload))
	}
	path := "/api/runs/" + q.ID + "/logs?node_id=" + url.QueryEscape(q.NodeID) + "&container=" + url.QueryEscape(q.Container) + "&source_offset=" + strconv.FormatInt(*q.SourceOffset, 10) + "&source_uid=" + url.QueryEscape(q.SourceUID)
	request := httptest.NewRequest("GET", path, nil)
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if reply.Code != http.StatusConflict || !strings.Contains(reply.Body.String(), `"id":"log_source_expired"`) || !strings.Contains(reply.Body.String(), "same source_offset and source_generation") {
		t.Fatal(reply.Code, reply.Body.String())
	}
}

func TestSourceCursorRejectsForeignSelection(t *testing.T) {
	for _, field := range []string{"run", "node", "pod", "container", "identity", "forged"} {
		t.Run(field, func(t *testing.T) {
			var sessions sourceSessions
			read := testSourceRead()
			read.args.ReaderIdentity = "reader"
			sessions.mu.Lock()
			first, err := sessions.lookup(read)
			sessions.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			read.args.SourceUID = first.uid
			switch field {
			case "run":
				read.run.ID = "other"
			case "node":
				read.entry.NodeID = "other"
			case "pod":
				read.entry.PodUID = "other"
			case "container":
				read.entry.Container = "other"
			case "identity":
				read.args.ReaderIdentity = "other"
			case "forged":
				read.args.SourceUID = "pod~forged"
			}
			sessions.mu.Lock()
			_, err = sessions.lookup(read)
			sessions.mu.Unlock()
			if publicerr.Classify(err).Code() != publicerr.Conflict {
				t.Fatal("foreign cursor was accepted", err)
			}
		})
	}
}

func TestLostCursorKeepsOldAttemptSeparate(t *testing.T) {
	f := newRunningTailFixture(t)
	old := f.entry
	waits := 0
	f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
		waits++
		if waits == 2 {
			f.run.Status = stepmodel.RunPassed
			f.status = stepmodel.StepPassed
			return nil
		}
		if waits > 2 {
			return context.DeadlineExceeded
		}
		f.reader.owner.sources.closeRun(f.run.ID)
		f.pods.text += "old attempt end\n"
		f.finish(ctx, t)
		f.run.Status = stepmodel.RunRunning
		f.status = stepmodel.StepRunning
		f.entry.NodeID, f.entry.PodUID, f.entry.PodName = "next-node", "next-pod", "next-pod"
		if err := f.reader.owner.c.logs.Track(ctx, f.run.ID, []runlog.ContainerLog{f.entry}); err != nil {
			t.Fatal(err)
		}
		reservation, err := f.reader.owner.c.logs.Reserve(ctx, f.run.ID, f.entry)
		if err != nil {
			t.Fatal(err)
		}
		if err = reservation.Capture(ctx, runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader("next attempt\n"))}); err != nil {
			t.Fatal(err)
		}
		step := f.step()
		step.Attempts = append([]stepmodel.StepAttempt{{NodeID: old.NodeID, PodName: old.PodName, Status: stepmodel.StepPassed}}, step.Attempts...)
		step.AttemptCount = len(step.Attempts)
		if err = f.reader.owner.c.store.SaveProgress(ctx, f.run.ID, stateport.Progress{Steps: []stepmodel.RunStep{step}}); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	code := f.app.run(t.Context(), []string{"log", f.run.ID, "build", "--tail", "--follow"})
	if code != 0 || waits != 2 {
		t.Fatal(code, waits, f.out.String(), f.diagnostic.String())
	}
	for _, line := range []string{"first live line\n", "old attempt end\n", "next attempt\n"} {
		f.assertLine(t, line)
	}
	if strings.Index(f.out.String(), "old attempt end\n") > strings.Index(f.out.String(), "next attempt\n") {
		t.Fatal("attempt output mixed", f.out.String())
	}
}

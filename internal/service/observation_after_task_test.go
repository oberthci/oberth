package service_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"github.com/oberthci/oberth/internal/stepmodel"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

const afterTaskRemedy = "Use the server's taskId (26 capital letters and digits), not the host's background ID."

func TestAfterTaskWrongFormRefusedBeforeStorage(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	orphan := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, TimeoutS: 1})
	f.offset.Store(int64(2 * time.Second))
	for _, id := range []string{"host-background-1", strings.Repeat("a", 26), strings.Repeat("A", 25), strings.Repeat("A", 27), strings.Repeat("A", 25) + "0", strings.Repeat("A", 25) + "8", strings.Repeat("A", 25) + "\n"} {
		t.Run(id, func(t *testing.T) {
			args := apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: id}
			raw, _ := json.Marshal(args)
			nextID := rand.Text()
			f.c.NewID = func() string { return nextID }
			f.restart(t)
			_, err := f.s.CreateTask(t.Context(), workerCaller(), "run_wait", raw)
			requireAfterTaskRemedy(t, err)
			if _, err := db.PredecessorObservation(t.Context(), caller().Identity, nextID); err == nil {
				t.Fatal("invalid continuation was stored")
			}
			old, err := db.Observation(t.Context(), caller().Identity, orphan.TaskID)
			if err != nil || old.Status != "working" || old.Revision != 1 {
				t.Fatal("invalid continuation changed the overdue task", old, err)
			}
		})
	}
}

func TestBlockingWaitRefusesEveryAfterTask(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	for _, id := range []string{rand.Text(), "host-background-1", strings.Repeat("a", 26)} {
		_, err := f.s.PrepareRunWait(t.Context(), workerCaller(), apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: id})
		requireCode(t, err, publicerr.InvalidInput)
		problem := publicerr.Classify(err)
		if problem.Reason() != "Invalid field: after_task." || problem.Remedy() != "Leave out after_task for a blocking wait." {
			t.Fatal("blocking wait suggested an unsupported task continuation", problem)
		}
	}
}

func requireAfterTaskRemedy(t *testing.T, err error) {
	t.Helper()
	requireCode(t, err, publicerr.InvalidInput)
	p := publicerr.Classify(err)
	if p.Remedy() != afterTaskRemedy || len(p.Reason()) > 80 || len(p.Remedy()) > 120 {
		t.Fatal("wrong task ID lost its bounded remedy", p)
	}
}

func TestAfterTaskWrongFormMCPTasksRefusal(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	who := workerCaller()
	who.CredentialID = "credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	wire := rvTaskWire("tools/call", map[string]any{"name": "run_wait", "arguments": apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: "host-background-1"}})
	body, _ := json.Marshal(wire)
	request := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
	request.Header = wire.Headers()
	request.Header.Set("Authorization", "Bearer valid")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	var reply struct {
		Result struct {
			IsError bool
			TaskID  string
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil || response.Code != 200 || !reply.Result.IsError || reply.Result.TaskID != "" || len(reply.Result.Content) != 1 {
		t.Fatal("malformed after_task was not refused", response.Body.String(), err)
	}
	var problem struct{ Remedy stepmodel.NextStep }
	if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), &problem); err != nil || problem.Remedy.Message != afterTaskRemedy {
		t.Fatal("MCP refusal lost the task ID remedy", response.Body.String(), err)
	}
}

func TestAfterTaskExpiredKeepsSnapshotNeeded(t *testing.T) {
	f, db, _, h := realNoticeFixture(t)
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	old := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	readObservation(t, f, old.TaskID)
	row, err := db.PredecessorObservation(t.Context(), caller().Identity, old.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	row.ID, row.Expires = rand.Text(), f.c.Now().Add(-time.Second)
	if err := db.InsertObservation(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: row.ID})
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, next.TaskID))
	if !out.SnapshotNeeded || out.HoldsDrained || len(out.HeldNotices) != 1 || !reflect.DeepEqual(out.HeldNotices[0], h) {
		t.Fatal("expired predecessor changed the released fallback", out)
	}
}

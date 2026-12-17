package service_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

// v0.30.65 persisted command strings in Saved notices, RunResult and EventSnapshot.
// Keep those released field shapes as refusal fixtures, never decode them as calls.
func TestTaskCommandStringStateNamesFreshWait(t *testing.T) {
	for _, field := range []string{"Saved", "RunResult", "EventSnapshot"} {
		t.Run(field, func(t *testing.T) {
			f, db, _, _ := realNoticeFixture(t)
			task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
			row, err := db.Observation(t.Context(), caller().Identity, task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			var state map[string]json.RawMessage
			if err := json.Unmarshal(row.State, &state); err != nil {
				t.Fatal(err)
			}
			state[field] = commandStringState(field)
			row.State, _ = json.Marshal(state)
			row.Status = "completed"
			row.Revision++
			if ok, err := db.SaveObservation(t.Context(), row, row.Revision-1); err != nil || !ok {
				t.Fatal(ok, err)
			}
			f.restart(t)
			_, err = f.s.ReadTask(t.Context(), workerCaller(), task.TaskID, false)
			requireFreshWaitRefusal(t, err)
			_, err = f.s.WaitTask(t.Context(), workerCaller(), task.TaskID)
			requireFreshWaitRefusal(t, err)
			raw, _ := json.Marshal(apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: task.TaskID})
			_, err = f.s.CreateTask(t.Context(), workerCaller(), "run_wait", raw)
			requireFreshWaitRefusal(t, err)
			// The next step actually works; no obsolete state is imported or rewritten.
			fresh := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
			if fresh.TaskID == task.TaskID {
				t.Fatal("fresh wait reused obsolete state")
			}
			unchanged, err := db.Observation(t.Context(), caller().Identity, task.TaskID)
			if err != nil || string(unchanged.State) != string(row.State) {
				t.Fatal("refusal rewrote state", err)
			}
		})
	}
}

func requireFreshWaitRefusal(t *testing.T, err error) {
	t.Helper()
	requireCode(t, err, publicerr.InvalidInput)
	p := publicerr.Classify(err)
	if p.Reason() != "Task state cannot be read." || p.Remedy() != "Start a new run_wait without after_task." {
		t.Fatal("obsolete state lost its next step", p)
	}
}

func commandStringState(field string) json.RawMessage {
	switch field {
	case "Saved":
		return json.RawMessage(`[{"first_command":"oberth log 12345678"}]`)
	case "RunResult":
		return json.RawMessage(`{"held_notices":[{"first_command":"oberth log 12345678"}]}`)
	default:
		return json.RawMessage(`{"events":[{"next_command":"oberth run list"}]}`)
	}
}

func TestUnreadableOverdueTaskAllowsFreshWait(t *testing.T) {
	f, db, _, _ := realNoticeFixture(t)
	task := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1})
	row, err := db.Observation(t.Context(), caller().Identity, task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(row.State, &state); err != nil {
		t.Fatal(err)
	}
	state["Saved"] = commandStringState("Saved")
	row.State, _ = json.Marshal(state)
	row.Revision++
	if ok, err := db.SaveObservation(t.Context(), row, row.Revision-1); err != nil || !ok {
		t.Fatal(ok, err)
	}
	f.offset.Store(int64(2 * time.Second))
	f.restart(t)
	_, err = f.s.ReadTask(t.Context(), workerCaller(), task.TaskID, false)
	requireFreshWaitRefusal(t, err)
	fresh := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	if fresh.TaskID == task.TaskID {
		t.Fatal("fresh wait reused obsolete state")
	}
	retired, err := db.Observation(t.Context(), caller().Identity, task.TaskID)
	if err != nil || retired.Status != "cancelled" || string(retired.State) != string(row.State) {
		t.Fatal("overdue cleanup decoded state or retained a quota orphan", retired.Status, err)
	}
}

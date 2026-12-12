package api_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestModelTrafficFixtureByteBudget(t *testing.T) {
	logTrafficSkillBytes(t)
	r, err := api.Builtin(setup(t, nil).bindings)
	if err != nil {
		t.Fatal(err)
	}
	desc, input, output := 0, 0, 0
	for _, tool := range listTools(t, r, admin()) {
		desc += len(tool.Description)
		b, _ := json.Marshal(tool.InputSchema)
		input += len(b)
		b, _ = json.Marshal(tool.OutputSchema)
		output += len(b)
	}
	t.Logf("BYTES tool_descriptions %d", desc)
	t.Logf("BYTES input_schemas %d", input)
	if input > 45045 {
		t.Error("tool input schema byte budget exceeded")
	}
	t.Logf("BYTES output_schemas %d", output)
	t.Logf("BYTES task_notice %d", len(mustTrafficJSON(t, apicontract.Task{TaskID: "11111111111111111111111111111111", Status: "working", StatusMessage: "Observing CI", CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), LastUpdatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), TTLMS: 90000000, PollIntervalMS: 1000})))
	var discoverReply struct{ Result struct{ Instructions string } }
	_ = json.Unmarshal(discover(setup(t, nil)).Body.Bytes(), &discoverReply)
	t.Logf("BYTES server_instructions %d", len(discoverReply.Result.Instructions))
	run := `{"id":"11111111111111111111111111111111","repo":"origin/team/widget","ref":"refs/heads/fix","object_sha":"1111111111111111111111111111111111111111","commit_sha":"1111111111111111111111111111111111111111","status":"passed","created_at":"2026-01-01T00:00:00Z","started_at":"2026-01-01T00:00:01Z","finished_at":"2026-01-01T00:00:10Z","step_count":3,"passed":3,"steps_planned_exact":true,"actor":"uplink:agent","trigger":"branch","steps":[{"plan_path":"0","name":"lint","status":"passed","started_at":"2026-01-01T00:00:01Z","finished_at":"2026-01-01T00:00:03Z","attempt_count":1},{"plan_path":"1","name":"test","status":"passed","started_at":"2026-01-01T00:00:03Z","finished_at":"2026-01-01T00:00:08Z","attempt_count":1},{"plan_path":"2","name":"build","status":"passed","started_at":"2026-01-01T00:00:08Z","finished_at":"2026-01-01T00:00:10Z","attempt_count":1}]}`
	issue := `{"id":1,"revision":1,"kind":"manual","title":"Fix CI","state":"open","work_status":"","view":"backlog","upstream":"origin","repo":"origin/team/widget","occurrences":0,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}`
	fixtures := map[string]string{"run_get": run, "run_wait": `{"run":` + run + `,"timed_out":false}`, "commit_status": run, "events_wait": `{"events":[{"id":1,"kind":"run.finished","repo":"origin/team/widget","run_id":"11111111111111111111111111111111","at":"2026-01-01T00:00:10Z"}],"next_after_id":1,"latest_id":1,"timed_out":false}`, "issue_list": `{"issues":[` + issue + `,` + issue + `,` + issue + `],"total":3,"agents":{"count":3,"by_vendor":{"chatgpt":1,"claude":1,"gemini":1}}}`}
	for _, d := range apicontract.Definitions(apicontract.Bindings{}) {
		raw, ok := fixtures[d.Name]
		if !ok {
			continue
		}
		v := reflect.New(d.ResultType).Interface()
		if err := json.Unmarshal([]byte(raw), v); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("BYTES result_%s %d SHAPE %s", d.Name, len(b), b)
		// Include the pre-existing agent count/vendor summary in the three-issue envelope.
		limits := map[string]int{"run_get": 1200, "run_wait": 1120, "commit_status": 1100, "events_wait": 300, "issue_list": 1200}
		if len(b) > limits[d.Name] {
			t.Errorf("%s: %d bytes exceeds %d", d.Name, len(b), limits[d.Name])
		}
	}
}

func TestWorkspaceAgentTrafficByteBudget(t *testing.T) {
	at := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	agents := model.AgentsOnline{Count: 3, ByVendor: map[string]int{"chatgpt": 1, "claude": 1, "gemini": 1}, Rows: []model.OnlineAgent{
		{Agent: "build-lane", Host: "build-host", Vendor: "chatgpt", Issues: []int64{2323, 2298}, LastSeen: at, RunID: "11111111111111111111111111111111", RunState: "held", Step: "verify"},
		{Agent: "test-lane", Host: "test-host", Vendor: "claude", Issues: []int64{2322, 2321, 2320, 2319}, LastSeen: at},
		{Agent: "review-lane", Host: "review-host", Vendor: "gemini", Issues: []int64{2318}, LastSeen: at},
	}}
	raw := mustTrafficJSON(t, agents)
	t.Logf("BYTES workspace_agents %d", len(raw))
	if len(raw) > 850 {
		t.Fatalf("workspace agent roster: %d bytes exceeds 850", len(raw))
	}
	agents.Rows = nil
	compact := mustTrafficJSON(t, agents)
	t.Logf("BYTES compact_agents %d", len(compact))
	if len(compact) > 90 || strings.Contains(string(compact), `"rows"`) {
		t.Fatalf("compact agents must omit roster bytes: %s", compact)
	}
}

func mustTrafficJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func logTrafficSkillBytes(t *testing.T) {
	t.Helper()
	for _, root := range []string{"../../agent/skills/oberth", "skills/oberth-ci"} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && filepath.Ext(path) == ".md" {
				b, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				t.Logf("BYTES %s %d", path, len(b))
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

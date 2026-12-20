package api_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCommitToolNamesAndUnifiedLogs(t *testing.T) {
	f := setup(t, nil)
	definitions := map[string]apicontract.Definition{}
	for _, d := range apicontract.Definitions(f.bindings) {
		definitions[d.Name] = d
	}
	for _, old := range []string{"status", "wait", "logs"} {
		if _, ok := definitions[old]; ok {
			t.Errorf("ambiguous tool still registered: %s", old)
		}
		if w := rpc(f, old, map[string]any{}); !strings.Contains(w.Body.String(), `"code":-32602`) {
			t.Errorf("removed tool accepted: %s: %s", old, w.Body.String())
		}
	}
	for _, tc := range []struct {
		name, command string
		input, output reflect.Type
		wait          bool
	}{
		{"commit_status", "commit status", reflect.TypeFor[apicontract.StatusArgs](), reflect.TypeFor[stepmodel.RunSummary](), false},
		{"commit_wait", "commit wait", reflect.TypeFor[apicontract.WaitArgs](), reflect.TypeFor[apicontract.WaitResult](), true},
		{"run_wait", "run wait", reflect.TypeFor[apicontract.RunWaitArgs](), reflect.TypeFor[apicontract.WaitResult](), true},
		{"run_logs", "log", reflect.TypeFor[apicontract.RunLogsArgs](), reflect.TypeFor[apicontract.LogResult](), false},
	} {
		d := definitions[tc.name]
		if !reflect.DeepEqual([]any{d.Command, d.InputType, d.ResultType, d.LongPoll, d.Mutation}, []any{tc.command, tc.input, tc.output, tc.wait, false}) {
			t.Errorf("tool contract changed: %s: %+v", tc.name, d)
		}
	}
	for _, args := range []map[string]any{{"id": "12345678"}, {"repo": "origin/team/widget", "sha": strings.Repeat("1", 40)}} {
		assertSuccess(t, rpc(f, "run_logs", args))
	}
}

func TestUnknownToolsUseOneRefusal(t *testing.T) {
	for _, old := range []string{"status", "wait", "logs", "missing_tool"} {
		t.Run(old, func(t *testing.T) {
			f := setup(t, nil)
			w := rpc(f, old, map[string]any{})
			var reply struct {
				Error struct {
					Code    int
					Message string
				}
				Result json.RawMessage
			}
			if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
			want := "Tool or route is unknown."
			if w.Code != 400 || reply.Error.Code != -32602 || reply.Error.Message != want || len(reply.Result) != 0 || len([]rune(reply.Error.Message)) > 80 {
				t.Fatalf("unknown name must use the ordinary refusal: %s", w.Body.String())
			}
		})
	}
}

func TestSkillFollowsNextActionAndRunConsent(t *testing.T) {
	f := setup(t, nil)
	entry := skillManifest(t, f)
	skill := strings.Join(strings.Fields(readSkillText(t, f, entry.URI)), " ")
	repair := strings.Join(strings.Fields(readSkillText(t, f, strings.TrimSuffix(entry.URI, "SKILL.md")+"references/fix-resume.md")), " ")
	requireGuidance(t, skill, "Follow the server's next line", "Held-step assistance is enabled for eligible branch runs by default", "oberth.assist=0", "An assisted push is consent for exec and resume in that run", "Ask again before commit, push or promote")
	for _, obsolete := range []string{"only when live held-step", "Terminal failures: terminal retry", "do not call status"} {
		if strings.Contains(skill, obsolete) {
			t.Errorf("contradictory guidance: %s", obsolete)
		}
	}
	requireGuidance(t, repair, "Reuse the assisted push consent for exec and resume in this run",
		"Git reads: status, diff, log, show, reflog HEAD, remote show, tag -l, `git branch --list`.", "Commit outside the hold.")
	if strings.Contains(repair, "With consent:") {
		t.Error("live repair still asks per operation")
	}
	requireGuidance(t, skill, "none: read run_logs", "only when the next line names run_resume")
	requireGuidance(t, skill, "Capture/resume stops held processes, exec too, restores the Git index and clears .git/index.lock",
		"other .git edits refuse resume")
	for _, name := range []string{"run_hold_exec", "run_resume"} {
		for _, d := range apicontract.Definitions(f.bindings) {
			if d.Name == name && !strings.Contains(d.Description, "Reuse assisted push consent for this run") {
				t.Errorf("%s lost run consent", name)
			}
		}
	}
}

func TestCommitWaitCreatesObservationTask(t *testing.T) {
	f := setup(t, nil)
	w := rpc(f, "commit_wait", map[string]any{"sha": strings.Repeat("1", 40), "repo": "origin/team/widget"})
	assertSuccess(t, w)
	var reply struct {
		Result struct {
			ResultType string `json:"resultType"`
			TaskID     string `json:"taskId"`
		}
	}
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Result.ResultType != "task" || reply.Result.TaskID == "" {
		t.Fatalf("commit wait lost observation Tasks: %s", w.Body.String())
	}
}

func TestCLIRepairReusesRunConsent(t *testing.T) {
	raw, err := os.ReadFile("../../agent/skills/oberth/references/cli.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(raw)), " ")
	requireGuidance(t, text, "An assisted push is consent for exec and resume in that run", "Ask again before commit, push or promote", "Reuse assisted push consent; review the current step, argv and timeout", "-o oberth.assist=0")
	if strings.Contains(text, "After consent, review the current step") {
		t.Error("CLI asks per exec")
	}
}

func requireGuidance(t *testing.T, text string, phrases ...string) {
	t.Helper()
	for _, phrase := range phrases {
		if !strings.Contains(text, phrase) {
			t.Errorf("missing guidance: %s", phrase)
		}
	}
}

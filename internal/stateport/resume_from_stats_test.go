package stateport

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func TestResumeFromStepStatsDeduplicateAndMerge(t *testing.T) {
	r := Run{Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}}
	r.Repo = "forge/team/repo"
	at := time.Unix(100, 0)
	audit := AssistStatsAudit{At: at, HoldAudit: HoldAudit{NodeID: "test", PodUID: "pod", FromStep: "gen", Cycle: &AssistCycleChange{Operation: "resume", NativeUID: "native", Generation: 1}}}
	later := audit
	later.At = at.Add(time.Second)
	later.FromStep = "build" // A duplicate must not change the first target.
	facts := AssistStatsRun{Run: r, Audits: []AssistStatsAudit{later, audit}}
	var acc AssistStatsAccumulator
	for range 2 {
		if n, err := acc.Add(t.Context(), []AssistStatsRun{facts}); err != nil || n != 1 {
			t.Fatal(n, err)
		}
	}
	counts, repos := acc.Result()
	want := map[string]int{"gen": 2}
	if counts.Resumes != 2 || !reflect.DeepEqual(counts.ResumesByFromStep, want) || len(repos) != 1 || !reflect.DeepEqual(repos[0].ResumesByFromStep, want) {
		t.Fatal(counts, repos)
	}
}

func TestResumeFromStepAuditOnlyAllowsResumeIntent(t *testing.T) {
	for _, op := range []string{"reserve", "resume", "exec", "checkpoint", "finish", "offer"} {
		q := HoldAction{RunID: "run", NodeID: "test", PodUID: "pod", Kind: "cycle", FromStep: "gen", Cycle: &AssistCycleChange{Operation: op, NativeUID: "native", Generation: 1}}

		switch op {
		case "exec":
			q.Argv = []string{"true"}
			q.TimeoutS = 1
		case "checkpoint":
			q.Cycle.Cause = "dispatch_unknown"
		case "finish":
			q.Cycle.Outcome = "unknown"
		case "offer":
			q.Kind = "offer"
		}
		without := q
		without.FromStep = ""
		if !without.Valid() {
			t.Fatal("control must be a valid action", op)
		}
		want := op == "reserve" || op == "resume"
		if q.Valid() != want {
			t.Fatal(op, q.Valid())
		}
		if want && q.Audit("").FromStep != "gen" {
			t.Fatal("target lost in audit")
		}
	}
}

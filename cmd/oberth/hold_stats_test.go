package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldStatsCLIContract(t *testing.T) {
	for _, output := range []string{"text", "json", "detail"} {
		t.Run(output, func(t *testing.T) { checkHoldStatsCLI(t, output) })
	}
}

func checkHoldStatsCLI(t *testing.T, output string) {
	t.Helper()
	b := fake.Bindings()
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	c := model.AssistStatsCounts{SupersededWhileHeld: 1, HoldsOpened: 3, HoldsNotOpened: 2, CancelledWhileHeld: 1, NotOpenedReasons: []model.AssistReasonCount{{Reason: "expired", Count: 1}, {Reason: "cancelled", Count: 1}}, ExecSessions: 12, RunCount: 4, MedianExecSessionsPerRun: new(1.0), MedianHoldsOfferedPerRun: new(.5), MedianResumesPerRun: new(.5), SkewNote: "one run exceeds 25% of activity", TopExecRuns: []model.AssistRunContribution{{ID: "exec-run", Repo: "origin/team/widget", Count: 10, SharePercent: 83.333}}, TopHoldRuns: []model.AssistRunContribution{{ID: "hold-run", Repo: "origin/team/widget", Count: 4, SharePercent: 80}}, HoldsOffered: 5, FailedStepsWithoutRecordedHold: 2, UnrecordedHoldReasons: []model.AssistReasonCount{{Reason: "armed hold not recorded", Count: 2}}, Resumes: 3, StepsContinued: 3, SuccessfulContinuations: 2, MedianRunMinutes: new(6.0)}
	value := apicontract.RunHoldStats{AssistStats: model.AssistStats{Since: at.Add(-24 * time.Hour), Until: at, Definitions: []model.AssistStatDefinition{{Metric: "Runs in window", Unit: "run", Meaning: "Runs started in [since, until), using creation time for runs that never started."}}, RowCap: 1000, Partial: true, PartialReason: "request rows: budget reached", CoveredSequence: 42, CoveredThrough: new(at.Add(-time.Hour)), Totals: c, Repositories: []model.AssistRepoStats{{Repo: "origin/team/widget", AssistStatsCounts: c}}}}
	b.RunHoldStats.Handler = &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: value}
	app, out, diagnostic := fixture(t, b)
	args := []string{"run", "hold", "stats", "--since", "7d", "--repo", "origin/team/widget", "--id", "abcdef12", "--until", "2026-11-16T12:00:00Z", "--exclude-planted"}
	if output == "json" {
		args = append(args, "-o", "json")
	}
	if output == "detail" {
		args = append(args, "--detail")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	h := b.RunHoldStats.Handler.(*fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats])
	inputs, _, calls := h.Observed()
	want := apicontract.RunHoldStatsArgs{View: "full", Since: "7d", Repo: "origin/team/widget", ID: "abcdef12", Until: "2026-11-16T12:00:00Z", ExcludePlanted: true}
	if calls != 1 || !reflect.DeepEqual(inputs, []apicontract.RunHoldStatsArgs{want}) {
		t.Fatal(inputs, calls)
	}
	assertHoldStatsOutput(t, output, out.String())
	if output == "detail" {
		if strings.Count(out.String(), "Runs started in [since, until), using creation time for runs that never started.") != 1 || strings.Contains(out.String(), "Window: run creation") {
			t.Fatal("duplicate or incorrect window definition", out.String())
		}
		for _, want := range []string{"Holds offered count recorded openings and cycles, including holds never opened.", "Per-run evidence cap: 1000 rows per kind."} {
			if !strings.Contains(out.String(), want) {
				t.Fatal("stats method or bound missing", want, out.String())
			}
		}
	}
}

func assertHoldStatsOutput(t *testing.T, output, text string) {
	t.Helper()
	if output == "json" {
		assertHoldStatsJSON(t, text)
		return
	}
	for _, want := range []string{"Superseded while held: 1", "Holds opened: 3 (claim, look, exec or resume)", "Holds not opened: 2", "Cancelled while held: 1", "Not opened, expired: 1", "Not opened, cancelled: 1", "Holds offered: 5", "Failed steps without a recorded hold (offer unknown): 2", "Median hold to resume: unknown", "covered through 2026-11-16T11:00:00Z", "Steps continued after a resume: 3", "Successful continuations: 2", "whether they later pass or fail", "Median run: 6m0s", "refusal reasons recorded since unknown", "partial: request rows: budget reached", "through sequence 42 inclusive"} {
		if !strings.Contains(text, want) {
			t.Fatal(want, text)
		}
	}
	if !strings.Contains(text, "armed hold not recorded: 2") {
		t.Fatal("unrecorded breakdown missing", text)
	}
	if !strings.Contains(text, "Repository: origin/team/widget |") {
		t.Fatal("detail disclosure", text)
	}
	if strings.Contains(text, "Action repeats within 60 s per hold, actor and reason count once; reported blocks count once per hold.") != (output == "detail") {
		t.Fatal("refusal folding detail", text)
	}
}

func assertHoldStatsJSON(t *testing.T, text string) {
	t.Helper()
	var got apicontract.RunHoldStats
	if err := json.Unmarshal([]byte(text), &got); err != nil || got.Totals.HoldsOffered != 5 || got.Totals.StepsContinued != 3 || got.Totals.SuccessfulContinuations != 2 || got.Totals.FailedStepsWithoutRecordedHold != 2 || got.CoveredThrough == nil || len(got.Totals.UnrecordedHoldReasons) != 1 || got.Totals.UnrecordedHoldReasons[0] != (model.AssistReasonCount{Reason: "armed hold not recorded", Count: 2}) {
		t.Fatal(text, err)
	}
	if len(got.Repositories) != 1 || len(got.Definitions) != 1 {
		t.Fatal("JSON lost the repository rows or the metric definitions", text)
	}
	if !reflect.DeepEqual([]int{got.Totals.SupersededWhileHeld, got.Totals.HoldsOpened, got.Totals.HoldsNotOpened, got.Totals.CancelledWhileHeld}, []int{1, 3, 2, 1}) {
		t.Fatal("lost pickup outcomes", got.Totals)
	}
	assertHoldStatsMetadata(t, got)
}

func TestHoldStatsReasonBreakdowns(t *testing.T) {
	for _, mode := range []string{"summary", "detail"} {
		t.Run(mode, func(t *testing.T) { checkHoldStatsBreakdowns(t, mode == "detail") })
	}
}

func checkHoldStatsBreakdowns(t *testing.T, detail bool) {
	t.Helper()
	b := fake.Bindings()
	c := model.AssistStatsCounts{HoldsNotOffered: 2, NotOfferedReasons: []model.AssistReasonCount{{Reason: "not armed", Count: 2}}, RefusalCount: 3, Refusals: []model.AssistReasonCount{{Reason: "not held", Count: 3}}, ReleaseReasons: []model.AssistReasonCount{{Reason: "other: source change", Count: 1}}}
	b.RunHoldStats.Handler = &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: apicontract.RunHoldStats{AssistStats: model.AssistStats{Totals: c, Repositories: []model.AssistRepoStats{{Repo: "origin/team/widget", AssistStatsCounts: c}}}}}
	app, out, diagnostic := fixture(t, b)
	args := []string{"run", "hold", "stats"}
	if detail {
		args = append(args, "--detail")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	want := 2
	for _, row := range []string{
		"Holds not offered: 2\n  not armed: 2\n",
		"Action refusals (recorded): 3\nRefusal not held: 3\n",
		"Release other: source change: 1\n",
	} {
		if got := strings.Count(out.String(), row); got != want {
			t.Fatal("breakdown must follow its summary", row, out.String())
		}
	}
	for _, reason := range []string{"not armed", "not held", "other: source change"} {
		if got := strings.Count(out.String(), reason); got != want {
			t.Fatal("breakdown disclosure", reason, out.String())
		}
	}
	if !strings.Contains(out.String(), "Action refusals (recorded): 3\n") {
		t.Fatal("refusal summary missing", out.String())
	}
}

func assertHoldStatsMetadata(t *testing.T, got apicontract.RunHoldStats) {
	t.Helper()
	if got.Totals.RunCount != 4 || got.Totals.MedianExecSessionsPerRun == nil || *got.Totals.MedianExecSessionsPerRun != 1 || got.Totals.SkewNote == "" || len(got.Totals.TopExecRuns) != 1 || got.Totals.TopExecRuns[0].ID != "exec-run" || len(got.Totals.TopHoldRuns) != 1 || got.CoveredSequence != 42 || got.PartialReason != "request rows: budget reached" {
		t.Fatal("method or coverage metadata missing", got)
	}
}

func TestHoldStatsHumanDurationsKeepJSONPrecision(t *testing.T) {
	for _, output := range []string{"text", "detail", "json"} {
		t.Run(output, func(t *testing.T) { checkHoldStatsHumanDurations(t, output) })
	}
}

func checkHoldStatsHumanDurations(t *testing.T, output string) {
	t.Helper()
	b := fake.Bindings()
	counts := model.AssistStatsCounts{MedianRunMinutes: new(2.1386021323833333), HoldToResumeSeconds: new(7.1622517844999996), MedianExecSessionsPerRun: new(1.5)}
	at := time.Date(2026, 12, 12, 18, 26, 51, 996361193, time.UTC)
	value := apicontract.RunHoldStats{AssistStats: model.AssistStats{RefusalsSince: &at, Totals: counts, Repositories: []model.AssistRepoStats{{Repo: "origin/team/api", AssistStatsCounts: counts}}}}
	b.RunHoldStats.Handler = &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: value}
	app, out, diagnostic := fixture(t, b)
	args := []string{"run", "hold", "stats"}
	if output == "json" {
		args = append(args, "-o", "json")
	}
	if output == "detail" {
		args = append(args, "--detail")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	if output == "json" {
		var got apicontract.RunHoldStats
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || !reflect.DeepEqual(got.AssistStats, value.AssistStats) {
			t.Fatal(err, out.String())
		}
		return
	}
	checkHoldStatsHumanFooter(t, out.String(), output == "detail")
	for _, want := range []string{"Median hold to resume: 7s", "Median run: 2m8s", "Exec sessions: 0; 1.5 median/run"} {
		if strings.Count(out.String(), want) != 2 {
			t.Fatal(want, out.String())
		}
	}
}

func checkHoldStatsHumanFooter(t *testing.T, text string, detail bool) {
	t.Helper()
	if !strings.Contains(text, "Live claims: unknown\n") {
		t.Fatal("absent claims must read as unknown", text)
	}
	if !strings.Contains(text, "refusal reasons recorded since 2026-12-12T18:26:51Z\n") {
		t.Fatal("human refusal time must use RFC3339", text)
	}
	if detail && (!strings.Contains(text, "Median run duration uses completed unassisted runs") || strings.Contains(text, "Median run minutes")) {
		t.Fatal("human duration note must name the displayed duration", text)
	}
}

func TestHoldRecordStatsTextSplitsAttemptsAndClocks(t *testing.T) {
	text := holdStatsRows(model.AssistStatsCounts{HoldsOpened: 17, HoldsWithExecPatchOrResume: 14, HoldsOnlyOpened: 3, ExpiredHolds: 6, ExpiredHoldReasons: []model.AssistReasonCount{{Reason: "native deadline", Count: 5}, {Reason: "notice window", Count: 1}}}, false)
	for _, want := range []string{"Holds opened: 17 (claim, look, exec or resume)", "Holds with an exec, patch or resume: 14", "Holds only opened: 3", "Expired, native deadline: 5", "Expired, notice window: 1"} {
		if !strings.Contains(text, want) {
			t.Fatal(text)
		}
	}
}

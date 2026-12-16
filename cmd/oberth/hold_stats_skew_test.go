package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestHoldStatsCLISkewSummaryAndDetail(t *testing.T) {
	c := model.AssistStatsCounts{RunCount: 4, ExecSessions: 12, HoldsOffered: 10, Resumes: 4, MedianExecSessionsPerRun: new(1.0), MedianHoldsOfferedPerRun: new(.5), MedianResumesPerRun: new(.5), SkewNote: "one run exceeds 25% of activity", TopExecRuns: []model.AssistRunContribution{{ID: "exec-run", Repo: "origin/team/a", Count: 10, SharePercent: 83.333}}, TopHoldRuns: []model.AssistRunContribution{{ID: "hold-run", Repo: "origin/team/b", Count: 9, SharePercent: 90}}}
	stats := model.AssistStats{Totals: c, Repositories: []model.AssistRepoStats{{Repo: "origin/team/a", AssistStatsCounts: c}, {Repo: "origin/team/b", AssistStatsCounts: c}}}
	raw, err := json.Marshal(stats)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err = json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	for _, detail := range []bool{false, true} {
		var out bytes.Buffer
		if err = renderHoldStats(&out, value, detail); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Totals across 2 repositories: one run exceeds 25% of activity\n", "Exec sessions: 12; 1 median/run", "Holds offered: 10; 0.5 median/run", "Resumes: 4; 0.5 median/run", "Repository: origin/team/a |", "Repository: origin/team/b |", "Top exec runs (up to 5):", "exec-run | origin/team/a | 10 (83.3%)", "Top hold runs (up to 5):", "hold-run | origin/team/b | 9 (90.0%)"} {
			if !strings.Contains(out.String(), want) {
				t.Fatal("missing summary", want, out.String())
			}
		}
		for _, line := range strings.Split(out.String(), "\n") {
			if strings.ContainsAny(line, "\r\t") {
				t.Fatal("row contains control characters", line)
			}
		}
	}
}

func TestHoldStatsCLIRowsStayOneLine(t *testing.T) {
	c := model.AssistStatsCounts{TopExecRuns: []model.AssistRunContribution{{ID: "run\nsecond", Repo: "origin/team/a\nsecond", Count: 1, SharePercent: 100}}}
	raw, err := json.Marshal(model.AssistStats{Totals: c, Repositories: []model.AssistRepoStats{{Repo: "origin/team/a\nsecond", AssistStatsCounts: c}}})
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err = json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = renderHoldStats(&out, value, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Repository: origin/team/a second |", "run second | origin/team/a second | 1 (100.0%)"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal("row split across lines", out.String())
		}
	}
}

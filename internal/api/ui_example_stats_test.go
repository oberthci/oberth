package api_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func exampleProductionStats() model.AssistStats {
	stats := skewWireStats()
	stats.Since, stats.Until = testNow().Add(-24*time.Hour), testNow()
	stats.Totals.UnrecordedHoldReasons = []model.AssistReasonCount{{Reason: "before hold: failed before starting", Count: 1}, {Reason: "before hold: Pod refused by the cluster", Count: 1}}
	stats.Totals.FailedStepsWithoutRecordedHold = 2
	stats.Totals.MedianRunMinutes = new(2.1386021323833333)
	stats.Totals.HoldToResumeSeconds = new(7.1622517844999996)
	for i := range stats.Repositories {
		stats.Repositories[i].AssistStatsCounts = stats.Totals
	}
	return stats
}

func TestUIExampleStatsIncludeProductionReasonsAndDurations(t *testing.T) {
	f := uiExample(t)
	response := request(f, "GET", "/api/runs/hold-stats?since=24h", nil)
	assertSuccess(t, response)
	for _, want := range []string{"before hold: failed before starting", "before hold: Pod refused by the cluster", "2.1386021323833333", "7.1622517844999996"} {
		if !strings.Contains(response.Body.String(), want) {
			t.Fatal("production stats fixture missing", want, response.Body.String())
		}
	}
}

func TestUIExampleRuleLogStates(t *testing.T) {
	f := uiExample(t)
	for _, id := range []string{"22222222", "23420001"} {
		response := request(f, "GET", "/api/runs/"+id+"?view=dashboard", nil)
		assertSuccess(t, response)
		var run struct {
			Held  bool `json:"held"`
			Steps []struct {
				Logs []struct {
					Container string `json:"container"`
				} `json:"logs"`
				Attempts []struct {
					Pod string `json:"pod_name"`
				} `json:"attempts"`
			} `json:"steps"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &run); err != nil {
			t.Fatal(err)
		}
		multiple, longPod := false, false
		for _, step := range run.Steps {
			containers := map[string]bool{}
			for _, log := range step.Logs {
				containers[log.Container] = true
			}
			multiple = multiple || len(containers) >= 2
			for _, attempt := range step.Attempts {
				longPod = longPod || len(attempt.Pod) >= 48
			}
		}
		if !multiple || !longPod || id == "23420001" && !run.Held {
			t.Fatal("production log state missing", id, response.Body.String())
		}
	}
}

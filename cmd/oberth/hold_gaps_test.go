package main

import (
	"bytes"
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"strings"
	"testing"
	"time"
)

func TestHoldGapsStatsMeasuredCoverage(t *testing.T) {
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	agents := []model.AssistAgentCount{{Agent: "repair-a", Actor: "worker", Opened: 1, Resumed: 1, Passed: 1}, {Agent: "worker", Actor: "worker", Opened: 1}}
	stats := model.AssistStats{Since: at.Add(-time.Hour), Until: at, ParticipantsSince: &at, ParticipantsPartial: true, Totals: model.AssistStatsCounts{HoldsOffered: 3, HoldsOpened: 2, HoldsWithExecPatchOrResume: 1, HoldsResumed: 1, HoldsPassed: 1, MinutesNotRepeated: new(30.0), MinutesNotRepeatedSamples: 1, Agents: agents}, Repositories: []model.AssistRepoStats{{Repo: "origin/team/widget"}}}
	var out bytes.Buffer
	raw, err := json.Marshal(stats)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err = json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	if err := renderHoldStats(&out, value, true); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Totals across 1 repositories", "Holds offered: 3", "Holds opened: 2 (claim, look, exec or resume)", "Holds with an exec, patch or resume: 1", "Holds resumed: 1 (1 passed, 0 failed)", "  Agent repair-a of worker: holds acted on 1, resumed 1, passed 1, repair tried 0, patch or resume sent 0\n  Agent worker: holds acted on 1, resumed 0, passed 0, repair tried 0, patch or resume sent 0", "Agent rows credit recorded claims, looks, execs and resumes by label.", "Minutes not repeated: 30.0 (upper bound; each resumed run needs a clean run; 1 measured runs; 0 unknown)", "participants recorded since 2030-01-01T00:00:00Z; participant figures partial"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(want, out.String())
		}
	}
}

func TestHoldGapsSnapshotDoesNotAnnounceWait(t *testing.T) {
	var d apicontract.Definition
	for _, candidate := range apicontract.Definitions(apicontract.Bindings{}) {
		if candidate.Name == "events_wait" {
			d = candidate
			break
		}
	}
	if text := waitingFor(d, []byte(`{"snapshot":true}`)); text != "" {
		t.Fatal(text)
	}
	if text := waitingFor(d, []byte(`{}`)); !strings.HasPrefix(text, "Waiting up to ") {
		t.Fatal(text)
	}
}

package service_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldListShowsOnlyLiveProducerChoices(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.RerunFrom = map[string]bool{"setup": true, "build.gen": true, "other": false}
	for _, scene := range []string{"live", "blocked", "unknown", "unbound"} {
		current := h
		switch scene {
		case "blocked":
			current.Actionable = false
		case "unknown":
			current.AvailabilityUnknown = true
		case "unbound":
			current.PodUID = ""
		}
		f.holds.setLive(runID, []model.LiveHold{current})
		call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
		page, err := execute(t.Context(), call, err)
		if err != nil || len(page.Holds) != 1 {
			t.Fatal(scene, page, err)
		}
		data, err := json.Marshal(page.Holds[0])
		if err != nil {
			t.Fatal(err)
		}
		var row struct {
			Choices []string `json:"from_steps"`
		}
		if err = json.Unmarshal(data, &row); err != nil {
			t.Fatal(err)
		}
		var want []string
		if scene == "live" {
			want = []string{"build.gen", "setup"}
		}
		if !slices.Equal(row.Choices, want) {
			t.Fatal(scene, "incorrect upstream choices", string(data))
		}
	}
}

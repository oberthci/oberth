package api_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldStatsMCPKeepsAuthoredAdviceNames(t *testing.T) {
	for _, name := range []string{"next", "remedy", "first_command", "next_command", "build"} {
		t.Run(name, func(t *testing.T) {
			counts := model.AssistStatsCounts{Resumes: 1, ResumesByFromStep: map[string]int{name: 1}}
			value := apicontract.RunHoldStats{AssistStats: model.AssistStats{
				Totals: counts, Repositories: []model.AssistRepoStats{{Repo: "origin/team/widget", AssistStatsCounts: counts}},
			}}
			f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
				b.RunHoldStats.Handler = &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: value}
			})
			w := nextFormRPC(f, "run_hold_stats", map[string]any{})
			var wire struct {
				Result struct {
					IsError           bool
					Content           []struct{ Text string }
					StructuredContent json.RawMessage
				}
			}
			if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil || wire.Result.IsError || len(wire.Result.Content) != 1 {
				t.Fatal("authored step name broke stats", w.Body.String(), err)
			}
			want, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(wire.Result.StructuredContent, want) || wire.Result.Content[0].Text != string(want) {
				t.Fatal("authored step counts changed", w.Body.String())
			}
		})
	}
}

package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldStatsCLIKeepsAuthoredAdviceNames(t *testing.T) {
	for _, name := range []string{"next", "remedy", "first_command", "next_command", "build"} {
		for _, output := range []string{"json", "text", "detail"} {
			t.Run(name+"/"+output, func(t *testing.T) { checkHoldStatsAdviceName(t, name, output) })
		}
	}
}

func checkHoldStatsAdviceName(t *testing.T, name, output string) {
	t.Helper()
	counts := model.AssistStatsCounts{Resumes: 1, ResumesByFromStep: map[string]int{name: 1}}
	value := apicontract.RunHoldStats{AssistStats: model.AssistStats{
		Totals: counts, Repositories: []model.AssistRepoStats{{Repo: "origin/team/widget", AssistStatsCounts: counts}},
	}}
	b := fake.Bindings()
	b.RunHoldStats.Handler = &fake.Handler[apicontract.RunHoldStatsArgs, apicontract.RunHoldStats]{Value: value}
	app, out, diagnostic := fixture(t, b)
	args := []string{"run", "hold", "stats"}
	if output == "json" {
		args = append(args, "--json")
	}
	if output == "detail" {
		args = append(args, "--detail")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal("authored step name broke stats", code, diagnostic.String())
	}
	if output == "json" {
		var got apicontract.RunHoldStats
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || !reflect.DeepEqual(got, value) {
			t.Fatal("authored step counts changed", out.String(), err)
		}
		return
	}
	want := 0
	if output == "detail" {
		want = 2
	}
	if strings.Count(out.String(), "Resume from "+name+": 1\n") != want {
		t.Fatal("authored step counts missing from totals or repository", out.String())
	}
}

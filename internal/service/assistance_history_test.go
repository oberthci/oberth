package service_test

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestAssistanceExclusionHistoricalRunGet(t *testing.T) {
	f := setup(t)
	oracle := openHistoricalAssistance(t, f)
	wants := map[string]model.AssistanceExclusion{
		"historical-cycle":          {Reason: "held", Step: "build"},
		"historical-held":           {Reason: "held", Step: "build"},
		"historical-expired":        {Reason: "hold expired", Step: "build"},
		"historical-replaced":       {Reason: "pod replaced", Step: "build"},
		"historical-unknown":        {Reason: "hold state unknown", Step: "(unknown)"},
		"historical-root":           {Reason: "held", Step: ""},
		"historical-resumed":        {Reason: "resumed", Step: "build"},
		"historical-resume-missing": {Reason: "resumed", Step: "(unknown)"},
		"historical-unused":         {},
	}
	for name, want := range wants {
		r, ok := oracle[name]
		if !ok {
			t.Fatal("fixture missing history", name)
		}
		t.Run(name, func(t *testing.T) { checkHistoricalAssistance(t, f, r, want) })
	}
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: "origin/team/repo", Limit: 100})
	if err != nil || len(page.Runs) < len(wants) {
		t.Fatal("historical list failed", err)
	}
	for _, r := range page.Runs {
		if r.AssistanceExclusion.Reason != "" {
			t.Fatal("historical list gained detail labels", r)
		}
	}
}

func openHistoricalAssistance(t *testing.T, f *fixture) map[string]stateport.Run {
	t.Helper()
	file, err := os.Open("../store/testdata/migrations/schema12.sqlite.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	z, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	body, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "history.sqlite")
	if err = os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), path, store.DefaultOptions(f.c.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	metadata, err := os.ReadFile("../store/testdata/migrations/schema12.json")
	if err != nil {
		t.Fatal(err)
	}
	var oracle struct{ Historical map[string]stateport.Run }
	if err = json.Unmarshal(metadata, &oracle); err != nil {
		t.Fatal(err)
	}
	useNoticeStore(t, f, db)
	return oracle.Historical
}

func checkHistoricalAssistance(t *testing.T, f *fixture, r stateport.Run, want model.AssistanceExclusion) {
	t.Helper()
	call, err := f.s.Bindings().RunGet.Handler.Prepare(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunGetArgs{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "running" && r.Status != "queued" {
		want = visibleTerminalExclusion(want)
	}
	got, err := call(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fresh apicontract.RunRecord
	if err = json.Unmarshal(raw, &fresh); err != nil || fresh.AssistanceExclusion != want {
		t.Fatal("historical run_get lost durable explanation", fresh.AssistanceExclusion, want, err)
	}
}

package service_test

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/store"
)

func TestAssistanceExclusionHistoricalRunGet(t *testing.T) {
	t.Parallel()
	f := setup(t)
	openHistoricalAssistance(t, f)
	// The fixture numbers its runs in this order.
	wants := []struct {
		name string
		want model.AssistanceExclusion
	}{
		{"historical-cycle", model.AssistanceExclusion{Reason: "held", Step: "build"}},
		{"historical-held", model.AssistanceExclusion{Reason: "held", Step: "build"}},
		{"historical-expired", model.AssistanceExclusion{Reason: "hold expired", Step: "build"}},
		{"historical-replaced", model.AssistanceExclusion{Reason: "pod replaced", Step: "build"}},
		{"historical-unknown", model.AssistanceExclusion{Reason: "hold state unknown", Step: "(unknown)"}},
		{"historical-root", model.AssistanceExclusion{Reason: "held", Step: ""}},
		{"historical-resumed", model.AssistanceExclusion{Reason: "resumed", Step: "build"}},
		{"historical-resume-missing", model.AssistanceExclusion{Reason: "resumed", Step: "(unknown)"}},
		{"historical-unused", model.AssistanceExclusion{}},
	}
	for i, tc := range wants {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checkHistoricalAssistance(t, f, fmt.Sprintf("%032x", i+1), tc.want)
		})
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

// openHistoricalAssistance reads schema 12 history that v0.30.58 migrated to schema 23.
func openHistoricalAssistance(t *testing.T, f *fixture) {
	t.Helper()
	file, err := os.Open("testdata/historical-assistance.sqlite.gz")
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
	useNoticeStore(t, f, db)
}

func checkHistoricalAssistance(t *testing.T, f *fixture, id string, want model.AssistanceExclusion) {
	t.Helper()
	call, err := f.s.Bindings().RunGet.Handler.Prepare(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunGetArgs{ID: id})
	if err != nil {
		t.Fatal(err)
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

package contracttest

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func checkRunFinished(t *testing.T, f RunFixture) {
	for _, custom := range []bool{false, true} {
		id, summary := "finished", "run passed"
		if custom {
			id, summary = "finished-custom", "recorded result"
		}
		r := acceptOneRun(t, f, RunCase{ID: id})
		a := stateport.Action{Actor: r.Origin.Actor}
		if custom {
			a.Events = []stateport.EventWrite{{Dedupe: id, Event: model.AgentEvent{
				Kind: string(model.EventRunFinished), Repo: r.Repo, Ref: r.Ref, RunID: r.ID,
				ObjectSHA: r.ObjectSHA, CommitSHA: r.CommitSHA, At: r.CreatedAt, Summary: summary,
			}}}
		}
		update := stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}
		mustRun(t, f.Port.Finish(t.Context(), a, update))
		if err := f.Port.Finish(t.Context(), a, update); err == nil {
			t.Fatal("terminal update accepted twice")
		}
		got, err := f.Port.Run(t.Context(), r.ID)
		mustRun(t, err)
		assertRunFinishedEvent(t, f, got, summary)
	}
}

func assertRunFinishedEvent(t *testing.T, f RunFixture, run stateport.Run, summary string) {
	t.Helper()
	page, err := f.Port.Events(t.Context(), stateport.EventFilter{
		Repositories: []string{run.Repo}, RunIDs: []string{run.ID}, Kinds: []model.EventKind{model.EventRunFinished},
		InitialHistory: true, Limit: 10,
	})
	mustRun(t, err)
	if len(page.Events) != 1 {
		t.Fatalf("run %s finished events = %v, want one", run.ID, page.Events)
	}
	e := page.Events[0]
	if run.FinishedAt == nil || !e.At.Equal(*run.FinishedAt) || e.RunID != run.ID || e.Repo != run.Repo || e.Ref != run.Ref ||
		e.ObjectSHA != run.ObjectSHA || e.CommitSHA == nil || run.CommitSHA == nil || *e.CommitSHA != *run.CommitSHA || e.Summary != summary {
		t.Fatalf("run.finished = %+v, want run %s, finish %v and summary %q", e, run.ID, run.FinishedAt, summary)
	}
}

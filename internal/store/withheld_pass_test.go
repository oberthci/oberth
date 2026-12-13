package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPreviouslyFinishedWithheldPassReadsAdmittedReason(t *testing.T) {
	for _, reason := range []string{admissioncontract.CredentialWithheldReason, admissioncontract.CredentialUnverifiedReason, ""} {
		for _, tc := range []struct {
			status stepmodel.RunStatus
			saved  string
		}{{stepmodel.RunPassed, ""}, {stepmodel.RunPassed, "run passed"}, {stepmodel.RunPassed, "saved result"}, {stepmodel.RunFailed, "native failure"}} {
			t.Run(reason+"/"+tc.saved+"/"+string(tc.status), func(t *testing.T) {
				checkPersistedPassReads(t, reason, tc.saved, tc.status)
			})
		}
	}
}

func checkPersistedPassReads(t *testing.T, reason, saved string, status stepmodel.RunStatus) {
	t.Helper()
	s := testStore(t)
	r, _ := accepted(t, s, "withheld-pass")
	// Seed the persisted result directly, without the service finish path.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status=?,
summary=json_set(summary,'$.status',?,'$.display_reason',?),
admission=json_set(admission,'$.plan.entries[0].credential_reason',?) WHERE id=?`, status, status, saved, reason, r.ID)
	requireOK(t, err)
	want := saved
	if status == stepmodel.RunPassed && reason != "" {
		want = reason
	}
	for name, read := range map[string]func() (stateport.Run, error){
		"full":   func() (stateport.Run, error) { return s.Run(t.Context(), r.ID) },
		"lookup": func() (stateport.Run, error) { return s.LookupRun(t.Context(), nil, r.ID) },
		"ref":    func() (stateport.Run, error) { return s.RunByRef(t.Context(), nil, r.Ref) },
		"commit": func() (stateport.Run, error) { return s.RunByCommit(t.Context(), nil, *r.CommitSHA) },
	} {
		got, err := read()
		requireOK(t, err)
		if got.DisplayReason != want {
			t.Fatal(name, "lost admitted qualification", got.RunSummary, want)
		}
	}
	for _, filter := range []stateport.RunFilter{{Limit: 1}, {Limit: 1, Latest: true}, {Limit: 1, LatestRepository: true}} {
		got, err := s.Runs(t.Context(), filter)
		requireOK(t, err)
		if len(got) != 1 || got[0].DisplayReason != want {
			t.Fatal("summary lost qualification", got, want)
		}
	}
	state, err := s.RunState(t.Context(), r.ID)
	requireOK(t, err)
	if state.DisplayReason != want {
		t.Fatal("wait state lost qualification", state, want)
	}
	marks, err := s.RecentRuns(t.Context(), map[string]stateport.RunHistory{r.Repo: {Ref: r.Ref, Through: r.Sequence}})
	requireOK(t, err)
	if len(marks[r.Repo]) != 1 || marks[r.Repo][0].DisplayReason != want {
		t.Fatal("strip lost qualification", marks, want)
	}
	var recorded string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT json_extract(summary,'$.display_reason') FROM runs WHERE id=?`, r.ID).Scan(&recorded))
	if recorded != saved {
		t.Fatal("read rewrote the saved summary", recorded, saved)
	}
}

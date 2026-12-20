package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

// TestRecentRunsWalksTheHistoryIndex pins the cost of the repository strip:
// the named repositories are looked up by name, each one's newest runs come
// from a bounded walk of run_history, and each run row by its key, so no plan
// step scans the run history.
func TestRecentRunsWalksTheHistoryIndex(t *testing.T) {
	s := testStore(t)
	plan := boundQueryPlan(t, s, recentRunsQuery, []any{encode([]string{"origin/team/repo", "origin/team/other"}), stateport.RecentRunLimit})
	for _, step := range strings.Split(plan, "\n") {
		if strings.HasPrefix(step, "SCAN runs") || strings.HasPrefix(step, "SCAN recent") {
			t.Fatal("the strip scans run history:\n" + plan)
		}
	}
	if strings.Contains(plan, "USE TEMP B-TREE FOR ORDER BY") {
		t.Fatal("the strip sorts the selected history:\n" + plan)
	}
	for _, wanted := range []string{"SEARCH repositories USING COVERING INDEX", "SEARCH recent USING COVERING INDEX run_history",
		"SEARCH runs USING INTEGER PRIMARY KEY", "SCAN jsonb_each VIRTUAL TABLE INDEX"} {
		if !strings.Contains(plan, wanted) {
			t.Fatalf("the strip plan lacks %q:\n%s", wanted, plan)
		}
	}
}

func TestRecentRunsReadsHistoricalCredentialReasons(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "saved-pass")
	for _, storage := range []string{"?", "CAST(? AS BLOB)", "jsonb(?)"} {
		for _, tc := range []struct{ name, entries, want string }{
			{"literal", `{"credential_reason":"first"},{"credential_reason":"last"}`, "first"},
			{"escaped underscore", `{"credential\u005freason":"first"}`, "first"},
			{"escaped name", `{"\u0063\u0072\u0065\u0064\u0065\u006e\u0074\u0069\u0061\u006c\u005f\u0072\u0065\u0061\u0073\u006f\u006e":"first"}`, "first"},
			{"hex escape", `{"\x63redential_reason":"first"}`, "first"},
			{"line continuation", "{\"cre\\\ndential_reason\":\"first\"}", "first"},
			{"escaped unquoted", `{\u0063redential_reason:"first"}`, "first"},
			{"single quoted", `{'credential_reason':'first'}`, "first"},
			{"unquoted", `{credential_reason:'first'}`, "first"},
			{"only a value", `{"name":"credential_reason"}`, "saved reason"},
		} {
			t.Run(storage+"/"+tc.name, func(t *testing.T) {
				body := `{"plan":{"entries":[{},` + tc.entries + `]}}`
				_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed',admission=`+storage+`,
summary=json_set(summary,'$.display_reason','saved reason') WHERE id=?`, body, r.ID)
				requireOK(t, err)
				got, err := s.RecentRuns(t.Context(), []string{r.Repo}, 1)
				requireOK(t, err)
				if len(got[r.Repo]) != 1 || got[r.Repo][0].DisplayReason != tc.want {
					t.Fatalf("want %q, got %+v", tc.want, got)
				}
			})
		}
	}
}

// A damaged admission that names no reason costs the strip nothing. One that
// may name a reason is refused: its pass must not look ordinary.
func TestRecentRunsRefusesDamagedAdmissionThatMayNameReason(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "broken-pass")
	for body, refused := range map[string]bool{"": false, "{": false, `{"plan":{"entries":[{"credential_reason":"first"`: true, `{"\u0063`: true} {
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed',admission=?,
summary=json_set(summary,'$.display_reason','saved reason') WHERE id=?`, body, r.ID)
		requireOK(t, err)
		got, err := s.RecentRuns(t.Context(), []string{r.Repo}, 1)
		if refused != (err != nil) || !refused && got[r.Repo][0].DisplayReason != "saved reason" {
			t.Fatalf("%q: %+v, %v", body, got, err)
		}
	}
}

func TestRecentRunsSkipsReasonReadAndUsesOneQuery(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "ordinary-pass")
	probe := probeQueries(t, s)
	for _, storage := range []string{"?", "CAST(? AS BLOB)"} {
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed',admission=`+storage+`,
summary=json_set(summary,'$.display_reason','saved reason') WHERE id=?`, `{"plan":{"entries":[{"name":"build"}]}}`, r.ID)
		requireOK(t, err)
		got, err := s.RecentRuns(t.Context(), []string{r.Repo}, 1)
		requireOK(t, err)
		if len(got[r.Repo]) != 1 || got[r.Repo][0].DisplayReason != "saved reason" || len(probe.take()) != 1 {
			t.Fatal("recent runs lost the saved reason or changed the statement count", got)
		}
		// If the reason reader runs after the precheck, it receives invalid
		// JSON and the statement fails. The precheck sees the real admission.
		query := strings.Replace(recentRunsQuery, "jsonb_each(runs.admission,", "jsonb_each('{',", 1)
		rows, err := s.readers.QueryContext(t.Context(), query, encode([]string{r.Repo}), 1)
		requireOK(t, err)
		if !rows.Next() {
			t.Fatalf("%s: ordinary admission reached the reason reader: %v", storage, rows.Err())
		}
		requireOK(t, rows.Close())
		probe.take()
	}
}

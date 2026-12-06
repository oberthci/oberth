package store

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestSchema13BackfillUndecodableRuns(t *testing.T) {
	for _, tc := range []struct {
		column, body, flag string
	}{
		{"admission", `{"plan":{"entries":"unreadable"}}`, "assisted"},
		{"admission", `{`, "assisted"},
		{"summary", `{"created_at":"unreadable"}`, "hold_excluded"},
		{"origin", `{"assisted":true,"actor":123,"extra_history":"retained"}`, "assisted"},
		{"findings", `{}`, "resumed_from"},
	} {
		t.Run(tc.column+"/"+tc.body, func(t *testing.T) {
			path, _ := migrationFixturePath(t, 12)
			s, err := open(t.Context(), path, testOptions(), frozenSchema12())
			requireOK(t, err)
			bad := seedSchema12Run(t, s, "unreadable")
			later := seedSchema12Run(t, s, "later")
			flag := "true"
			if tc.flag == "resumed_from" {
				flag = `"missing-predecessor"`
			}
			_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET origin=json_set(origin,?,json(?),'$.extra_history','retained') WHERE id IN (?,?)`, "$."+tc.flag, flag, bad.ID, later.ID)
			requireOK(t, err)
			_, err = s.writer.ExecContext(t.Context(), fmt.Sprintf(`UPDATE runs SET %s=? WHERE id=?`, tc.column), tc.body, bad.ID)
			requireOK(t, err)
			head := independentHead(t, s.readers)
			before := backfillRunBytes(t, s, bad.ID)
			_, err = s.Run(t.Context(), bad.ID)
			requireCode(t, err, publicerr.SchemaRefused)
			requireOK(t, s.Close())

			s, err = Open(t.Context(), path, testOptions())
			requireOK(t, err)
			defer s.Close()
			if independentHead(t, s.readers) != head {
				t.Fatal("backfill changed audit")
			}
			if after := backfillRunBytes(t, s, bad.ID); after != before {
				t.Fatal("backfill rewrote undecodable history", before, after)
			}
			var exclusion string
			requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT json_extract(origin,'$.assistance_exclusion') FROM runs WHERE id=?`, bad.ID).Scan(&exclusion))
			var got model.AssistanceExclusion
			requireOK(t, json.Unmarshal([]byte(exclusion), &got))
			if got != (model.AssistanceExclusion{Reason: "hold state unknown", Step: "(unknown)"}) {
				t.Fatal("undecodable run lost conservative exclusion", got)
			}
			_, err = s.Run(t.Context(), bad.ID)
			requireCode(t, err, publicerr.SchemaRefused)
			r, err := s.Run(t.Context(), later.ID)
			requireOK(t, err)
			if !r.Origin.HasAssistance() || r.Origin.AssistanceExclusion.Reason == "" {
				t.Fatal("backfill stopped at undecodable run", r.Origin)
			}
		})
	}
}

// Compare all retained fields, excluding only the intended JSON addition.
func backfillRunBytes(t *testing.T, s *Store, id string) string {
	t.Helper()
	var columns string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT group_concat(CASE name WHEN 'origin' THEN 'json_remove(origin,''$.assistance_exclusion'')' WHEN 'admission' THEN 'hex(admission)' ELSE name END,',') FROM pragma_table_info('runs') WHERE name<>'admission'`).Scan(&columns))
	var body string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT json_array(`+columns+`) FROM runs WHERE id=?`, id).Scan(&body))
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	var admission []byte
	requireOK(t, tx.QueryRowContext(t.Context(), `SELECT admission FROM runs WHERE id=?`, id).Scan(&admission))
	admission, err = resolveMigrationPayloadJSON(t.Context(), tx, admission, "admission")
	requireOK(t, err)
	return body + string(admission)
}

func TestSchema13BackfillReadFailureRollsBack(t *testing.T) {
	path, _ := migrationFixturePath(t, 12)
	s, err := open(t.Context(), path, testOptions(), frozenSchema12())
	requireOK(t, err)
	r := seedSchema12Run(t, s, "unreadable-count")
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET origin=json_set(origin,'$.assisted',json('true')),step_count='unreadable' WHERE id=?`, r.ID)
	requireOK(t, err)
	requireOK(t, s.Close())
	if s, err := Open(t.Context(), path, testOptions()); err == nil {
		requireOK(t, s.Close())
		t.Fatal("backfill ignored SQL scan failure")
	}
	s, err = open(t.Context(), path, testOptions(), frozenSchema12())
	requireOK(t, err)
	defer s.Close()
	requireOK(t, checkLayout(t.Context(), s.readers, baseline12))
	var number int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT schema_number FROM protocol`).Scan(&number))
	if number != 12 {
		t.Fatal("read failure advanced schema", number)
	}
	for _, old := range historicalExclusionFixture(t) {
		got, err := migrationRunForTest(t.Context(), s, old.ID)
		requireOK(t, err)
		if encode(got) != encode(old) {
			t.Fatal("read failure leaked a historical exclusion", old.ID)
		}
	}
}

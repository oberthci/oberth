package store

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunAdviceMetadataUsesAdmittedFailureNameAndDefaultRef(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "advice-metadata")
	bindings := []sourcecontract.Binding{{Descriptor: sourcecontract.Descriptor{Kind: sourcecontract.Main}, Export: sourcecontract.Export{DefaultBranch: sourcecontract.Ref{Name: "refs/heads/main"}}}}
	tx, err := s.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	body, err := storePayloadJSON(t.Context(), tx, []byte(encode(map[string]any{"source_bindings": bindings})), "admission")
	requireOK(t, err)
	requireOK(t, tx.Commit())
	var stored struct {
		Bindings json.RawMessage `json:"source_bindings"`
	}
	requireOK(t, json.Unmarshal(body, &stored))
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.failure',json(?)),admission=json_set(admission,'$.workflow',42,'$.source_bindings',json(?)) WHERE id=?`, encode(stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "build", Name: "native name"}), string(stored.Bindings), r.ID)
	requireOK(t, err)
	lookup, err := s.LookupRun(t.Context(), nil, r.ID)
	requireOK(t, err)
	// Exercise ordinary and latest page queries, including the cursor page.
	views := []stateport.Run{lookup}
	for _, filter := range []stateport.RunFilter{{Limit: 10}, {Limit: 10, Latest: true}, {Limit: 10, LatestRepository: true}, {Limit: 10, Cursor: r.ID}} {
		rows, err := s.Runs(t.Context(), filter)
		requireOK(t, err)
		if filter.Cursor == "" && len(rows) != 1 {
			t.Fatal(rows)
		}
		views = append(views, rows...)
	}
	for _, v := range views {
		if v.Admission.Workflow != nil || len(v.Admission.Plan.Entries) != 1 || v.Admission.Plan.Entries[0].Name != "build" || v.DefaultBranch() != "refs/heads/main" {
			t.Fatalf("lost scoped advice metadata: %+v", v.Admission)
		}
		raw, _ := json.Marshal(v.Admission)
		if strings.Contains(string(raw), "native name") {
			t.Fatal(string(raw))
		}
	}
}

func TestRunAdviceDefaultRefExportEncodings(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "export-encoding")
	for _, tc := range []struct{ name, value, want string }{
		{"text", `'{"default_branch":{"ref":"refs/heads/saved","ref":"refs/heads/later"}}'`, "refs/heads/saved"},
		{"text blob", `CAST('{"default_branch":{"ref":"refs/heads/saved"}}' AS BLOB)`, "refs/heads/saved"},
		{"JSONB", `jsonb('{"default_branch":{"ref":"refs/heads/saved"}}')`, "refs/heads/saved"},
		{"JSON5", `'{default_branch:{ref:"refs/heads/saved"}}'`, "refs/heads/saved"},
		{"numeric", `'{"default_branch":{"ref":42}}'`, "42"},
		{"object", `'{"default_branch":{"ref":{"saved":42}}}'`, `{"saved":42}`},
		{"absent", `'{"default_branch":{}}'`, ""},
		{"oversize", `json_object('default_branch',json_object('ref',printf('%01000d',1)))`, strings.Repeat("0", 999) + "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.writer.ExecContext(t.Context(), `INSERT INTO payloads VALUES(?,`+tc.value+`)`, tc.name)
			requireOK(t, err)
			_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,
 '$.source_bindings',json_array(json_object('descriptor',json_object('kind','main'),'export',json_object('$payload',?)))) WHERE id=?`, tc.name, r.ID)
			requireOK(t, err)
			lookup, err := s.LookupRun(t.Context(), nil, r.ID)
			requireOK(t, err)
			if lookup.DefaultBranch() != tc.want {
				t.Fatal("lookup default ref", lookup.DefaultBranch())
			}
			for _, filter := range []stateport.RunFilter{{Limit: 10}, {Limit: 10, LatestRepository: true}, {Limit: 10, LatestRepository: true, CurrentRefs: true, Ref: r.Ref}} {
				rows, err := s.Runs(t.Context(), filter)
				requireOK(t, err)
				if len(rows) != 1 || rows[0].DefaultBranch() != lookup.DefaultBranch() {
					t.Fatal("history default ref", rows)
				}
			}
		})
	}
}

func TestRunAdviceUnreadableAdmissionKeepsHistory(t *testing.T) {
	for _, admission := range []string{
		`{`,
		`{"plan":{"entries":"unreadable"}}`,
		`{"source_bindings":"unreadable"}`,
		`{"plan":{"entries":{"plan_path":"build","name":"wrong shape"}},"source_bindings":{}}`,
	} {
		t.Run(admission, func(t *testing.T) {
			checkUnreadableAdviceHistory(t, admission)
		})
	}
}

func checkUnreadableAdviceHistory(t *testing.T, admission string) {
	t.Helper()
	s := testStore(t)
	older, _ := accepted(t, s, "readable-history")
	broken, _ := accepted(t, s, "unreadable-history")
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=? WHERE id=?`, admission, broken.ID)
	requireOK(t, err)
	for _, filter := range []stateport.RunFilter{
		{Limit: 10}, {Limit: 10, Latest: true}, {Limit: 10, LatestRepository: true},
		{Limit: 10, Cursor: broken.ID},
	} {
		rows, err := s.Runs(t.Context(), filter)
		requireOK(t, err)
		want := []string{broken.ID, older.ID}
		if filter.Latest || filter.LatestRepository {
			want = want[:1]
		}
		if filter.Cursor != "" {
			want = []string{older.ID}
		}
		requireUnreadableAdvicePage(t, rows, want)
	}
	lookup, err := s.LookupRun(t.Context(), nil, broken.ID)
	requireOK(t, err)
	if lookup.ID != broken.ID || len(lookup.Admission.Plan.Entries) != 0 || lookup.DefaultBranch() != "" {
		t.Fatal(lookup)
	}
}

func requireUnreadableAdvicePage(t *testing.T, rows []stateport.Run, want []string) {
	t.Helper()
	if len(rows) != len(want) {
		t.Fatalf("rows=%+v want=%v", rows, want)
	}
	for i, row := range rows {
		if row.ID != want[i] {
			t.Fatalf("page order: got %s want %s", row.ID, want[i])
		}
		if row.ID == "unreadable-history" && (len(row.Admission.Plan.Entries) != 0 || row.DefaultBranch() != "") {
			t.Fatalf("unreadable admission produced advice facts: %+v", row)
		}
	}
}

func TestRunViewValidatesAdmissionOnce(t *testing.T) {
	s := testStore(t)
	// The second validation belongs to the separate source export payload.
	if n := countJSONValidationOps(t, s, runViewQuery, "run"); n != 2 {
		t.Fatalf("run view uses %d JSON validations, want one for admission and one for the source export", n)
	}
}

func TestAuthorCommitRefusalSurvivesAdviceProjection(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "author-advice")
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.failure',json(?)),admission=json_set(admission,'$.plan.entries[0].hold_refusal','author: needs a commit') WHERE id=?`, encode(stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "build"}), r.ID)
	requireOK(t, err)
	got, err := s.LookupRun(t.Context(), nil, r.ID)
	requireOK(t, err)
	if len(got.Admission.Plan.Entries) != 1 || got.Admission.Plan.Entries[0].HoldRefusal != "author: needs a commit" {
		t.Fatalf("history lost author refusal: %+v", got.Admission.Plan)
	}
}

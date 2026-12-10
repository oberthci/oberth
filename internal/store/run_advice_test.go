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

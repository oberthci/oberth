package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

// Like production: 41 consumers share an approximately 11.6 KiB ref export,
// plus a Workflow snapshot of approximately 128 KiB.
func denseAdmission(t *testing.T, view admissioncontract.PreparedView, id string) *admissioncontract.PreparedAdmission {
	t.Helper()
	view.RunID = id
	view.Workflow.Annotations = map[string]string{"fixture": strings.Repeat("w", 128<<10)}
	binding := view.SourceBindings[0]
	binding.Export.Tags = nil
	for i := 0; i < 80; i++ {
		binding.Export.Tags = append(binding.Export.Tags, sourcecontract.Ref{Name: fmt.Sprintf("refs/tags/release-%03d", i), ObjectSHA: view.ObjectSHA, CommitSHA: view.CommitSHA})
	}
	view.SourceBindings = nil
	for i := 0; i < 41; i++ {
		binding.Template = fmt.Sprintf("step-%02d", i)
		view.SourceBindings = append(view.SourceBindings, binding)
	}
	sealed, err := admissioncontract.Seal(view)
	requireOK(t, err)
	return sealed
}

func bindingAction(view admissioncontract.PreparedView) model.AuditAction {
	return model.AuditAction{Actor: "operator", Action: "ci.argo.submit.binding", ResourceType: "run", ResourceID: view.RunID,
		Details: encode(map[string]any{"reason": "admitted", "commit_sha": view.CommitSHA, "sources": view.SourceBindings})}
}

func TestPayloadWritesShareCopiesAndStaySmall(t *testing.T) {
	s := testStore(t)
	_, fixture, err := readMigrationFixture("testdata/migrations", 22)
	requireOK(t, err)
	_, input := accepted(t, s, "seed")
	for _, id := range []string{"first", "second"} {
		input.Prepared = denseAdmission(t, fixture.Run.Admission, id)
		input.Request.ReceiveID = "receive-" + id
		input.Actions = []model.AuditAction{bindingAction(input.Prepared.View())}
		_, err := acceptForTest(t.Context(), s, input)
		requireOK(t, err)
		// Replay resolves the receipt before comparing the original caller identity.
		_, err = acceptForTest(t.Context(), s, input)
		requireOK(t, err)
		got, err := s.Run(t.Context(), id)
		requireOK(t, err)
		if encode(got.Admission) != encode(input.Prepared.View()) {
			t.Fatal("writer changed public admission")
		}
	}
	view := input.Prepared.View()
	schedule := view.Clone()
	schedule.RunID, schedule.Trigger, schedule.ScheduleEntry = "", model.TriggerSchedule, "nightly"
	prepared := sealView(t, schedule)
	requireOK(t, s.RetainSchedule(t.Context(), prepared))
	repo, err := s.Repository(t.Context(), schedule.Repository, nil)
	requireOK(t, err)

	export, err := json.Marshal(view.SourceBindings[0].Export)
	requireOK(t, err)
	workflow, err := sourcecontract.CanonicalJSON(view.Workflow)
	requireOK(t, err)
	for _, body := range [][]byte{export, workflow} {
		var copies int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM payloads WHERE digest=?`, hashBytes(body)).Scan(&copies))
		if copies != 1 {
			t.Fatalf("identical runs stored %d copies", copies)
		}
	}

	var total int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM payloads`).Scan(&total))
	if total != 3 {
		t.Fatalf("want one seed Workflow, one shared Workflow and one shared export; got %d payloads", total)
	}
	assertPayloadColumnsSmall(t, s)
	gotSchedule, err := s.ScheduleAdmission(t.Context(), repo.ID, schedule.ScheduleEntry, prepared.View().Digest)
	requireOK(t, err)
	if encode(gotSchedule) != encode(prepared.View()) {
		t.Fatal("writer changed public schedule admission")
	}
	// Removing a schedule does not own its shared blobs; run and audit readers
	// must still resolve them, and retention keeps the same payload catalog.
	requireOK(t, s.ForgetSchedule(t.Context(), repo.ID, schedule.ScheduleEntry))
	assertRetainedPayloads(t, s, view, total)
	actions, _, err := s.Audit(t.Context(), 0, 100)
	requireOK(t, err)
	for _, a := range actions {
		if a.Action == "ci.argo.submit.binding" && a.ResourceID == "second" && a.Details != input.Actions[0].Details {
			t.Fatal("writer changed audit details")
		}
	}
}

func assertRetainedPayloads(t *testing.T, s *Store, view admissioncontract.PreparedView, total int) {
	t.Helper()
	retainedRun, err := s.Run(t.Context(), view.RunID)
	requireOK(t, err)
	if encode(retainedRun.Admission) != encode(view) {
		t.Fatal("schedule removal damaged a shared run payload")
	}
	var retained int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM payloads`).Scan(&retained))
	if retained != total {
		t.Fatal("schedule removal deleted retained payloads", retained, total)
	}
}

func TestPayloadResolverRejectsMissingOrChangedContent(t *testing.T) {
	s := testStore(t)
	_, fixture, err := readMigrationFixture("testdata/migrations", 22)
	requireOK(t, err)
	_, input := accepted(t, s, "seed")
	input.Prepared = denseAdmission(t, fixture.Run.Admission, "resolve")
	input.Request.ReceiveID = "receive-resolve"
	_, err = acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	body, err := json.Marshal(input.Prepared.View().SourceBindings[0].Export)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `DROP TRIGGER payload_immutable; UPDATE payloads SET value='{}' WHERE digest=?`, hashBytes(body))
	requireOK(t, err)
	if _, err = s.Run(t.Context(), "resolve"); err == nil {
		t.Fatal("corrupt content resolved")
	}
	tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = resolvePayloadJSON(t.Context(), tx, []byte(`{"workflow":{"$payload":"missing"}}`), "admission")
	if err == nil {
		t.Fatal("missing content resolved")
	}
}

func assertPayloadColumnsSmall(t *testing.T, s *Store) {
	t.Helper()
	// Check every hot column independently; any inline-write regression fails even
	// if the other writers still deduplicate correctly.
	for _, query := range []string{
		`SELECT max(length(admission)) FROM runs`,
		`SELECT max(length(binding)) FROM receives`,
		`SELECT max(length(details)) FROM audit`,
		`SELECT max(length(value)) FROM schedule_admissions`,
	} {
		var size int
		requireOK(t, s.readers.QueryRowContext(t.Context(), query).Scan(&size))
		if size > 64<<10 {
			t.Fatalf("inline payload returned: %s = %d bytes (limit 65536)", query, size)
		}
	}
}

package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestSecretPresenceAdmissionCallers(t *testing.T) {
	for _, caller := range []string{"push", "check", "schedule", "scheduled-child"} {
		for _, state := range []string{"absent", "unknown", "no-reader"} {
			t.Run(caller+"/"+state, func(t *testing.T) { checkSecretAdmissionCaller(t, caller, state) })
		}
	}
}

func checkSecretAdmissionCaller(t *testing.T, caller, state string) {
	t.Helper()
	f := newFixture(t)
	w := workflow()
	w.Spec.Templates[0].Metadata.Annotations = map[string]string{argoworkflow.SecretPathsAnnotation: "ci/token"}
	w.Spec.Templates[0].Container.Command = []string{"oberth", "secretstore", "exec", "--", "true"}
	f.setDocument(w)
	load := f.authority.LoadFunc
	f.authority.LoadFunc = func(ctx context.Context, scope app.Scope) (admissioncontract.PrepareRequest, argoworkflow.Policy, error) {
		q, p, err := load(ctx, scope)
		q.Grants = []admissioncontract.GrantEvidence{{Repository: scope.Repository, File: scope.File, Step: "build", Path: "ci/token", Kind: "secret", State: admissioncontract.StateVerified, Revision: "1"}}
		if state != "no-reader" {
			p.SecretPresent = func(context.Context, admissioncontract.GrantEvidence) (bool, error) {
				return false, map[string]error{"unknown": errors.New("fixture store unavailable")}[state]
			}
		}
		return q, p, err
	}
	s := f.new(t)
	r := request()
	var prepared *admissioncontract.PreparedAdmission
	var err error
	switch caller {
	case "push":
		prepared, err = s.Admit(t.Context(), r, f.source)
	case "check":
		prepared, err = s.Check(t.Context(), r)
	case "schedule":
		r.ScheduleEntry = "nightly"
		prepared, err = s.PrepareSchedule(t.Context(), r)
	case "scheduled-child":
		prepared, err = s.PrepareScheduledChild(t.Context(), admissioncontract.PreparedView{Repository: r.Repository, RunID: r.RunID, Ref: r.Ref.Name, ObjectSHA: r.Ref.ObjectSHA, CommitSHA: r.Ref.CommitSHA, SelectedFile: ".oberth/build.yaml", Trigger: model.TriggerSchedule, ScheduleEntry: "nightly"}, r.RepositoryID)
	}
	if caller == "check" {
		checkSecretInspection(t, state, prepared, err)
		return
	}
	admitted := secretCallerAdmitted(caller, state)
	if (err == nil) != admitted || (prepared != nil) != admitted {
		t.Fatal("caller confused unknown and missing presence", err)
	}
	if err != nil && strings.Contains(err.Error(), "secret put") != (state == "absent") {
		t.Fatal("caller prescribed a write without known absence", err)
	}
}

func secretCallerAdmitted(caller, state string) bool {
	return state == "unknown" || caller == "schedule" || caller == "scheduled-child"
}

func checkSecretInspection(t *testing.T, state string, prepared *admissioncontract.PreparedAdmission, err error) {
	t.Helper()
	if err != nil || prepared == nil {
		t.Fatal("inspection failed instead of retaining findings", err)
	}
	findings := prepared.View().Findings
	if (len(findings) == 0) != (state == "unknown") {
		t.Fatal("inspection confused unknown and missing presence", findings)
	}
}

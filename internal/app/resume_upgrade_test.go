package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
)

// A fresh submitter models the new server reading a previously admitted run.
// Tightening image policy exercises real admission, not a synthetic refusal.
func TestUpgradeOlderAdmissionResumesOrNamesCurrentRule(t *testing.T) {
	for _, action := range []string{"resume", "held commit"} {
		for _, tighten := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/tighten=%t", action, tighten), func(t *testing.T) {
				checkOlderAdmission(t, action, tighten)
			})
		}
	}
	for _, row := range []struct {
		name         string
		old, current []*core.Node
	}{
		{"placement upgrade", nil, workspaceNodes("node-a")},
		{"fitting nodes changed", workspaceNodes("node-a", "node-b"), workspaceNodes("node-b", "node-c")},
		{"placement rollback", workspaceNodes("node-a"), nil},
		{"same fitting nodes", workspaceNodes("node-a"), workspaceNodes("node-a")},
	} {
		for _, action := range []string{"resume", "push resume", "held commit"} {
			t.Run(row.name+"/"+action, func(t *testing.T) {
				checkPlacementResume(t, action, row.old, row.current)
			})
		}
	}
}

func checkOlderAdmission(t *testing.T, action string, tighten bool) {
	t.Helper()
	f, previous, native, old := appResumeFixture(t)
	if err := previous.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	base := f.authority.LoadFunc
	f.d.Authority = fake.Authority{LoadFunc: func(ctx context.Context, scope app.Scope) (admissioncontract.PrepareRequest, argoworkflow.Policy, error) {
		q, p, err := base(ctx, scope)
		if tighten {
			p.ImagePrefixes = []string{"new.example/"}
		}
		return q, p, err
	}}
	current, err := app.New(f.d)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = current.Close(context.Background()) }()
	q := service.ResumeRequest{Run: old, Actor: request().Actor, ID: "resume", Commit: strings.Repeat("f", 40)}
	if action == "resume" {
		_, err = current.ResumeRun(t.Context(), q)
	} else {
		_, err = current.PrepareHeldCommit(t.Context(), q)
	}
	if !tighten {
		if err != nil || native.applied != (action == "resume") {
			t.Fatal("compatible older admission refused", err)
		}
		return
	}
	checkUpgradeRuleRefusal(t, f, err, native.applied)
}

func checkUpgradeRuleRefusal(t *testing.T, f *fixture, err error, applied bool) {
	t.Helper()
	if err == nil || applied {
		t.Fatal("tightened admission dispatched native work", err)
	}
	body, marshalErr := json.Marshal(publicerr.Classify(err))
	if marshalErr != nil || !strings.Contains(string(body), "image is outside the allowed registries") {
		t.Fatalf("refusal lost current image rule: %s (%v)", body, marshalErr)
	}
	if _, err := f.runs.Run(t.Context(), "r2"); err == nil {
		t.Fatal("refusal inserted successor")
	}
}

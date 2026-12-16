package app_test

import (
	"context"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"testing"
)

func TestScheduleRefusesAccountDeletedAfterEnsure(t *testing.T) {
	f := newFixture(t)
	accounts := map[string]string{}
	ensured := 0
	authority, err := app.NewAuthority(app.AuthorityConfig{SecretPresent: storedSecretFixture, Namespace: "runs", ServerNamespace: "oberth", ArgoNamespace: "argo", Grants: f.runs.Grants,
		Templates: func(context.Context, string) (*wf.WorkflowTemplate, error) { return nil, nil },
		EnsureAccount: func(_ context.Context, name string) error {
			ensured++
			accounts[name] = "new-uid"
			delete(accounts, name) // deletion between creation and verification
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	f.authority.LoadFunc = authority.Load
	executor := newTestExecutor(t, argojob.Config{Accounts: argofake.Accounts{Names: accounts}, SecretStore: scheduleStore(t)})
	f.native.HookFunc = executor.Hooks
	s := f.new(t)
	r := request()
	r.ScheduleEntry = "nightly"
	prepared, err := s.PrepareSchedule(t.Context(), r)
	if ensured != 1 {
		t.Fatalf("ensure calls %d", ensured)
	}
	if err == nil {
		v := prepared.View()
		t.Fatalf("executable schedule accepted absent account: state=%s uid=%q findings=%v", v.Identity.State, v.Identity.Pipeline.UID, v.Findings)
	}
}

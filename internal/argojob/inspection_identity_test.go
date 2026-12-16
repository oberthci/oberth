package argojob_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestInspectionReportsMissingAccountsWithoutProvisioning(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		missing []string
		want    admissioncontract.EvidenceState
	}{
		{"none", nil, admissioncontract.StateVerified},
		{"pipeline", []string{"pipeline"}, admissioncontract.StateCreatedByRun},
		{"resource", []string{"resource"}, admissioncontract.StateLiveRequired},
		{"both", []string{"pipeline", "resource"}, admissioncontract.StateLiveRequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			names := map[string]string{"pipeline": "pipeline-uid", "resource": "resource-uid"}
			for _, missing := range tc.missing {
				delete(names, missing)
			}
			e := newTestExecutor(t, argojob.Config{Accounts: fake.Accounts{Names: names}})
			hooks := e.Hooks(nativebinding.Preparation{})
			q := admissioncontract.IdentityRequest{Mode: admissioncontract.ModeInspect, Namespace: "runs", PipelineAccount: "pipeline", ResourceAccount: "resource"}
			evidence, err := hooks.VerifyIdentities(t.Context(), q)
			if err != nil || evidence.State != tc.want || evidence.Resource == nil {
				t.Fatal("missing account was not deferred", evidence, err)
			}
			if evidence.Pipeline.UID != names["pipeline"] || evidence.Resource.UID != names["resource"] {
				t.Fatal("inspection invented account evidence", evidence)
			}
			q.Mode = admissioncontract.ModeSubmit
			if _, err := hooks.VerifyIdentities(t.Context(), q); (err == nil) != (len(tc.missing) == 0) {
				t.Fatal("submission did not verify the created accounts", err)
			}
		})
	}
}

// Only an absent account is left to the run. One that exists without a usable
// identity, or cannot be read, refuses in inspection as it does in submission.
func TestInspectionRefusesUnusablePipelineAccount(t *testing.T) {
	t.Parallel()
	denied := apierrors.NewForbidden(schema.GroupResource{Resource: "serviceaccounts"}, "pipeline", errors.New("fixture"))
	for name, accounts := range map[string]argojob.Accounts{
		"no identity":     fake.Accounts{Names: map[string]string{"pipeline": ""}},
		"another account": answeringAccounts{account: &core.ServiceAccount{ObjectMeta: meta.ObjectMeta{Name: "forged", UID: "forged-uid"}}},
		"unreadable":      answeringAccounts{err: denied},
	} {
		t.Run(name, func(t *testing.T) {
			hooks := newTestExecutor(t, argojob.Config{Accounts: accounts}).Hooks(nativebinding.Preparation{})
			for _, mode := range []admissioncontract.Mode{admissioncontract.ModeInspect, admissioncontract.ModeSubmit} {
				q := admissioncontract.IdentityRequest{Mode: mode, Namespace: "runs", PipelineAccount: "pipeline"}
				if evidence, err := hooks.VerifyIdentities(t.Context(), q); err == nil {
					t.Fatal("accepted an unusable account", mode, evidence)
				}
			}
		})
	}
}

type answeringAccounts struct {
	argojob.Accounts
	account *core.ServiceAccount
	err     error
}

func (a answeringAccounts) Get(context.Context, string, meta.GetOptions) (*core.ServiceAccount, error) {
	return a.account, a.err
}

package argojob_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Exercise the native diagnostic boundary before the scoped service reader.
func TestReviewHoldListKeepsPrivateNativeCauseFromScopedReader(t *testing.T) {
	f := liveResume(t)
	cause := apierrors.NewForbidden(schema.GroupResource{Resource: "pods/exec"}, "held", errors.New("private-policy-diagnostic-SENTINEL"))
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error { return cause }
	e := newTestExecutor(t, f.config)
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.ID = "abcdef01000000000000000000000001"
	r.Admission.RunID = r.ID
	owner.SeedRun(r)
	owner.SeedRepository(stateport.Repository{ID: r.RepositoryID, Canonical: r.Repo, Upstream: strings.Split(r.Repo, "/")[0], Name: "widget"})
	svc := conditionalService(t, compositionStore(t), owner, func(c *service.Config) {
		c.Catalog, c.HoldStore = owner, owner
		c.Logs = ports.LogsFuncs{UsageFunc: func(context.Context, stateport.Run) (logcontract.Usage, error) { return logcontract.Usage{}, nil }}
		c.Authority = ports.AuthorityFuncs{
			CurrentFunc:   func(_ context.Context, a actor.Actor) (actor.Actor, error) { return a, nil },
			KeyPolicyFunc: func(context.Context, actor.Actor) (service.KeyPolicy, error) { return service.KeyPolicy{}, nil },
		}
		c.Holds = ports.HoldExecFuncs{ListFunc: func(ctx context.Context, _ stateport.Run) ([]model.LiveHold, error) {
			rows, err := e.Holds(ctx, f.request.Binding)
			for i := range rows {
				rows[i].RunID = r.ID
			}
			return rows, err
		}}
	})
	reader := actor.Actor{Identity: "reader", Fingerprint: "reader-key", AuthMethod: "key", Scope: []string{strings.Split(r.Repo, "/")[0]}}
	if reader.Admin {
		t.Fatal("fixture must be a non-administrator")
	}
	call, err := svc.PrepareRunHoldList(t.Context(), apicontract.Caller{Actor: reader}, apicontract.RunHoldListArgs{ID: r.ID})
	compositionOK(t, err)
	page, err := call(t.Context())
	if err != nil || len(page.Holds) != 1 {
		t.Fatalf("read: %v count=%d", err, len(page.Holds))
	}
	if strings.Contains(page.Holds[0].Detail, "SENTINEL") {
		t.Fatal("scoped hold list contains the private Kubernetes diagnostic")
	}
	if !page.Holds[0].AvailabilityUnknown || page.Holds[0].Actionable || !strings.Contains(page.Holds[0].Remedy, "pods/exec") {
		t.Fatal("hold denial lost operator diagnosis", page.Holds)
	}
	get, err := svc.PrepareRunGet(t.Context(), apicontract.Caller{Actor: reader}, apicontract.RunGetArgs{ID: r.ID})
	compositionOK(t, err)
	record, err := get(t.Context())
	compositionOK(t, err)
	body, err := json.Marshal(record)
	compositionOK(t, err)
	if strings.Contains(string(body), "SENTINEL") || len(record.Holds) != 0 || record.DisplayReason != "hold state unknown" {
		t.Fatal("run_get changed unknown-hold presentation or exposed its private cause", string(body))
	}
}

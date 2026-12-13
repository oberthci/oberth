package argoworkflow

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
)

func presenceOutageGraph(t *testing.T, p Policy) *graph {
	t.Helper()
	w := twoSecretSteps()
	declareSecretPaths(w.GetTemplateByName("sign"), "team/first,team/second,team/third")
	r := requestFor(t, w)
	for _, path := range []string{"team/first", "team/second", "team/third"} {
		r.Grants = append(r.Grants, clusterGrant("sign", "secret", path))
	}
	g := newGraph(t.Context(), w, r, p)
	g.build()
	g.selectSecretGrants()
	return g
}

func TestSecretPresenceUnknownStopsProbesAndKeepsKnownAbsence(t *testing.T) {
	for _, absent := range []bool{false, true} {
		t.Run(map[bool]string{false: "present", true: "absent"}[absent], func(t *testing.T) {
			var paths []string
			g := presenceOutageGraph(t, Policy{SecretPresent: func(_ context.Context, grant admissioncontract.GrantEvidence) (bool, error) {
				paths = append(paths, grant.Path)
				if grant.Path == "team/first" {
					return !absent, nil
				}
				return false, errors.New("fixture store unavailable")
			}})
			err := g.checkSecretPresence(t.Context())
			if (err != nil) != absent || !reflect.DeepEqual(paths, []string{"team/first", "team/second"}) {
				t.Fatal("unknown changed an earlier result or probed another secret", paths, err)
			}
			if absent && (len(g.findings) != 1 || !strings.Contains(err.Error(), "Secret value is absent.") || !strings.Contains(err.Error(), "oberth secret put") || strings.Contains(err.Error(), "team/second")) {
				t.Fatal("known absence lost its exact repair", err)
			}
		})
	}
}

func TestSecretPresenceSharesOneAdmissionDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var paths []string
		cleanup := make(chan struct{})
		defer close(cleanup)
		g := presenceOutageGraph(t, Policy{SecretPresent: func(ctx context.Context, grant admissioncontract.GrantEvidence) (bool, error) {
			paths = append(paths, grant.Path)
			if grant.Path == "team/first" {
				<-time.After(750 * time.Millisecond)
				return true, nil
			}
			<-ctx.Done()
			// Store-session revocation has its own cleanup context. Admission
			// must not wait for cleanup or launch another metadata request.
			<-cleanup
			return false, ctx.Err()
		}})
		done := make(chan error, 1)
		go func() { done <- g.checkSecretPresence(t.Context()) }()
		synctest.Wait()
		<-time.After(999 * time.Millisecond)
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatal("presence stopped before its total budget", err)
		default:
		}
		<-time.After(time.Millisecond)
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal("hung presence refused admission", err)
			}
		default:
			t.Fatal("presence exceeded its one-second total budget")
		}
		if !reflect.DeepEqual(paths, []string{"team/first", "team/second"}) {
			t.Fatal("presence continued probing after timeout", paths)
		}
		if g.ctx.Err() != nil {
			t.Fatal("presence deadline cancelled admission")
		}
	})
}

func TestSecretPresenceOutagePreservesSelectedAndWithheldGrants(t *testing.T) {
	r := secretSelectionRequest(t, "public/withheld,public/delivered")
	delivered := clusterGrant("main", "secret", "public/delivered")
	r.Grants = []admissioncontract.GrantEvidence{withheldGrant("main", "public/withheld"), delivered, clusterGrant("*", "secret", "public/delivered")}
	hooks := identityHooks()
	hooks.LoginAudience = "login"
	var input admissioncontract.TransformInput
	hooks.TransformNative = func(_ context.Context, _ *wf.Workflow, in admissioncontract.TransformInput) error {
		input = in
		return nil
	}
	p := Policy{SecretPresent: func(_ context.Context, grant admissioncontract.GrantEvidence) (bool, error) {
		if grant != delivered {
			t.Error("probed an unselected or withheld grant", grant)
		}
		return false, errors.New("fixture store unavailable")
	}}
	prepared, err := Prepare(t.Context(), r, p, hooks)
	if err != nil || prepared == nil {
		t.Fatal("store outage refused an authorized run", err)
	}
	checkWithheldInput(t, input, true)
	if !reflect.DeepEqual(input.SecretGrants["main"], []admissioncontract.GrantEvidence{delivered}) || input.CredentialSteps["main"] != "main" || !reflect.DeepEqual(prepared.View().Grants, r.Grants) {
		t.Fatal("presence changed authority or delivery selection")
	}
	r.Grants = r.Grants[:1]
	if prepared, err := Prepare(t.Context(), r, p, hooks); err == nil || prepared != nil {
		t.Fatal("store outage admitted a missing grant")
	}
}

func TestSecretPresenceCancellationStopsProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan struct{})
		stopped := make(chan error, 1)
		g := presenceOutageGraph(t, Policy{SecretPresent: func(probe context.Context, _ admissioncontract.GrantEvidence) (bool, error) {
			close(started)
			<-probe.Done()
			stopped <- probe.Err()
			return false, probe.Err()
		}})
		done := make(chan error, 1)
		go func() { done <- g.checkSecretPresence(ctx) }()
		<-started
		cancel()
		synctest.Wait()
		select {
		case err := <-stopped:
			if !errors.Is(err, context.Canceled) {
				t.Fatal("probe did not inherit cancellation", err)
			}
		default:
			t.Error("cancelled admission kept its probe alive")
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal("cancellation fabricated an absent value", err)
			}
		default:
			t.Error("cancelled admission kept waiting for presence")
			<-done
		}
	})
}

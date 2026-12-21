package app_test

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"strings"
	"testing"
)

func TestReviewEnabledPushExplainsRefusal(t *testing.T) {
	t.Parallel()
	for _, gated := range []bool{false, true} {
		f := newFixture(t)
		w := workflow()
		w.Spec.Templates[0].Container.Command = nil
		f.setDocument(w)
		s := f.new(t)
		r := receive()
		r.Source = f.source
		r.Updates[0].Request.Assist = new(true)
		if gated {
			if _, err := s.Gate(t.Context(), r); err != nil {
				t.Fatal(err)
			}
		}
		for range 2 {
			out, err := s.Deliver(t.Context(), r)
			if err != nil {
				t.Fatal(err)
			}
			checkReviewNoticeLines(t, out.Lines())
		}
	}
}

func checkReviewNoticeLines(t *testing.T, lines []string) {
	t.Helper()
	got := [3]int{}
	for _, line := range lines {
		if line == "assist not used: no steps armed" {
			got[2]++
			continue
		}
		if strings.HasPrefix(line, "assist not used:") {
			got[0]++
			if line != "assist not used: build: no explicit command" || len(line) > 80 {
				t.Fatal(line)
			}
		}
		if strings.Contains(line, "assist is not available") {
			got[1]++
		}
	}
	want := [3]int{1, 0, 1}
	if got != want {
		t.Fatal(lines)
	}
}

func TestFailureRetryPushArmsFinalAttempt(t *testing.T) {
	t.Parallel()
	for _, policy := range []wf.RetryPolicy{wf.RetryPolicyOnFailure, wf.RetryPolicyOnTransientError} {
		t.Run(string(policy), func(t *testing.T) {
			checkFailureRetryPushArmsFinalAttempt(t, policy)
		})
	}
}

func checkFailureRetryPushArmsFinalAttempt(t *testing.T, policy wf.RetryPolicy) {
	t.Helper()
	f := newFixture(t)
	useNativeAssist(t, f, true)
	w := workflow()
	w.Spec.Templates[0].RetryStrategy = &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: policy, Backoff: &wf.Backoff{Duration: "30s", Factor: new(intstr.FromInt(2))}}
	f.setDocument(w)
	s := f.new(t)
	r := receive()
	r.Source = f.source
	r.Updates[0].Request.Assist = new(true)
	for range 2 {
		out, err := s.Deliver(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Join(out.Lines(), "\n")
		if strings.Contains(lines, "assist not used:") {
			t.Fatal(lines)
		}
	}
	run, err := f.runs.Run(t.Context(), "r1")
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Admission.Plan.Entries) != 1 {
		t.Fatal(run.Admission.Plan)
	}
	entry := run.Admission.Plan.Entries[0]
	if !entry.HoldArmed || entry.HoldRefusal != "" {
		t.Fatal("finite native retry leaf not armed", entry)
	}
	values := map[string]string{}
	for _, env := range run.Admission.Workflow.GetTemplateByName("build").Container.Env {
		values[env.Name] = env.Value
	}
	for name, want := range map[string]string{"OBERTH_HOLD_ATTEMPT": "{{retries}}", "OBERTH_HOLD_LIMIT": "2"} {
		if values[name] != want {
			t.Fatalf("%s = %q, want %q", name, values[name], want)
		}
	}
	if f.creates.Load() != 1 {
		t.Fatal("delivery replay repeated native creation", f.creates.Load())
	}
}

func TestAuthorRepairDeclarationInCheckAndPush(t *testing.T) {
	f := newFixture(t)
	w := workflow()
	w.Spec.Templates[0].Metadata = wf.Metadata{Annotations: map[string]string{"oberth.ci/repair": "commit"}}
	f.setDocument(w)
	s := f.new(t)
	req := request()
	req.Assist = new(true)
	checked, err := s.Check(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	e := checked.View().Plan.Entries[0]
	if e.HoldRefusal != "author: needs a commit" || e.HoldEligible || e.HoldArmed {
		t.Fatalf("check lost declaration: %+v", e)
	}
	r := receive()
	r.Source = f.source
	r.Updates[0].Request.Assist = new(true)
	for range 2 {
		out, err := s.Deliver(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(out.Lines(), "\n"), "assist not used: build: author: needs a commit") {
			t.Fatal(out.Lines())
		}
	}
}

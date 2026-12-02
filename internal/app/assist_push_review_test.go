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

func TestFailureRetryPushExplainsNoArmedSteps(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	useNativeAssist(t, f, true)
	w := workflow()
	w.Spec.Templates[0].RetryStrategy = &wf.RetryStrategy{Limit: new(intstr.FromInt(2)), RetryPolicy: wf.RetryPolicyOnFailure, Backoff: &wf.Backoff{Duration: "30s", Factor: new(intstr.FromInt(2))}}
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
		if !strings.Contains(lines, "assist not used: no steps armed") || !strings.Contains(lines, "assist not used: build: retries on failure") {
			t.Fatal(lines)
		}
	}
}

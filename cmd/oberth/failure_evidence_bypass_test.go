package main

import (
	"encoding/json"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"strings"
	"testing"
)

func TestFailureEvidenceReviewAdversarial(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, message, hidden string }{}
	for _, c := range []struct{ name, mark string }{
		{"zero-width-space", "\u200b"},
		{"zero-width-joiner", "\u200d"},
		{"word-joiner", "\u2060"},
		{"bom", "\ufeff"},
		{"combining-grapheme-joiner", "\u034f"},
		{"combining-acute", "\u0301"},
		{"nul", "\x00"},
	} {
		for _, form := range []struct{ name, message, hidden string }{
			{"assignment-before", "password" + c.mark + "=SECRET_SENTINEL", "SECRET_SENTINEL"},
			{"assignment-in-key", "pass" + c.mark + "word=SECRET_SENTINEL", "SECRET_SENTINEL"},
			{"reference-before-space", "admission denied by policy" + c.mark + " other-tenant-SENTINEL", "other-tenant-"},
			{"reference-bare", "admission denied by policy" + c.mark + "other-tenant-SENTINEL", "other-tenant-"},
		} {
			cases = append(cases, struct{ name, message, hidden string }{c.name + "/" + form.name, form.message, form.hidden})
		}
	}
	cases = append(cases, []struct{ name, message, hidden string }{
		{"mixed-script/assignment-key", "p\u0430ssword=SECRET_SENTINEL", "SECRET_SENTINEL"},
		{"mixed-script/reference-kind", "admission denied by pol\u0456cy other-tenant-SENTINEL", "other-tenant-"},
		{"mixed-script/prefix-assignment", "\u5bc6\u7801 password=SECRET_SENTINEL", "SECRET_SENTINEL"},
		{"mixed-script/prefix-reference", "\u62d2\u7edd policy other-tenant-SENTINEL", "other-tenant-"},
		{"long-line/assignment-early", "password=SECRET_SENTINEL" + strings.Repeat("x", 1<<20), "SECRET_SENTINEL"},
		{"long-line/reference-early", "policy other-tenant-SENTINEL " + strings.Repeat("x", 1<<20), "other-tenant-"},
		{"long-line/assignment-late", strings.Repeat("x", 1<<20) + " password=SECRET_SENTINEL", "SECRET_SENTINEL"},
		{"long-line/reference-late", strings.Repeat("x", 1<<20) + " policy other-tenant-SENTINEL", "other-tenant-"},
		{"long-line/unicode-space", "policy" + strings.Repeat("\u2000", 30000) + "other-tenant-SENTINEL", "other-tenant-"},
		{"invalid-utf8/assignment", "pass\xffword=SECRET_SENTINEL", "SECRET_SENTINEL"},
		{"invalid-utf8/reference", "poli\xffcy other-tenant-SENTINEL", "other-tenant-"},
	}...)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, source := range []string{"workflow", "event", "event-reason"} {
				t.Run(source, func(t *testing.T) {
					w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "own-run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: tc.message}}
					var events []core.Event
					if source != "workflow" {
						w.Status.Message = "admission denied"
						event := core.Event{ObjectMeta: meta.ObjectMeta{Namespace: "ci"}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: "ci", UID: w.UID}, Reason: "FailedCreate", Message: tc.message}
						if source == "event-reason" {
							event.Reason, event.Message = tc.message, "admission denied"
						}
						events = []core.Event{event}
					}
					assertCapturedFailureSafeForReader(t, w, events, tc.hidden)
				})
			}
		})
	}
}

func TestFailureEvidenceReviewControlRegression(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, control string }{
		{"CR", "\r"}, {"VT", "\v"}, {"FF", "\f"}, {"NEL", "\u0085"},
	} {
		for _, form := range []struct{ name, message, hidden string }{
			{"assignment-in-key", "pass" + c.control + "word=SECRET_SENTINEL", "SECRET_SENTINEL"},
			{"reference-in-kind", "admission denied by poli" + c.control + "cy other-tenant-SENTINEL", "other-tenant-"},
		} {
			t.Run(c.name+"/"+form.name, func(t *testing.T) {
				t.Parallel()
				for _, source := range []string{"workflow", "event", "event-reason"} {
					t.Run(source, func(t *testing.T) {
						w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "own-run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: form.message}}
						var events []core.Event
						if source != "workflow" {
							w.Status.Message = "admission denied"
							e := core.Event{ObjectMeta: meta.ObjectMeta{Namespace: "ci"}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: "ci", UID: w.UID}, Reason: "FailedCreate", Message: form.message}
							if source == "event-reason" {
								e.Reason, e.Message = form.message, "admission denied"
							}
							events = []core.Event{e}
						}
						assertCapturedFailureSafeForReader(t, w, events, form.hidden)
					})
				}
			})
		}
	}
}

func TestFailureEvidenceReviewEncodedForms(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, message, hidden string }{
		{"ansi-key", "pass\x1b[0mword=SECRET_SENTINEL", "SECRET_SENTINEL"},
		{"json-escaped-key", `{"pass\u0077ord": 847392613}`, "847392613"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "json-escaped-key" {
				var parsed map[string]any
				if err := json.Unmarshal([]byte(tc.message), &parsed); err != nil {
					t.Fatal(err)
				}
				if parsed["password"] != float64(847392613) {
					t.Fatalf("fixture is not a JSON password: %#v", parsed)
				}
			}
			w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "own-run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: tc.message}}
			assertCapturedFailureSafeForReader(t, w, nil, tc.hidden)
		})
	}
}

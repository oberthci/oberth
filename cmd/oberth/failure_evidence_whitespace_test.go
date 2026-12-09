package main

import (
	"encoding/json"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
)

func TestFailureEvidenceReviewWhitespaceVariants(t *testing.T) {
	t.Parallel()
	for _, ws := range []struct{ name, value string }{
		{"space", " "}, {"LF", "\n"}, {"CRLF", "\r\n"}, {"tab", "\t"},
		{"unicode-line-separator", "\u2028"}, {"unicode-paragraph-separator", "\u2029"},
		{"unicode-next-line", "\u0085"}, {"no-break-space", "\u00a0"},
	} {
		t.Run(ws.name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct{ name, message, hidden string }{
				{"reference-bare", "admission denied by policy" + ws.value + "other-tenant-SENTINEL", "other-tenant-SENTINEL"},
				{"reference-colon", "admission denied by policy" + ws.value + ":" + ws.value + "other-tenant-SENTINEL", "other-tenant-SENTINEL"},
				{"assignment-before", "password" + ws.value + "=SECRET_SENTINEL", "SECRET_SENTINEL"},
				{"assignment-both", "password" + ws.value + "=" + ws.value + "SECRET_SENTINEL", "SECRET_SENTINEL"},
				{"assignment-after", "password=" + ws.value + "SECRET_SENTINEL", "SECRET_SENTINEL"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					reviewWhitespaceSources(t, tc.message, tc.hidden)
				})
			}
		})
	}
}

func TestFailureEvidenceReviewJSONColonWhitespace(t *testing.T) {
	t.Parallel()
	for _, before := range []string{"", " ", "\t", "\r\n", " \t\r\n"} {
		for _, after := range []string{"", " ", "\t", "\r\n", " \t\r\n"} {
			message := "{\"password\"" + before + ":" + after + "847392613}"
			t.Run(message, func(t *testing.T) {
				t.Parallel()
				if !json.Valid([]byte(message)) {
					t.Fatal("fixture is not valid JSON")
				}
				reviewWhitespaceSources(t, message, "847392613")
			})
		}
	}
}

func reviewWhitespaceSources(t *testing.T, message, hidden string) {
	t.Helper()
	for _, source := range []string{"workflow", "event", "event-reason"} {
		t.Run(source, func(t *testing.T) {
			w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "own-run", Namespace: "ci", UID: "own-workflow"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowError, Message: message}}
			var events []core.Event
			if source != "workflow" {
				w.Status.Message = "admission denied"
				reason, body := "FailedCreate", message
				if source == "event-reason" {
					reason, body = message, "admission denied"
				}
				events = []core.Event{{ObjectMeta: meta.ObjectMeta{Namespace: "ci"}, InvolvedObject: core.ObjectReference{Kind: "Workflow", Namespace: "ci", UID: w.UID}, Reason: reason, Message: body}}
			}
			assertCapturedFailureSafeForReader(t, w, events, hidden)
		})
	}
}

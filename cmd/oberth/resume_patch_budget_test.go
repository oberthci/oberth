package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/client"
)

func TestResumePatchCLIEncodedRequestBoundary(t *testing.T) {
	for _, agent := range []string{"", "lane"} {
		t.Run("agent="+agent, func(t *testing.T) {
			t.Setenv("OBERTH_AGENT", agent)
			for _, escaped := range []bool{false, true} {
				for _, extra := range []int{0, 1} {
					checkResumePatchCLIEncodedRequestBoundary(t, escaped, extra)
				}
			}
		})
	}
}

func checkResumePatchCLIEncodedRequestBoundary(t *testing.T, escaped bool, extra int) {
	t.Helper()
	bindings := fake.Bindings()
	app, out, diagnostic := fixture(t, bindings)
	q := resumePatchCLIInput(t, escaped, extra)
	transport, sends := app.config.Transport, 0
	app.config.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) != apicontract.RequestBytes+extra {
			t.Fatal("CLI changed encoded request budget", len(raw))
		}
		sends++
		r.Body = io.NopCloser(bytes.NewReader(raw))
		return transport.RoundTrip(r)
	})
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	app.in = bytes.NewReader(raw)
	code := app.run(t.Context(), []string{"run", "resume", "-"})
	h := bindings.RunResume.Handler.(*fake.Handler[apicontract.RunResumeArgs, apicontract.ResumeResult])
	_, _, calls := h.Observed()
	if extra == 0 {
		if code != 0 || sends != 1 || calls != 1 {
			t.Fatal("bounded patch lost on CLI", code, sends, calls, out.String(), diagnostic.String())
		}
		checkResumePatchCLIInput(t, h, q.Patch)
	} else if code == 0 || sends != 0 || calls != 0 || !strings.Contains(diagnostic.String(), "request") {
		t.Fatal("oversized CLI request sent or accepted", code, sends, calls, diagnostic.String())
	}
}

func resumePatchCLIInput(t *testing.T, escaped bool, extra int) apicontract.RunResumeArgs {
	t.Helper()
	q := apicontract.RunResumeArgs{ID: "12345678", Step: "build", PodUID: "held-pod-uid", HoldGeneration: 1}
	envelope := func() []byte {
		raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"_meta": resumePatchCLIMetadata(t), "name": "run_resume", "arguments": q}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	q.Patch = "diff --git a/file b/file\nnew file mode 100644\n--- /dev/null\n+++ b/file\n@@ -0,0 +1 @@\n+\n"
	room := apicontract.RequestBytes + extra - len(envelope())
	payload := strings.Repeat("x", room)
	if escaped {
		payload = strings.Repeat("<", room/6) + strings.Repeat("x", room%6)
	}
	q.Patch = strings.TrimSuffix(q.Patch, "\n") + payload + "\n"
	if len(envelope()) != apicontract.RequestBytes+extra {
		t.Fatal("incorrect request fixture")
	}
	if extra == 0 {
		submission, err := assistpatch.ParseSubmission(t.Context(), q.Patch)
		if err != nil {
			t.Fatal("invalid boundary patch", err)
		}
		capture, err := submission.Capture(t.Context(), nil, nil)
		if err != nil || string(capture.Changes["file"].File.Data) != payload+"\n" {
			t.Fatal("backend refused boundary patch", err)
		}
	}
	return q
}

func checkResumePatchCLIInput(t *testing.T, h *fake.Handler[apicontract.RunResumeArgs, apicontract.ResumeResult], patch string) {
	t.Helper()
	inputs, _, _ := h.Observed()
	if len(inputs) != 1 || inputs[0].Patch != patch {
		t.Fatal("CLI changed submitted diff")
	}
}

func resumePatchCLIMetadata(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	meta := apicontract.ClientMetadata()
	agent := os.Getenv("OBERTH_AGENT")
	if agent == "" {
		return meta
	}
	session, err := client.LocalIssueSession(agent)
	if err != nil {
		t.Fatal(err)
	}
	meta[apicontract.ClientAgentMeta], _ = json.Marshal(session.Agent)
	meta[apicontract.ClientHostMeta], _ = json.Marshal(session.Host)
	return meta
}

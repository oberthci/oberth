package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
)

func TestCLILiveHoldWithCompletionCleanup(t *testing.T) {
	t.Parallel()
	for _, exit := range []int{1, 0} {
		t.Run(fmt.Sprint(exit), func(t *testing.T) {
			delivery := newDeliveryFixture(t)
			document := strings.Replace(patchChannelWorkflow, "spec:\n", `spec:
  volumeClaimGC: {strategy: OnWorkflowCompletion}
  volumeClaimTemplates:
    - metadata: {name: work}
      spec:
        accessModes: [ReadWriteOnce]
        resources: {requests: {storage: 1Gi}}
`, 1)
			config, w := prepareHoldWorkflow(t, delivery, io.Discard, holdWorkflowFixture{document: document})
			configurePatchChannels(t, &config, w, delivery.o.c.clock.Now)
			pods := config.Pods.(*argofake.Pods)
			transport := pods.ExecFunc
			reruns := 0
			pods.ExecFunc = liveCleanupTransport(transport, exit, delivery.o.c.clock.Now, &reruns)
			f := heldStatusFor(t, delivery.o, config, "abcdef1234567890abcdef1234567890")
			f.observe(t)
			caller := f.caller()
			caller.CredentialID = "operator"
			runCLI := func(words ...string) string {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
				if code := app.run(ctx, words); code != 0 {
					t.Fatal("live hold command failed", words, code, out.String(), diagnostic.String())
				}
				return out.String()
			}
			var page apicontract.HoldPage
			if err := json.Unmarshal([]byte(runCLI("run", "hold", "list", f.run.ID, "--json")), &page); err != nil || len(page.Holds) != 1 || !page.Holds[0].Actionable {
				t.Fatal("live cleanup policy refused the hold", page, err)
			}
			var waited apicontract.WaitResult
			if err := json.Unmarshal([]byte(runCLI("run", "wait", f.run.ID, "--until", "held", "--json")), &waited); err != nil || waited.TimedOut || waited.Run == nil || waited.Run.DisplayReason != "held for a fix" {
				t.Fatal("wait disagreed with hold list", waited, err)
			}
			h := page.Holds[0]
			runCLI("run", "hold", "exec", "--id", f.run.ID, "--step", h.Step, "--argv", `["true"]`)
			runCLI("run", "patch", "--id", f.run.ID, "--step", h.Step, "--json")
			runCLI("run", "resume", "--id", f.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1")
			if reruns != 1 || pods.Deletes != 0 {
				t.Fatal("live fix changed the Pod or repeated dispatch", reruns, pods.Deletes)
			}
		})
	}
}

func liveCleanupTransport(transport func(context.Context, argojob.ExecRequest) error, exit int, now func() time.Time, reruns *int) func(context.Context, argojob.ExecRequest) error {
	return func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "preview" {
			return transport(ctx, q)
		}
		if q.Command[1] == "capture" {
			q.Command = append([]string(nil), q.Command...)
			q.Command[1] = "preview"
			var diagnostic strings.Builder
			destination := q.Err
			q.Err = &diagnostic
			if err := transport(ctx, q); err != nil {
				return err
			}
			_, err := io.WriteString(destination, strings.ReplaceAll(diagnostic.String(), "patch-preview", "patch-capture"))
			return err
		}
		id := ""
		for i, word := range q.Command {
			if word == "--operation-id" {
				id = q.Command[i+1]
			}
		}
		reply := map[string]any{"t": "held", "generation": 1, "operation_id": id, "heldSince": now(), "offered_at": now(), "ttl": 1200, "remaining_ms": 60000}
		if exit != 0 {
			reply["original_exit"] = exit
		}
		switch q.Command[1] {
		case "exec":
			reply["t"], reply["code"] = "exit", 0
		case "rerun":
			(*reruns)++
			reply["t"] = "rerunning"
		}
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(reply)
	}
}

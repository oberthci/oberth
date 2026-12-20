package main

import (
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	argoclient "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

func TestResumeTaskReceiptCLIAndMCP(t *testing.T) {
	for _, transport := range []string{"CLI", "MCP"} {
		for _, code := range []int{0, 7} {
			t.Run(transport+"/"+string(rune('0'+code)), func(t *testing.T) { checkTaskReceiptTransport(t, transport, code) })
		}
	}
}

func checkTaskReceiptTransport(t *testing.T, transport string, code int) {
	t.Helper()
	delivery := newDeliveryFixture(t)
	config, workflow := preparePatchChannel(t, delivery, io.Discard)
	configurePatchChannels(t, &config, workflow, delivery.o.c.clock.Now)
	client := argoclient.NewSimpleClientset()
	config.TaskResults = client.ArgoprojV1alpha1().WorkflowTaskResults(workflow.Namespace)
	f := heldStatusFor(t, delivery.o, config, "abcdef1234567890abcdef1234567890")
	checkpointTransport(t, &f.config)
	f.pickUp(t)
	holds, err := f.observed.LiveHolds(t.Context(), f.run)
	if err != nil || len(holds) != 1 {
		t.Fatal(holds, err)
	}
	h := holds[0]
	checkDispatch := nativeResumeTransport(t, f, h, nativeResumeOutcome{code: code, phase: wf.NodeRunning})
	pods := f.config.Pods.(*argofake.Pods)
	previous := pods.ExecFunc
	pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		err := previous(ctx, q)
		if q.Command[1] == "rerun" {
			w := f.config.Workflows.(*patchWorkflows).Object
			n := w.Status.Nodes[h.NodeID]
			result := &wf.WorkflowTaskResult{ObjectMeta: meta.ObjectMeta{Name: n.ID, Namespace: w.Namespace,
				Labels:          map[string]string{"workflows.argoproj.io/workflow": w.Name},
				OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID}}}}
			result.Outputs = n.Outputs
			if _, err := client.ArgoprojV1alpha1().WorkflowTaskResults(w.Namespace).Create(ctx, result, meta.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			n.Outputs = nil
			w.Status.Nodes[n.ID] = n
		}
		return err
	}
	caller := f.caller()
	caller.CredentialID = "operator"
	app, out, diagnostic := fixtureCaller(t, f.svc.Bindings(), caller)
	server := liveLogAPI(t, f.svc.Bindings())
	synctest.Test(t, func(t *testing.T) {
		start := (clock.RealClock{}).Now()
		if transport == "CLI" {
			if status := app.run(t.Context(), []string{"run", "resume", f.run.ID, "--pod-uid", h.PodUID, "--hold-generation", "1", "--json"}); status != 0 {
				t.Fatal(status, out.String(), diagnostic.String())
			}
		} else {
			args := resumeBudgetArgs(f, h)
			args.Step = ""
			heldStatusTool(t, server, "run_resume", args)
		}
		if elapsed := (clock.RealClock{}).Now().Sub(start); elapsed > time.Second {
			t.Fatal("transport waited for controller", elapsed)
		}
	})
	checkDispatch()
	assertUnobservedNativeResume(t, f)
}

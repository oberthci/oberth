package main

import (
	"encoding/json"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHeldFirstNativePendingUnknownVerified(t *testing.T) {
	f := newHeldStatusFixture(t)
	w := f.config.Workflows.(*patchWorkflows).Object
	n := w.Status.Nodes["node"]
	n.Phase = wf.NodePending
	w.Status.Nodes[n.ID] = n
	for _, phase := range []string{"pending", "unverified", "verified"} {
		if phase == "unverified" {
			f.publish(argojob.New(f.config))
		} else {
			if phase == "verified" {
				n.Phase = wf.NodeRunning
				w.Status.Nodes[n.ID] = n
			}
			f.observe(t)
		}
		call, err := f.svc.PrepareRunHoldList(t.Context(), f.caller(), apicontract.RunHoldListArgs{ID: f.run.ID})
		if err != nil {
			t.Fatal(err)
		}
		page, err := call(t.Context())
		if err != nil || len(page.Holds) != 1 || page.Holds[0].Actionable != (phase == "verified") {
			t.Fatal("native eligibility was changed", phase, page, err)
		}
		if phase == "pending" && page.Holds[0].Reason != "starting" {
			t.Fatal("fixture did not reproduce Pending-node refusal", page)
		}
		checkHeldFirstNativeView(t, f, phase)
	}
}

func checkHeldFirstNativeView(t *testing.T, f *heldStatusFixture, phase string) {
	t.Helper()
	var got apicontract.RunRecord
	raw := heldStatusTool(t, liveLogAPI(t, f.svc.Bindings()), "run_get", apicontract.RunGetArgs{ID: f.run.ID})
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := stepmodel.ReasonHeld
	if phase == "unverified" {
		want = "hold state unknown"
	}
	if !got.Held || got.Status != stepmodel.RunRunning || got.DisplayReason != want {
		t.Fatal("native hold lost its public presentation", phase, got)
	}
	if phase == "pending" && !strings.Contains(got.Detail, "starting") {
		t.Fatal("native refusal disappeared from detail", got.Detail)
	}
	app, out, diagnostic := fixture(t, f.svc.Bindings())
	if code := app.run(t.Context(), []string{"run", "get", f.run.ID, "--json"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Status != stepmodel.RunRunning || got.DisplayReason != want {
		t.Fatal("CLI disagrees with native held view", phase, out.String(), err)
	}
}

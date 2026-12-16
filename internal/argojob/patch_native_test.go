package argojob_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"io"
	"strings"
	"testing"
)

func patchNative(t *testing.T) (*liveResumeFixture, *argojob.Executor) {
	t.Helper()
	f := liveResume(t)
	runs := f.config.Runs.(*statefake.Runs)
	r, err := runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.SourceBindings = append(r.Admission.SourceBindings, sourcecontract.Binding{Template: r.Admission.Plan.Entries[0].Template, Descriptor: sourcecontract.Descriptor{Kind: sourcecontract.Main}, Revision: f.request.Binding.Revision})
	runs.SeedRun(r)
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	compositionOK(t, tw.Close())
	compositionOK(t, gz.Close())
	f.config.AssistSource = func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		return io.NopCloser(bytes.NewReader(archive.Bytes())), map[string]int64{}, nil
	}
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "preview" {
			return transport(ctx, q)
		}
		c := assistpatch.Capture{Changes: map[string]assistpatch.Change{"review.txt": {File: assistpatch.File{Data: []byte("reviewable edit\n")}}}}
		if err := json.NewEncoder(q.Out).Encode(c); err != nil {
			return err
		}
		_, id := frameIdentity(q.Command)
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(map[string]any{"t": "exit", "generation": 1, "operation_id": id})
	}
	return f, newTestExecutor(t, f.config)
}
func TestAssistPatchRequiresHoldExecAuthority(t *testing.T) {
	for _, mode := range []string{"eligible", "secret-route", "wrong-native", "wrong-run", "wrong-namespace", "wrong-source", "wrong-pod", "ineligible", "not-armed", "dynamic", "consumed", "rerunning", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			f, e := patchNative(t)
			mutatePatchNative(t, f, mode)
			b := f.request.Binding
			got, err := e.RunPatch(t.Context(), b, assistpatch.ReadRequest{})
			if mode == "eligible" {
				if err != nil || !strings.Contains(got.Patch, "reviewable edit") || f.writes != 0 || f.dispatches != 0 {
					t.Fatal("eligible patch read changed run", got, err, f.writes, f.dispatches)
				}
			} else if err == nil || got.Patch != "" || len(got.Metadata.Files) > 0 {
				t.Fatal("non-exec reader got patch", mode, got, err)
			}
		})
	}
}
func TestAssistPatchExactRunSecret(t *testing.T) {
	f, _ := patchNative(t)
	values := [][]byte{[]byte("reviewable edit")}
	seen := false
	f.config.PatchSecrets = func(_ context.Context, r stateport.Run) ([][]byte, error) {
		if r.ID != f.request.Binding.RunID {
			t.Fatal("wrong run resolution")
		}
		seen = true
		return values, nil
	}
	got, err := newTestExecutor(t, f.config).RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Limit: 1})
	if err == nil || !seen || got.Patch != "" || len(got.Metadata.Files) > 0 || !strings.Contains(err.Error(), assistpatch.SecretReason) {
		t.Fatal("exact run secret escaped before byte 1", got, err)
	}
	if !bytes.Equal(values[0], make([]byte, len(values[0]))) {
		t.Fatal("resolved material retained after read")
	}
}

func mutatePatchNative(t *testing.T, f *liveResumeFixture, mode string) {
	t.Helper()
	switch mode {
	case "secret-route", "ineligible", "not-armed", "dynamic", "consumed":
		mutatePatchPlan(t, f, mode)
	case "wrong-native":
		f.request.Binding.Workflow.UID = "another-native"
	case "wrong-namespace":
		f.request.Binding.Workflow.Namespace = "other"
	case "wrong-source":
		f.request.Binding.Revision.Commit = strings.Repeat("d", 40)
	case "wrong-run":
		f.request.Binding.RunID = "another-run"
	case "wrong-pod":
		pod := f.pods.Object.DeepCopy()
		pod.UID = "replacement"
		f.pods.Object = pod
	case "rerunning":
		f.accepted = true
	case "unavailable":
		f.config.Cache.(*fake.Cache).PodObjects = nil
	}
}

func mutatePatchPlan(t *testing.T, f *liveResumeFixture, mode string) {
	t.Helper()
	owner := f.config.Runs.(*statefake.Runs)
	r, _ := owner.Run(t.Context(), f.request.Binding.RunID)
	switch mode {
	case "secret-route":
		r.Admission.Plan.Entries[0].SecretRoute = true
	case "ineligible":
		r.Admission.Plan.Entries[0].HoldEligible = false
	case "not-armed":
		r.Admission.Plan.Entries[0].HoldArmed = false
	case "dynamic":
		r.Admission.Plan.Entries[0].Dynamic = true
	case "consumed":
		r.Admission.Plan.Entries[0].ResultConsumed = true
	}
	owner.SeedRun(r)
}
func TestAssistPatchResolutionFailure(t *testing.T) {
	f, _ := patchNative(t)
	values := [][]byte{[]byte("private-value")}
	f.config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
		return values, fmt.Errorf("private-resolution-cause")
	}
	got, err := newTestExecutor(t, f.config).RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	if err == nil || got.Patch != "" || strings.Contains(err.Error(), "private-resolution-cause") {
		t.Fatal("resolution failure escaped", got, err)
	}
	if !bytes.Equal(values[0], make([]byte, len(values[0]))) {
		t.Fatal("partial resolution retained")
	}
}

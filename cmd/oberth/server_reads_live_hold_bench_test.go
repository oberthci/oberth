package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/file"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// Exercise the real native LiveHolds path with an owned, compressed Workflow and
// a running held Pod. Only the cluster transport is fake; SQL, fallback discovery,
// decompression, binding checks, authority, pickup checks and encoding are real.
func BenchmarkServerReadLiveHold(b *testing.B) {
	s, db, id, meter := serverReadFixture(b)
	name := nativebinding.WorkflowName(id)
	digest := strings.Repeat("a", 64)
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: "bench", UID: "native",
		Labels:      map[string]string{nativebinding.EngineLabel: nativebinding.EngineValue, nativebinding.RunLabel: id, nativebinding.RepositoryLabel: "1", nativebinding.CommitLabel: digest, nativebinding.TriggerLabel: "branch"},
		Annotations: map[string]string{nativebinding.RunIDAnnotation: id, nativebinding.RefAnnotation: "refs/heads/main", nativebinding.IdentityAnnotation: digest, "payload": strings.Repeat("w", 8192)}},
		Spec: wf.WorkflowSpec{Entrypoint: "build", Templates: []wf.Template{{Name: "build", Container: &core.Container{
			Name: "main", Image: "bench", Command: []string{"/oberth-hold/bin/oberth-hold", "run", "--", "false"},
			ReadinessProbe: &core.Probe{ProbeHandler: core.ProbeHandler{Exec: &core.ExecAction{Command: []string{"/oberth-hold/bin/oberth-hold", "status", "--probe"}}}},
			Env:            []core.EnvVar{{Name: "OBERTH_HOLD_ATTEMPT", Value: "0"}, {Name: "OBERTH_HOLD_LIMIT", Value: "0"}, {Name: "OBERTH_HOLD_PROTOCOL", Value: "3"}, {Name: "OBERTH_HOLD_POD_UID", ValueFrom: &core.EnvVarSource{FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.uid"}}}},
		}}}},
		Status: wf.WorkflowStatus{Phase: wf.WorkflowRunning, Nodes: wf.Nodes{"node-1": {ID: "node-1", Name: name + ".build", TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodeRunning}}},
	}
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "held-pod", Namespace: w.Namespace, UID: types.UID("pod"),
		Labels:          map[string]string{"workflows.argoproj.io/workflow": name},
		Annotations:     map[string]string{"workflows.argoproj.io/node-id": "node-1", "workflows.argoproj.io/node-name": name + ".build"},
		OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: name, UID: w.UID, Controller: new(true)}}},
		Spec:   core.PodSpec{Containers: []core.Container{{Name: "main"}}},
		Status: core.PodStatus{Phase: core.PodRunning, ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}},
	}
	full, err := s.Run(b.Context(), id)
	if err != nil {
		b.Fatal(err)
	}
	full.Admission.RunID, full.Admission.Repository, full.Admission.Ref, full.Admission.CommitSHA = id, "origin/team/repo", "refs/heads/main", digest
	full.Admission.Digest, full.Admission.SpecDigest, full.Admission.Trigger = digest, digest, model.TriggerBranch
	full.Admission.Identity.Namespace = w.Namespace
	full.Admission.Workflow = w.DeepCopy()
	full.Origin.WorkflowName, full.Origin.WorkflowUID = name, "native"
	if _, err = db.ExecContext(b.Context(), `UPDATE runs SET admission=?,origin=? WHERE id=?`, serverReadEncode(full.Admission), serverReadEncode(full.Origin), id); err != nil {
		b.Fatal(err)
	}
	// Force the same compressed native graph on both sides of the comparison.

	nodes, err := json.Marshal(w.Status.Nodes)
	if err != nil {
		b.Fatal(err)
	}
	w.Status.CompressedNodes = file.CompressEncodeString(b.Context(), string(nodes))
	w.Status.Nodes = nil
	native := newTestExecutor(b, argojob.Config{Runs: s, Cache: &fake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{p}}, Now: serverReadClock})
	// The observer's held receipt is fixed rather than refreshed by a background
	// cluster loop. Native discovery and its light-read fallback still run in full.
	list := func(ctx context.Context, r stateport.Run) ([]model.LiveHold, error) {
		rows, err := native.LiveHolds(ctx, r)
		for i := range rows {
			rows[i].AvailabilityUnknown, rows[i].Actionable = false, true
			rows[i].State, rows[i].Reason, rows[i].Generation = "held", "", 1
			rows[i].HeldSince, rows[i].SecondsAfterOpen, rows[i].RemainingMS = serverReadClock(), 1200, 60000
		}
		return rows, err
	}
	svc := newServerBenchService(b, s, db, list)
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	read := func() (any, error) {
		call, err := svc.PrepareRunHoldList(b.Context(), caller, apicontract.RunHoldListArgs{ID: id})
		if err != nil {
			return nil, err
		}
		out, err := call(b.Context())
		if err == nil && (len(out.Holds) != 1 || out.Holds[0].PodUID != "pod") {
			return nil, fmt.Errorf("live fixture lost its owned hold: %+v", out)
		}
		return out, err
	}
	benchmarkServerJSON(b, meter, read)
}

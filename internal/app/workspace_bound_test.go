package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestWorkspaceBoundVolumeRefusalAtPushBoundary(t *testing.T) {
	f := newFixture(t)
	w := workspaceWorkflow()
	for _, name := range []string{"cache", "artifacts"} {
		w.Spec.Volumes = append(w.Spec.Volumes, core.Volume{Name: name, VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: name}}})
		w.Spec.Templates[0].Container.VolumeMounts = append(w.Spec.Templates[0].Container.VolumeMounts, core.VolumeMount{Name: name, MountPath: "/" + name})
	}
	f.setDocument(w)
	// The fixture's authority supplies the same repository grant as a live push.
	load := f.authority.LoadFunc
	f.authority.LoadFunc = func(ctx context.Context, scope app.Scope) (admissioncontract.PrepareRequest, argoworkflow.Policy, error) {
		r, p, err := load(ctx, scope)
		p.PVCClaims = map[string]bool{"cache": true, "artifacts": true}
		return r, p, err
	}
	nodes := workspaceNodes("node-a", "node-b")
	f.native.Hook.PlacementNodes = func() []*core.Node { return nodes }
	var bindingFailure error
	f.native.Hook.BoundVolume = func(_ context.Context, name string) (*core.PersistentVolume, error) {
		if bindingFailure != nil {
			return nil, bindingFailure
		}
		node := "node-a"
		if name == "cache" {
			node = "node-b"
		}
		return &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: name + "-volume"}, Spec: core.PersistentVolumeSpec{NodeAffinity: &core.VolumeNodeAffinity{Required: &core.NodeSelector{NodeSelectorTerms: []core.NodeSelectorTerm{{MatchFields: []core.NodeSelectorRequirement{{Key: "metadata.name", Operator: core.NodeSelectorOpIn, Values: []string{node}}}}}}}}}, nil
	}
	s := f.new(t)
	r := receive()
	r.Source = f.source
	_, err := s.Gate(t.Context(), r)
	assertBoundPushRefusal(t, err)
	if f.creates.Load() != 0 || saved(f, r.ID) {
		t.Fatal("refused binding accepted a run")
	}
	// An unreadable binding stays a dependency error, not a no-fit finding.
	cause := errors.New("binding read unavailable")
	bindingFailure = cause
	r.ID = "binding-read-failure"
	_, err = s.Gate(t.Context(), r)
	if err == nil || publicerr.Permanent(err) || !errors.Is(err, cause) {
		t.Fatal("read failure became a capacity refusal", err)
	}
	bindingFailure = nil
	nodes = nil
	r.ID = "binding-node-inventory"
	_, err = s.Gate(t.Context(), r)
	if err == nil || publicerr.Classify(err).Code() != publicerr.Unavailable || !strings.Contains(publicerr.Classify(err).Reason(), "node inventory") {
		t.Fatal("missing bound-node evidence admitted or misclassified", err)
	}

}

func assertBoundPushRefusal(t *testing.T, err error) {
	t.Helper()
	if err == nil || !publicerr.Permanent(err) {
		t.Fatal("conflicting bindings admitted", err)
	}
	raw, marshalErr := json.Marshal(publicerr.Classify(err))
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	for _, want := range []string{"cache-volume", "artifacts-volume", "node-a", "node-b", "bound volumes have no fitting node"} {
		if !strings.Contains(err.Error(), want) || !strings.Contains(string(raw), want) {
			t.Fatal("push/API lost binding cause", want, err, string(raw))
		}
	}
}

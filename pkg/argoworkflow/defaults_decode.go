package argoworkflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"reflect"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/argoproj/argo-workflows/v4/util/template"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
)

// The pinned controller decodes over authored list elements, retaining omitted
// fields by index. Refuse when that execution differs from the inspected merge.
func (g *graph) checkDefaultsDecode(authored, effective *wf.Template, path string) {
	if g.workflow.Spec.TemplateDefaults == nil {
		return
	}
	base, err := controllerDefaults(g.ctx, g.workflow.Spec)
	if err == nil && base != nil {
		effective, err = defaults.Template(base, authored)
	}
	if err != nil {
		g.refuse(path, "native")
		return
	}
	raw, err := json.Marshal(effective)
	native := authored.DeepCopy()
	if err == nil {
		err = json.Unmarshal(raw, native)
	}
	native.SetType(authored.GetType())
	after, encodeErr := json.Marshal(native)
	if errors.Join(err, encodeErr) != nil {
		g.refuse(path, "native")
		return
	}
	var want, got any
	if err := errors.Join(json.Unmarshal(raw, &want), json.Unmarshal(after, &got)); err != nil {
		g.refuse(path, "native")
		return
	}
	if list := defaultsDecodeDifference(want, got, ""); list != "" {
		g.refuse(path+list, "defaults_decode")
	}
}

// The controller substitutes workflow parameters in the defaults before merging;
// a value that becomes empty is omitted like any other. Nil means no change.
func controllerDefaults(ctx context.Context, spec wf.WorkflowSpec) (*wf.Template, error) {
	raw, err := json.Marshal(spec.TemplateDefaults)
	if err != nil || !bytes.Contains(raw, []byte("{{")) {
		return nil, err
	}
	values := map[string]any{}
	for _, p := range spec.Arguments.Parameters {
		if p.Value != nil {
			values["workflow.parameters."+p.Name] = p.Value.String()
		}
	}
	ctx = logging.WithLogger(ctx, logging.NewSlogLoggerCustom(logging.Error, logging.Text, io.Discard))
	text, err := template.Replace(ctx, string(raw), values, true)
	if err != nil {
		return nil, err
	}
	var out wf.Template
	return &out, json.Unmarshal([]byte(text), &out)
}

// Stop at the containing list rather than printing values, including secrets.
func defaultsDecodeDifference(want, got any, path string) string {
	if reflect.DeepEqual(want, got) {
		return ""
	}
	a, aMap := want.(map[string]any)
	b, bMap := got.(map[string]any)
	if !aMap || !bMap {
		return path
	}
	keys := maps.Clone(a)
	maps.Copy(keys, b)
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if difference := defaultsDecodeDifference(a[key], b[key], path+"."+key); difference != "" {
			return difference
		}
	}
	return path
}

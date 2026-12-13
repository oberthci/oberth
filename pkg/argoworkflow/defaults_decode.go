package argoworkflow

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

// The pinned controller decodes over authored list elements, retaining omitted
// fields by index. Refuse when that execution differs from the inspected merge.
func (g *graph) checkDefaultsDecode(authored, effective *wf.Template, path string) {
	if g.workflow.Spec.TemplateDefaults == nil {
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

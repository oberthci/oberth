package argoworkflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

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
	base, err := g.controllerBase()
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
		f := finding(path+list, "defaults_decode")
		if key := missingListKey(authored, want, list); key != "" {
			f.Remedy = "Name all inherited entries, including " + key + ", or move this list out of templateDefaults."
		}
		g.findings = append(g.findings, f)
	}
}

// Evaluated once per graph, because pushed expressions can be expensive.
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
	ctx = logging.WithLogger(ctx, silentNativeLogger())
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

var safeListKey = regexp.MustCompile(`^[a-zA-Z0-9_./-]{1,36}$`)

// Only show a short literal list identity, never an entry's value or source.
func missingListKey(authored *wf.Template, merged any, path string) string {
	raw, err := json.Marshal(authored)
	var own any
	if err != nil || json.Unmarshal(raw, &own) != nil {
		return ""
	}
	key := "name"
	for field := range strings.SplitSeq(strings.TrimPrefix(path, "."), ".") {
		a, _ := own.(map[string]any)
		b, _ := merged.(map[string]any)
		own, merged = a[field], b[field]
		switch field {
		case "volumeMounts":
			key = "mountPath"
		case "ports":
			key = "containerPort"
		}
	}
	entries, _ := own.([]any)
	seen := map[string]bool{}
	for _, entry := range entries {
		item, _ := entry.(map[string]any)
		seen[fmt.Sprint(item[key])] = true
	}
	effective, _ := merged.([]any)
	for _, entry := range effective {
		item, _ := entry.(map[string]any)
		name := fmt.Sprint(item[key])
		if !seen[name] && safeListKey.MatchString(name) {
			return name
		}
	}
	return ""
}

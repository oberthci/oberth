package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/publicerr"
)

// Native location selection follows argument substitution. Frozen hold patches
// require literal locations, including non-plugin archive fallback dependencies.
func holdLiteralLocations(ctx context.Context, leaf nativeLeaf) (*wf.Template, error) {
	// Keep authored source declarations intact for binding validation. Only
	// this copy supplies the native plugin and archive-fallback inventory.
	t := leaf.template.DeepCopy()
	name := t.Name
	if name == "" {
		name = leaf.key
	}
	if err := holdLiteralLocation(name, "archive", t.ArchiveLocation, leaf.issued); err != nil {
		return nil, err
	}
	for _, group := range []struct {
		name      string
		artifacts wf.Artifacts
	}{{"inputs", t.Inputs.Artifacts}, {"outputs", t.Outputs.Artifacts}} {
		for i := range group.artifacts {
			artifact := &group.artifacts[i]
			if err := holdLiteralLocation(name, group.name+"."+artifact.Name, &artifact.ArtifactLocation, leaf.issued); err != nil {
				return nil, err
			}
		}
	}
	if leaf.workflow != nil || leaf.inputs != nil {
		if err := holdInvocationLocations(ctx, leaf, t, name); err != nil {
			return nil, err
		}
	}
	return t, nil
}

func holdInvocationLocations(ctx context.Context, leaf nativeLeaf, inventory *wf.Template, name string) error {
	var unknown []int
	for i := range inventory.Inputs.Artifacts {
		input := &inventory.Inputs.Artifacts[i]
		location, known, err := holdInvocationLocation(leaf, name, input.Name)
		if err != nil {
			return err
		}
		if !known {
			unknown = append(unknown, i)
			input.ArtifactLocation = wf.ArtifactLocation{}
		} else {
			input.ArtifactLocation = *location
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	complete := inventory.DeepCopy()
	for _, i := range unknown {
		complete.Inputs.Artifacts[i].ArtifactLocation = wf.ArtifactLocation{Raw: &wf.RawArtifact{}}
	}
	low, high := leaf, leaf
	low.template, high.template = inventory, complete
	// Input uncertainty matters only if it can change native plugin containers.
	// Compare both completeness bounds through the same native inventory path.
	if !slices.Equal(holdNativePlugins(ctx, low), holdNativePlugins(ctx, high)) {
		return holdInputInventoryRefusal(name, inventory.Inputs.Artifacts[unknown[0]].Name)
	}
	return nil
}

func holdInvocationLocation(leaf nativeLeaf, template, artifact string) (*wf.ArtifactLocation, bool, error) {
	locations := leaf.inputs[artifact]
	var selected *wf.ArtifactLocation
	stable := len(locations) > 0
	for _, location := range locations {
		if location == nil {
			stable = false
			continue
		}
		literal := location.DeepCopy()
		if err := holdLiteralLocation(template, "inputs."+artifact, literal, leaf.issued); err != nil {
			return nil, false, err
		}
		if selected != nil && selected.HasLocation() != literal.HasLocation() {
			stable = false
		}
		selected = literal
	}
	return selected, stable, nil
}

func holdInputInventoryRefusal(template, artifact string) error {
	refusal := publicerr.New(publicerr.InvalidInput, "Hold input location is unresolved.", "Use one literal parent input location for the named artifact.", nil)
	refusal.Context = []string{fmt.Sprintf("Template %q, artifact %q.", template, artifact)}
	return refusal
}

func holdLiteralLocation(template, artifact string, location *wf.ArtifactLocation, issued map[string]string) error {
	raw, err := json.Marshal(location)
	if err != nil {
		return limited()
	}
	if !bytes.Contains(raw, []byte("{{")) {
		return nil
	}
	var fields any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&fields); err != nil {
		return limited()
	}
	fields = holdIssuedLocation(fields, issued)
	field := holdExpressionField(fields, "")
	if field == "" {
		raw, err = json.Marshal(fields)
		if err != nil || json.Unmarshal(raw, location) != nil {
			return limited()
		}
		return nil
	}
	refusal := publicerr.New(publicerr.InvalidInput, "Hold needs literal artifact locations.", "Use literal values in the named field.", nil)
	refusal.Context = []string{fmt.Sprintf("Template %q, artifact %q, field %s.", template, artifact, field)}
	return refusal
}

// Whole-field tokens only: no expression parser, interpolation or authored
// parameter lookup. The issuer enumerates the tokens it actually supplied.
func holdIssuedLocation(value any, issued map[string]string) any {
	switch v := value.(type) {
	case string:
		if literal, ok := issued[v]; ok {
			return literal
		}
	case map[string]any:
		for key, item := range v {
			v[key] = holdIssuedLocation(item, issued)
		}
	case []any:
		for i, item := range v {
			v[i] = holdIssuedLocation(item, issued)
		}
	}
	return value
}

// Walk the native JSON shape so every location backend and nested field shares
// the same rule. Sorted keys make the first reported field deterministic.
func holdExpressionField(value any, path string) string {
	switch value := value.(type) {
	case string:
		if strings.Contains(value, "{{") {
			return path
		}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(value)) {
			if field := holdExpressionField(value[key], strings.TrimPrefix(path+"."+key, ".")); field != "" {
				return field
			}
		}
	case []any:
		for i, item := range value {
			if field := holdExpressionField(item, fmt.Sprintf("%s[%d]", path, i)); field != "" {
				return field
			}
		}
	}
	return ""
}

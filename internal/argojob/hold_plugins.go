package argojob

import (
	"bytes"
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
func holdLiteralLocations(leaf nativeLeaf) error {
	t := leaf.template
	name := t.Name
	if name == "" {
		name = leaf.key
	}
	if err := holdLiteralLocation(name, "archive", t.ArchiveLocation); err != nil {
		return err
	}
	for _, group := range []struct {
		name      string
		artifacts wf.Artifacts
	}{{"inputs", t.Inputs.Artifacts}, {"outputs", t.Outputs.Artifacts}} {
		for _, artifact := range group.artifacts {
			if err := holdLiteralLocation(name, group.name+"."+artifact.Name, &artifact.ArtifactLocation); err != nil {
				return err
			}
		}
	}
	return nil
}

func holdLiteralLocation(template, artifact string, location *wf.ArtifactLocation) error {
	raw, err := json.Marshal(location)
	if err != nil {
		return limited()
	}
	if !bytes.Contains(raw, []byte("{{")) {
		return nil
	}
	var fields any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return limited()
	}
	refusal := publicerr.New(publicerr.InvalidInput, "Hold needs literal artifact locations.", "Use literal values in the named field.", nil)
	refusal.Context = []string{fmt.Sprintf("Template %q, artifact %q, field %s.", template, artifact, holdExpressionField(fields, ""))}
	return refusal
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

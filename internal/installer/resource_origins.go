package installer

import (
	"encoding/json"
	"reflect"
	"strings"

	"helm.sh/helm/v3/pkg/chart"
)

func resourceChartValues(ch *chart.Chart, defaults, overrides map[string]any) (map[string]any, error) {
	values := merge(defaults, overrides)
	origins, err := declaredChartValues(ch, map[string]any{"resourceOrigins": resourceOrigins(values, ch.Values, overrides)})
	if err != nil {
		return nil, err
	}
	delete(values, "resourceOrigins")
	return merge(values, origins), nil
}

// Native Helm Config contains rendered defaults too. Keep resource provenance
// separately so those fields do not become overrides or enter runtime status.
func resourceOrigins(values, defaults, explicit map[string]any) map[string]any {
	origins := inheritedResourceOrigins(values)
	visitResourceFields(values, func(path string, value any) {
		if origins[path] != "" {
			return
		}
		origin := "default"
		if explicit != nil {
			if selected, ok := resourceField(explicit, path); ok && selected != nil {
				origin = "chosen"
			}
		} else if before, _ := resourceField(defaults, path); !reflect.DeepEqual(value, before) {
			origin = "chosen"
		}
		origins[path] = origin
	})
	return resourceOriginValues(origins)
}

func inheritedResourceOrigins(values map[string]any) map[string]string {
	raw, _ := json.Marshal(values["resourceOrigins"])
	origins := map[string]string{}
	_ = json.Unmarshal(raw, &origins)
	if origins == nil {
		origins = map[string]string{}
	}
	return origins
}

func resourceOriginValues(origins map[string]string) map[string]any {
	result := map[string]any{}
	for path, origin := range origins {
		result[path] = origin
	}
	return result
}

func resourceChoiceOrigins(c Choices, stored map[string]any) map[string]any {
	origins := inheritedResourceOrigins(stored)
	if c.replaceValues {
		clear(origins)
	}
	markResourceChoices(origins, c.Values)
	return resourceOriginValues(origins)
}

func markResourceChoices(origins map[string]string, selected map[string]any) {
	visitResourceFields(selected, func(path string, value any) {
		origin := "chosen"
		if value == nil {
			origin = "default"
		}
		for saved := range origins {
			if strings.HasPrefix(saved, path+".") {
				origins[saved] = origin
			}
		}
		origins[path] = origin
	})
}

func resourceOperatorValues(values map[string]any, origins map[string]string) map[string]any {
	result := copyValues(values)
	visitResourceFields(result, func(path string, _ any) {
		if origins[path] != "default" {
			return
		}
		parts := strings.Split(path, ".")
		parent, _ := resourceField(result, strings.Join(parts[:len(parts)-1], "."))
		if object, ok := parent.(map[string]any); ok {
			delete(object, parts[len(parts)-1])
		}
	})
	return result
}

func resourceField(values map[string]any, path string) (any, bool) {
	var value any = values
	for _, name := range strings.Split(path, ".") {
		object, _ := value.(map[string]any)
		var present bool
		value, present = object[name]
		if !present {
			return nil, false
		}
	}
	return value, true
}

func visitResourceFields(values map[string]any, visit func(string, any)) {
	for _, path := range []string{"resources", "argoNative.controller.resources", "argoNative.executor.resources", "storeNative.server.resources"} {
		if value, ok := resourceField(values, path); ok {
			visitResourceObject(value, path, visit)
		}
	}
}

func visitResourceObject(value any, path string, visit func(string, any)) {
	if object, ok := value.(map[string]any); ok {
		for name, child := range object {
			visitResourceObject(child, path+"."+name, visit)
		}
	} else {
		visit(path, value)
	}
}

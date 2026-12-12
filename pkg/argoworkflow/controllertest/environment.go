package controllertest

import (
	"os"
	"strings"
)

// Environment keeps host tooling but removes the enclosing Oberth step's
// runtime bindings. Fixtures supply their own bindings after this boundary.
// The namespace requirement belongs to the test gate, not to the outer step.
func Environment(values ...string) []string {
	var environment []string
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		if !strings.HasPrefix(key, "OBERTH_") || key == "OBERTH_REQUIRE_HOLD_NAMESPACES" {
			environment = append(environment, value)
		}
	}
	return append(environment, values...)
}

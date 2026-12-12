package argojob

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// The Pod supplies filesystem mounts; the hold process needs no mount or user
// namespace privileges. Execute the real entry, socket, source binding and
// command-start receipt against the composed fixture's private directories.
func TestComposedWrappedSecretProcess(t *testing.T) {
	root := os.Getenv("OBERTH_COMPOSE_HOLD_ROOT")
	if root == "" {
		return
	}
	var argv []string
	if err := json.Unmarshal([]byte(os.Getenv("OBERTH_COMPOSE_HOLD_ARGV")), &argv); err != nil {
		t.Fatal(err)
	}
	source, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	environment := slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "OBERTH_COMPOSE_HOLD_") })
	os.Clearenv()
	for _, value := range environment {
		key, value, _ := strings.Cut(value, "=")
		if err := os.Setenv(key, value); err != nil {
			t.Fatal(err)
		}
	}
	runtime := holdRuntime{root: root, sourceRoot: source, listen: bindHoldSocket}
	os.Exit(holdEntry(t.Context(), argv, HoldIO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}, runtime))
}

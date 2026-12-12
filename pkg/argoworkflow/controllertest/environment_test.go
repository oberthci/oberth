package controllertest

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestNativeFixtureEnvironment(t *testing.T) {
	for _, key := range []string{"OBERTH_HOLD_SOURCE", "OBERTH_HOLD_INPUTS", "OBERTH_HOLD_PATCH_ONLY", "OBERTH_SECRETSTORE_CONFIG", "OBERTH_SECRETS_DIR", "OBERTH_FINAL_RETRY_PROCESS", "OBERTH_SOURCE_ROOT"} {
		t.Setenv(key, "outer-step")
	}
	t.Setenv("OBERTH_REQUIRE_HOLD_NAMESPACES", "1")
	t.Setenv("GOTMPDIR", t.TempDir())
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fixture := &Fixture{result: func() (string, error) { return self, nil }}
	command := fixture.Command(t.Context(), t, "-test.run=^TestNativeFixtureEnvironmentChild$")
	command.Dir = ""
	command.Env = append(command.Env, "OBERTH_FIXTURE_ENV_CHILD=1")
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "PASS") {
		t.Fatalf("outer step leaked into native fixture: %v\n%s", err, output)
	}
	if got := Environment("OBERTH_HOLD_SOURCE=fixture"); !slices.Contains(got, "OBERTH_HOLD_SOURCE=fixture") || slices.Contains(got, "OBERTH_HOLD_SOURCE=outer-step") {
		t.Fatal("explicit fixture binding was lost or inherited")
	}
}

func TestNativeFixtureEnvironmentChild(t *testing.T) {
	if os.Getenv("OBERTH_FIXTURE_ENV_CHILD") != "1" {
		return
	}
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		if strings.HasPrefix(key, "OBERTH_") && key != "OBERTH_FIXTURE_ENV_CHILD" && key != "OBERTH_REQUIRE_HOLD_NAMESPACES" {
			t.Errorf("inherited runtime binding: %s", key)
		}
	}
	if os.Getenv("OBERTH_REQUIRE_HOLD_NAMESPACES") != "1" || os.Getenv("GOTMPDIR") == "" {
		t.Fatal("test gate or host tooling environment was lost")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatal(err)
	}
}

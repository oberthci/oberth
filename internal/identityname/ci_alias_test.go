package identityname

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/reponame"
	"k8s.io/apimachinery/pkg/util/validation"
)

func TestCITierCannotAliasRelease(t *testing.T) {
	key := Key{Repository: "ci/ci/" + strings.Repeat("ci-", 12) + "widget", File: ".oberth/release.yaml", Step: "publish"}
	if _, err := reponame.ParseRepository(key.Repository); err != nil {
		t.Fatal("invalid fixture", err)
	}
	for _, kinds := range [][]Kind{{Pipeline, PipelineCI}, {Step, StepCI}} {
		t.Run(string(kinds[0]), func(t *testing.T) {
			assertDistinctIdentityKinds(t, key, kinds, map[string]Key{})
		})
	}
}

func TestRepeatedCINamesKeepAllKindsDistinct(t *testing.T) {
	seen := map[string]Key{}
	for _, upstream := range []string{"ci", "ci-ci", "CI", "ci-", "cici", "forge"} {
		for _, organization := range []string{"ci", "ci-ci", "team"} {
			for count := 0; count <= 64; count++ {
				repeated := strings.Repeat("ci-", count)
				key := Key{Repository: upstream + "/" + organization + "/" + repeated + "widget", File: ".oberth/" + repeated + "build.yaml", Step: repeated + "publish"}
				assertDistinctIdentityKinds(t, key, []Kind{Pipeline, PipelineCI, Step, StepCI, StepCIDefault}, seen)
			}
		}
	}
}

func assertDistinctIdentityKinds(t *testing.T, key Key, kinds []Kind, seen map[string]Key) {
	t.Helper()
	for _, kind := range kinds {
		input := key
		if kind == Pipeline || kind == PipelineCI {
			input.File, input.Step = "", ""
		}
		name, err := Name(input, kind)
		if err != nil {
			t.Fatal(err)
		}
		if problems := validation.IsDNS1123Label(name); len(problems) != 0 {
			t.Fatalf("%s: %q is not a bounded DNS label: %v", kind, name, problems)
		}
		if previous, exists := seen[name]; exists {
			t.Fatalf("%s for %+v aliases %+v: %s", kind, input, previous, name)
		}
		seen[name] = input
	}
}

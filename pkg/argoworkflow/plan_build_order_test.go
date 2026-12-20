package argoworkflow

import (
	"github.com/oberthci/oberth/internal/admissioncontract"
	"os"
	"slices"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"sigs.k8s.io/yaml"
)

func TestOwnBuildPlanExecutionLevels(t *testing.T) {
	raw, err := os.ReadFile("../../.oberth/build.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var w wf.Workflow
	if err := yaml.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	p, err := planFixture(t.Context(), &w, admissionFixture{})
	if err != nil {
		t.Fatal(err)
	}
	levels := []string{
		"cache-warm", "prepare-base", "compile-go store-check release-bytes-build",
		"compile-browser gitcache-0 plans policy-names-pass lint-and-guards-pass",
		"browser-ui-0 browser-go browser-ui-1 workflow-0 installer-0 installer-1 installer-2 installer-3 support-0 argojob-0 argojob-1 core-0 python cli-0 cli-1 cli-2 cli-3 cli-4 cli-5 cli-6 cli-7 store-0 store-1 store-2 store-3 store-4 store-5 service-0 service-1 service-2 release-0", "cache-save",
	}
	offset, previous := 0, 0
	for _, level := range levels {
		names := strings.Fields(level)
		assertOwnBuildLevel(t, p.Entries[offset:min(offset+len(names), len(p.Entries))], names, previous)
		previous = p.Entries[offset].ParallelGroup
		offset += len(names)
	}
	if !p.Exact || offset != len(p.Entries) {
		t.Fatal(p)
	}
}

func assertOwnBuildLevel(t *testing.T, entries []admissioncontract.PlanEntry, want []string, previous int) {
	t.Helper()
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, want) {
		t.Fatalf("got level %q want %q", names, want)
	}
	group := entries[0].ParallelGroup
	if (len(want) > 1) != (group > 0) || group > 0 && group == previous {
		t.Fatalf("level %q group %d", want, group)
	}
	for _, e := range entries {
		if e.ParallelGroup != group {
			t.Fatalf("level %q splits at %s", want, e.Path)
		}
	}
}

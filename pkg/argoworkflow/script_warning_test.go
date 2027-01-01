package argoworkflow

import (
	"context"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/sourcecontract"
	core "k8s.io/api/core/v1"
)

func TestCommittedScriptArguments(t *testing.T) {
	for _, tc := range []struct {
		cmd, args   []string
		path, where string
		direct      bool
	}{
		{[]string{"./start"}, nil, "demo/start", "c.command[0]", true},
		{[]string{"/usr/bin/python3", "-u"}, []string{"../journey.py"}, "journey.py", "c.args[0]", false},
		{[]string{"bash", "run.sh"}, nil, "demo/run.sh", "c.command[1]", false},
		{[]string{"sh", "-ec"}, []string{"echo running"}, "", "", false},
		{[]string{"python3", "-m", "unittest"}, nil, "", "", false},
		{[]string{"bash", "/tmp/helper.sh"}, nil, "", "", false},
		{[]string{"../../external"}, nil, "", "", false},
		{[]string{"python3", "{{inputs.parameters.script}}"}, nil, "", "", false},
		{[]string{"go", "test", "./..."}, nil, "", "", false},
	} {
		use, ok := containerScript(&core.Container{WorkingDir: "/work/src/demo", Command: tc.cmd, Args: tc.args}, "c")
		if ok != (tc.path != "") || use.file != tc.path || use.where != tc.where || use.direct != tc.direct {
			t.Error(tc, use, ok)
		}
	}
}

func TestScriptWarningNeedsModeEvidenceAndMainSource(t *testing.T) {
	for _, tc := range []struct {
		name  string
		modes map[string]uint32
		warn  bool
	}{
		{"unavailable", nil, false}, {"executable", map[string]uint32{"demo.sh": 0o100755}, false},
		{"absent", map[string]uint32{}, true}, {"no source", map[string]uint32{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := sourceWorkflow()
			if tc.name == "no source" {
				w = simpleWorkflow()
			}
			w.Spec.Templates[0].Container.Command = []string{"./demo.sh"}
			r := requestFor(t, w)
			hooks := sourceHooks(sourcecontract.Binding{Template: "main", Artifact: "source", Path: "/work/src", Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}, RepositoryID: 1, Revision: r.SourceReceipt.Revision})
			hooks.SourceModes = func(_ context.Context, paths []string) map[string]uint32 {
				if tc.name == "no source" || !slices.Equal(paths, []string{"demo.sh"}) {
					t.Fatal(paths)
				}
				return tc.modes
			}
			result, err := prepareFixture(t.Context(), r, submitPolicy(), hooks)
			if err != nil {
				t.Fatal(err)
			}
			found := slices.ContainsFunc(result.View().Findings, func(f admissioncontract.Finding) bool {
				return f.Advisory && f.Code == "script_missing"
			})
			if found != tc.warn {
				t.Fatal(result.View().Findings)
			}
		})
	}
}

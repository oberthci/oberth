package main

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/testwait"
)

func workflowCheckFixture(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"check_go.py", "ci_artifacts.py", "git_fixtures.py", "rw_gate.py", "ci-inputs.sh", "ci-prepare.sh", "ci-shards.json", "ci-test-weights.json"} {
		copyFile(t, "../../hack/"+name, filepath.Join(dir, "hack/"+name))
	}
	// This fixture proves dispatch and artifact selection. PreparedGit's
	// offline integration test runs the real floor lane and its native tests.
	writeFixtureCommand(t, filepath.Join(dir, "hack/git-floor.sh"), `"$OBERTH_TEST_GIT_FIXTURES/2.51.0/bin/git" --version > "$SHARD_CALLS_FILE.floor"
`)
	writeFixtureCommand(t, filepath.Join(dir, "bin/test2json"), `exec '`+fixtureExecutable(t, "python3")+`' -I "$FIXTURE_ROOT/hack/check-go-fixture.py" tool test2json "$@"
`)

	file := filepath.Join(dir, "bin/python3")
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	body = []byte(strings.Replace(string(body), "exit 0", `case "$*" in
 *hack/git_fixtures.py*stage*) while [ "$1" != stage ]; do shift; done; shift; fixture_output=$1; exec '`+fixtureExecutable(t, "python3")+`' -I "$FIXTURE_ROOT/hack/copy-git-fixtures.py" "$fixture_output";;
 *hack/check_go.py*|*hack/ci_artifacts.py*|*hack/git_fixtures.py*) exec '`+fixtureExecutable(t, "python3")+`' -I "$@";;
esac
exit 0`, 1))
	if err := testwait.WriteExecutable(file, body, 0700); err != nil {
		t.Fatal(err)
	}
	// Script-dispatch tests copy the already qualified bundle; preparation's
	// real download/build and offline native execution have their own tests.
	if err := os.WriteFile(filepath.Join(dir, "hack/copy-git-fixtures.py"), []byte(workflowPreparedGit), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hack/check-go-fixture.py"), []byte(workflowCheckGo), 0600); err != nil {
		t.Fatal(err)
	}
}

func executeCIShardGroup(t *testing.T, wf *wfv1.Workflow, parent wfv1.DAGTask) {
	t.Helper()
	if parent.Depends != "prepare-base.Succeeded" {
		t.Fatal("race tests lost their base predecessor")
	}
	group := wf.GetTemplateByName(parent.Template)
	t.Run("wrong-base-pin", func(t *testing.T) { prepareCIShardGroup(t, wf, true) })
	values := prepareCIShardGroup(t, wf, false)
	executed, ordering := 0, false
	for _, task := range group.DAG.Tasks {
		// CheckFlow covers the separate plans, Python and vet lane dispatch.
		if task.Name == "plans" || task.Name == "python" || task.Name == "vet" || strings.HasPrefix(task.Name, "browser-") || strings.HasPrefix(task.Name, "compile-") {
			continue
		}
		executed++
		ordering = ordering || task.Name == "workflow-0"
		t.Run(task.Name, func(t *testing.T) { executeCIShardStep(t, wf, task, values) })
	}
	if executed < 2 || !ordering {
		t.Fatal("written scripts must exercise Go and ordering lanes")
	}
}

func prepareCIShardGroup(t *testing.T, wf *wfv1.Workflow, broken bool) map[string]string {
	t.Helper()
	dir := workflowFixture(t)
	values := workflowValues(dir)
	if !broken {
		// The compile fixture copies qualified inputs instead of rebuilding them.
		command := exec.CommandContext(t.Context(), fixtureExecutable(t, "python3"), "-B", "-I", "../../hack/git_fixtures.py", "check")
		preparedGit, err := command.CombinedOutput()
		if err != nil {
			t.Fatal("host prepared Git fixtures unavailable", err, string(preparedGit))
		}
		values["WORKFLOW_GIT_FIXTURES"] = strings.TrimSpace(string(preparedGit))
	}
	private := t.TempDir()
	values["GOTMPDIR"], values["TMPDIR"] = private, private
	values["BUILD_LOG"] = filepath.Join(private, "build.log")
	values["CHECK_ARTIFACTS"] = filepath.Join(private, "logs")
	values["CI_PREPARED"] = filepath.Join(private, "compiled")
	configureBaseFixture(t, dir)
	if output, err := executeWorkflowTemplate(t, wf, wf.GetTemplateByName("prepare-base"), values); err != nil {
		t.Fatal("written base predecessor failed", err, string(output))
	}
	if broken {
		if err := os.WriteFile(filepath.Join(dir, ".oberth/pins/base-image.digest"), []byte("sha256:"+strings.Repeat("0", 64)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	output, err := executeWorkflowTemplate(t, wf, wf.GetTemplateByName("go-prepare"), values)
	if broken {
		if err == nil {
			t.Fatal("bad base pin reached race tests", string(output))
		}
		if !strings.Contains(string(output), "Prepared base index does not match the source pin.") {
			t.Fatal("compilation failed outside the base pin check", string(output))
		}
		if _, statErr := os.Stat(values["CI_PREPARED"]); !os.IsNotExist(statErr) {
			t.Fatal("failed compilation published its handoff", statErr)
		}
		return nil
	}
	if err != nil {
		t.Fatal("written compilation predecessor failed", err, string(output))
	}
	return values
}

func executeCIShardStep(t *testing.T, wf *wfv1.Workflow, task wfv1.DAGTask, prepared map[string]string) {
	t.Helper()
	values := maps.Clone(prepared)
	private := t.TempDir()
	values["CI_SHARD"] = task.Arguments.Parameters[0].Value.String()
	values["GOTMPDIR"], values["TMPDIR"] = private, private
	values["BUILD_LOG"] = filepath.Join(private, "build.log")
	values["CHECK_ARTIFACTS"] = filepath.Join(private, "logs")
	values["SHARD_CALLS_FILE"] = filepath.Join(private, "shard-calls.jsonl")
	output, err := executeWorkflowTemplate(t, wf, wf.GetTemplateByName(task.Template), values)
	if err != nil {
		t.Fatal("written shard script failed", err, string(output))
	}
	assertTestsUsePreparedGit(t, values["SHARD_CALLS_FILE"], task.Name, private)
	if task.Name == "workflow-0" {
		floor, err := os.ReadFile(values["SHARD_CALLS_FILE"] + ".floor")
		if err != nil || strings.TrimSpace(string(floor)) != "git version 2.51.0" {
			t.Fatal("workflow did not dispatch the prepared floor Git", err, string(floor))
		}
	}
	if _, err := os.Stat(values["BUILD_LOG"]); !os.IsNotExist(err) {
		t.Fatal("unchanged-source consumer rebuilt its product or base helper", err)
	}
}

const workflowCheckGo = `import json, os, re, sys
from pathlib import Path
args = sys.argv[1:]
root = Path(os.environ['FIXTURE_ROOT']).resolve()
module = 'github.com/oberthci/oberth/'
weights = json.loads((root/'hack/ci-test-weights.json').read_text())
def test_names(package):
    return ['TestWorkflowFixture'+str(i) for i in range(64)] + sorted(weights.get(package.removeprefix(module), {}))

if args == ['list', './...'] or args[:3] == ['list', '-race', '-json=ImportPath,TestGoFiles,XTestGoFiles']:
    plan = json.loads((root/'hack/ci-shards.json').read_text())
    for item in plan.values():
        for p in item['packages']: (root/p).mkdir(parents=True, exist_ok=True)
    for item in plan.values():
        for p in item['packages']:
            print(json.dumps({'ImportPath':module+p,'TestGoFiles':['fixture_test.go']}) if '-race' in args else module+p)
elif args[:2] == ['run', '-race']:
    binary = Path(args[-1])/'oberth-fixture.test'
    binary.write_text("#!/bin/sh\nprintf '%s\\n' " + ' '.join(test_names(str(Path.cwd().relative_to(root)))) + "\n")
    binary.chmod(0o700)
    print(json.dumps({'binary':str(binary),'GOFLAGS':os.environ.get('GOFLAGS','')}))
elif args[:3] == ['run', './hack/checkfixture/main.go', '--controller']:
    binary = Path(args[-1])/'controller.test'
    binary.write_text("#!/bin/sh\nexit 0\n")
    binary.chmod(0o700)
    print(json.dumps({'binary':str(binary)}))
elif args[:1] == ['test'] and '-c' in args:
    assert '-race' in args, args
    output = args.index('-o')+1
    target = Path(args[output])
    for package in args[output+1:]:
        binary = target/(package.rsplit('/',1)[1]+'.test') if target.is_dir() else target
        binary.write_text("#!/bin/sh\nprintf '%s\\n' " + ' '.join(test_names(package)) + "\n")
        binary.chmod(0o700)
elif '-list=.' in args:
    for package in args[args.index('-list=.')+1:]:
        for name in test_names(package):
            print(json.dumps({'Package':package,'Output':name+'\n'}))
else:
    if args[:2] == ['tool', 'test2json']:
        assert '-test.count=1' in args, args
        package, pattern = args[args.index('-p')+1], next(a.split('=',1)[1] for a in args if a.startswith('-test.run='))
    else:
        assert '-race' in args and '-count=1' in args, args
        package = module+'test/ordering' if args[:3] == ['-C','test/ordering','test'] else args[-1]
        pattern = next((a.split('=',1)[1] for a in args if a.startswith('-run=')), '.')
    for name in test_names(package):
        if re.search(pattern, name):
            for action in ['run','pass']:
                print(json.dumps({'Action':action,'Package':package,'Test':name}))
    with Path(os.environ['SHARD_CALLS_FILE']).open('a') as log:
        log.write(json.dumps({'Shard':os.environ.get('CI_SHARD',''),'Git':os.environ.get('OBERTH_TEST_GIT',''),'Args':args})+'\n')
    print(json.dumps({'Action':'pass','Package':package,'Elapsed':0.01}))
`

const workflowPreparedGit = `import os, shutil, sys
sys.dont_write_bytecode = True
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
import git_fixtures
source = git_fixtures.check(os.environ["WORKFLOW_GIT_FIXTURES"])
shutil.copytree(source, sys.argv[1])
git_fixtures.check(sys.argv[1])
`

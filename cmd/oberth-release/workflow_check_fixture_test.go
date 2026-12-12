package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	wfv1 "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

func workflowCheckFixture(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"check_go.py", "ci-shards.json"} {
		copyFile(t, "../../hack/"+name, filepath.Join(dir, "hack/"+name))
	}
	file := filepath.Join(dir, "bin/python3")
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	body = []byte(strings.Replace(string(body), "exit 0", "case \"$*\" in *hack/check_go.py*) exec '"+fixtureExecutable(t, "python3")+"' -I \"$@\";; esac\nexit 0", 1))
	if err := os.WriteFile(file, body, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hack/check-go-fixture.py"), []byte(workflowCheckGo), 0600); err != nil {
		t.Fatal(err)
	}
}

func executeCIShardGroup(t *testing.T, wf *wfv1.Workflow, parent wfv1.DAGTask) {
	t.Helper()
	if parent.Depends != "prepare-tests.Succeeded" {
		t.Fatal("race tests lost their base predecessor")
	}
	group := wf.GetTemplateByName(parent.Template)
	executed, ordering := 0, false
	for _, task := range group.DAG.Tasks {
		// CheckFlow covers the separate plans, Python and vet lane dispatch.
		if task.Name == "plans" || task.Name == "python" || task.Name == "vet" {
			continue
		}
		executed++
		ordering = ordering || task.Name == "ordering"
		t.Run(task.Name, func(t *testing.T) {
			t.Run("pass", func(t *testing.T) { executeCIShardStep(t, wf, task, false) })
			t.Run("wrong-base-pin", func(t *testing.T) { executeCIShardStep(t, wf, task, true) })
		})
	}
	if executed < 2 || !ordering {
		t.Fatal("written scripts must exercise Go and ordering lanes")
	}
}

func executeCIShardStep(t *testing.T, wf *wfv1.Workflow, task wfv1.DAGTask, broken bool) {
	t.Helper()
	dir := workflowFixture(t)
	values := workflowValues(dir)
	values["CI_SHARD"] = task.Arguments.Parameters[0].Value.String()
	configureBaseFixture(t, dir)
	if output, err := executeWorkflowTemplate(t, wf, wf.GetTemplateByName("prepare-base"), values); err != nil {
		t.Fatal("written base predecessor failed", err, string(output))
	}
	// Distinct Pods have distinct /tmp mounts even when the path is identical.
	values["GOTMPDIR"] = filepath.Join(dir, "tmp/prepare-go")
	values["CI_SHARD"] = "prepare"
	if output, err := executeWorkflowTemplate(t, wf, wf.GetTemplateByName("go-shard"), values); err != nil {
		t.Fatal("written test preparation failed", err, string(output))
	}
	values["GOTMPDIR"] = filepath.Join(dir, "tmp/go")
	values["CI_SHARD"] = task.Arguments.Parameters[0].Value.String()
	if broken {
		if err := os.WriteFile(filepath.Join(dir, ".oberth/pins/base-image.digest"), []byte("sha256:"+strings.Repeat("0", 64)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	output, err := executeWorkflowTemplate(t, wf, wf.GetTemplateByName(task.Template), values)
	if broken {
		if err == nil {
			t.Fatal("bad base pin reached race tests", string(output))
		}
		if _, err := os.Stat(filepath.Join(dir, "shard-calls.jsonl")); !os.IsNotExist(err) {
			t.Fatal("tests ran before base refusal", err)
		}
		return
	}
	if err != nil {
		t.Fatal("written shard script failed", err, string(output))
	}
	assertTestsUseBaseGit(t, dir, task.Name)
}

const workflowCheckGo = `import json, os, re, sys
from pathlib import Path
args = sys.argv[1:]
root = Path(os.environ['FIXTURE_ROOT'])
module = 'github.com/oberthci/oberth/'
names = ['TestWorkflowFixture'+str(i) for i in range(64)]
if args == ['list', './...']:
    plan = json.loads((root/'hack/ci-shards.json').read_text())
    for item in plan.values():
        for p in item['packages']: (root/p).mkdir(parents=True, exist_ok=True)
    print('\n'.join(module+p for item in plan.values() for p in item['packages']))
elif args[:2] == ['run', '-race']:
    binary = Path(args[-1])/'oberth-fixture.test'
    binary.write_text("#!/bin/sh\nprintf '%s\\n' " + ' '.join(names) + "\n")
    binary.chmod(0o700)
    print(json.dumps({'binary':str(binary),'GOFLAGS':os.environ.get('GOFLAGS','')}))
elif '-c' in args:
    assert '-race' in args, args
    binary = Path(args[args.index('-o')+1])
    binary.write_text("#!/bin/sh\nprintf '%s\\n' " + ' '.join(names) + "\n")
    binary.chmod(0o700)
elif '-list=.' in args:
    for package in args[args.index('-list=.')+1:]:
        for name in names:
            print(json.dumps({'Package':package,'Output':name+'\n'}))
else:
    if args[:2] == ['tool', 'test2json']:
        assert '-test.count=1' in args, args
        package, pattern = args[args.index('-p')+1], next(a.split('=',1)[1] for a in args if a.startswith('-test.run='))
    else:
        assert '-race' in args and '-count=1' in args, args
        package = module+'test/ordering' if args[:3] == ['-C','test/ordering','test'] else args[-1]
        pattern = next((a.split('=',1)[1] for a in args if a.startswith('-run=')), '.')
    for name in names:
        if re.search(pattern, name):
            for action in ['run','pass']:
                print(json.dumps({'Action':action,'Package':package,'Test':name}))
    with (root/'shard-calls.jsonl').open('a') as log:
        log.write(json.dumps({'Shard':os.environ.get('CI_SHARD',''),'Git':os.environ.get('OBERTH_TEST_GIT','')})+'\n')
    print(json.dumps({'Action':'pass','Package':package,'Elapsed':0.01}))
`

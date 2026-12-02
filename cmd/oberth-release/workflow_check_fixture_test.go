package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func workflowCheckFixture(t *testing.T, dir string) {
	t.Helper()
	copyFile(t, "../../hack/check_go.py", filepath.Join(dir, "hack/check_go.py"))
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

const workflowCheckGo = `import json, os, sys
from pathlib import Path
args = sys.argv[1:]
root = Path(os.environ['FIXTURE_ROOT'])
module = 'github.com/oberthci/oberth/'
if args == ['list', './...']:
    print(module+'cmd/oberth', module+'internal/installer', module+'internal/workflowpolicy', sep='\n')
elif args[:2] == ['run', '-race']:
    binary = Path(args[-1])/'oberth-fixture.test'
    binary.write_text("#!/bin/sh\nprintf '%s\\n' TestWorkflowFixture\n")
    binary.chmod(0o700)
    print(json.dumps({'binary':str(binary),'GOFLAGS':os.environ.get('GOFLAGS','')}))
else:
    if args[:2] == ['tool', 'test2json']:
        assert '-test.count=1' in args and 'TestWorkflowFixture' in args[-1], args
        record, package = 'test-git-cli', module+'cmd/oberth'
        for action in ['run','pass']:
            print(json.dumps({'Action':action,'Package':package,'Test':'TestWorkflowFixture'}))
    else:
        assert '-race' in args and '-count=1' in args, args
        if args[:3] == ['-C','test/ordering','test']:
            record, package = 'ordering-test-git', module+'test/ordering'
        elif args[-1] == module+'internal/installer':
            record, package = 'test-git-installer', args[-1]
        else:
            assert args[-1] == module+'internal/workflowpolicy', args
            record, package = 'test-git', args[-1]
    (root/record).write_text(os.environ.get('OBERTH_TEST_GIT',''))
    print(json.dumps({'Action':'pass','Package':package,'Elapsed':0.01}))
`

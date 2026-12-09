package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestStaticEntrypointsRunTheSameChecks(t *testing.T) {
	for _, entry := range []string{"make", "script"} {
		t.Run(entry, func(t *testing.T) {
			dir := workflowFixture(t)
			log := filepath.Join(dir, "static.log")
			writeFixtureCommand(t, filepath.Join(dir, "bin/git"), "exit 0\n")
			writeFixtureCommand(t, filepath.Join(dir, "bin/go"), `case "$*" in
'env GOCACHE') printf '%s\n' "$PWD/.cache/go";;
'env GOVERSION') printf 'go1.26.10\n';;
*'version --short') . hack/gate-pins; printf '%s\n' "${LINT_VERSION#v}";;
*'run '*./...) echo lint >> "$STATIC_LOG";;
'test -count=1 -timeout=120s ./pkg/argoworkflow -run '*) echo examples >> "$STATIC_LOG";;
*) exit 98;; esac
`)
			writeFixtureCommand(t, filepath.Join(dir, "bin/python3"), `if [ "${1:-}" = -I ]; then shift; fi
case "$*" in
*'hack/tools/go_tool.py lint version --short') . hack/gate-pins; printf '%s\n' "${LINT_VERSION#v}";;
*'hack/tools/go_tool.py lint run --config .golangci.yml ./...') echo lint >> "$STATIC_LOG";;
'hack/guards/run.py') echo guards >> "$STATIC_LOG";;
'-m unittest discover -s hack -p test_ui.py') echo units >> "$STATIC_LOG";;
'-m unittest discover -s hack -p test_docs.py') echo docs >> "$STATIC_LOG";;
'hack/plans/parity.py --check') echo parity >> "$STATIC_LOG";;
*) exit 98;; esac
`)
			delivery, _ := staticPolicyFile(t, "present")
			command := exec.CommandContext(t.Context(), "make", "--no-print-directory", "static")
			if entry == "script" {
				command = exec.CommandContext(t.Context(), "bash", "hack/static.sh")
			}
			command.Dir = dir
			command.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"),
				"STATIC_LOG="+log, "OBERTH_SECRETS_DIR="+delivery, "BUILD_DEFAULT_REF=main",
				"GOLANGCI_LINT="+filepath.Join(dir, "hack/lint-tool.sh"))
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatal("static entry point failed", err, string(output))
			}
			body, err := os.ReadFile(log)
			if err != nil || string(body) != "lint\nguards\nunits\ndocs\nexamples\nparity\n" {
				t.Fatal("static entry point checks differ", err, string(body))
			}
		})
	}
}

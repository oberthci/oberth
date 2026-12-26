package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestStaticIndependentFailuresDoNotSuppressOtherChecks(t *testing.T) {
	w, err := argoworkflow.Decode(ownWorkflow(t, "build"))
	if err != nil {
		t.Fatal(err)
	}
	dir := workflowFixture(t)
	values := staticFixture(t, dir)
	values["OBERTH_SECRETS_DIR"], values["EXPECTED_NAMES"] = staticPolicyFile(t, "present")
	path := filepath.Join(dir, "bin/python3")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body = append(body, []byte(`
case "$*" in
 *'hack/tools/go_tool.py lint run '*) exit 17;;
 'hack/guards/run.py public') exit 19;;
 '-m unittest discover -s hack -p test_ui.py') exit 23;;
 'hack/plans/parity.py --check') exit 29;;
esac
`)...)
	if err := testwait.WriteExecutable(path, body, 0700); err != nil {
		t.Fatal(err)
	}
	output, err := executeWorkflowTemplate(t, w, w.GetTemplateByName("lint-and-guards-pass"), values)
	if err == nil {
		t.Fatal("independent failures passed")
	}
	for _, failure := range []string{"lint(2)", "guards(2)", "parity(29)"} {
		if !strings.Contains(string(output), failure) {
			t.Fatal("static step hid a failure", failure, string(output))
		}
	}
	body, readErr := os.ReadFile(values["STATIC_LOG"])
	if readErr != nil || string(body) != "diff\nlint\nshort-clocks\nguards\nexamples\nparity\ntest-names\n" {
		t.Fatal("public static checks differ", readErr, string(body))
	}
}

func TestStaticEntrypointsRunTheSameChecks(t *testing.T) {
	for _, entry := range []string{"make", "script"} {
		t.Run(entry, func(t *testing.T) {
			dir := workflowFixture(t)
			log := filepath.Join(dir, "static.log")
			writeFixtureCommand(t, filepath.Join(dir, "bin/git"), `case "$*" in
'diff --name-only main HEAD -- Makefile hack .oberth') echo diff >> "$STATIC_LOG";;
'hash-object --stdin') exec "$REAL_GIT" "$@";;
*) exit 97;;
esac
`)
			writeFixtureCommand(t, filepath.Join(dir, "bin/go"), `case "$*" in
'env GOCACHE') printf '%s\n' "$PWD/.cache/go";;
'env GOVERSION') printf 'go1.26.10\n';;
'test -count=1 ./hack/guards -run ^Test(ShortFixtureClocks|TrackedFixturesKeepShortClocksAfterStartup)$') echo short-clocks >> "$STATIC_LOG";;
'test -count=1 -timeout=120s ./pkg/argoworkflow -run '*) echo examples >> "$STATIC_LOG";;
*) exit 98;; esac
`)
			writeFixtureCommand(t, filepath.Join(dir, "bin/python3"), `if [ "${1:-}" = -I ]; then shift; fi
case "$*" in
*'hack/tools/go_tool.py lint version --short') . hack/gate-pins; printf '%s\n' "${LINT_VERSION#v}";;
*'hack/tools/go_tool.py lint run --config .golangci.yml ./...') echo lint >> "$STATIC_LOG";;
'hack/guards/run.py'|'hack/guards/run.py public') echo guards >> "$STATIC_LOG";;
'-m unittest discover -s hack -p test_ui.py') echo units >> "$STATIC_LOG";;
'-m unittest discover -s hack -p test_docs.py') echo docs >> "$STATIC_LOG";;
'hack/test_names.py '*) [ "$2" = "$PWD" ] && [ "$3" = main ] && [ "$4" = HEAD ] || exit 92; echo test-names >> "$STATIC_LOG";;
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
				"REAL_GIT="+fixtureExecutable(t, "git"), "GOLANGCI_LINT_CACHE=", "CHECK_CACHE_DIR=",
				"GOLANGCI_LINT="+filepath.Join(dir, "hack/lint-tool.sh"))
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatal("static entry point failed", err, string(output))
			}
			body, err := os.ReadFile(log)
			if err != nil || string(body) != "diff\nlint\nshort-clocks\nguards\nexamples\nparity\ntest-names\n" {
				t.Fatal("static entry point checks differ", err, string(body))
			}
		})
	}
}

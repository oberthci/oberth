package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestHintR2WireReasonIsOnlyTranslatedForPeople(t *testing.T) {
	const wire = "passed before patch; not predictive"
	const plain = "assisted; not checked by every step"
	value := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Ref: "refs/heads/topic", Status: stepmodel.RunPassed, DisplayReason: wire}}
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: value}
	for _, asJSON := range []bool{false, true} {
		app, out, diag := fixture(t, b)
		args := []string{"run", "get", value.ID}
		if asJSON {
			args = append(args, "--json")
		}
		if code := app.run(t.Context(), args); code != 0 {
			t.Fatal(code, diag.String())
		}
		if asJSON {
			var got apicontract.RunRecord
			if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.DisplayReason != wire {
				t.Fatal(out.String(), err)
			}
		} else if strings.Contains(out.String(), wire) || !strings.Contains(out.String(), plain) {
			t.Fatal(out.String())
		}
	}
}

func TestHintR2AuthoringSetupAdvice(t *testing.T) {
	for _, command := range []string{"init", "check"} {
		for _, branch := range []string{"main", "topic"} {
			for _, remote := range []bool{false, true} {
				t.Run(command+"/"+branch+map[bool]string{false: "/missing", true: "/bound"}[remote], func(t *testing.T) {
					checkHintAuthoringSetup(t, command, branch, remote)
				})
			}
		}
	}
}

func TestHintR2LocalGitCancellation(t *testing.T) {
	for _, args := range [][]string{{"init"}, {"promote", "--repo", "origin/team/widget"}} {
		t.Run(args[0], func(t *testing.T) {
			dir := t.TempDir()
			ready := filepath.Join(dir, "ready")
			if err := syscall.Mkfifo(ready, 0600); err != nil {
				t.Fatal(err)
			}
			pipe, err := os.OpenFile(ready, os.O_RDWR, 0600)
			if err != nil {
				t.Fatal(err)
			}
			defer pipe.Close()
			script := "#!/bin/sh\nprintf x > \"$HINTCLI_READY\"\nexec /bin/sleep 600\n"
			if err := testwait.WriteExecutable(filepath.Join(dir, "git"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("HINTCLI_READY", ready)
			app, _, diag := fixture(t, fake.Bindings())
			app.directory = dir
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan int, 1)
			go func() { done <- app.run(ctx, args) }()
			marker := make([]byte, 1)
			if _, err := pipe.Read(marker); err != nil {
				t.Fatal(err)
			}
			cancel()
			if code := <-done; code != 130 || diag.String() != "Stopped.\n" {
				t.Fatalf("exit=%d diagnostics=%q", code, diag.String())
			}
		})
	}
}

func TestHintR2AuthoringJSONDoesNotProbeRemote(t *testing.T) {
	for _, name := range []string{"init", "check"} {
		t.Run(name, func(t *testing.T) {
			b := fake.Bindings()
			b.RunCheck.Handler = &fake.Handler[apicontract.RunCheckArgs, apicontract.RunCheckResult]{Value: apicontract.RunCheckResult{OK: true}}
			app, out, diag := fixture(t, b)
			app.directory = t.TempDir()
			app.git = func(_ context.Context, args []string) (string, error) {
				if args[0] == "remote" {
					t.Fatal("JSON output probed remotes")
				}
				return app.directory, nil
			}
			args := []string{name, "--json"}
			if name == "check" {
				args = append(args, "--repo", "origin/team/widget")
			}
			if code := app.run(t.Context(), args); code != 0 {
				t.Fatal(code, diag.String())
			}
			if name == "check" && !strings.Contains(out.String(), `"ok":true`) {
				t.Fatal(out.String())
			}
			if name == "init" && out.Len() != 0 {
				t.Fatal("init JSON changed", out.String())
			}
		})
	}
}

func TestHintR2GitFailureKeepsDiagnostic(t *testing.T) {
	dir := t.TempDir()
	if err := testwait.WriteExecutable(filepath.Join(dir, "git"), []byte("#!/bin/sh\nprintf 'invented Git refusal' >&2\nexit 7\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, err := runGit(t.Context(), dir, "rev-parse", "HEAD")
	problem := publicerr.Classify(err)
	if err == nil || problem.Reason() != "Git checkout operation failed." || problem.Detail != "invented Git refusal" {
		t.Fatal(problem)
	}
}

func checkHintAuthoringSetup(t *testing.T, command, branch string, remote bool) {
	t.Helper()

	b := fake.Bindings()
	b.RunCheck.Handler = &fake.Handler[apicontract.RunCheckArgs, apicontract.RunCheckResult]{Value: apicontract.RunCheckResult{OK: true}}
	app, out, diag := fixture(t, b)
	app.directory = t.TempDir()
	if _, err := runGit(t.Context(), app.directory, "init", "--initial-branch", branch); err != nil {
		t.Fatal(err)
	}
	if remote {
		if _, err := runGit(t.Context(), app.directory, "remote", "add", "oberth", "https://forge.example/team/widget"); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{command}
	if command == "check" {
		args = append(args, "--repo", "origin/team/widget")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diag.String())
	}
	want := "oberth repo add <forge-URL>"
	if remote {
		want = "git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1"
	}
	if !strings.Contains(out.String(), want) || !remote && strings.Contains(out.String(), "git push") {
		t.Fatal(out.String())
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCMDOUTLogResultIncludesReason(t *testing.T) {
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning, DisplayReason: stepmodel.ReasonHeld, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepHeld}}}}}
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{Content: "repair output\n", Meta: logcontract.Meta{Reason: stepmodel.ReasonHeld}}}
	app, out, diag := fixture(t, b)
	if code := app.run(t.Context(), []string{"log", "run"}); code != 0 {
		t.Fatal(code, diag.String())
	}
	if !strings.Contains(out.String(), "result: running · held for a fix\n") {
		t.Fatal(out.String())
	}
}

func TestCMDOUTLogNoticesUseFinalRead(t *testing.T) {
	for _, final := range []string{"incomplete", "complete", "absent"} {
		for _, flags := range [][]string{nil, {"--tail"}, {"--follow"}, {"--tail", "--follow"}, {"--detail"}, {"--tail", "--detail"}} {
			t.Run(final+"/"+strings.Join(flags, "-"), func(t *testing.T) { checkCMDOUTLogNotices(t, final, flags) })
		}
	}
}

func checkCMDOUTLogNotices(t *testing.T, final string, flags []string) {
	t.Helper()
	b := logDetailBindings()
	h := &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{}
	reads := 0
	h.Run = func(context.Context) (apicontract.LogResult, error) {
		reads++
		usage := &logcontract.Usage{Trimmed: true, Incomplete: true, CaptureLimited: true, CaptureReason: "run log byte limit reached", PurgePending: true, ProtectionReason: "archive eligibility unknown"}
		if reads == 2 && final == "complete" {
			usage = &logcontract.Usage{AccountingComplete: true}
		}
		if reads == 2 && final == "absent" {
			usage = nil
		}
		return apicontract.LogResult{Content: "step output\n", Usage: usage}, nil
	}
	b.RunLogs.Handler = h
	app, out, diag := fixture(t, b)
	if code := app.run(t.Context(), append([]string{"log", "run"}, flags...)); code != 0 || reads != 2 {
		t.Fatal(code, reads, diag.String())
	}
	notices := []string{"capture incomplete", "log trimmed", "run log byte limit reached", "purge pending"}
	if strings.Contains(strings.Join(flags, " "), "--detail") {
		notices = append(notices, "accounting incomplete", "archive eligibility unknown")
	}
	want := 0
	if final == "incomplete" {
		want = 1
	}
	for _, notice := range notices {
		assertCMDOUTLogNotice(t, out.String(), notice, want)
	}
}

func assertCMDOUTLogNotice(t *testing.T, text, notice string, want int) {
	t.Helper()
	if strings.Count(text, notice) != want || want == 1 && strings.Index(text, notice) < strings.LastIndex(text, "second diagnostic") {
		t.Fatalf("%q not final, once: %s", notice, text)
	}
}

func TestCMDOUTSystemStatusOrder(t *testing.T) {
	raw := json.RawMessage(`{"ready":true,"version":"1.2.3","parts":[{"name":"store"}],"settings":[]}`)
	for _, detail := range []bool{false, true} {
		var out bytes.Buffer
		if err := (application{out: &out}).render(raw, false, commonOptions{detail: detail}); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(out.String(), "ready: true\nversion:\n1.2.3\nparts[0] / name: store\n") {
			t.Fatal(out.String())
		}
	}
	var out bytes.Buffer
	if err := (application{out: &out}).render(raw, false, commonOptions{json: true}); err != nil {
		t.Fatal(err)
	}
	var got, want any
	if json.Unmarshal(out.Bytes(), &got) != nil || json.Unmarshal(raw, &want) != nil {
		t.Fatal(out.String())
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if !bytes.Equal(a, b) {
		t.Fatal("JSON changed", out.String())
	}
}

func TestCMDOUTInviteShowsPublicFactsOnly(t *testing.T) {
	b := fake.Bindings()
	expiry := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	b.UplinkInvite.Handler = &fake.Handler[apicontract.UplinkInviteArgs, model.Invitation]{Value: model.Invitation{ID: "invitation-id", Identity: "agent", ServerURL: "https://oberth.local", Scope: []string{"origin/team/widget"}, ExpiresAt: expiry, CAPin: "private-handoff-pin"}}
	app, out, diag := fixture(t, b)
	app.base = t.TempDir()
	if err := os.Chmod(app.base, 0700); err != nil {
		t.Fatal(err)
	}
	env, key := app.env, issuerKey(t, issuerSSH, issuerHostKeys)
	app.env = func(name string) string {
		if name == "OBERTH_CLIENT_KEY" {
			return key
		}
		return env(name)
	}
	path := filepath.Join(app.base, "invitation.json")
	if code := app.run(t.Context(), []string{"invite", "--repo", "origin/team/widget", "--out", path}); code != 0 {
		t.Fatal(code, diag.String())
	}
	for _, text := range []string{"scope:\norigin/team/widget", "expires:\n" + expiry.Format(time.RFC3339), path, "oberth join"} {
		if !strings.Contains(out.String(), text) {
			t.Fatal("missing", text, out.String())
		}
	}
	raw, err := os.ReadFile(path)
	var invitation model.InvitationFile
	if err != nil || json.Unmarshal(raw, &invitation) != nil {
		t.Fatal("handoff unreadable", err)
	}
	for _, secret := range []string{invitation.Secret, invitation.CAPin, invitation.ID} {
		if secret == "" || strings.Contains(out.String()+diag.String(), secret) {
			t.Fatal("handoff contents exposed")
		}
	}
}

func TestCMDOUTInitCommitsBeforePushAndCheckUnchanged(t *testing.T) {
	for _, command := range []string{"init", "release", "check"} {
		t.Run(command, func(t *testing.T) {
			checkCMDOUTAuthoringHint(t, command)
		})
	}
}

func checkCMDOUTAuthoringHint(t *testing.T, command string) {
	t.Helper()
	b := fake.Bindings()
	b.RunCheck.Handler = &fake.Handler[apicontract.RunCheckArgs, apicontract.RunCheckResult]{Value: apicontract.RunCheckResult{OK: true}}
	app, out, diag := fixture(t, b)
	app.directory = t.TempDir()
	app.git = func(_ context.Context, args []string) (string, error) {
		if args[0] == "remote" {
			return "oberth", nil
		}
		return app.directory, nil
	}
	args := []string{"init"}
	path := ".oberth/build.yaml"
	if command == "release" {
		args = append(args, "--release")
		path = ".oberth/release.yaml"
	}
	if command == "check" {
		args = []string{"check", "--repo", "origin/team/widget"}
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diag.String())
	}
	if command == "check" {
		want := "next:\n" + apicontract.NewBranchRunCommand + "\n"
		if !strings.HasSuffix(out.String(), want) || strings.Contains(out.String(), "git add") || strings.Contains(out.String(), "git commit") {
			t.Fatal(out.String())
		}
		return
	}
	assertCMDOUTInitHint(t, out.String(), path)
}

func assertCMDOUTInitHint(t *testing.T, text, path string) {
	t.Helper()
	add, commit, push := strings.Index(text, "git add :/"+path), strings.Index(text, "git commit"), strings.Index(text, apicontract.NewBranchRunCommand)
	if add < 0 || commit < add || push < commit {
		t.Fatal("init hint must add and commit before push", text)
	}
}

func TestCMDOUTNoticesSurviveBrokenConnection(t *testing.T) {
	for _, flags := range [][]string{nil, {"--tail"}, {"--follow"}, {"--tail", "--follow"}} {
		t.Run(strings.Join(flags, "-"), func(t *testing.T) {
			b := logDetailBindings()
			reads := 0
			b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Run: func(context.Context) (apicontract.LogResult, error) {
				reads++
				if reads == 2 {
					return apicontract.LogResult{}, publicerr.New(publicerr.Unavailable, "Connection lost.", "Reconnect.", nil)
				}
				return apicontract.LogResult{Content: "retained output\n", Usage: &logcontract.Usage{Incomplete: true, Trimmed: true, AccountingComplete: true}}, nil
			}}
			app, out, diag := fixture(t, b)
			if code := app.run(t.Context(), append([]string{"log", "run"}, flags...)); code == 0 || reads != 2 {
				t.Fatal(code, reads, diag.String())
			}
			for _, notice := range []string{"capture incomplete", "log trimmed"} {
				if strings.Count(out.String(), notice) != 1 {
					t.Errorf("missing final notice %q: %s", notice, out.String())
				}
			}
		})
	}
}

func TestCMDOUTHeldLogNotices(t *testing.T) {
	for _, flags := range [][]string{nil, {"--tail"}, {"--follow"}, {"--tail", "--follow"}} {
		t.Run(strings.Join(flags, "-"), func(t *testing.T) {
			b := fake.Bindings()
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepHeld}}}}}
			b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{Content: "held output\n", Usage: &logcontract.Usage{Incomplete: true}, Meta: logcontract.Meta{Reason: stepmodel.ReasonHeld}}}
			app, out, diag := fixture(t, b)
			app.config.Wait = func(context.Context, time.Duration) error { return context.Canceled }
			code := app.run(t.Context(), append([]string{"log", "run"}, flags...))
			wantCode := 0
			if strings.Contains(strings.Join(flags, " "), "--follow") {
				wantCode = 130
			}
			if code != wantCode {
				t.Fatal(code, diag.String())
			}
			if strings.Count(out.String(), "capture incomplete") != 1 || !strings.HasSuffix(out.String(), "capture incomplete\n") {
				t.Fatal("held capture notice lost or repeated", out.String())
			}
		})
	}
}

func TestCMDOUTLiveTailReadFailure(t *testing.T) {
	b := fake.Bindings()
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepRunning}}}}}
	reads := 0
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Run: func(context.Context) (apicontract.LogResult, error) {
		reads++
		if reads > 1 {
			return apicontract.LogResult{}, publicerr.New(publicerr.Unavailable, "Connection lost.", "Reconnect.", nil)
		}
		return apicontract.LogResult{Usage: &logcontract.Usage{Incomplete: true}, Meta: logcontract.Meta{Follow: true}, Containers: []apicontract.Container{{NodeID: "node", Container: "main"}}}, nil
	}}
	app, out, diag := fixture(t, b)
	if code := app.run(t.Context(), []string{"log", "run", "--tail"}); code == 0 || reads != 2 {
		t.Fatal(code, reads, diag.String())
	}
	if strings.Count(out.String(), "capture incomplete") != 1 {
		t.Fatal("last successful tail read's notice lost", out.String())
	}
}

func TestCMDOUTInitHintFromSubdirectory(t *testing.T) {
	for _, release := range []bool{false, true} {
		t.Run(map[bool]string{false: "build", true: "release"}[release], func(t *testing.T) { checkCMDOUTInitHintFromSubdirectory(t, release) })
	}
}

func checkCMDOUTInitHintFromSubdirectory(t *testing.T, release bool) {
	t.Helper()
	app, out, diag := fixture(t, fake.Bindings())
	root := t.TempDir()
	if _, err := runGit(t.Context(), root, "init"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(t.Context(), root, "remote", "add", "oberth", "https://example.invalid/repository"); err != nil {
		t.Fatal(err)
	}
	app.directory = filepath.Join(root, "nested")
	if err := os.Mkdir(app.directory, 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"init"}
	name := "build.yaml"
	if release {
		args = append(args, "--release")
		name = "release.yaml"
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diag.String())
	}
	_, hint, ok := strings.Cut(out.String(), "git add ")
	if !ok {
		t.Fatal("staging hint missing")
	}
	path, _, _ := strings.Cut(hint, "\n")
	if result, err := runGit(t.Context(), app.directory, "add", strings.TrimSpace(path)); err != nil {
		t.Fatal("printed staging command fails in invoking directory", err, result)
	}
	staged, err := runGit(t.Context(), root, "diff", "--cached", "--name-only")
	if err != nil || strings.TrimSpace(staged) != ".oberth/"+name {
		t.Fatal("wrong file staged", err, staged)
	}
}

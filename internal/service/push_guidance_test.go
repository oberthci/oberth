package service_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type pushGuidanceRow struct {
	name, text      string
	skill, terminal bool
}

// The same inventory checks live producers and all loaded references. A tool
// being registered is insufficient: this actor must be allowed to use it.
func TestPushWorkflowGuidance(t *testing.T) {
	t.Parallel()
	// Producer reads stay serial: they build the inventory consumed by the subtests.
	a := caller()
	a.Scope = []string{":push", repository}
	rows := pushNextGuidance(t, a)
	rows = append(rows, pushRemedyGuidance(t)...)
	rows = append(rows, pushSkillGuidance(t)...)
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			checkPushGuidance(t, a, row)
		})
	}
}

func pushNextGuidance(t *testing.T, a actor.Actor) []pushGuidanceRow {
	t.Helper()
	var rows []pushGuidanceRow
	for _, tc := range pushGuidanceCases() {
		f := setup(t)
		r := seedResumeAdvice(f)
		r.Origin.Actor = a.Identity
		r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
		tc.change(&r)
		if tc.name == "newer" {
			newer := r
			newer.ID = resumedID
			newer.Sequence++
			f.store.native.SeedRun(newer)
		}
		f.store.Actors[a.Fingerprint] = a
		f.store.native.SeedRun(r)
		f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepPassed}, {Path: "test", Status: stepmodel.StepFailed}})
		got, err := f.s.RunGet(t.Context(), a, viewQuery{ID: r.ID})
		if err != nil {
			t.Fatal(tc.name, err)
		}
		rows = append(rows, pushGuidanceRow{tc.name + " next", nextTestText(got.Next), false, r.Status != stepmodel.RunRunning && r.Status != stepmodel.RunQueued}, pushGuidanceRow{tc.name + " advisory", got.Advisory, false, true})
		checkPushRetryChoice(t, tc.name, nextTestText(got.Next))
	}
	f, c := pushHeldFixture(t, false, true)
	got, err := f.s.RunGet(t.Context(), c.Actor, viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	return append(rows, pushGuidanceRow{"held next", nextTestText(got.Next), false, false})
}

func pushGuidanceCases() []struct {
	name   string
	change func(*stateport.Run)
} {
	return []struct {
		name   string
		change func(*stateport.Run)
	}{
		{"queued", func(r *stateport.Run) { r.Status = stepmodel.RunQueued }},
		{"running", func(r *stateport.Run) { r.Status = stepmodel.RunRunning }},
		{"cancelled", func(r *stateport.Run) { r.Status = stepmodel.RunCancelled }},
		{"author", func(*stateport.Run) {}},
		{"expired", func(r *stateport.Run) { r.Origin.ResumeAvailability.Until = at().Add(-1) }},
		{"unknown availability", func(r *stateport.Run) { r.Origin.ResumeAvailability.Available = false }},
		{"pipeline changed", func(r *stateport.Run) { r.DisplayReason = "pipeline changed; push for a full run" }},
		{"infrastructure", func(r *stateport.Run) { r.Failure.Class = stepmodel.FailureInfrastructure }},
		{"unknown failure", func(r *stateport.Run) { r.Failure = nil }},
		{"passed", func(r *stateport.Run) { r.Status = stepmodel.RunPassed }},
		{"resumed pass", func(r *stateport.Run) { r.Status = stepmodel.RunPassed; r.Origin.ResumedFrom = resumedID }},
		{"assisted pass", func(r *stateport.Run) { r.Status = stepmodel.RunPassed; r.Origin.Assisted = true }},
		{"foreign assisted pass", func(r *stateport.Run) {
			r.Status = stepmodel.RunPassed
			r.Origin.Assisted = true
			r.Origin.Actor = "other"
		}},
		{"default", func(r *stateport.Run) { r.Ref = "refs/heads/main" }},
		{"no binding", func(r *stateport.Run) { r.Origin.WorkflowUID = "" }},
		{"no admission", func(r *stateport.Run) { r.HasAdmission = false; r.Origin.WorkflowUID = "" }},
		{"newer", func(*stateport.Run) {}},
	}
}

func checkPushRetryChoice(t *testing.T, scenario, next string) {
	t.Helper()
	if scenario == "author" && next != "git push oberth HEAD -o oberth.resume=1" {
		t.Errorf("eligible push retry: %q", next)
	}
	if (scenario == "expired" || scenario == "unknown availability") && !strings.HasPrefix(next, "git push oberth HEAD -o oberth.run=1") {
		t.Errorf("unavailable retry: %q", next)
	}
	if scenario == "foreign assisted pass" && strings.Contains(next, "patch") {
		t.Errorf("foreign patch advice: %q", next)
	}
}

func pushRemedyGuidance(t *testing.T) []pushGuidanceRow {
	t.Helper()
	var rows []pushGuidanceRow
	for _, mode := range []string{"foreign", "unclaimed", "expired", "released"} {
		p, c, v := pushClaimFixture(t, mode)
		read, err := p.f.s.PrepareIssueGet(t.Context(), c, apicontract.IssueGetArgs{ID: v.ID})
		_, readErr := execute(t.Context(), read, err)
		call, err := p.f.s.PrepareIssueAppend(t.Context(), c, apicontract.IssueAppendArgs{ID: v.ID, Text: "progress"})
		_, appendErr := execute(t.Context(), call, err)
		for name, err := range map[string]error{"issue_get": readErr, "issue_append": appendErr} {
			if err == nil {
				t.Fatal("unowned claim accepted", mode, name)
			}
			rows = append(rows, pushGuidanceRow{mode + " " + name, publicerr.Classify(err).Remedy(), false, false})
		}
	}
	f, c := pushHeldFixture(t, false, true)
	r := mustFixtureRun(t, f)
	r.Status = stepmodel.RunFailed
	f.store.native.SeedRun(r)
	call, err := f.s.PrepareRunResume(t.Context(), c, apicontract.RunResumeArgs{ID: r.ID, Commit: head})
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.Forbidden)
	remedy := publicerr.Classify(err).Remedy()
	if !strings.Contains(remedy, "git push oberth HEAD -o oberth.resume=1") || !strings.Contains(remedy, "git push oberth HEAD -o oberth.run=1") || len(remedy) > 120 {
		t.Fatal("terminal remedy", remedy)
	}
	return append(rows, pushGuidanceRow{"terminal refusal", remedy, false, true})
}

func pushSkillGuidance(t *testing.T) []pushGuidanceRow {
	t.Helper()
	paths, err := filepath.Glob("../api/skills/oberth-ci/**/*.md")
	if err != nil {
		t.Fatal(err)
	}
	paths = append(paths, "../api/skills/oberth-ci/SKILL.md", "../../agent/skills/oberth/SKILL.md")
	main, err := os.ReadFile("../api/skills/oberth-ci/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(main)), " ")
	for _, boundary := range []struct{ name, pattern string }{
		{"push reads", `:push\b[^.]*\bGit\b[^.]*\bexisting reads\b`},
		{"own live claims", `:push\b[^.]*\bget\b[^.]*\bappend\b[^.]*\b(?:own|your)\b[^.]*\blive claims?\b`},
		{"own holds", `\blist\b[^.]*\bexec\b[^.]*\bresume\b[^.]*\bpatch\b[^.]*\brelease\b[^.]*\bown holds\b`},
		{"own cancellation", `\bcancel\b[^.]*\bown runs\b`},
		{"operator fallback", `\b(?:else|otherwise)\b[^.]*\bask\b[^.]*\boperator\b`},
		{"retry eligibility", `\bnext line names run_resume or oberth\.resume=1\b`},
	} {
		if !regexp.MustCompile("(?i)" + boundary.pattern).MatchString(text) {
			t.Fatalf("missing push skill boundary: %s", boundary.name)
		}
	}
	var rows []pushGuidanceRow
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, pushGuidanceRow{path, string(b), true, false})
	}
	return rows
}

func checkPushGuidance(t *testing.T, a actor.Actor, row pushGuidanceRow) {
	t.Helper()
	checkPushWholeLines(t, row)
	checkPushTools(t, a, row)
	if !row.skill && strings.Contains(row.text, "Rerun for") {
		t.Error("rerun needs an operator", row.text)
	}
	for _, m := range regexp.MustCompile(`-o (oberth\.[a-z]+=[a-z0-9]+)`).FindAllStringSubmatch(row.text, -1) {
		if !row.skill && m[1] != "oberth.run=1" && m[1] != "oberth.resume=1" {
			t.Fatal("unsupported workflow push option", m[1])
		}
		access, _ := apicontract.Required("push")
		if !access.Allows(a) {
			t.Fatal("push denied")
		}
	}
}

func checkPushWholeLines(t *testing.T, row pushGuidanceRow) {
	t.Helper()
	if !row.skill && (strings.ContainsAny(row.text, "\r\n") || len([]rune(row.text)) > 120) {
		t.Fatal("not a whole bounded line", row.text)
	}
	if strings.HasPrefix(row.text, "git push ") && strings.Contains(strings.Split(row.text, " #")[0], ";") {
		t.Fatal("push advice contains an executable prose suffix", row.text)
	}
	for _, code := range regexp.MustCompile("`[^`]+`").FindAllString(row.text, -1) {
		if strings.Contains(code, "git push") && strings.ContainsAny(code, "\r\n") {
			t.Error("split push command", code)
		}
	}
}

func checkPushTools(t *testing.T, a actor.Actor, row pushGuidanceRow) {
	t.Helper()
	// The single skill restriction routes every unsupported recipe to an operator;
	// terminal run_resume recipes also fall under its explicit Git-only rule.
	for _, d := range apicontract.Definitions(apicontract.Bindings{}) {
		named := regexp.MustCompile(`\b` + d.Name + `\b`).MatchString(row.text)
		cli := regexp.MustCompile(`\boberth ` + regexp.QuoteMeta(d.Command) + `\b`).MatchString(row.text)
		if !named && !cli {
			continue
		}
		allowed := d.Access.Allows(a) && (!row.terminal || d.Name != "run_resume")
		if !allowed && !row.skill && row.text != "Ask an operator to "+d.Name+"." {
			t.Errorf("advice names denied tool %s: %s", d.Name, row.text)
		}
	}
}

func TestPushGuidanceCommandsUseCurrentFixBranch(t *testing.T) {
	root := t.TempDir()
	local := filepath.Join(root, "local")
	remote := filepath.Join(root, "remote")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
		return string(out)
	}
	git("init", "--bare", remote)
	git("-C", remote, "config", "receive.advertisePushOptions", "true")
	git("init", "-b", "fix/2371-x", local)
	git("-C", local, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "fixture")
	git("-C", local, "remote", "add", "oberth", remote)
	// Git still writes the push options of a dry run after receive-pack may have
	// ended; reading to the end keeps that write from breaking the pipe.
	git("-C", local, "config", "remote.oberth.receivepack", `sh -c 'git receive-pack "$@"; status=$?; cat >/dev/null; exit $status' receive-pack`)
	a := caller()
	a.Scope = []string{":push", repository}
	rows := append(pushNextGuidance(t, a), pushRemedyGuidance(t)...)
	seen := map[string]bool{}
	for _, row := range rows {
		for _, command := range regexp.MustCompile(`git push oberth HEAD(?: -o oberth\.(?:resume|run)=1)?`).FindAllString(row.text, -1) {
			if seen[command] {
				continue
			}
			seen[command] = true
			args := append([]string{"-C", local, "push", "--dry-run", "--porcelain"}, strings.Fields(command)[2:]...)
			out := git(args...)
			if !strings.Contains(out, "HEAD:refs/heads/fix/2371-x") {
				t.Fatal(command, out)
			}
		}
	}
	if len(seen) != 3 {
		t.Fatalf("incomplete command inventory: %v", seen)
	}
}

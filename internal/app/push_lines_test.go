package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/app"
)

func TestPushFeedbackIsCompleteWithoutInternalCodes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		out  app.Outcome
		want string
	}{
		{"parked", app.Outcome{Repo: "origin/team/widget", Ref: "refs/heads/topic", State: "parked"}, "refs/heads/topic: branch parked; nothing ran. Push a new commit to this ref with -o oberth.run=1; an unchanged push starts nothing."},
		{"deleted", app.Outcome{Repo: "origin/team/widget", Ref: "refs/heads/topic", State: "deleted"}, "refs/heads/topic: ref deleted; nothing ran."},
		{"absent", app.Outcome{Repo: "origin/team/widget", Ref: "refs/heads/topic", File: ".oberth/build.yaml", State: "absent"}, "refs/heads/topic .oberth/build.yaml: no pipeline; nothing ran. Add the selected pipeline file to start CI."},
		{"accepted", app.Outcome{Repo: "origin/team/widget", Ref: "refs/heads/topic", RunID: "r1", State: "accepted", WatchURL: "https://oberth.ci/runs/r1"}, "refs/heads/topic r1: run accepted. oberth run list --repo 'origin/team/widget' --ref 'refs/heads/topic'\n  next: oberth run wait r1\n  watch: https://oberth.ci/runs/r1"},
		{"CI tag", app.Outcome{Repo: "origin/team/widget", Ref: "refs/tags/check", RunID: "r1", State: "started"}, "refs/tags/check r1: run started.\n  not a release version; ran CI\n  next: oberth run wait r1"},
		{"suffix release", app.Outcome{Repo: "origin/team/widget", Ref: "refs/tags/v1.2.3-r1", RunID: "r1", State: "started"}, "refs/tags/v1.2.3-r1 r1: run started.\n  next: oberth run wait r1"},
		{"prerelease", app.Outcome{Repo: "origin/team/widget", Ref: "refs/tags/v1.2.3-rc.1", RunID: "r1", State: "accepted"}, "refs/tags/v1.2.3-rc.1 r1: run accepted. oberth run list --repo 'origin/team/widget' --ref 'refs/tags/v1.2.3-rc.1'\n  next: oberth run wait r1"},
		{"started", app.Outcome{Repo: "origin/team/widget", Ref: "refs/heads/topic", RunID: "r1", State: "started"}, "refs/heads/topic r1: run started.\n  next: oberth run wait r1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := (app.PushResult{Outcomes: []app.Outcome{tc.out}}).Lines()
			if len(lines) != 1 || lines[0] != tc.want {
				t.Fatal(lines)
			}
		})
	}
}
func TestGateTimeoutHasOnePushRefusalHeader(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	s := f.new(t)
	r := receive()
	r.Source = f.source
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := s.Gate(ctx, r)
	if err == nil {
		t.Fatal("expired gate accepted")
	}
	text := err.Error()
	if !strings.HasPrefix(text, "push refused; nothing ran\nadmission timed out. Try the push again.") {
		t.Fatal(text)
	}
	if strings.Contains(text, "timeout:") || strings.Contains(text, "  :") || strings.Contains(text, "context canceled") || strings.Contains(text, "detail:") {
		t.Fatal("internal code or empty field", text)
	}
}

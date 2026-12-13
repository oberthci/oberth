package main

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSourceReplacementAnnouncesRestartOnce(t *testing.T) {
	for _, id := range []string{"log_source_changed", "log_source_identity", "log_source_expired"} {
		for _, json := range []bool{false, true} {
			t.Run(id+map[bool]string{false: "/text", true: "/json"}[json], func(t *testing.T) {
				checkSourceRestartNotice(t, id, json)
			})
		}
	}
}

func TestLogRestartDuringCursorOpenAnnouncesNewSource(t *testing.T) {
	f, _ := newShortLogFixture(t, false, 0)
	synctest.Test(t, func(t *testing.T) {
		defer f.reader.owner.sources.closeRun("")
		f.bindApplication(t)
		waits := 0
		f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
			waits++
			if waits == 1 {
				f.pods.OnLogs = func() {
					if f.pods.Opens == 2 {
						f.pods.Object.Status.ContainerStatuses[0].RestartCount++
						f.pods.text = "replacement line\n"
					}
				}
			} else {
				f.run.Status = stepmodel.RunPassed
				f.setStatus(ctx, t, stepmodel.StepPassed)
			}
			if waits > 2 {
				return context.DeadlineExceeded
			}
			return nil
		}
		f.follow(t, &waits, 2)
		f.assertLine(t, "first live line\n")
		f.assertLine(t, "replacement line\n")
		f.assertLine(t, "Log source changed; output starts again.\n")
		if f.diagnostic.Len() != 0 {
			t.Fatal(f.diagnostic.String())
		}
	})
}

func TestLogReplacementAfterLostCursorAnnouncesRestart(t *testing.T) {
	f, _ := newShortLogFixture(t, false, 0)
	f.captureCheckpoint(t.Context(), t, 1)
	synctest.Test(t, func(t *testing.T) {
		defer f.reader.owner.sources.closeRun("")
		f.bindApplication(t)
		waits := 0
		f.app.config.Wait = func(ctx context.Context, _ time.Duration) error {
			waits++
			if waits == 1 {
				f.reader.owner.sources.closeRun(f.run.ID)
				f.pods.text = "replacement line\n"
			} else {
				f.run.Status = stepmodel.RunPassed
				f.setStatus(ctx, t, stepmodel.StepPassed)
			}
			if waits > 2 {
				return context.DeadlineExceeded
			}
			return nil
		}
		f.follow(t, &waits, 2)
		f.assertLine(t, "first live line\n")
		f.assertLine(t, "replacement line\n")
		f.assertLine(t, "Log source changed; output starts again.\n")
		if f.diagnostic.Len() != 0 {
			t.Fatal(f.diagnostic.String())
		}
	})
}

func checkSourceRestartNotice(t *testing.T, id string, json bool) {
	t.Helper()
	b := fake.Bindings()
	b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Run: func(context.Context) (apicontract.LogResult, error) {
		p := publicerr.New(publicerr.Conflict, "Log source changed.", "Read again.", nil)
		p.ID = id
		return apicontract.LogResult{}, p
	}}
	app, out, _ := fixture(t, b)
	s := &flowSession{ctx: t.Context(), app: app}
	s.options.json = json
	defer s.close()
	q := apicontract.RunLogsArgs{ID: "run", NodeID: "node", Container: "main", SourceUID: "pod~cursor", SourceOffset: new(int64(37)), SourceGeneration: new(int64(4))}
	if _, err := s.currentFollowPage(&q, &logCursor{}); err != nil {
		t.Fatal(err)
	}
	want := ""
	if !json && id != "log_source_expired" {
		want = "Log source changed; output starts again.\n"
	}
	if out.String() != want || strings.Count(out.String(), "\n") > 1 {
		t.Fatal("incorrect restart notice", out.String())
	}
	if id == "log_source_expired" && (*q.SourceOffset != 37 || *q.SourceGeneration != 4) {
		t.Fatal("reconnect changed the source position", q)
	}
}

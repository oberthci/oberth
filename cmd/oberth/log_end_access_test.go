package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestLogFollowEOFAccessLossStopsAtNextPoll(t *testing.T) {
	for _, loss := range []string{"forbidden", "replaced", "gone"} {
		t.Run(loss, func(t *testing.T) {
			f := newRunningTailFixture(t)
			f.pods.endFollow = true
			waits := 0
			f.app.config.Wait = func(context.Context, time.Duration) error {
				waits++
				if waits > 1 {
					return context.DeadlineExceeded
				}
				resource := schema.GroupResource{Resource: "pods"}
				switch loss {
				case "forbidden":
					f.pods.GetFunc = func() (*core.Pod, error) {
						return nil, apierrors.NewForbidden(resource, f.entry.PodName, nil)
					}
				case "gone":
					f.pods.GetFunc = func() (*core.Pod, error) {
						return nil, apierrors.NewNotFound(resource, f.entry.PodName)
					}
				case "replaced":
					f.pods.Object.UID = "replacement"
				}
				return nil
			}
			code := f.app.run(t.Context(), []string{"log", f.run.ID, "build"})
			message := strings.Join(strings.Fields(f.diagnostic.String()), " ")
			want := liveLogFailure(nil)
			if loss == "forbidden" {
				want = liveLogFailure(apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, f.entry.PodName, nil))
			}
			if code != 1 || waits != 1 || message != want.Reason()+" "+want.Remedy() || len(f.reader.owner.sources.entries) != 0 {
				t.Fatal("access loss did not stop at the next poll", code, waits, message)
			}
			f.assertLine(t, "first live line\n")
		})
	}
}

func TestSourceEOFReopenHonorsRequestDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sessions sourceSessions
		defer sessions.closeRun("")
		read := testSourceRead()
		opens := 0
		open := func(ctx context.Context, _ bool) (io.ReadCloser, error) {
			opens++
			if opens == 1 {
				return io.NopCloser(strings.NewReader("line\n")), nil
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		session, err := sessions.session(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		page, err := session.page(liveLogContext(t), read, open)
		if err != nil {
			t.Fatal(err)
		}
		read.args.SourceOffset = new(page.Meta.SourceOffset)
		ctx, cancel := context.WithTimeout(liveLogContext(t), 30*time.Second)
		defer cancel()
		_, err = session.page(ctx, read, open)
		if opens != 2 || ctx.Err() == nil || publicerr.Classify(err).Reason() != liveLogFailure(context.Canceled).Reason() {
			t.Fatal("blocked reopen ignored the request deadline", opens, err)
		}
	})
}

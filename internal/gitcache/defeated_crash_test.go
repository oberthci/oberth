package gitcache_test

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/gitcache/contracttest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

type trackingCrash struct{ Root, Scratch, Binary, Upstream, Commit string }

func TestTrackingInvalidationSurvivesCrashBeforeHeadPublication(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	x.pipeline.Git(t, x.pipeline.Bare, "update-ref", "-d", "refs/heads/main")
	if err := x.c.Close(); err != nil {
		t.Fatal(err)
	}
	fixture := trackingCrash{x.cfg.Root, x.cfg.Scratch, x.cfg.Binary, x.pipeline.Bare, x.pipeline.Commit}
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTrackingInvalidationCrashWorker$")
	child.Env = append(os.Environ(), "OBERTH_TRACKING_CRASH="+string(data))
	output, err := child.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 73 {
		t.Fatal("worker did not crash at the invalidation boundary", err, string(output))
	}
	x.c = reviewNew(t, x.cfg)
	x.forge.arm(t, "pipeline")
	x.forge.failWith(t, gitssh.ReasonUnanswered)
	gitcache.SetHeadWait(x.c, 100*time.Millisecond)
	if got := <-asyncPin(t, x, x.pipeline.Commit); got.reachable || got.err == nil {
		t.Fatal("crash revived defeated tracking", got)
	}
}

func TestTrackingInvalidationCrashWorker(t *testing.T) {
	contracttest.NativeProcess(t)
	data := os.Getenv("OBERTH_TRACKING_CRASH")
	if data == "" {
		t.Skip("subprocess boundary worker")
	}
	var f trackingCrash
	if err := json.Unmarshal([]byte(data), &f); err != nil {
		t.Fatal(err)
	}
	c, err := gitcache.New(t.Context(), gitcache.Config{Root: f.Root, Scratch: f.Scratch, Binary: f.Binary,
		Now: func() time.Time { return time.Unix(2000000000, 0).Add(gitcache.RefreshInterval) },
		Upstream: func(context.Context, string) (gitcache.Remote, error) {
			return gitcache.Remote{URL: f.Upstream, DefaultBranch: "refs/heads/main", RepositoryID: int64(len(pinnedPipeline))}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	gitcache.EvidenceBarrier(c, func(phase string) {
		if phase == "head invalidation" {
			os.Exit(73)
		}
	})
	_, _, _ = c.Pin(t.Context(), sourcecontract.Revision{Repository: pinnedPipeline, Commit: f.Commit})
	t.Fatal("incompatible head did not reach durable invalidation")
}

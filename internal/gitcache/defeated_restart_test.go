package gitcache_test

import (
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitssh"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefeatedTrackingInvalidationFailureRefuses(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	b := rewriteProducer(t, x)
	p := filepath.Join(x.cfg.Root, "origin", "team", "pipeline.git")
	x.f.Git(t, p, "fetch", x.pipeline.Work, b)
	stamp := filepath.Join(p, "oberth-refreshed")
	previous := readEvidenceStamp(t, p)
	if err := os.Remove(stamp); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(stamp, 0700); err != nil {
		t.Fatal(err)
	}
	if got := <-asyncPin(t, x, b); got.reachable || got.err == nil {
		t.Fatal("failed durable invalidation authorized the new head", got)
	}
	if err := os.Remove(stamp); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stamp, previous, 0600); err != nil {
		t.Fatal(err)
	}
	if got := <-asyncPin(t, x, b); !got.reachable || got.err != nil {
		t.Fatal("repaired invalidation did not admit current head", got)
	}
	if _, binding, _ := strings.Cut(string(readEvidenceStamp(t, p)), "\n"); binding != "" {
		t.Fatal("failed invalidation suppressed the next durable invalidation")
	}
}

func TestDefeatedTrackingIsDurableBeforeHeadPublication(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	x.pipeline.Git(t, x.pipeline.Bare, "update-ref", "-d", "refs/heads/main")
	barrier := stopEvidence(t, x.c, "head invalidation")
	p := filepath.Join(x.cfg.Root, "origin", "team", "pipeline.git")
	previous, _, _ := strings.Cut(string(readEvidenceStamp(t, p)), "\n")
	done := asyncPin(t, x, x.pipeline.Commit)
	barrier.wait(t)
	stamp := readEvidenceStamp(t, filepath.Join(x.cfg.Root, "origin", "team", "pipeline.git"))
	if _, binding, _ := strings.Cut(string(stamp), "\n"); binding != "" {
		t.Fatal("head publication preceded durable invalidation", string(stamp))
	}
	if at, _, _ := strings.Cut(string(stamp), "\n"); at != previous {
		t.Fatal("head invalidation changed inventory time", at, previous)
	}
	barrier.open()
	if got := <-done; got.reachable {
		t.Fatal(got)
	}
}

func TestRVRestartMustNotReviveSupersededTracking(t *testing.T) {
	for _, kind := range []string{"changed head", "absence", "refusal", "unchanged head control"} {
		t.Run(kind, func(t *testing.T) {
			x := newPinFixture(t)
			x.start(t)
			x.forge.arm(t, "none")
			switch kind {
			case "changed head":
				b := rewriteProducer(t, x)
				store := filepath.Join(x.f.Root, "cache", "origin", "team", "pipeline.git")
				x.f.Git(t, store, "fetch", x.pipeline.Work, b)
				if got := <-asyncPin(t, x, b); !got.reachable || got.err != nil {
					t.Fatal(got)
				}
			case "absence":
				x.pipeline.Git(t, x.pipeline.Bare, "update-ref", "-d", "refs/heads/main")
			case "refusal":
				x.forge.arm(t, "pipeline")
				x.forge.failWith(t, gitssh.ReasonIdentityRefused)
			}
			got := <-asyncPin(t, x, x.pipeline.Commit)
			want := kind == "unchanged head control"
			if got.reachable != want {
				t.Fatal("incorrect before restart", got)
			}
			if err := x.c.Close(); err != nil {
				t.Fatal(err)
			}
			x.c = reviewNew(t, x.cfg)
			x.forge.arm(t, "pipeline")
			x.forge.failWith(t, gitssh.ReasonUnanswered)
			gitcache.SetHeadWait(x.c, 100*time.Millisecond)
			got = <-asyncPin(t, x, x.pipeline.Commit)
			t.Logf("after restart: reachable=%v error=%v", got.reachable, got.err)
			if got.reachable != want {
				t.Fatal("restart revived superseded tracking evidence", got)
			}
		})
	}
}

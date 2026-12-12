package app_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPushOnlyTagReceiveRefusesBeforeAdmission(t *testing.T) {
	for _, admin := range []bool{false, true} {
		for _, ref := range []string{"refs/tags/v1.2.3", "refs/tags/v1.2.3-rc.1", "refs/tags/v1.2.3-r.1", "refs/tags/checkpoint"} {
			for _, deletion := range []bool{false, true} {
				t.Run(fmt.Sprintf("admin=%t/%s/deletion=%t", admin, ref, deletion), func(t *testing.T) {
					checkPushOnlyTagReceive(t, admin, ref, deletion)
				})
			}
		}
	}
}

func checkPushOnlyTagReceive(t *testing.T, admin bool, ref string, deletion bool) {
	t.Helper()
	f, r := releaseFixture(t)
	db := realStore(t)
	forward := &serviceForward{}
	f.d.Runs, f.d.Service = db, forward
	wiring := f.new(t)
	cfg := newServicePorts(t, db, wiring)
	cfg.Authority.(*testAuthority).agent = true
	lookups := 0
	cfg.Git = ports.GitFuncs{ReleaseTagFunc: func(_ context.Context, _ stateport.Repository, ref gitport.Ref) (gitport.Ref, error) {
		lookups++
		return ref, nil
	}}
	svc, err := service.New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	forward.Service = svc
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	r.Updates[0].Request.Ref.Name = ref
	if deletion {
		r.Updates[0].Deleted = true
		r.Updates[0].Request.Ref.ObjectSHA = ""
		r.Updates[0].Request.Ref.CommitSHA = ""
	}
	r.Updates[0].Request.Actor = actor.Actor{Identity: "lane", Fingerprint: "lane", AuthMethod: "ssh", Admin: admin, Scope: []string{":push", request().Repository}}
	forge := &tagForge{f: f, receive: r.ID}
	r.Forge = forge
	_, err = wiring.Gate(t.Context(), r)
	if err == nil || !strings.Contains(err.Error(), "not authorized") {
		t.Fatal("push-only tag was not refused by authority", err)
	}
	if lookups != 0 || len(forge.delivered) != 0 || f.prepares.Load() != 0 || f.creates.Load() != 0 {
		t.Fatalf("refused tag had effects: lookup=%d delivery=%d prepare=%d create=%d", lookups, len(forge.delivered), f.prepares.Load(), f.creates.Load())
	}
	if rows, err := db.Runs(t.Context(), stateport.RunFilter{Limit: 10}); err != nil || len(rows) != 0 {
		t.Fatal("refused tag left runs", rows, err)
	}
	if _, err := db.AcceptedRuns(t.Context(), r.ID); publicerr.Classify(err).Code() != publicerr.NotFound {
		t.Fatal("refused batch receipt changed", err)
	}
}

func TestOrdinaryTagReceiveKeepsAuthority(t *testing.T) {
	for _, agent := range []bool{false, true} {
		for _, ref := range []string{"refs/tags/v1.2.3", "refs/tags/checkpoint"} {
			t.Run(fmt.Sprintf("agent=%t/%s", agent, ref), func(t *testing.T) {
				f, r := releaseFixture(t)
				db := realStore(t)
				forward := &serviceForward{}
				f.d.Runs, f.d.Service = db, forward
				wiring := f.new(t)
				cfg := newServicePorts(t, db, wiring)
				cfg.Authority.(*testAuthority).agent = agent
				lookups := 0
				cfg.Git = ports.GitFuncs{ReleaseTagFunc: func(_ context.Context, _ stateport.Repository, ref gitport.Ref) (gitport.Ref, error) {
					lookups++
					return ref, nil
				}}
				svc, err := service.New(t.Context(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				forward.Service = svc
				t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
				r.Updates[0].Request.Ref.Name = ref
				r.Updates[0].Request.Actor = actor.Actor{Identity: "ordinary", Fingerprint: "ordinary", AuthMethod: "ssh", Admin: !agent}
				forge := &tagForge{f: f, receive: r.ID}
				r.Forge = forge
				if _, err := wiring.Gate(t.Context(), r); err != nil {
					t.Fatal("ordinary tag refused", err)
				}
				want := 0
				if service.IsReleaseTag(ref) {
					want = 1
				}
				if lookups != want || len(forge.delivered) != want || f.prepares.Load() != 1 {
					t.Fatal("ordinary tag admission changed", lookups, len(forge.delivered), f.prepares.Load())
				}
			})
		}
	}
}

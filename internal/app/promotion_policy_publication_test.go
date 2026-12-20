package app_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestPromotionPolicyDuringTopicPublication(t *testing.T) {
	gittest.NativeProcess(t)
	for _, tc := range []struct {
		change, refusal string
	}{
		{change: "topic only"},
		{change: "new default policy", refusal: "This repository does not allow uplink promotion."},
		{change: "registration moved", refusal: "Server Git refresh failed; no promotion recorded."},
		{change: "registration unreadable", refusal: "Server Git refresh failed; no promotion recorded."},
		{change: "registration receipt", refusal: "Server Git refresh failed; no promotion recorded."},
		{change: "key denied", refusal: "Forge Git ls-remote denied the key; no promotion recorded."},
		{change: "forge outage", refusal: "Forge Git ls-remote failed; no promotion recorded."},
	} {
		t.Run(tc.change, func(t *testing.T) {
			checkPromotionPolicyDuringTopicPublication(t, tc.change, tc.refusal)
		})
	}
}

type promotionPreparation struct {
	call apicontract.Call[apicontract.PromoteResult]
	err  error
}

func checkPromotionPolicyDuringTopicPublication(t *testing.T, change, refusal string) {
	t.Helper()
	const path = ".oberth/promotion.yaml"
	repo := gittest.New(t)
	repo.Write(t, path, []byte("uplinks_may_promote: true\nallow_without_branch_ci: true\n"))
	base := repo.CommitFile(t, "allow promotion")
	repo.Git(t, repo.Work, "push", repo.Bare, "main")
	repo.Write(t, "source.txt", []byte("source\n"))
	source := repo.CommitFile(t, "promotion source")
	repo.Write(t, "topic.txt", []byte("topic\n"))
	topic := repo.CommitFile(t, "independent publication")
	repo.Git(t, repo.Work, "reset", "--hard", base)
	repo.Write(t, path, []byte("uplinks_may_promote: false\n"))
	stricter := repo.CommitFile(t, "require an administrator")
	binary, wait, open := promotionPolicyBarrier(t, repo, base)
	defer open()
	registrationChange := promotionPolicyRegistration(repo)
	nativeGit := repo.Binary
	repo.Binary = binary
	cache := repo.CacheWithDiagnostics(t, nil, nil)
	repo.Binary = nativeGit
	repo.Git(t, repo.Store(), "fetch", repo.Work, source, topic)
	const topicRef = "refs/heads/topic"
	repo.Git(t, repo.Store(), "update-ref", topicRef, topic)

	svc, ports := promotionPolicyService(t, cache)
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "developer", AuthMethod: "key"}}
	q := apicontract.PromoteArgs{Repo: gittest.Repository, SHA: source}
	done := make(chan promotionPreparation, 1)
	go func() {
		call, err := svc.PreparePromote(t.Context(), caller, q)
		done <- promotionPreparation{call, err}
	}()
	wait()
	intent := model.Publication{ID: "topic-publication", Repo: q.Repo, Ref: topicRef, ObjectSHA: topic, CommitSHA: &topic, PreviousSHA: new(string), ReceivedHeads: []string{""}, Actor: "developer"}
	_, err := cache.Publish(t.Context(), intent)
	landedOK(t, err)
	if got := repo.Git(t, repo.Bare, "rev-parse", topicRef); got != topic {
		t.Fatal("topic was not published during the policy read", got)
	}
	switch change {
	case "new default policy":
		repo.Git(t, repo.Work, "push", repo.Bare, stricter+":refs/heads/main")
	case "forge outage":
		landedOK(t, os.Rename(repo.Bare, repo.Bare+".offline"))
	case "key denied":
		landedOK(t, os.WriteFile(filepath.Join(repo.Root, "deny-key"), nil, 0600))
	case "registration receipt":
		landedOK(t, cache.RegistrationChange(t.Context(), q.Repo, func() error { return nil }))
	default:
		registrationChange.Store(&change)
	}
	open()
	got := <-done
	if refusal != "" {
		checkPromotionPolicyRefusal(t, ports, got, refusal)
		return
	}
	landedOK(t, got.err)
	promoted, err := got.call(t.Context())
	landedOK(t, err)
	row, err := ports.Promotions.Promotion(t.Context(), promoted.ID)
	landedOK(t, err)
	if row.BaseSHA != base || row.SourceSHA != source || promoted.RunID != "promotion-run" {
		t.Fatal("promotion lost its policy head or source", row, promoted)
	}
}

func promotionPolicyRegistration(repo *gittest.Fixture) *atomic.Pointer[string] {
	var change atomic.Pointer[string]
	repo.Registration = func() (int64, string, error) {
		const fingerprint = "SHA256:fixture"
		if current := change.Load(); current != nil {
			switch *current {
			case "registration moved":
				return 2, fingerprint, nil
			case "registration unreadable":
				return 0, "", errors.New("registration read failed")
			}
		}
		return 1, fingerprint, nil
	}
	return &change
}

func checkPromotionPolicyRefusal(t *testing.T, ports service.Config, got promotionPreparation, refusal string) {
	t.Helper()
	problem := publicerr.Classify(got.err)
	if got.call != nil || problem == nil || problem.Reason() != refusal {
		t.Fatalf("want %q, got %v", refusal, got.err)
	}
	rows, err := ports.Promotions.Promotions(t.Context(), stateport.RecordFilter{Repositories: []string{gittest.Repository}})
	if err != nil || len(rows) != 0 {
		t.Fatal("refused policy read recorded a promotion", rows, err)
	}
}

// Hold the first object check after the live default head is observed.
func promotionPolicyBarrier(t *testing.T, repo *gittest.Fixture, head string) (string, func(), func()) {
	t.Helper()
	pipe, stopped := filepath.Join(repo.Root, "continue"), filepath.Join(repo.Root, "stopped")
	landedOK(t, syscall.Mkfifo(pipe, 0600))
	gate, err := os.OpenFile(pipe, os.O_RDWR, 0600)
	landedOK(t, err)
	t.Cleanup(func() { _ = gate.Close() })
	binary := filepath.Join(repo.Root, "git")
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
  *"cat-file -e %s")
    if mkdir '%s' 2>/dev/null; then read -r resume < '%s'; fi ;;
  *"ls-remote "*)
    if test -f '%s'; then printf '%%s\n' 'Git SSH identity was refused.' >&2; exit 128; fi ;;
esac
exec '%s' "$@"
`, head, stopped, pipe, filepath.Join(repo.Root, "deny-key"), repo.Binary)
	landedOK(t, testwait.WriteExecutable(binary, []byte(script), 0700))
	wait := func() {
		ctx, cancel := testwait.Context(t)
		defer cancel()
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			if _, err := os.Stat(stopped); err == nil {
				return
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				t.Fatal("promotion did not reach its default head object")
			}
		}
	}
	return binary, wait, sync.OnceFunc(func() { _, _ = gate.WriteString("continue\n") })
}

type promotionPolicyStarter func(context.Context, service.StartRequest) (apicontract.Receipt, error)

func (f promotionPolicyStarter) StartRun(ctx context.Context, req service.StartRequest) (apicontract.Receipt, error) {
	return f(ctx, req)
}

func promotionPolicyService(t *testing.T, cache interface {
	app.Source
	service.MovingGit
}) (*service.Service, service.Config) {
	t.Helper()
	f := newFixture(t)
	f.source.Export, f.source.Read = cache.Checkout, cache.ReadFile
	ports := newServicePorts(t, f.runs.Store, f.new(t))
	ports.MovingGit = cache
	ports.Starter = promotionPolicyStarter(func(context.Context, service.StartRequest) (apicontract.Receipt, error) {
		return apicontract.Receipt{ID: "promotion-run"}, nil
	})
	ports.OnError = func(error) {}
	s, err := service.New(t.Context(), ports)
	landedOK(t, err)
	t.Cleanup(func() { landedOK(t, s.Shutdown(context.Background())) })
	return s, ports
}

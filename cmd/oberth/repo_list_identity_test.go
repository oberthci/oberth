package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/clientcert/issuer"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestRepoListSurvivesUnreadableIdentity(t *testing.T) {
	t.Parallel()
	for _, fault := range []string{"corrupt", "permissions", "directory", "missing", "substituted", "symlink"} {
		for _, broken := range []int{0, 1} {
			t.Run(fault+string(rune('1'+broken)), func(t *testing.T) {
				checkUnreadableRepositoryIdentity(t, fault, broken)
			})
		}
	}
}

func checkUnreadableRepositoryIdentity(t *testing.T, fault string, broken int) {
	t.Helper()
	a, one, two := repositoryKeyFixture(t)
	r := []stateport.Repository{one, two}[broken]
	identity, err := changeRepositoryIdentity(t, a, r, "create")
	if err != nil {
		t.Fatal(err)
	}
	svc := repositoryListService(t, a, nil)
	checkRepositoryIdentityList(t, svc, r.Canonical, identity.Fingerprint)
	damageRepositoryIdentity(t, a.repositoryKeyPath(r.ID), fault)
	if _, err := a.RepositoryIdentity(t.Context(), r, "show"); err == nil {
		t.Fatal("explicit key read accepted damaged identity")
	}
	if _, err := a.owner.upstream(t.Context(), r.Canonical); err == nil {
		t.Fatal("forge transport accepted damaged identity")
	}
	checkRepositoryIdentityList(t, svc, r.Canonical, "")
}

func checkRepositoryIdentityList(t *testing.T, svc *service.Service, repo, fingerprint string) {
	t.Helper()
	app, out, diagnostic := fixture(t, svc.Bindings())
	if code := app.run(t.Context(), []string{"tool", "repo_list", `{"recent_runs":true}`, "--json"}); code != 0 {
		t.Fatal("repository list failed", code, out.String(), diagnostic.String())
	}
	var page apicontract.RepoPage
	if err := json.Unmarshal(out.Bytes(), &page); err != nil || len(page.Repositories) != 2 {
		t.Fatal("repository list lost registrations", out.String(), err)
	}
	for _, r := range page.Repositories {
		if r.DefaultBranch != "refs/heads/main" || r.BranchCount == nil || *r.BranchCount != 0 || r.RecentRuns == nil {
			t.Fatal("repository facts lost", r)
		}
		checkListedRepositoryIdentity(t, r, repo, fingerprint)
	}
	if strings.Contains(out.String(), "PRIVATE KEY") || strings.Contains(out.String(), "public_key") || strings.Contains(out.String(), "repository-identities") {
		t.Fatal("key material or private path entered list", out.String())
	}
}

func checkListedRepositoryIdentity(t *testing.T, r apicontract.Repository, repo, fingerprint string) {
	t.Helper()
	if r.Repo == repo && fingerprint == "" {
		if r.SSHIdentity == nil || r.SSHIdentity.DisplayReason != "SSH identity refused." || r.SSHIdentity.Remedy == "" || r.SSHIdentity.Fingerprint != "" {
			t.Fatal("refused identity lost safe status and remedy", r.SSHIdentity)
		}
		return
	}
	if r.SSHIdentity == nil || r.SSHIdentity.Fingerprint == "" || (r.Repo == repo && r.SSHIdentity.Fingerprint != fingerprint) {
		t.Fatal("readable identity lost", r)
	}
}

func damageRepositoryIdentity(t *testing.T, path, fault string) {
	t.Helper()
	var err error
	switch fault {
	case "corrupt":
		err = os.WriteFile(path, []byte("invalid private identity"), 0600)
	case "permissions":
		err = os.Chmod(path, 0644)
	case "missing":
		err = os.Remove(path)
	case "substituted":
		err = generateServerKey(path)
	case "symlink":
		if err = os.Rename(path, path+".original"); err == nil {
			err = os.Symlink(path+".original", path)
		}
	case "directory":
		if err = os.Remove(path); err == nil {
			err = os.Mkdir(path, 0700)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

func repositoryListService(t *testing.T, a serverAdministration, refs *[]gitport.Ref) *service.Service {
	t.Helper()
	db, o, absent := a.owner.c.store, a.owner, collectedNativePorts{}
	people := service.People{Issues: db, Enrollment: db, Grants: db, Publication: authorityPublication{o}, Cluster: clusterPolicy{o}, Administration: a, Admin: serverPeopleStore{db, o}, Issuer: &issuer.Authority{}, Backup: db, Random: rand.Reader, Schedules: serverSchedules{o}, CAPin: "unused", PublicURL: "https://ci.oberth.ci", BackupOptions: stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema}}
	svc, err := service.New(t.Context(), service.Config{
		People: people, Publications: db, Promotions: db, MovingGit: absent, HoldStore: db, Holds: absent,
		Runs: db, Catalog: db, Events: db, Authority: retainedReadAuthority{},
		Git: contracttest.GitFuncs{ListRefsFunc: func(context.Context, string) ([]gitport.Ref, error) {
			if refs == nil {
				return nil, nil
			}
			return *refs, nil
		}},
		Source: serviceSource{defaultBranch: "refs/heads/main"}, Exec: contracttest.ExecFuncs{}, Starter: absent, Logs: contracttest.LogsFuncs{},
		Now: func() time.Time { return time.Unix(2000000000, 0) }, NewID: func() string { return "unused" },
		OnError: func(err error) { t.Error(err) }, AfterFunc: func(d time.Duration, f func()) service.Timer { return time.AfterFunc(d, f) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	return svc
}

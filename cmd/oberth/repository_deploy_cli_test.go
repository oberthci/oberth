package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestRepoAddDedicatedKeyPrintsPublicKeyAndRechecks(t *testing.T) {
	b := fake.Bindings()
	b.UpstreamList.Handler = &fake.Handler[apicontract.UpstreamListArgs, apicontract.UpstreamPage]{Value: apicontract.UpstreamPage{Upstreams: []apicontract.Upstream{{Name: "origin", Org: "team", BaseURL: "ssh://forge.oberth.ci/team"}}}}
	added := &fake.Handler[apicontract.RepoAddArgs, apicontract.Repository]{Value: apicontract.Repository{Repo: "origin/team/widget", SSHIdentity: &apicontract.RepositoryIdentity{Source: "repository", Fingerprint: "SHA256:public", PublicKey: "ssh-ed25519 public\n", Remedy: "Add as a deploy key with write access, then rerun the repo add command."}}}
	checked := &fake.Handler[apicontract.RepoVerifyArgs, apicontract.Repository]{Error: publicerr.New(publicerr.Forbidden, gitport.ForgeDeniedReason, gitport.ForgeDeniedRemedy, nil)}
	b.RepoAdd.Handler, b.RepoVerify.Handler = added, checked
	command := urlCheckoutCommand(t, b, false)
	command.app.env = func(string) string { return "" }
	if code := command.run(t, "--upstream", "origin", "--dedicated-key"); code != 1 {
		t.Fatal("denied key was not refused", code)
	}
	inputs, _, calls := added.Observed()
	_, _, probes := checked.Observed()
	if calls != 1 || len(inputs) != 1 || !inputs[0].DedicatedKey || probes != 1 {
		t.Fatal("repo key flag or reachability recheck lost", inputs, calls, probes, command.diagnostic.String())
	}
	output := command.out.String()
	if !strings.Contains(output, "ssh-ed25519 public\nAdd as a deploy key with write access") || strings.Contains(output, "PRIVATE KEY") || !strings.Contains(command.diagnostic.String(), gitport.ForgeDeniedReason) {
		t.Fatal("key setup output incorrect", output, command.diagnostic.String())
	}
}

func TestRepoAddDedicatedKeyDoesNotProbeANewUpstreamIdentity(t *testing.T) {
	b := fake.Bindings()
	b.UpstreamList.Handler = &fake.Handler[apicontract.UpstreamListArgs, apicontract.UpstreamPage]{Value: apicontract.UpstreamPage{Upstreams: []apicontract.Upstream{}}}
	upstream := &fake.Handler[apicontract.UpstreamAddArgs, apicontract.Upstream]{Value: apicontract.Upstream{Name: "origin"}}
	b.UpstreamAdd.Handler = upstream
	b.RepoAdd.Handler = &fake.Handler[apicontract.RepoAddArgs, apicontract.Repository]{Value: apicontract.Repository{Repo: "origin/team/widget"}}
	command := urlCheckoutCommand(t, b, false)
	command.app.env = func(string) string { return "" }
	if code := command.run(t, "--upstream", "origin", "--dedicated-key"); code != 0 {
		t.Fatal("new upstream setup failed", command.diagnostic.String())
	}
	inputs, _, calls := upstream.Observed()
	if calls != 1 || len(inputs) != 1 || !inputs[0].NoWait || inputs[0].CheckRepo != "" || inputs[0].DedicatedKey {
		t.Fatal("new upstream used a repository key or probed its unrelated identity", inputs)
	}
}

func TestReviewDedicatedKeySurvivesHostTrustRetry(t *testing.T) {
	b := fake.Bindings()
	b.UpstreamList.Handler = &fake.Handler[apicontract.UpstreamListArgs, apicontract.UpstreamPage]{Value: apicontract.UpstreamPage{Upstreams: []apicontract.Upstream{}}}
	problem := publicerr.New(publicerr.Forbidden, forgeTrustReason, "Verify the offered fingerprint.", nil)
	problem.ID = forgeTrustID
	b.UpstreamAdd.Handler = &fake.Handler[apicontract.UpstreamAddArgs, apicontract.Upstream]{Error: problem}
	command := urlCheckoutCommand(t, b, false)
	command.app.env = func(string) string { return "" }
	if code := command.run(t, "--upstream", "origin", "--dedicated-key"); code != 1 {
		t.Fatal("trust confirmation unexpectedly succeeded", code)
	}
	diagnostic := command.diagnostic.String()
	for _, label := range []string{"Retry:", "Changed key only:"} {
		_, retry, found := strings.Cut(diagnostic, label)
		if !found {
			t.Fatal("no retry command", label, diagnostic)
		}
		retry = strings.SplitN(strings.TrimSpace(retry), "\n", 2)[0]
		if !strings.Contains(retry, "--dedicated-key") {
			t.Fatal("host trust retry drops the requested repository key:", label, retry)
		}
	}
}

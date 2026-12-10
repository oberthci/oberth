//go:build linux

package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestComposedWithheldAndDefaultCredentialDelivery(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.secretBackend(t)
	f.prepareSecretCommit(t)
	// One step has a deliverable path and a withheld path.
	document := f.git.Git(t, f.git.Work, "show", "HEAD:.oberth/build.yaml") + "\n"
	f.git.Write(t, ".oberth/build.yaml", []byte(strings.Replace(document, "registry/key\n", "registry/key,registry/public\n", 1)))
	commit := f.git.CommitFile(t, "mixed conditional credential paths")
	f.git.Git(t, f.git.Work, "push", f.git.Bare, "HEAD:refs/heads/main")
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	f.putConditionalFixtures(t)
	if output, err := f.pushResult(t, "refs/heads/conditional", "-o", "oberth.run=1"); err != nil {
		t.Fatal("withheld branch was refused", output, err)
	}
	branch := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.Ref == "refs/heads/conditional" && r.Origin.WorkflowUID != "" })
	f.deliverSource(t, branch)
	f.checkWithheldRunViews(t, branch)
	f.checkConditionalBroker(t, branch)
	for _, conditional := range []bool{false, true} {
		grant := apicontract.AccessAllowArgs{Repo: gittest.Repository, Workflow: ".oberth/build.yaml", Step: "build", Secret: "registry/key", DefaultBranchOnly: conditional}
		err := f.administratorClient(t).Invoke(t.Context(), "access_allow", grant, nil)
		if conditional && err != nil || !conditional && (err == nil || !strings.Contains(err.Error(), "condition would change")) {
			t.Fatal("unexpected condition edit result", err)
		}
		f.checkConditionalBroker(t, branch)
		f.checkWithheldRunViews(t, branch)
	}
	who := f.joinedActor(t)
	who.Admin = true
	q := service.StartRequest{Request: model.CIRequest{ReceiveID: "conditional-default", Repo: gittest.Repository, Ref: "refs/heads/main", ObjectSHA: commit, CommitSHA: &commit, Trigger: model.TriggerBranch, Actor: who}}
	receipt, err := f.owners.wiring.StartRun(t.Context(), q)
	if err != nil {
		t.Fatal("verified default run refused", err)
	}
	main := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.ID == receipt.ID && r.Origin.WorkflowUID != "" })
	if main.Admission.Plan.Entries[0].CredentialReason != "" {
		t.Fatal("default run retained withholding", main.Admission.Plan)
	}
	f.consumeSecretStep(t, main, f.deliverSource(t, main))
}

func (f *composedFixture) putConditionalFixtures(t *testing.T) {
	t.Helper()
	remote := f.administratorClient(t)
	for _, item := range []struct {
		path, value string
		conditional bool
	}{{"registry/key", "fixture-secret", true}, {"registry/public", "fixture-public", false}} {
		grant := apicontract.AccessAllowArgs{Repo: gittest.Repository, Workflow: ".oberth/build.yaml", Step: "build", Secret: item.path, DefaultBranchOnly: item.conditional}
		if err := remote.Invoke(t.Context(), "access_allow", grant, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := remote.PutSecret(t.Context(), apicontract.SecretPutArgs{Repo: grant.Repo, Workflow: grant.Workflow, Step: grant.Step, Secret: grant.Secret}, []byte(item.value)); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *composedFixture) checkWithheldRunViews(t *testing.T, r stateport.Run) {
	t.Helper()
	var got apicontract.RunRecord
	if err := f.administratorClient(t).Invoke(t.Context(), "run_get", apicontract.RunGetArgs{ID: r.ID}, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Steps) != 1 || got.Steps[0].DisplayReason != admissioncontract.CredentialWithheldReason {
		t.Fatal("MCP run_get lost withholding", got.Steps)
	}
	if !strings.Contains(got.Steps[0].Detail, "armed: patch-only") {
		t.Fatal("MCP run_get lost patch-only fact", got.Steps)
	}
	raw, _ := json.Marshal(got)
	var out bytes.Buffer
	if err := (application{out: &out}).render(raw, false, commonOptions{}); err != nil || !strings.Contains(out.String(), admissioncontract.CredentialWithheldReason) {
		t.Fatal("CLI run get lost withholding", out.String(), err)
	}
	rows, err := f.owners.c.store.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Action: "ci.argo.submit.binding", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ResourceID == r.ID && strings.Contains(row.Details, admissioncontract.CredentialWithheldReason) {
			return
		}
	}
	t.Fatal("run binding audit lost withholding")
}

func (f *composedFixture) checkConditionalBroker(t *testing.T, r stateport.Run) {
	t.Helper()
	template := r.Admission.Workflow.Spec.Templates[0]
	env := map[string]string{}
	for _, v := range template.Container.Env {
		env[v.Name] = v.Value
	}
	if strings.Contains(env[runtimeconfig.SecretPathsEnv], "registry/key") || !strings.Contains(env[runtimeconfig.SecretPathsEnv], "registry/public") {
		t.Fatal("native helper path selection lost withholding", env[runtimeconfig.SecretPathsEnv])
	}
	claims, _ := json.Marshal(map[string]string{"sub": "system:serviceaccount:" + f.config.PipelineNamespace + ":" + template.ServiceAccountName})
	jwt := "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".signature"
	f.prepareComposedSecretRequest(t, r, jwt, env)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(f.ca) {
		t.Fatal("invalid source trust")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: f.publicHostname()}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	for _, item := range []struct {
		path   string
		status int
	}{{"registry/key", 404}, {"registry/public", 200}} {
		body, _ := json.Marshal(secretstore.BrokerRequest{Path: item.path})
		request, err := http.NewRequestWithContext(t.Context(), "POST", "https://"+f.sourceListener.Addr().String()+secretstore.BrokerPath, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("X-Vault-Token", jwt)
		reply, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		assertConditionalReply(t, reply, item.status)
	}
}

func assertConditionalReply(t *testing.T, reply *http.Response, status int) {
	t.Helper()
	var value secretstore.BrokerResponse
	_ = json.NewDecoder(reply.Body).Decode(&value)
	_ = reply.Body.Close()
	if reply.StatusCode != status {
		t.Fatal("delivery ignored condition", reply.StatusCode, status)
	}
	if status == 200 && string(value.Value) != "fixture-public" {
		t.Fatal("unconditional credential was not delivered")
	}
	if status != 200 && len(value.Value) != 0 {
		t.Fatal("withheld credential was delivered")
	}
}

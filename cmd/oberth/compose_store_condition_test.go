//go:build linux && store_integration

package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/stateport"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// This opts into a local store process, with a local TokenReview server, and
// exercises the published ACL below the broker with the admitted Pod identity.
func TestComposedStoreRefusesConditionedPathFromBranchPod(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.prepareSecretCommit(t)
	doc := f.git.Git(t, f.git.Work, "show", "HEAD:.oberth/build.yaml")
	f.git.Write(t, ".oberth/build.yaml", []byte(strings.Replace(doc, "registry/key", "registry/key,registry/public", 1)))
	f.git.CommitFile(t, "mixed store conditions")
	f.git.Git(t, f.git.Work, "push", f.git.Bare, "HEAD:refs/heads/main")
	f.prepareAdministrator(t)
	sign := f.localConditionStore(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindOperatorPush(t)
	f.putConditionalFixtures(t)
	if out, err := f.pushResult(t, "refs/heads/store-branch", "-o", "oberth.run=1"); err != nil {
		t.Fatal("branch push failed", out, err)
	}
	branch := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.Ref == "refs/heads/store-branch" && r.Origin.WorkflowUID != "" })
	f.deliverSource(t, branch)
	f.checkDirectConditionStore(t, branch, sign, false)
	f.git.Write(t, "advance.txt", []byte("new default head\n"))
	commit := f.git.CommitFile(t, "advance default head")
	if out, err := f.pushResult(t, "refs/heads/main", "-o", "oberth.run=1"); err != nil {
		t.Fatal("operator default push failed", out, err)
	}
	main := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.Ref == "refs/heads/main" && r.Origin.WorkflowUID != "" })
	assertConditionedPushAdmission(t, main, commit)
	f.deliverSource(t, main)
	f.checkDirectConditionStore(t, main, sign, true)
}

func (f *composedFixture) checkDirectConditionStore(t *testing.T, r stateport.Run, sign func(string, string) []byte, delivered bool) {
	t.Helper()
	template := r.Admission.Workflow.Spec.Templates[0]
	pod, err := f.kube.CoreV1().Pods(f.config.PipelineNamespace).Get(t.Context(), r.Origin.WorkflowName, meta.GetOptions{})
	if err != nil || pod.UID == "" || pod.Spec.ServiceAccountName != template.ServiceAccountName {
		t.Fatal("admitted Pod identity differs", err)
	}
	var delivery runtimeconfig.SecretDelivery
	for _, env := range template.Container.Env {
		if env.Name == runtimeconfig.SecretConfigEnv {
			if err := json.Unmarshal([]byte(env.Value), &delivery); err != nil {
				t.Fatal(err)
			}
		}
	}
	client, err := secretstore.New(secretstore.Connection{URL: delivery.Address, ServerName: delivery.ServerName, CA: []byte(delivery.CAPEM)})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	cfg := secretstore.Config(delivery.Access)
	jwt := sign(pod.Namespace, pod.Spec.ServiceAccountName)
	values, err := client.Fetch(t.Context(), cfg, jwt, []string{"registry/public"})
	if err != nil || string(values["registry/public"]) != "fixture-public" {
		t.Fatal("sibling unavailable at store", err)
	}
	values, err = client.Fetch(t.Context(), cfg, jwt, []string{"registry/key"})
	if delivered {
		if err != nil || string(values["registry/key"]) != "fixture-secret" {
			t.Fatal("default push was withheld at store", err)
		}
		return
	}
	if err == nil || len(values) != 0 {
		t.Fatal("branch Pod read conditioned value directly from store")
	}
	var session struct {
		Auth struct {
			Token string `json:"client_token"`
		} `json:"auth"`
	}
	_, err = client.JSON(t.Context(), secretstore.Request{Method: "POST", Path: "/auth/" + cfg.AuthMount + "/login", Body: map[string]string{"role": cfg.StepRole, "jwt": string(jwt)}}, &session)
	if err != nil || session.Auth.Token == "" {
		t.Fatal("branch store login failed", err)
	}
	defer func() { _ = client.Revoke(t.Context(), []byte(session.Auth.Token)) }()
	account, err := identityname.Name(identityname.Key{Repository: gittest.Repository, File: ".oberth/build.yaml", Step: "build"}, identityname.StepCIDefault)
	if err != nil {
		t.Fatal(err)
	}
	status, err := client.JSON(t.Context(), secretstore.Request{Method: "GET", Path: "/" + cfg.Mount + "/steps/" + account + "/registry/key", Token: []byte(session.Auth.Token)}, nil)
	if status != http.StatusForbidden || err == nil {
		t.Fatal("store ACL did not refuse conditioned account", status)
	}
}

func (f *composedFixture) localConditionStore(t *testing.T) func(string, string) []byte {
	t.Helper()
	address := startConditionStore(t)
	target, _ := url.Parse("http://" + address)
	f.config.SecretStore.Audience = "condition-store"
	cfg := storeConfiguration(f.config)
	sign, auth := configureConditionReview(t, cfg)
	proxy := httptest.NewTLSServer(conditionStoreProxy(target, auth))
	t.Cleanup(proxy.Close)
	f.config.SecretStore.Address = proxy.URL
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: proxy.Certificate().Raw})
	if err := os.WriteFile(f.config.Files.SecretStoreCA, ca, 0600); err != nil {
		t.Fatal(err)
	}
	client, err := secretstore.New(secretstore.Connection{URL: proxy.URL, ServerName: "example.com", CA: ca})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	root := []byte("condition-fixture-root")
	if err := client.Setup(t.Context(), root, cfg); err != nil {
		t.Fatal("local store setup failed", err)
	}
	if err := os.WriteFile(f.config.Files.SecretStoreToken, sign(cfg.ServerNamespace, cfg.ServerAccount), 0600); err != nil {
		t.Fatal(err)
	}
	return sign
}

// The local process has no in-cluster files. Substitute the local TokenReview
// configuration at bootstrap; Setup installs and checks actual policies/roles.
// Only auth configuration is adapted; login and store reads reach the store.
func conditionStoreProxy(target *url.URL, auth map[string]any) *httputil.ReverseProxy {
	p := httputil.NewSingleHostReverseProxy(target)
	direct := p.Director
	p.Director = func(r *http.Request) {
		direct(r)
		if r.Method != "POST" || !strings.HasSuffix(r.URL.Path, "/config") {
			return
		}
		raw, _ := io.ReadAll(r.Body)
		bootstrap := []byte(`{"disable_local_ca_jwt":false,"kubernetes_host":"https://kubernetes.default.svc"}`)
		if bytes.Equal(raw, bootstrap) {
			raw, _ = json.Marshal(auth)
		}
		r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	}
	p.ModifyResponse = func(r *http.Response) error {
		if r.Request.Method != "GET" || !strings.HasSuffix(r.Request.URL.Path, "/config") || r.StatusCode != http.StatusOK {
			return nil
		}
		var reply map[string]any
		err := json.NewDecoder(r.Body).Decode(&reply)
		_ = r.Body.Close()
		if err != nil {
			return err
		}
		if data, ok := reply["data"].(map[string]any); ok {
			data["kubernetes_host"] = "https://kubernetes.default.svc"
			data["disable_local_ca_jwt"] = false
		}
		raw, err := json.Marshal(reply)
		r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
		r.Header.Del("Content-Length")
		return err
	}
	return p
}

func startConditionStore(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	command := exec.CommandContext(ctx, "bao", "server", "-dev", "-dev-listen-address="+address, "-dev-root-token-id=condition-fixture-root")
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = time.Second
	command.Stdout, command.Stderr = io.Discard, io.Discard
	if err := command.Start(); err != nil {
		t.Fatal("local store did not start", err)
	}
	t.Cleanup(func() { cancel(); _ = command.Wait() })
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("local store startup timed out")
		case <-ticker.C:
			req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+address+"/v1/sys/health", nil)
			response, err := http.DefaultClient.Do(req)
			if err == nil {
				_ = response.Body.Close()
				if response.StatusCode == 200 {
					return address
				}
			}
		}
	}
}

func configureConditionReview(t *testing.T, cfg secretstore.Config) (func(string, string) []byte, map[string]any) {
	t.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer := conditionSigner{private: private, audience: cfg.Audience}
	sign := func(ns, name string) []byte { return signer.jwt(t, ns, name) }
	reviewer := httptest.NewTLSServer(http.HandlerFunc(conditionReviewHandler))
	t.Cleanup(reviewer.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: reviewer.Certificate().Raw})
	public, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	auth := map[string]any{"kubernetes_host": reviewer.URL, "kubernetes_ca_cert": string(ca), "token_reviewer_jwt": string(sign("review", "review")), "disable_local_ca_jwt": true, "disable_iss_validation": true, "pem_keys": []string{string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public}))}}
	return sign, auth
}

type conditionSigner struct {
	private  *rsa.PrivateKey
	audience string
}

func (s conditionSigner) jwt(t *testing.T, ns, name string) []byte {
	t.Helper()
	expires, ok := t.Deadline()
	if !ok {
		t.Fatal("store integration needs a test deadline")
	}
	claims, _ := json.Marshal(map[string]any{"sub": "system:serviceaccount:" + ns + ":" + name, "iss": "kubernetes/serviceaccount", "aud": []string{s.audience}, "exp": expires.Add(time.Hour).Unix(), "iat": expires.Add(-time.Hour).Unix(), "kubernetes.io": map[string]any{"namespace": ns, "serviceaccount": map[string]string{"name": name, "uid": "uid-" + name}}})
	input := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + base64.RawURLEncoding.EncodeToString(claims)
	hash := sha256.Sum256([]byte(input))
	signature, err := rsa.SignPKCS1v15(rand.Reader, s.private, crypto.SHA256, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	return []byte(input + "." + base64.RawURLEncoding.EncodeToString(signature))
}

func conditionReviewHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		parts := strings.Split(r.URL.Path, "/")
		name, ns := parts[len(parts)-1], parts[len(parts)-3]
		_ = json.NewEncoder(w).Encode(map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]string{"name": name, "namespace": ns, "uid": "uid-" + name}})
		return
	}
	var review struct {
		Spec struct {
			Token     string   `json:"token"`
			Audiences []string `json:"audiences"`
		} `json:"spec"`
	}
	if json.NewDecoder(r.Body).Decode(&review) != nil {
		w.WriteHeader(400)
		return
	}
	parts := strings.Split(review.Spec.Token, ".")
	if len(parts) != 3 {
		w.WriteHeader(400)
		return
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claim struct {
		Subject string `json:"sub"`
	}
	if err != nil || json.NewDecoder(bytes.NewReader(raw)).Decode(&claim) != nil {
		w.WriteHeader(400)
		return
	}
	_, name, _ := strings.Cut(strings.TrimPrefix(claim.Subject, "system:serviceaccount:"), ":")
	_ = json.NewEncoder(w).Encode(map[string]any{"apiVersion": "authentication.k8s.io/v1", "kind": "TokenReview", "status": map[string]any{"authenticated": true, "audiences": review.Spec.Audiences, "user": map[string]any{"username": claim.Subject, "uid": "uid-" + name}}})
}

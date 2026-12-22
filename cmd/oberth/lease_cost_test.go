package main

import (
	"context"
	"encoding/pem"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sshserver"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"k8s.io/utils/clock"
)

func TestLeaseTransportCost(t *testing.T) {
	state := leaseFixtureStore(t)
	childEnv, requests, _, _ := leaseFixtureAPI(t, state, fake.Bindings())
	binary := composeBinary(t)
	cli := func() *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), binary, "run", "get", strings.Repeat("a", 32), "--json")
		cmd.Env = childEnv
		return cmd
	}
	if got := sampleLeaseCost(t, "oberth run get", cli, requests); got != 40 {
		t.Fatalf("20 CLI operations made %d requests, want 20 work requests and 20 cleanup requests", got)
	}
	git := leaseFixtureGit(t, state, binary)
	git.Git(t, git.Work, "fetch", "oberth") // Warm the already-unchanged ref and object store.
	git.packs.Store(0)
	git.books.Store(0)
	fetch := func() *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), git.Binary, "fetch", "oberth")
		cmd.Dir = git.Work
		cmd.Env = leaseGitEnv()
		return cmd
	}
	if got := sampleLeaseCost(t, "git fetch", fetch, &git.packs); got != 20 {
		t.Fatalf("20 Git operations made %d pack requests, want 20", got)
	}
	if got := git.books.Load(); got != 20 {
		t.Fatalf("20 Git operations made %d lease bookings, want 20 piggybacked on channel-open", got)
	}
	t.Logf("git lease bookings on channel-open = %d", git.books.Load())
}

func sampleLeaseCost(t *testing.T, label string, command func() *exec.Cmd, requests *atomic.Int64) int64 {
	t.Helper()
	before := requests.Load()
	var times [20]time.Duration
	for i := range times {
		start := time.Now() //nolint:forbidigo // Measure a real process invocation end to end.
		if output, err := command().CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", label, err, output)
		}
		times[i] = time.Since(start) //nolint:forbidigo // Measure the real process completion time.
	}
	slices.Sort(times[:])
	t.Logf("%s: n=20 median=%s worst=%s requests=%d", label, (times[9]+times[10])/2, times[19], requests.Load()-before)
	return requests.Load() - before
}

func leaseFixtureStore(t *testing.T) *store.Store {
	t.Helper()
	state, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "state.db"), store.DefaultOptions(clock.RealClock{}.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	return state
}

func leaseFixtureAPI(t *testing.T, state *store.Store, bindings apicontract.Bindings) ([]string, *atomic.Int64, *httptest.Server, *fake.Authenticator) {
	t.Helper()
	runtime := fake.NewClock().Runtime()
	runtime.Now = clock.RealClock{}.Now
	registry, err := api.Builtin(bindings)
	if err != nil {
		t.Fatal(err)
	}
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "person", AuthMethod: "bearer", Kind: "agent"}, CredentialID: "fixture-credential"}
	auth := fake.NewAuth(caller)
	server, err := api.New(api.Config{AgentLeases: state, Registry: registry, Auth: auth, Runtime: runtime,
		Classify: publicerr.Classify, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	requests := new(atomic.Int64)
	apiServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		server.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(apiServer.Close)
	t.Cleanup(server.BeginDrain)
	dir := t.TempDir()
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	token, ca := filepath.Join(dir, "token"), filepath.Join(dir, "ca.pem")
	if err = client.WritePrivate(token, []byte("valid")); err != nil {
		t.Fatal(err)
	}
	if err = client.WritePrivate(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: apiServer.Certificate().Raw})); err != nil {
		t.Fatal(err)
	}
	return append(leaseGitEnv(), "XDG_CONFIG_HOME="+dir, "OBERTH_URL="+apiServer.URL, "OBERTH_CA_FILE="+ca, "OBERTH_TOKEN_FILE="+token), requests, apiServer, auth
}

func leaseGitEnv() []string {
	return []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
}

type leaseGitFixture struct {
	*gittest.Fixture
	packs, books            atomic.Int64
	leaseID                 atomic.Pointer[string]
	endLease                atomic.Pointer[func()]
	ended                   chan struct{}
	address, pins, identity string
}

func leaseFixtureGit(t *testing.T, state *store.Store, binary string, afterPack ...func(*leaseGitFixture, sshserver.Session)) *leaseGitFixture {
	t.Helper()
	return leaseFixtureGitRun(t, state, binary, func(ctx context.Context, f *leaseGitFixture, session sshserver.Session) error {
		if err := runLeaseFixturePack(ctx, f, session); err != nil {
			return err
		}
		for _, observe := range afterPack {
			observe(f, session)
		}
		return nil
	})
}

func leaseFixtureGitRun(t *testing.T, state *store.Store, binary string, run func(context.Context, *leaseGitFixture, sshserver.Session) error) *leaseGitFixture {
	t.Helper()
	f := &leaseGitFixture{Fixture: gittest.New(t), ended: make(chan struct{}, 1)}
	dir := t.TempDir()
	hostKey, host := composeSSHKey(t, dir, "host")
	identity, key := composeSSHKey(t, dir, "client")
	private, err := client.ReadPrivate(hostKey)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey(private)
	clear(private)
	if err != nil {
		t.Fatal(err)
	}
	if err = state.RegisterKey(t.Context(), stateport.Action{Actor: "operator"}, stateport.Key{Identity: "person", Kind: "agent", ParkOnPush: true, Scope: []string{"origin"}, Fingerprint: ssh.FingerprintSHA256(key)}); err != nil {
		t.Fatalf("register fixture SSH key: %v", err)
	}
	now := clock.RealClock{}.Now
	owner := &serverOwners{c: &composition{store: state, clock: serverClock{Now: now}}}
	config := sshserver.Config{Signer: signer, Lookup: owner.sshIdentity, Now: now, Run: func(ctx context.Context, session sshserver.Session) error {
		f.packs.Add(1)
		id := stateport.AgentLeaseAttribution(ctx, session.Identity.Actor).ID
		f.leaseID.Store(&id)
		return run(ctx, f, session)
	}}
	config.BookLease = func(ctx context.Context, identity sshserver.Identity, request gitport.AgentLeaseRequest) (sshserver.AgentLease, error) {
		f.books.Add(1)
		lease, err := owner.bookGitLease(ctx, identity, request)
		if err == nil {
			f.endLease.Store(&lease.End)
			end := lease.End
			lease.End = func() {
				end()
				select {
				case f.ended <- struct{}{}:
				default:
				}
			}
		}
		return lease, err
	}
	server, err := sshserver.New(config)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, listener) }()
	t.Cleanup(func() { cancel(); <-done })
	address := listener.Addr().String()
	pins := filepath.Join(dir, "known_hosts")
	if err = os.WriteFile(pins, []byte(knownhosts.Line([]string{address}, host)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	flow := flowSession{ctx: t.Context(), app: application{directory: f.Work, executable: func() (string, error) { return binary, nil }}}
	command, err := flow.pushCommand(dir, pins, &url.URL{Scheme: "ssh", Host: address}, identity)
	if err != nil {
		t.Fatal(err)
	}
	if err = flow.bindGitRemote(gittest.Repository, command); err != nil {
		t.Fatal(err)
	}
	f.address, f.pins, f.identity = address, pins, identity
	return f
}

func runLeaseFixturePack(ctx context.Context, f *leaseGitFixture, session sshserver.Session) error {
	cmd := exec.CommandContext(ctx, f.Binary, "-c", "receive.advertisePushOptions=true", strings.TrimPrefix(session.Command.Service, "git-"), f.Bare)
	cmd.Env, cmd.Stdout, cmd.Stderr = leaseGitEnv(), session.Output, session.Diagnostics
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer stdin.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(stdin, session.Input)
		_ = stdin.Close()
	}()
	return cmd.Wait()
}

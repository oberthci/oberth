package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"golang.org/x/crypto/ssh"
)

type keyProbeGit struct {
	gitport.Git
	read func(context.Context, string, string) (gitport.Ref, error)
}

func (g keyProbeGit) RemoteRef(ctx context.Context, repo, ref string) (gitport.Ref, error) {
	return g.read(ctx, repo, ref)
}

func upstreamKeyAdministration(t *testing.T, names ...string) serverAdministration {
	t.Helper()
	clock := fake.NewClock()
	dir := t.TempDir()
	db, err := store.Create(t.Context(), filepath.Join(dir, "state.db"), store.DefaultOptions(clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	key, _ := composeSSHKey(t, t.TempDir(), "mounted-key")
	a := serverAdministration{&serverOwners{c: &composition{store: db, config: serverConfig{DatabaseFile: filepath.Join(dir, "state.db"), Files: serverFiles{ForgeKey: key}}, diagnostic: &bytes.Buffer{}}}}
	a.owner.c.clock.Now = time.Now //nolint:forbidigo // Probe context deadlines follow wall time.
	for _, name := range names {
		keyName := "shared"
		if name == "dedicated" {
			keyName = name
		}
		u := stateport.Upstream{Name: name, Org: name + "team", Kind: "ssh", BaseURL: "ssh://" + name + ".oberth.ci/" + name + "team", KeyName: keyName}
		if err = db.RegisterUpstream(t.Context(), stateport.Action{Actor: "operator"}, u); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func replacementUpstreamKey(t *testing.T) (string, ssh.PublicKey) {
	t.Helper()
	path, public := composeSSHKey(t, t.TempDir(), "replacement")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	return string(raw), public
}

func TestUpstreamSharedKeyRequiresConfirmationBeforeWrite(t *testing.T) {
	a := upstreamKeyAdministration(t, "a", "b", "dedicated", "removed")
	if err := a.owner.c.store.RemoveUpstream(t.Context(), stateport.Action{Actor: "operator"}, "removed"); err != nil {
		t.Fatal(err)
	}
	private, _ := replacementUpstreamKey(t)
	before, err := a.PublicIdentity(t.Context(), "shared")
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.PersistKey(t.Context(), apicontract.UpstreamProvideKeyArgs{Name: "a", PrivateKey: private})
	problem := publicerr.Classify(err)
	if err == nil || problem.Reason() != "Shared identity needs confirmation." || !strings.Contains(problem.Remedy(), "--shared") || !slices.Equal(problem.Context, []string{"Affected upstreams: a, b"}) {
		t.Fatal("shared key replacement did not require explicit confirmation with the affected names")
	}
	after, err := a.PublicIdentity(t.Context(), "shared")
	if err != nil || before.PublicKey != after.PublicKey {
		t.Fatal("refusal changed shared identity")
	}
	path := filepath.Join(a.identityDirectory("shared"), "id_ed25519")
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("refusal wrote an imported key")
	}
	assertNoUpstreamPrivateKey(t, private, problem.Error())
}

func TestUpstreamKeyScopeAndPrivatePersistence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name              string
		names             []string
		shared, dedicated bool
		scope             string
		affected          []string
	}{
		{"single", []string{"a"}, false, false, "shared identity replaced; affects: a", []string{"a"}},
		{"shared", []string{"a", "b", "dedicated"}, true, false, "shared identity replaced; affects: a, b", []string{"a", "b"}},
		{"dedicated", []string{"a", "b", "dedicated"}, false, true, "dedicated identity for dedicated", []string{"dedicated"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := upstreamKeyAdministration(t, tc.names...)
			private, public := replacementUpstreamKey(t)
			name, keyName := "a", "shared"
			if tc.dedicated {
				name, keyName = "dedicated", "dedicated"
			}
			out, err := a.PersistKey(t.Context(), apicontract.UpstreamProvideKeyArgs{Name: name, PrivateKey: private, Shared: tc.shared, DedicatedKey: tc.dedicated})
			if err != nil || out.Scope != tc.scope || out.PublicKey != string(ssh.MarshalAuthorizedKey(public)) || out.Fingerprint != ssh.FingerprintSHA256(public) {
				t.Fatal("key import lost its scope or public identity", err)
			}
			assertUpstreamKeyPersisted(t, a, keyName, private)
			assertUncheckedKeyUpstreams(t, out.Upstreams, tc.affected)
			assertUpstreamKeyResultPrivate(t, a, private, out)
			if tc.dedicated {
				untouched, err := a.PublicIdentity(t.Context(), "shared")
				if err != nil || untouched.PublicKey == out.PublicKey {
					t.Fatal("dedicated import changed the shared identity")
				}
			}
		})
	}
}

func TestUpstreamKeyScopeFlagsCannotBypassSharedGuard(t *testing.T) {
	t.Parallel()
	for _, tc := range []apicontract.UpstreamProvideKeyArgs{
		{Name: "a", DedicatedKey: true}, {Name: "a", Shared: true, DedicatedKey: true}, {Name: "dedicated", Shared: true},
	} {
		a := upstreamKeyAdministration(t, "a", "b", "dedicated")
		tc.PrivateKey, _ = replacementUpstreamKey(t)
		_, err := a.PersistKey(t.Context(), tc)
		if err == nil || publicerr.Classify(err).Reason() != "Identity scope does not match." {
			t.Fatal("scope flags bypassed the identity guard")
		}
	}
}

func TestUpstreamSameSharedKeyNeedsNoConfirmation(t *testing.T) {
	a := upstreamKeyAdministration(t, "a", "b")
	raw, err := os.ReadFile(a.owner.c.config.Files.ForgeKey)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	out, err := a.PersistKey(t.Context(), apicontract.UpstreamProvideKeyArgs{Name: "a", PrivateKey: string(raw)})
	if err != nil || out.Scope != "shared identity unchanged; affects: a, b" {
		t.Fatal("unchanged identity was refused", err)
	}
}

func TestUpstreamSharedKeyProbesEveryAffectedUpstream(t *testing.T) {
	a := upstreamKeyAdministration(t, "a", "b", "c", "dedicated")
	private, public := replacementUpstreamKey(t)
	prepareUpstreamKeyProbes(t, a, []string{"a", "b", "c", "dedicated"})
	var checked []string
	a.owner.checks = &app.Checks{Deadline: context.WithTimeout, Git: keyProbeGit{read: func(ctx context.Context, repo, ref string) (gitport.Ref, error) {
		name, _, _ := strings.Cut(repo, "/")
		identity, err := a.PublicIdentity(ctx, "shared")
		if err != nil || identity.PublicKey != string(ssh.MarshalAuthorizedKey(public)) {
			t.Fatal("probe ran before the shared write")
		}
		checked = append(checked, name)
		if name != "b" {
			return gitport.Ref{}, errors.New(gitssh.ReasonIdentityRefused + "\nprivate child diagnostics")
		}
		return gitport.Ref{}, nil
	}}}
	out, err := a.PersistKey(t.Context(), apicontract.UpstreamProvideKeyArgs{Name: "b", PrivateKey: private, Shared: true})
	if err != nil || !slices.Equal(checked, []string{"a", "b", "c"}) || len(out.Upstreams) != 3 {
		t.Fatal("key change stopped probing after a refusal", checked, err)
	}
	for _, probe := range out.Upstreams {
		if probe.Name == "b" {
			if probe.Pending == nil || *probe.Pending {
				t.Fatal("readable upstream was refused")
			}
		} else {
			assertRefusedUpstreamKey(t, probe, public)
		}
	}
	assertUpstreamKeyResultPrivate(t, a, private, out)
}

func prepareUpstreamKeyProbes(t *testing.T, a serverAdministration, names []string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(a.pinsPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.pinsPath(), []byte("pins"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if _, err := a.owner.c.store.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, name+"/"+name+"team/widget"); err != nil {
			t.Fatal(err)
		}
	}
}

func assertUpstreamKeyPersisted(t *testing.T, a serverAdministration, keyName, private string) {
	t.Helper()
	path := filepath.Join(a.identityDirectory(keyName), "id_ed25519")
	data, err := os.ReadFile(path)
	if err != nil || string(data) != private {
		t.Fatal("key not persisted")
	}
	clear(data)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("key permissions are not private")
	}
}

func assertUncheckedKeyUpstreams(t *testing.T, probes []apicontract.Upstream, want []string) {
	t.Helper()
	var names []string
	for _, probe := range probes {
		names = append(names, probe.Name)
		if probe.Pending == nil || !*probe.Pending || probe.DisplayReason != "No repository was checked." {
			t.Fatal("unprobed upstream claimed verified access")
		}
	}
	if !slices.Equal(names, want) {
		t.Fatal("key import reported another scope", names)
	}
}

func assertRefusedUpstreamKey(t *testing.T, probe apicontract.Upstream, public ssh.PublicKey) {
	t.Helper()
	if probe.Pending == nil || !*probe.Pending || probe.DisplayReason != forgeKeyRefusedReason || !strings.Contains(probe.Remedy, "Add this public key on "+probe.Name+".oberth.ci") || !strings.Contains(strings.Join(probe.Context, "\n"), ssh.FingerprintSHA256(public)) {
		t.Fatal("refused upstream lacks its key fingerprint and forge remedy")
	}
	if publicerr.CheckMessage(probe.DisplayReason, 40) != nil || publicerr.CheckMessage(probe.Remedy, 120) != nil {
		t.Fatal("unbounded diagnostic")
	}
}

func assertUpstreamKeyResultPrivate(t *testing.T, a serverAdministration, private string, out apicontract.UpstreamKeyResult) {
	t.Helper()
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data) + a.owner.c.diagnostic.(*bytes.Buffer).String()
	if strings.Contains(text, "private child diagnostics") {
		t.Fatal("private probe diagnostics escaped")
	}
	assertNoUpstreamPrivateKey(t, private, text)
}

func assertNoUpstreamPrivateKey(t *testing.T, private, output string) {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(private), "\n") {
		if strings.Contains(output, line) {
			t.Fatal("private key appeared in output or logs")
		}
	}
}

type upstreamKeyCLIHandler struct{ a serverAdministration }

func (h upstreamKeyCLIHandler) Prepare(_ context.Context, _ apicontract.Caller, q apicontract.UpstreamProvideKeyArgs) (apicontract.Call[apicontract.UpstreamKeyResult], error) {
	return func(ctx context.Context) (apicontract.UpstreamKeyResult, error) { return h.a.PersistKey(ctx, q) }, nil
}

func TestUpstreamKeyCLIReadsSharedFlagAndRendersScope(t *testing.T) {
	t.Parallel()
	for _, jsonOutput := range []bool{false, true} {
		a := upstreamKeyAdministration(t, "a", "b")
		bindings := fake.Bindings()
		bindings.UpstreamProvideKey.Handler = upstreamKeyCLIHandler{a}
		command, output, diagnostic := fixture(t, bindings)
		private, _ := replacementUpstreamKey(t)
		raw, err := json.Marshal(apicontract.UpstreamProvideKeyArgs{Name: "a", PrivateKey: private})
		if err != nil {
			t.Fatal(err)
		}
		command.in = bytes.NewReader(raw)
		if code := command.run(t.Context(), []string{"upstream", "provide", "key", "-"}); code != 1 || !strings.Contains(diagnostic.String(), "Affected upstreams: a, b") {
			t.Fatal("CLI hid shared replacement refusal")
		}
		assertNoUpstreamPrivateKey(t, private, output.String()+diagnostic.String())
		output.Reset()
		diagnostic.Reset()
		command.in = bytes.NewReader(raw)
		args := []string{"upstream", "provide", "key", "-", "--shared"}
		if jsonOutput {
			args = append(args, "--json")
		}
		if code := command.run(t.Context(), args); code != 0 || !strings.Contains(output.String(), "shared identity replaced; affects: a, b") {
			t.Fatal("CLI did not confirm and render the shared scope", code, diagnostic.String())
		}
		if jsonOutput {
			var decoded apicontract.UpstreamKeyResult
			if err = json.Unmarshal(output.Bytes(), &decoded); err != nil || len(decoded.Upstreams) != 2 {
				t.Fatal("key result was not decoded", err)
			}
		}
		assertNoUpstreamPrivateKey(t, private, output.String()+diagnostic.String()+a.owner.c.diagnostic.(*bytes.Buffer).String())
	}
}

func TestUpstreamInvalidKeyNeverAppearsInDiagnostics(t *testing.T) {
	a := upstreamKeyAdministration(t, "a", "b")
	raw := "private-key-marker-that-must-not-be-echoed"
	_, err := a.PersistKey(t.Context(), apicontract.UpstreamProvideKeyArgs{Name: "a", PrivateKey: raw, Shared: true})
	if err == nil || publicerr.Classify(err).Reason() != "Private key is invalid." {
		t.Fatal("invalid private key was accepted")
	}
	assertNoUpstreamPrivateKey(t, raw, err.Error()+a.owner.c.diagnostic.(*bytes.Buffer).String())
}

func TestStdinPublicFlagsCannotOverrideOrSupplyPrivateFields(t *testing.T) {
	row, _, ok := findCommand(commands(), []string{"upstream", "provide", "key"})
	if !ok {
		t.Fatal("key command missing")
	}
	for _, tc := range []struct {
		raw  string
		args []string
		want string
	}{
		{`{"name":"a","shared":false}`, []string{"-", "--shared"}, "duplicate argument shared"},
		{`{"name":"a","Shared":false}`, []string{"-", "--shared"}, "duplicate argument shared"},
		{`{"name":"a"}` + strings.Repeat(" ", row.definition.InputBytes), []string{"-", "--shared"}, "tool input must be a bounded JSON object"},
		{`{"name":"a"}`, []string{"-", "--private-key", "private-marker"}, "private fields require tool input on stdin"},
		{`{"name":"a"}`, []string{"-", "unexpected"}, "stdin JSON accepts only named public flags"},
	} {
		_, problems := row.toolArgs(t.Context(), tc.args, strings.NewReader(tc.raw), nil)
		if !reflect.DeepEqual(problems, []string{tc.want}) {
			t.Fatal("stdin flag boundary differs", problems)
		}
		if strings.Contains(strings.Join(problems, "\n"), "private-marker") {
			t.Fatal("private flag echoed")
		}
	}
}

func TestForgeKeyRefusalRequiresCompleteShimHeadline(t *testing.T) {
	for _, tc := range []struct{ detail, want string }{
		{gitssh.ReasonIdentityRefused, forgeKeyRefusedReason},
		{"native prefix: " + gitssh.ReasonIdentityRefused, repositoryProbeFailureReason},
		{gitssh.ReasonUnanswered, repositoryProbeFailureReason},
		{gitssh.HostKeyMismatchReason, gitssh.HostKeyMismatchReason},
		{gitssh.ReasonIdentityRefused + "\n" + gitssh.HostKeyMismatchReason, gitssh.HostKeyMismatchReason},
	} {
		reason, remedy := probeFailureMessage(app.ProbeResult{Detail: tc.detail})
		if reason != tc.want {
			t.Fatal("private or transport diagnostic changed the refusal classification", reason)
		}
		if reason == forgeKeyRefusedReason && !strings.Contains(remedy, "Add this public key") {
			t.Fatal("key refusal lost the key remedy")
		}
		if reason == gitssh.HostKeyMismatchReason && strings.Contains(remedy, "Add this public key") {
			t.Fatal("host pin refusal got a key remedy")
		}
	}
}

func TestForgeKeyRefusalKeepsLongForgeOutOfBoundedReason(t *testing.T) {
	_, public := replacementUpstreamKey(t)
	host := strings.Repeat("forge", 35) + ".oberth.ci"
	err := forgeKeyRefusal("origin/team/widget", "ssh://"+host+"/team", string(ssh.MarshalAuthorizedKey(public)))
	problem := publicerr.Classify(err)
	if problem.Reason() != forgeKeyRefusedReason || publicerr.CheckMessage(problem.Reason(), 40) != nil || publicerr.CheckMessage(problem.Remedy(), 120) != nil || !strings.Contains(strings.Join(problem.Context, "\n"), host) {
		t.Fatal("long forge address broke the bounded diagnostic")
	}
}

func TestUpstreamSharedKeyImportsSerializeWriteAndProbe(t *testing.T) {
	t.Parallel()
	a := upstreamKeyAdministration(t, "a", "b")
	prepareUpstreamKeyProbes(t, a, []string{"a", "b"})
	first, _ := replacementUpstreamKey(t)
	second, _ := replacementUpstreamKey(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	a.owner.checks = &app.Checks{Deadline: context.WithTimeout, Git: keyProbeGit{read: func(ctx context.Context, _, _ string) (gitport.Ref, error) {
		switch calls.Add(1) {
		case 1:
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return gitport.Ref{}, ctx.Err()
			}
		}
		return gitport.Ref{}, nil
	}}}
	results := make(chan error, 2)
	go func() {
		_, err := a.PersistKey(t.Context(), apicontract.UpstreamProvideKeyArgs{Name: "a", PrivateKey: first, Shared: true})
		results <- err
	}()
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("first import never reached its probe")
	}
	// The first probe cannot finish until release. Its import must still
	// hold the same lock that a second import needs before writing the key.
	overlapped := a.owner.keyMu.TryLock()
	if overlapped {
		a.owner.keyMu.Unlock()
	}
	go func() {
		_, err := a.PersistKey(t.Context(), apicontract.UpstreamProvideKeyArgs{Name: "b", PrivateKey: second, Shared: true})
		results <- err
	}()
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal("concurrent key import failed", err)
		}
	}
	if overlapped {
		t.Fatal("concurrent import replaced the key before the first probe completed")
	}
}

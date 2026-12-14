package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type readUpgrade struct {
	oldCert, oldKey string
	pruned, first   bool
}

func TestReadRotationMeasuredUpgrade(t *testing.T) {
	for _, command := range [][]string{{"run", "wait", "12345678"}, {"run", "wait", "12345678", "--until", "held"}, {"log", "12345678", "build"}, {"log", "12345678"}} {
		for _, prune := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/prune-before-poll=%v", strings.Join(command, " "), prune), func(t *testing.T) {
				f := newReadRotationFixture(t, "measured")
				f.rotations = 8
				f.upgrade = &readUpgrade{oldCert: f.profile.AdminCert, oldKey: f.profile.AdminKey}
				if prune {
					f.mode = "prune before poll"
				}
				f.app.config.Now = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
				checkMeasuredUpgrade(t, f, command)
			})
		}
	}
}

func checkMeasuredUpgrade(t *testing.T, f *readRotationFixture, command []string) {
	t.Helper()
	if code := f.app.run(t.Context(), command); code != 0 || f.reads != 9 || f.now.Sub(f.since) < 72*time.Second || !f.upgrade.pruned {
		t.Fatalf("code=%d reads=%d elapsed=%s pruned=%v diagnostic=%s", code, f.reads, f.now.Sub(f.since), f.upgrade.pruned, &f.diagnostic)
	}
	if command[0] == "log" {
		checkRotationLines(t, f.out.String(), 9)
	}
}

func checkRotationLines(t *testing.T, output string, lines int) {
	t.Helper()
	for i := 1; i <= lines; i++ {
		if strings.Count(output, fmt.Sprintf("line-%d\n", i)) != 1 {
			t.Fatal("lost or repeated line", output)
		}
	}
}

// Every reply closes its connection, so each old-server poll proves that a new
// TLS handshake still offers the old certificate after the profile is replaced.
func (f *readRotationFixture) rotateUpgrade() {
	if f.reads >= 8 {
		f.now = f.since.Add(72 * time.Second)
		f.advanceUpgrade()
		return
	}
	if f.reads == 1 {
		f.since = f.now
		f.publish(2)
	}
	f.now = f.since.Add(time.Duration(f.reads-1) * 10 * time.Second)
	if f.reads == 7 {
		if err := f.server.Listener.Close(); err != nil {
			f.t.Error(err)
		}
	}
}

func (f *readRotationFixture) advanceUpgrade() {
	elapsed := f.now.Sub(f.since)
	if elapsed >= 71*time.Second && f.expected == 1 {
		listener, err := net.Listen("tcp", f.server.Listener.Addr().String())
		if err != nil {
			f.t.Fatal(err)
		}
		server := httptest.NewUnstartedServer(f.server.Config.Handler)
		server.Listener, server.TLS = listener, f.server.TLS.Clone()
		server.StartTLS()
		f.t.Cleanup(server.Close)
		f.server = server
		f.expected = 2
	}
	pruneAt := 72 * time.Second
	if f.mode == "prune before poll" {
		pruneAt = 70 * time.Second
	}
	if elapsed >= pruneAt && !f.upgrade.pruned {
		for _, path := range []string{f.upgrade.oldCert, f.upgrade.oldKey} {
			if err := os.Remove(path); err != nil {
				f.t.Fatal(err)
			}
		}
		f.upgrade.pruned = true
	}
}

func TestReadRotationJoinedUplink(t *testing.T) {
	for _, mode := range []string{"file changed", "refused"} {
		for _, command := range [][]string{{"log", "12345678", "build"}, {"log", "12345678"}} {
			t.Run(mode+"/"+strings.Join(command, " "), func(t *testing.T) {
				f := newReadRotationFixture(t, "uplink")
				prepareJoinedRead(t, f, mode)
				if code := f.app.run(t.Context(), command); code != 0 || f.reads != 2 {
					t.Fatal(code, f.reads, &f.diagnostic)
				}
				checkRotationLines(t, f.out.String(), 2)
			})
		}
	}
}

func prepareJoinedRead(t *testing.T, f *readRotationFixture, mode string) {
	t.Helper()
	dir := filepath.Dir(f.profile.CAFile)
	cert, key := filepath.Join(dir, "admin.crt"), filepath.Join(dir, "admin.key")
	for from, to := range map[string]string{f.profile.AdminCert: cert, f.profile.AdminKey: key} {
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	f.profile = client.Profile{ServerURL: f.server.URL, Uplink: true}
	raw, err := json.Marshal(f.profile)
	if err != nil {
		t.Fatal(err)
	}
	if err = client.WritePrivate(filepath.Join(dir, "installation.json"), raw); err != nil {
		t.Fatal(err)
	}
	nextCert, nextKey := f.certificate(2, false)
	original := f.server.Config.Handler
	f.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refused := int(r.TLS.PeerCertificates[0].SerialNumber.Int64()) != f.expected
		original.ServeHTTP(w, r)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.generation == 1 && (mode == "file changed" && f.reads == 1 || refused) {
			for path, data := range map[string][]byte{cert: nextCert, key: nextKey} {
				if err := client.WritePrivate(path, data); err != nil {
					t.Error(err)
				}
			}
			f.generation = 2
		}
	})
	f.app.config.Wait = func(ctx context.Context, delay time.Duration) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.now = f.now.Add(delay)
		return ctx.Err()
	}
}

func TestReadRotationEquivalentServerAddress(t *testing.T) {
	for _, source := range []string{"flag", "environment"} {
		t.Run(source, func(t *testing.T) {
			f := newReadRotationFixture(t, "file first")
			command := []string{"run", "wait", "12345678"}
			address := f.server.URL + "/mcp/"
			if source == "flag" {
				command = append(command, "--url", address)
			} else {
				env := f.app.env
				f.app.env = func(name string) string {
					if name == "OBERTH_URL" {
						return address
					}
					return env(name)
				}
			}
			checkReadRotation(t, f, command)
		})
	}
}

func TestReadRotationFirstPollUpgrade(t *testing.T) {
	for _, name := range []string{"run", "commit"} {
		t.Run(name, func(t *testing.T) {
			f := newReadRotationFixture(t, "measured")
			f.rotations = 0
			f.upgrade = &readUpgrade{oldCert: f.profile.AdminCert, oldKey: f.profile.AdminKey, first: true}
			f.app.config.Now = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
			if name == "run" {
				if code := f.app.run(t.Context(), []string{"run", "wait", "12345678"}); code != 0 {
					t.Fatal(code, &f.diagnostic)
				}
			} else {
				session := &flowSession{app: f.app, ctx: t.Context()}
				defer session.close()
				if _, err := session.waitFor(apicontract.WaitArgs{Repo: "forge/team/project", SHA: strings.Repeat("a", 40)}); err != nil {
					t.Fatal(err, &f.diagnostic)
				}
			}
			if f.reads != 1 || f.generation != 2 || f.now.Sub(f.since) < 71*time.Second {
				t.Fatal("first poll did not cross the restart", f.reads, f.generation, f.now.Sub(f.since))
			}
		})
	}
}

// The first long poll has received no answer when the installer publishes the
// replacement. Its socket and listener then disappear for eleven seconds.
func (f *readRotationFixture) interruptFirstRead(w http.ResponseWriter) {
	f.upgrade.first = false
	f.since = f.now
	f.now = f.now.Add(time.Minute)
	f.publish(2)
	if err := f.server.Listener.Close(); err != nil {
		f.t.Error(err)
	}
	connection, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		f.t.Error(err)
		return
	}
	if err = connection.Close(); err != nil {
		f.t.Error(err)
	}
}

func TestReadRotationNewCertificateRefused(t *testing.T) {
	f := newReadRotationFixture(t, "first bad")
	f.expected = 3
	session := &flowSession{app: f.app, ctx: t.Context()}
	defer session.close()
	start := f.now
	calls := 0
	invoke := func(ctx context.Context) error {
		calls++
		var result any
		err := session.remote.Invoke(ctx, "run_get", map[string]any{"id": "12345678"}, &result)
		if calls == 1 {
			f.publish(2)
		}
		return err
	}
	for _, want := range []int{2, 3} {
		if err := session.read(t.Context(), invoke, false); !logAuthenticationFailed(err) || calls != want || !f.now.Equal(start) {
			t.Fatal("refused identity replayed", err, calls, f.now.Sub(start))
		}
	}
}

func TestReadRotationNonAdministratorWaitAfterLog(t *testing.T) {
	for _, bearer := range []bool{false, true} {
		t.Run(fmt.Sprint(bearer), func(t *testing.T) {
			f := newReadRotationFixture(t, "uplink")
			prepareJoinedRead(t, f, "file changed")
			if bearer {
				if err := client.WritePrivate(filepath.Join(f.app.base, "installed", "token"), []byte("test-bearer")); err != nil {
					t.Fatal(err)
				}
			}
			session := &flowSession{app: f.app, ctx: t.Context()}
			defer session.close()
			var result any
			if err := session.invokeLog("run_get", map[string]any{"id": "12345678"}, &result); err != nil {
				t.Fatal(err)
			}

			f.expected = 2
			before := f.requests
			err := session.invoke("run_wait", map[string]any{"id": "12345678"}, &result)
			if !logAuthenticationFailed(err) || f.requests != before+1 {
				t.Fatal("wait renewed a non-administrator", err, f.requests-before)
			}
		})
	}
}

func TestReadRotationTwoChangesInFirstPoll(t *testing.T) {
	for _, name := range []string{"run", "held", "commit"} {
		t.Run(name, func(t *testing.T) {
			f := newReadRotationFixture(t, "measured")
			f.rotations = 0
			f.upgrade = &readUpgrade{oldCert: f.profile.AdminCert, oldKey: f.profile.AdminKey, first: true}
			f.app.config.Now = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
			interruptSecondRead(t, f)
			runFirstPoll(t, f, name)
			if f.generation != 3 || f.reads != 1 {
				t.Fatal("first poll did not cross both changes", f.generation, f.reads)
			}
			for _, name := range []string{"admin-2.crt", "admin-2.key"} {
				if _, err := os.Stat(filepath.Join(filepath.Dir(f.profile.CAFile), name)); !os.IsNotExist(err) {
					t.Fatal("intermediate credentials survived", name, err)
				}
			}
		})
	}
}

func runFirstPoll(t *testing.T, f *readRotationFixture, name string) {
	t.Helper()
	if name == "commit" {
		session := &flowSession{app: f.app, ctx: t.Context()}
		defer session.close()
		if _, err := session.waitFor(apicontract.WaitArgs{Repo: "forge/team/project", SHA: strings.Repeat("a", 40)}); err != nil {
			t.Fatal(err, &f.diagnostic)
		}
	} else {
		command := []string{"run", "wait", "12345678"}
		if name == "held" {
			command = append(command, "--until", "held")
		}
		if code := f.app.run(t.Context(), command); code != 0 {
			t.Fatal(code, &f.diagnostic)
		}
	}
}

// The first repeated long poll also loses its socket before any reply. The
// intermediate pair is pruned, so its transport's next attempt finds no file.
func interruptSecondRead(t *testing.T, f *readRotationFixture) {
	t.Helper()
	original := f.server.Config.Handler
	f.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.PeerCertificates[0].SerialNumber.Int64() != 2 {
			original.ServeHTTP(w, r)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		cert, key := f.profile.AdminCert, f.profile.AdminKey
		f.publish(3)
		f.expected = 3
		for _, path := range []string{cert, key} {
			if err := os.Remove(path); err != nil {
				t.Error(err)
			}
		}
		connection, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		if err = connection.Close(); err != nil {
			t.Error(err)
		}
	})
}

func TestReadRotationExplicitCertificateWithoutProfile(t *testing.T) {
	for _, command := range [][]string{{"run", "wait", "12345678"}, {"log", "12345678", "build"}, {"log", "12345678"}} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			f := newReadRotationFixture(t, "explicit")
			f.rotations = 0
			if err := os.Remove(filepath.Join(f.app.base, "installed", "installation.json")); err != nil {
				t.Fatal(err)
			}
			command = append(command, "--url", f.server.URL, "--ca-file", f.profile.CAFile, "--client-cert", f.profile.AdminCert, "--client-key", f.profile.AdminKey)
			if code := f.app.run(t.Context(), command); code != 0 {
				t.Fatal(code, &f.diagnostic)
			}
		})
	}
}

func TestReadRotationLogCertificatePEM(t *testing.T) {
	f := newReadRotationFixture(t, "explicit")
	data, err := client.ReadPublic(f.profile.AdminCert)
	if err != nil {
		t.Fatal(err)
	}
	if err = client.WritePrivate(f.profile.AdminCert, append(data, data...)); err != nil {
		t.Fatal(err)
	}
	bindings := fake.Bindings()
	bindings.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Run: func(context.Context) (apicontract.RunRecord, error) {
		return apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunPassed, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}}}}, nil
	}}
	bindings.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Run: func(context.Context) (apicontract.LogResult, error) {
		return apicontract.LogResult{Content: "line-1\n"}, nil
	}}
	app, out, diagnostic := fixture(t, bindings)
	original := app.env
	app.env = func(name string) string {
		switch name {
		case "OBERTH_CA_FILE":
			return f.profile.CAFile
		case "OBERTH_CLIENT_CERT":
			return f.profile.AdminCert
		case "OBERTH_CLIENT_KEY":
			return f.profile.AdminKey
		default:
			return original(name)
		}
	}
	if code := app.run(t.Context(), []string{"log", "12345678", "build"}); code != 0 || strings.Count(out.String(), "line-1\n") != 1 {
		t.Fatal(code, out, diagnostic)
	}
}

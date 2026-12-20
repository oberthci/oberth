package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/clientcert/issuer/issuertest"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Real TLS and profile I/O use an injected clock for upgrade sequencing.
type readRotationFixture struct {
	mu                                               sync.Mutex
	t                                                *testing.T
	app                                              application
	out, diagnostic                                  bytes.Buffer
	profile                                          client.Profile
	ca                                               tls.Certificate
	now, since                                       time.Time
	expected, generation, rotations, reads, requests int
	mode                                             string
	server                                           *httptest.Server
	upgrade                                          *readUpgrade
}

func TestReadRotationTLS(t *testing.T) {
	for _, command := range [][]string{{"run", "wait", "12345678"}, {"run", "wait", "12345678", "--until", "held"}, {"log", "12345678", "build"}, {"log", "12345678"}} {
		for _, mode := range []string{"file first", "missing", "twice"} {
			t.Run(strings.Join(command, " ")+"/"+mode, func(t *testing.T) {
				f := newReadRotationFixture(t, mode)
				checkReadRotation(t, f, command)
			})
		}
	}
}

func checkReadRotation(t *testing.T, f *readRotationFixture, command []string) {
	t.Helper()
	code := f.app.run(t.Context(), command)
	if code != 0 || f.generation != f.rotations+1 {
		t.Fatalf("code=%d generation=%d elapsed=%s output=%s diagnostic=%s", code, f.generation, f.now.Sub(f.since), &f.out, &f.diagnostic)
	}
	if command[0] == "log" {
		for i := 1; i <= f.rotations+1; i++ {
			if strings.Count(f.out.String(), fmt.Sprintf("line-%d\n", i)) != 1 {
				t.Fatal("lost or repeated log line", &f.out)
			}
		}
	}
}

func TestReadRotationFlowWaits(t *testing.T) {
	for _, name := range []string{"commit", "promotion", "publication"} {
		t.Run(name, func(t *testing.T) {
			f := newReadRotationFixture(t, "file first")
			session := &flowSession{app: f.app, ctx: t.Context()}
			defer session.close()
			var err error
			switch name {
			case "commit":
				_, err = session.waitFor(apicontract.WaitArgs{Repo: "forge/team/project", SHA: strings.Repeat("a", 40)})
			case "promotion":
				_, err = session.promotionStatus("12345678")
			case "publication":
				err = session.releaseReceipt("12345678")
			}
			if err != nil || f.generation != 2 || f.reads != 2 {
				t.Fatal("wait stopped across rotation", err, f.reads, &f.diagnostic)
			}
		})
	}
}

func TestReadRotationRefusalBounds(t *testing.T) {
	for _, mode := range []string{"unchanged", "first bad", "mutating", "ca", "url", "identity", "selection"} {
		t.Run(mode, func(t *testing.T) {
			f := newReadRotationFixture(t, mode)
			checkReadRefusal(t, f)
		})
	}
}

func checkReadRefusal(t *testing.T, f *readRotationFixture) {
	t.Helper()
	mode := f.mode
	start := f.now
	command := []string{"run", "wait", "12345678"}
	if mode == "mutating" {
		command = []string{"run", "cancel", "12345678"}
	}
	code := f.app.run(t.Context(), command)
	if mode == "selection" {
		if code != 0 || f.generation != 2 {
			t.Fatal("followed current profile", code, &f.diagnostic)
		}
		return
	}
	if code != 1 {
		t.Fatal("refusal was lost", code, &f.out, &f.diagnostic)
	}
	checkReadRefusalBound(t, f, start)
}

func checkReadRefusalBound(t *testing.T, f *readRotationFixture, start time.Time) {
	t.Helper()
	mode := f.mode
	switch mode {
	case "unchanged":
		if !f.now.Equal(start) || !strings.Contains(f.diagnostic.String(), "Caller credentials are invalid.") {
			t.Fatal("unchanged refusal bound", f.now.Sub(start), &f.diagnostic)
		}
	case "first bad", "mutating":
		if f.requests != 1 || !f.now.Equal(start) {
			t.Fatal("first refusal repeated", f.requests, f.now.Sub(start))
		}
	case "ca", "url", "identity":
		if f.reads != 1 {
			t.Fatal("followed changed authority", f.reads)
		}
	}

}

func newReadRotationFixture(t *testing.T, mode string) *readRotationFixture {
	t.Helper()
	f := &readRotationFixture{t: t, mode: mode, expected: 1, generation: 1, rotations: 1}
	if mode == "twice" {
		f.rotations = 2
	}
	f.now = time.Now() //nolint:forbidigo // Real TLS certificates need a current validity period; waits use f.now.
	base := t.TempDir()
	if err := os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "installed")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	authority, err := issuertest.GenerateAuthority(rand.Reader, func() time.Time { return f.now })
	if err != nil {
		t.Fatal(err)
	}
	f.ca, err = tls.X509KeyPair(authority["ca.crt"], authority["ca.key"])
	if err != nil {
		t.Fatal(err)
	}
	f.profile = client.Profile{Identity: "admin", CAFile: filepath.Join(dir, "ca.crt")}
	if err = client.WritePrivate(f.profile.CAFile, authority["ca.crt"]); err != nil {
		t.Fatal(err)
	}
	serverCert, serverKey := f.certificate(99, true)
	pair, err := tls.X509KeyPair(serverCert, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(authority["ca.crt"])
	f.server = httptest.NewUnstartedServer(http.HandlerFunc(f.serve))
	f.server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, Certificates: []tls.Certificate{pair}}
	f.server.StartTLS()
	t.Cleanup(f.server.Close)
	f.profile.ServerURL = f.server.URL
	f.publish(1)
	f.app = application{base: base, in: strings.NewReader(""), out: &f.out, diagnostic: &f.diagnostic, env: func(name string) string {
		if name == "OBERTH_PROFILE" {
			return "installed"
		}
		return ""
	}, config: client.Config{Now: func() time.Time { return f.now }, Wait: f.wait}}
	f.selectProfile()
	if mode == "first bad" || mode == "mutating" {
		f.expected = 2
	}
	return f
}

func (f *readRotationFixture) selectProfile() {
	t := f.t
	if f.mode == "selection" {
		f.app.env = func(string) string { return "" }
		if err := os.Symlink("installed", filepath.Join(f.app.base, "current")); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *readRotationFixture) certificate(serial int, server bool) ([]byte, []byte) {
	f.t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		f.t.Fatal(err)
	}
	parent, err := x509.ParseCertificate(f.ca.Certificate[0])
	if err != nil {
		f.t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(int64(serial)), Subject: pkix.Name{CommonName: "admin"}, NotBefore: f.now.Add(-time.Hour), NotAfter: f.now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	if server {
		leaf.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
		leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	if f.mode == "identity" && serial > 1 {
		leaf.Subject.CommonName = "other"
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, parent, pub, f.ca.PrivateKey.(crypto.Signer))
	if err != nil {
		f.t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		f.t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})
}

func (f *readRotationFixture) publish(generation int) {
	f.t.Helper()
	dir := filepath.Dir(f.profile.CAFile)
	cert, key := f.certificate(generation, false)
	f.profile.AdminCert, f.profile.AdminKey = filepath.Join(dir, fmt.Sprintf("admin-%d.crt", generation)), filepath.Join(dir, fmt.Sprintf("admin-%d.key", generation))
	for path, raw := range map[string][]byte{f.profile.AdminCert: cert, f.profile.AdminKey: key} {
		if err := client.WritePrivate(path, raw); err != nil {
			f.t.Fatal(err)
		}
	}
	data, err := json.Marshal(f.profile)
	if err != nil {
		f.t.Fatal(err)
	}
	if err = client.WritePrivate(filepath.Join(dir, "installation.json"), data); err != nil {
		f.t.Fatal(err)
	}
	f.generation = generation
}

func (f *readRotationFixture) wait(ctx context.Context, delay time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(delay)
	if f.upgrade != nil {
		f.advanceUpgrade()
		return ctx.Err()
	}
	return ctx.Err()
}

func (f *readRotationFixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	w.Header().Set("Connection", "close")
	w.Header().Set("Content-Type", "application/json")
	if int(r.TLS.PeerCertificates[0].SerialNumber.Int64()) != f.expected {
		problem := map[string]any{"code": publicerr.Forbidden, "reason": "Caller credentials are invalid.", "remedy": "Reconnect with a current bearer or verified client certificate."}
		w.WriteHeader(http.StatusUnauthorized)
		if err := json.NewEncoder(w).Encode(problem); err != nil {
			f.t.Error(err)
		}
		return
	}
	if r.URL.Path == apicontract.CommandLeaseEndPath {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var wire struct {
		Params struct {
			Name      string
			Arguments json.RawMessage
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
		f.t.Error(err)
		return
	}
	if f.upgrade != nil && f.upgrade.first && f.reads == 0 && (wire.Params.Name == "run_wait" || wire.Params.Name == "commit_wait") {
		f.interruptFirstRead(w)
		return
	}
	f.serveRead(w, wire.Params.Name, wire.Params.Arguments)
}

func (f *readRotationFixture) serveRead(w http.ResponseWriter, name string, input json.RawMessage) {
	run := stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunRunning, Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepRunning}}}
	if f.reads > f.rotations {
		run.Status, run.Steps[0].Status = stepmodel.RunPassed, stepmodel.StepPassed
	}
	switch name {
	case "run_get":
		f.reply(w, apicontract.RunRecord{RunSummary: run}, false)
	case "run_hold_list":
		f.reply(w, apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{RunID: run.ID, Step: "build", NodeID: "node", PodUID: "pod", Generation: 1, Actionable: true}, PodName: "held-pod"}}}, false)
	case "run_wait", "commit_wait":
		f.serveWait(w, input, run)
	case "promote_status":
		f.reads++
		result := apicontract.PromotionWaitResult{TimedOut: f.reads == 1, Promotion: &model.Promotion{ID: "12345678", Status: model.PromotionPassed}}
		f.reply(w, result, false)
		if result.TimedOut {
			f.rotate()
		}
	case "events_wait":
		f.reads++
		result := apicontract.EventResult{TimedOut: f.reads == 1}
		if !result.TimedOut {
			result.Events = []model.AgentEvent{{ID: 1, Kind: string(model.EventReleasePublished)}}
			result.NextAfterID = 1
		}
		f.reply(w, result, false)
		if result.TimedOut {
			f.rotate()
		}
	case "run_logs":
		f.serveLog(w, input)
	default:
		f.t.Error("unexpected tool", name)
		f.reply(w, map[string]any{}, false)
	}
}

func (f *readRotationFixture) serveWait(w http.ResponseWriter, input json.RawMessage, run stepmodel.RunSummary) {
	f.reads++
	result := apicontract.WaitResult{TimedOut: f.reads <= f.rotations, Run: &run}
	if !result.TimedOut {
		var args apicontract.RunWaitArgs
		if err := json.Unmarshal(input, &args); err != nil {
			f.t.Error(err)
		}
		if args.Until != "held" {
			result.Run.Status = stepmodel.RunPassed
		}
	}
	f.reply(w, result, false)
	if result.TimedOut {
		f.rotate()
	}
}

func (f *readRotationFixture) serveLog(w http.ResponseWriter, input json.RawMessage) {
	f.reads++
	var args apicontract.RunLogsArgs
	if err := json.Unmarshal(input, &args); err != nil {
		f.t.Error(err)
	}
	want := int64((f.reads - 1) * 7)
	if args.ByteOffset != nil && *args.ByteOffset != want {
		f.t.Error("cursor changed", *args.ByteOffset, want)
	}
	f.reply(w, apicontract.LogResult{Content: fmt.Sprintf("line-%d\n", f.reads), Meta: logcontract.Meta{NextByteOffset: int64(f.reads * 7), Follow: f.reads <= f.rotations}}, false)
	if f.reads <= f.rotations {
		f.rotate()
	}
}

func (f *readRotationFixture) rotate() {
	if f.upgrade != nil {
		f.rotateUpgrade()
		return
	}
	f.since = f.now
	old := f.profile.AdminCert
	if f.mode == "file first" {
		f.publish(f.generation + 1)
		f.expected = f.generation
	} else {
		f.expected++
		if f.mode != "unchanged" && f.mode != "uplink" {
			f.publish(f.expected)
		}
	}
	switch f.mode {
	case "file first", "missing", "ca", "url", "identity", "selection":
		if err := os.Remove(old); err != nil {
			f.t.Error(err)
		}
	}

	f.changeAuthority()
	if f.mode == "url" {
		f.profile.ServerURL = "https://elsewhere.invalid"
		f.publish(f.expected)
	}
	if f.mode == "identity" {
		f.publish(f.expected)
	}
	if f.mode == "selection" {
		if err := os.Remove(filepath.Join(f.app.base, "current")); err != nil {
			f.t.Error(err)
		}
		if err := os.Symlink("elsewhere", filepath.Join(f.app.base, "current")); err != nil {
			f.t.Error(err)
		}
	}
}

func (f *readRotationFixture) changeAuthority() {
	if f.mode == "ca" {
		raw, err := client.ReadPublic(f.profile.CAFile)
		if err != nil {
			f.t.Fatal(err)
		}
		other, err := issuertest.GenerateAuthority(rand.Reader, func() time.Time { return f.now })
		if err != nil {
			f.t.Fatal(err)
		}
		if err = client.WritePrivate(f.profile.CAFile, append(raw, other["ca.crt"]...)); err != nil {
			f.t.Fatal(err)
		}
		f.publish(f.expected)
	}
}

func (f *readRotationFixture) reply(w http.ResponseWriter, value any, refused bool) {
	if err := json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"structuredContent": value, "isError": refused}}); err != nil {
		f.t.Error(err)
	}
}

func TestReadRotationFirstRefusal(t *testing.T) {
	for _, command := range [][]string{{"run", "wait", "12345678", "--json"}, {"log", "12345678"}, {"log", "12345678", "build"}} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			f := newReadRotationFixture(t, "first bad")
			start := f.now
			if code := f.app.run(t.Context(), command); code != 1 || f.requests != 1 || !f.now.Equal(start) {
				t.Fatal("first refusal repeated", code, f.requests, &f.diagnostic)
			}
		})
	}
}

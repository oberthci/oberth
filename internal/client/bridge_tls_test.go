package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type tlsMemoryListener struct {
	incoming chan net.Conn
	closed   chan struct{}
	once     sync.Once
}

func (l *tlsMemoryListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.incoming:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *tlsMemoryListener) Close() error { l.once.Do(func() { close(l.closed) }); return nil }
func (*tlsMemoryListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8443}
}
func (l *tlsMemoryListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.incoming <- tlsMemoryConn{server}:
		return client, nil
	case <-ctx.Done():
		_ = client.Close()
		_ = server.Close()
		return nil, ctx.Err()
	}
}

type tlsMemoryConn struct{ net.Conn }

func (tlsMemoryConn) SetWriteDeadline(time.Time) error { return nil }

// The running bridge presents the certificate that oberth renew installs on its next call.
func TestBridgeRenewAndStdout(t *testing.T) {
	cfg, peers, _, _, rt := tlsBridgeConfig(t)
	dir := filepath.Join(cfg.Base, cfg.Profile)
	diagnostic := &lockedBuffer{}
	cfg.Diagnostic = diagnostic
	p := newBridgePeer(t, cfg)
	p.discover()
	if <-peers != 100 {
		t.Fatal("initial client identity missing")
	}
	p.send(1, "ping", nil)
	p.frame()
	select {
	case <-peers:
		t.Fatal("unchanged identity discarded connection")
	default:
	}
	checkPinnedBridgeTools(t, p)
	if got := diagnostic.String(); got != "" {
		t.Fatalf("bridge certificate far from expiry printed: %q", got)
	}
	renewBridgeIdentity(t.Context(), t, cfg, peers)
	p.send(2, "ping", nil)
	p.frame()
	select {
	case serial := <-peers:
		if serial != 2 {
			t.Fatal("stale client certificate")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("renewal never reached a new TLS handshake")
	}
	if rt.TLSClientConfig.InsecureSkipVerify || rt.Proxy != nil {
		t.Fatal("bridge widened trust")
	}
	other, _ := certificate(t, 101)
	if err := WritePrivate(filepath.Join(dir, "admin.crt"), other); err != nil {
		t.Fatal(err)
	}
	p.send(3, "ping", nil)
	if data := p.frame(); !bytesContainRPCError(data) {
		t.Fatal("mismatched replacement identity accepted")
	}
}

func checkPinnedBridgeTools(t *testing.T, p *bridgePeer) {
	t.Helper()
	for _, name := range []string{"run_get", "run_rerun"} {
		p.tool(name, name, map[string]string{"id": "11111111"}, nil)
		id, _ := json.Marshal(name)
		if _, refused, _, err := apicontract.ToolPayloadForID(p.frame(), id); err != nil || refused {
			t.Fatal("pinned joined tool failed", name, err)
		}
	}
}

func bytesContainRPCError(data []byte) bool {
	var v struct{ Error any }
	return json.Unmarshal(data, &v) == nil && v.Error != nil
}

func tlsBridgeConfig(t *testing.T) (BridgeConfig, chan int64, tls.Certificate, []byte, *http.Transport) {
	t.Helper()
	clock := fake.NewClock()
	ca, key := lastingCertificate(t, 100, 90*24*time.Hour, "oberth.local")
	pair, err := tls.X509KeyPair(ca, key)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca)
	peers := make(chan int64, 8)
	l := &tlsMemoryListener{incoming: make(chan net.Conn), closed: make(chan struct{})}
	serverConfig := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, Time: clock.Now, VerifyConnection: func(s tls.ConnectionState) error { peers <- s.PeerCertificates[0].SerialNumber.Int64(); return nil }}
	s := &http.Server{Handler: fake.BridgeLeaseHandler(server(t, renewingBindings(t, pair, clock.Now))), ErrorLog: log.New(io.Discard, "", 0)}
	served := make(chan error, 1)
	go func() { served <- s.Serve(tls.NewListener(l, serverConfig)) }()
	t.Cleanup(func() { _ = s.Close(); <-served })
	cfg := bridgeProfile(t, nil)
	dir := filepath.Join(cfg.Base, cfg.Profile)
	for name, data := range map[string][]byte{"installation.json": []byte(`{"server_url":"https://oberth.local","uplink":true}`), "ca.crt": ca, "admin.crt": ca, "admin.key": key} {
		if err := WritePrivate(filepath.Join(dir, name), data); err != nil {
			t.Fatal(err)
		}
	}
	rt, err := transport(Options{CAFile: filepath.Join(dir, "ca.crt"), ClientCert: filepath.Join(dir, "admin.crt"), ClientKey: filepath.Join(dir, "admin.key")})
	if err != nil {
		t.Fatal(err)
	}
	if !rt.TLSClientConfig.RootCAs.Equal(roots) {
		t.Fatal("bridge trusts authorities outside its pinned profile")
	}
	rt.DialContext = l.dial
	rt.TLSClientConfig.Time = clock.Now
	cfg.Config.Transport = rt
	return cfg, peers, pair, key, rt
}

// renewingBindings sign the submitted request for 30 days, as the server's client_renew does.
func renewingBindings(t *testing.T, pair tls.Certificate, now func() time.Time) apicontract.Bindings {
	t.Helper()
	b := fake.Bindings()
	h := &fake.Handler[apicontract.ClientRenewArgs, apicontract.Identity]{}
	h.Run = func(context.Context) (apicontract.Identity, error) {
		requests, _, _ := h.Observed()
		certificate, err := signedClient(pair, []byte(requests[len(requests)-1].CSR), clientLeaf(2, now(), 30*24*time.Hour))
		return apicontract.Identity{Identity: "lane", Scope: []string{":push", "origin/team/widget"}, Certificate: certificate}, err
	}
	b.ClientRenew.Handler = h
	b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "run1", Status: stepmodel.RunPassed}}}
	return b
}

func clientLeaf(serial int64, now time.Time, life time.Duration) *x509.Certificate {
	return &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(life), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
}

func signedClient(pair tls.Certificate, raw []byte, leaf *x509.Certificate) (string, error) {
	csr, err := clientcert.ParseCSR(raw)
	if err != nil {
		return "", err
	}
	ca, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return "", err
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, csr.PublicKey, pair.PrivateKey)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), err
}

// renewBridgeIdentity follows oberth renew: a separate client of the same profile calls
// client_renew with the current certificate and installs the reply beside the retained key.
func renewBridgeIdentity(ctx context.Context, t *testing.T, cfg BridgeConfig, peers chan int64) {
	t.Helper()
	dir := filepath.Join(cfg.Base, cfg.Profile)
	key, err := ReadPrivate(filepath.Join(dir, "admin.key"))
	if err != nil {
		t.Fatal(err)
	}
	ca, err := ReadPublic(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	csr, err := RenewalCSR(key)
	if err != nil {
		t.Fatal(err)
	}
	current, err := ReadPublic(filepath.Join(dir, "admin.crt"))
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := clientcert.ParseCertificate(current)
	if err != nil {
		t.Fatal(err)
	}
	profile, profileDir, err := loadProfile(cfg.Base, cfg.Profile)
	if err != nil {
		t.Fatal(err)
	}
	renewal, err := New(Config{Options: inheritProfile(Options{}, profile, profileDir), Transport: cfg.Config.Transport, Now: cfg.Config.Now})
	if err != nil {
		t.Fatal(err)
	}
	defer renewal.Close()
	var result apicontract.Identity
	if err = renewal.Invoke(ctx, "client_renew", apicontract.ClientRenewArgs{CSR: string(csr)}, &result); err != nil {
		t.Fatal(err)
	}
	if serial := <-peers; serial != leaf.SerialNumber.Int64() {
		t.Fatal("renewal did not authenticate with the current certificate", serial)
	}
	if err := InstallRenewed(filepath.Join(dir, "admin.crt"), Renewal{Key: key, CA: ca, Certificate: result.Certificate, Now: cfg.Config.Now()}); err != nil {
		t.Fatal(err)
	}
}

// With 6 days left a running bridge gives one renewal line a day, on stderr and in the next
// tool answer the agent reads, and stops after renewal.
func TestBridgeNotesCertificateExpiryOncePerDay(t *testing.T) {
	cfg, peers, pair, _, _ := tlsBridgeConfig(t)
	clock := fake.NewClock()
	cfg.Config.Now = clock.Now
	dir := filepath.Join(cfg.Base, cfg.Profile)
	key, err := ReadPrivate(filepath.Join(dir, "admin.key"))
	if err != nil {
		t.Fatal(err)
	}
	csr, err := RenewalCSR(key)
	if err != nil {
		t.Fatal(err)
	}
	expiring, err := signedClient(pair, csr, clientLeaf(3, clock.Now(), 6*24*time.Hour+time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = WritePrivate(filepath.Join(dir, "admin.crt"), []byte(expiring)); err != nil {
		t.Fatal(err)
	}
	diagnostic := &lockedBuffer{}
	cfg.Diagnostic = diagnostic
	p := newBridgePeer(t, cfg)
	p.discover()
	<-peers
	const notice = "Client certificate expires at 2026-01-07T01:00:00Z. Run OBERTH_PROFILE=test oberth renew."
	answered := 0
	ping := func(id int) {
		p.tool(id, "run_get", map[string]any{"id": "run1"}, nil)
		data := p.frame()
		if bytesContainRPCError(data) || !bytes.Contains(data, []byte(`run1`)) {
			t.Fatalf("bridge call failed: %s", data)
		}
		answered += bytes.Count(data, []byte(notice))
	}
	notices := func(want int) {
		t.Helper()
		if got := diagnostic.String(); got != strings.Repeat(notice+"\n", want) || answered != want {
			t.Fatalf("want %d expiry notices, %d in answers: %q", want, answered, got)
		}
	}
	ping(1)
	ping(2)
	notices(1)
	clock.Advance(23 * time.Hour)
	ping(3)
	notices(1)
	clock.Advance(time.Hour)
	ping(4)
	ping(5)
	notices(2)
	renewBridgeIdentity(t.Context(), t, cfg, peers)
	clock.Advance(24 * time.Hour)
	ping(6)
	notices(2)
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(data)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

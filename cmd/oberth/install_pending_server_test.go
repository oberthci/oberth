package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type pendingAdministratorServer struct {
	engine                                      *installer.Engine
	server                                      *httptest.Server
	oldClient                                   *client.Client
	database                                    string
	mu                                          sync.Mutex
	accepted                                    [32]byte
	schema                                      int
	refusals, oldStateReads, oldBackupTransfers int
}

func newPendingAdministratorServer(t *testing.T, engine *installer.Engine, schema int) *pendingAdministratorServer {
	t.Helper()
	p := &pendingAdministratorServer{engine: engine, schema: schema}
	if schema == 22 {
		p.database = previousUpgradeDatabase(t)
	} else {
		p.database = filepath.Join(t.TempDir(), "state.sqlite")
		s, err := store.Create(t.Context(), p.database, store.DefaultOptions(engine.Now))
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	p.server = httptest.NewUnstartedServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.server.Close)
	return p
}

func (p *pendingAdministratorServer) address() string {
	return "https://" + p.server.Listener.Addr().String()
}

func (p *pendingAdministratorServer) start(t *testing.T, profile installer.Profile) {
	t.Helper()
	ca, err := p.engine.Cluster.Client.CoreV1().Secrets(profile.Namespace).Get(t.Context(), "oberth-ca", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(ca.Data["tls.crt"], ca.Data["tls.key"])
	if err != nil {
		t.Fatal(err)
	}
	certificate := &x509.Certificate{SerialNumber: big.NewInt(17), NotBefore: p.engine.Now().Add(-time.Minute), NotAfter: p.engine.Now().AddDate(1, 0, 0), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, certificate, pair.Leaf, pair.Leaf.PublicKey, pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(pair.Leaf)
	pair.Certificate = [][]byte{der}
	p.server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Time: p.engine.Now, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, Certificates: []tls.Certificate{pair}}
	p.server.StartTLS()
	p.accept(t, profile)
	cert, err := client.ReadPublic(profile.AdminCert)
	if err != nil {
		t.Fatal(err)
	}
	key, err := client.ReadPrivate(profile.AdminKey)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	identity, err := tls.X509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	p.oldClient, err = client.New(client.Config{Options: client.Options{URL: p.address()}, Now: p.engine.Now,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, Certificates: []tls.Certificate{identity}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.oldClient.Close)
}

func (p *pendingAdministratorServer) accept(t *testing.T, profile installer.Profile) {
	t.Helper()
	raw, err := client.ReadPublic(profile.AdminCert)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := clientcert.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.accepted = sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	p.mu.Unlock()
}

func (p *pendingAdministratorServer) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	p.mu.Lock()
	accepted := sha256.Sum256(r.TLS.PeerCertificates[0].RawSubjectPublicKeyInfo) == p.accepted
	if !accepted {
		p.refusals++
	}
	schema := p.schema
	if accepted && r.URL.Path == "/api/admin/version" {
		p.oldStateReads++
	}
	if accepted && r.URL.Path == "/api/admin/database-backup" {
		p.oldBackupTransfers++
	}
	p.mu.Unlock()
	if !accepted {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(publicerr.New(publicerr.Forbidden, "Caller credentials are invalid.", "Reconnect with a current bearer or verified client certificate.", nil))
		return
	}
	p.reply(w, r, schema)
}

func (p *pendingAdministratorServer) reply(w http.ResponseWriter, r *http.Request, schema int) {
	switch r.URL.Path {
	case "/api/admin/version":
		_ = json.NewEncoder(w).Encode(apicontract.SystemStatus{SchemaVersion: schema, Protocol: stateport.DefaultProtocol(), Ready: true, Version: "v0.30.25"})
	case "/api/admin/database-backup":
		backup, err := store.NewBackup(p.database)
		var archive bytes.Buffer
		if err == nil {
			_, err = backup.Snapshot(r.Context(), stateport.Options{Schema: schema, Protocol: stateport.DefaultProtocol()}, &archive)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(archive.Bytes())
	case "/api/admin/audit-record":
		_ = json.NewEncoder(w).Encode(apicontract.Receipt{})
	default:
		http.NotFound(w, r)
	}
}

func (p *pendingAdministratorServer) assertHandoff(t *testing.T, pending installer.Profile) {
	t.Helper()
	p.mu.Lock()
	refusals, reads, backups := p.refusals, p.oldStateReads, p.oldBackupTransfers
	p.schema = store.Schema
	p.mu.Unlock()
	if refusals < 3 || reads < 2 || backups < 2 {
		t.Fatal("upgrade did not authenticate both source reads and backup with retained authority", refusals, reads, backups)
	}
	_, err := p.oldClient.InstallationState(t.Context())
	if err == nil || publicerr.Classify(err).Code() != publicerr.Forbidden {
		t.Fatal("completed handoff retained old administrator access", err)
	}
	current, err := (installationSession{app: application{config: client.Config{Now: p.engine.Now}}}).profileClient(pending)
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if _, err = current.InstallationState(t.Context()); err != nil {
		t.Fatal("staged administrator did not survive the handoff", err)
	}
}

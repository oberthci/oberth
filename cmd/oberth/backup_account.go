package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/kubeconfig"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type accountDatabase struct {
	client    kubernetes.Interface
	config    installer.BackupJobConfig
	http      *http.Client
	inspector stateport.Backup
	notes     io.Writer
}

func (s accountDatabase) Snapshot(ctx context.Context, options stateport.Options, out io.Writer) (stateport.BackupReport, error) {
	jwt, err := installer.BackupProjection(ctx, s.client, s.config.Installation.Namespace, apicontract.BackupSnapshotAudience)
	if err != nil {
		return stateport.BackupReport{}, backupAccountProblem()
	}
	defer clear(jwt)
	response, err := s.databaseResponse(ctx, jwt)
	if err != nil {
		return stateport.BackupReport{}, backupAccountProblem()
	}
	defer response.Body.Close()
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || media != "application/octet-stream" || response.StatusCode != http.StatusOK {
		if err == nil && media == "application/json" && response.StatusCode >= 400 {
			body, readErr := io.ReadAll(io.LimitReader(response.Body, apicontract.AdminBytes+1))
			if readErr == nil && len(body) <= apicontract.AdminBytes {
				return stateport.BackupReport{}, client.DatabaseBackupRefusal(body, response.StatusCode, s.config.Options.MaxBytes, s.config.Options.WithHistory)
			}
		}
		return stateport.BackupReport{}, backupAccountProblem()
	}
	report, err := s.inspector.Inspect(ctx, options, io.TeeReader(response.Body, out))
	if err == nil {
		err = checkBackupScope(report, options, s.notes)
	}
	return report, err
}

func (a application) backupInCluster(ctx context.Context, r installationRequest, out io.Writer) error {
	if r.text("namespace") == "" || r.text("profile") != "" || r.enabled("dry-run") || r.enabled("database-only") {
		return backupAccountProblem()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	access, err := rest.InClusterConfig()
	if err != nil {
		return backupAccountProblem()
	}
	client, err := kubernetes.NewForConfig(access)
	if err != nil {
		return backupAccountProblem()
	}
	config, err := installer.ReadBackupJob(ctx, client, r.text("namespace"))
	if err != nil {
		return err
	}
	options, limit, err := installationStateOptions(r)
	if err != nil {
		return err
	}
	config.Options.MaxBytes = limit
	config.Options.WithHistory = options.WithHistory
	session := installationSession{app: a, request: r, engine: accountBackupEngine(client, access, config)}
	return session.runAccountBackup(ctx, out, config)
}

func (s installationSession) runAccountBackup(ctx context.Context, out io.Writer, config installer.BackupJobConfig) error {
	r := s.request
	dir, err := os.MkdirTemp("", "oberth-backup-check-*")
	if err != nil {
		return backupAccountProblem()
	}
	defer os.RemoveAll(dir)
	inspector, err := store.NewBackup(filepath.Join(dir, "inspect.sqlite"))
	if err != nil {
		return err
	}
	if err = s.prepareIssueExport(); err != nil {
		return err
	}
	defer s.issueFiles.cleanup()
	s.attachIssueExport(inspector)
	httpClient, err := accountBackupHTTP(config.ServerCA)
	if err != nil {
		return err
	}
	defer httpClient.CloseIdleConnections()
	keep, _ := strconv.Atoi(r.text("keep"))
	database := accountDatabase{client: s.engine.Cluster.Client, config: config, http: httpClient, inspector: inspector, notes: s.app.diagnostic}
	archive, err := s.engine.BackupAccount(ctx, config, installer.BackupConfig{Source: database,
		Path: r.text("out"), Directory: r.text("directory"), Keep: keep, Now: s.app.config.Time(), AllowSharedDirectory: r.enabled("allow-shared-directory")})
	return s.backupResult(out, archive, err)
}

func accountBackupHTTP(ca []byte) (*http.Client, error) {
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, backupAccountProblem()
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

func accountBackupEngine(client kubernetes.Interface, access *rest.Config, config installer.BackupJobConfig) *installer.Engine {
	engine := &installer.Engine{Cluster: kubeconfig.Target{Client: client, Config: access}}
	engine.OpenStore = func(_ context.Context, cfg secretstore.Config) (*secretstore.Client, func(), error) {
		if cfg.ServerNamespace != config.Installation.Namespace {
			return nil, nil, backupAccountProblem()
		}
		name := "oberth-store." + cfg.ServerNamespace + ".svc"
		store, err := secretstore.New(secretstore.Connection{URL: "https://" + name + ":8200", ServerName: name, CA: config.ServerCA, RetryConnect: true})
		return store, func() {
			if store != nil {
				store.Close()
			}
		}, err
	}
	return engine
}

func backupAccountProblem() error {
	return installationProblem("Backup account access is incomplete.", "Use the scoped backup Job in the server namespace; keep operator profiles and decryption keys off the cluster.")
}

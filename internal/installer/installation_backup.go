package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/stateport"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func installationSecretNames() []string {
	return []string{"oberth-admin", "oberth-ca", "oberth-ssh-host", "oberth-forge-key", "oberth-store-tls"}
}

type backupSecret struct {
	Name string            `json:"name"`
	Type corev1.SecretType `json:"type"`
	Data map[string][]byte `json:"data"`
}

type installationBackupInfo struct {
	Version           int            `json:"version"`
	ServerVersion     string         `json:"server_version"`
	ClusterUID        string         `json:"cluster_uid"`
	Namespace         string         `json:"namespace"`
	PipelineNamespace string         `json:"pipeline_namespace"`
	BundledStore      bool           `json:"bundled_store"`
	StoreIncluded     bool           `json:"store_included"`
	Values            map[string]any `json:"values"`
}

// BackupInstallation binds all private reads to a fresh owner and cluster check.
// Database-only upgrade archives continue to use Backup directly.
func (e *Engine) BackupInstallation(ctx context.Context, c BackupConfig) (Archive, error) {
	if c.DryRun {
		return Backup(ctx, c)
	}
	if c.Source == nil {
		return Archive{}, problem("wiring", nil)
	}
	unlock, err := e.Credentials.lock()
	if err != nil {
		return Archive{}, err
	}
	defer unlock()
	profile, err := e.Credentials.profile()
	if err != nil {
		return Archive{}, problem("custody", nil)
	}
	uid, err := e.Cluster.UID(ctx)
	if err != nil {
		return Archive{}, problem("cluster", nil)
	}
	if err = e.Credentials.checkTarget(e.Cluster.Context, uid, profile.Namespace); err != nil {
		return Archive{}, err
	}
	if c.Now.IsZero() && e.Now != nil {
		c.Now = e.Now()
	}
	source, err := e.installationBackupSource(ctx, c.Source, profile, uid)
	if err != nil {
		return Archive{}, err
	}
	c.signing, _, err = e.backupSigning(ctx, profile.Namespace, profile.BackupPublicKey)
	if err != nil {
		return Archive{}, err
	}
	defer clear(c.signing)
	c.manifest = &bundleManifest{}
	source.manifest = c.manifest
	c.Source, c.Installation = source, true
	archive, err := Backup(ctx, c)
	if archive.SHA256 != "" {
		archive.StoreSnapshotHint = source.info.storeHint()
	}
	return archive, err
}

func (e *Engine) installationBackupSource(ctx context.Context, database SnapshotPort, profile Profile, uid string) (installationBackupSource, error) {
	history, err := e.ownedHistory(ctx, profile.Namespace)
	if err != nil {
		return installationBackupSource{}, err
	}
	deployed := history.Deployed
	if deployed.Number > 0 && !deployed.Installer() {
		return installationBackupSource{}, described("backup-release", nil, fmt.Sprintf("Release %s/oberth revision %d was not applied by Oberth.", profile.Namespace, deployed.Number))
	}
	values := deployed.Values
	if deployed.Number == 0 || len(values) == 0 {
		return installationBackupSource{}, described("backup-release", nil, fmt.Sprintf("Release %s/oberth has no deployed Oberth settings (latest revision %d, status %s).", profile.Namespace, history.Latest.Number, history.Latest.Status))
	}
	bundled := settingText(values, "secretStore", "bundled") == "on"
	source := installationBackupSource{database: database, engine: e, info: installationBackupInfo{
		Version: 1, ServerVersion: profile.ServerVersion, ClusterUID: uid, Namespace: profile.Namespace,
		PipelineNamespace: profile.PipelineNamespace, Values: values,
		BundledStore: bundled, StoreIncluded: bundled,
	}}
	return source, nil
}

func (i installationBackupInfo) storeHint() string {
	if i.StoreIncluded {
		return "Includes installation Secrets and the bundled store snapshot."
	}
	return "Includes installation Secrets; external-store backups remain operator-owned."
}

// An update of a bundled store whose backup role is not set up says once how
// to enable full backups, which refuse until then.
const (
	backupSetupReason = "Full backups need store snapshot access."
	backupSetupRemedy = "Run oberth secretstore setup --backup-only --config FILE --ca-file FILE --token-file FILE; retry."
	backupUnverified  = "Full backup: unverified; store access check failed."
)

func (e *Engine) updateSnapshotHint(ctx context.Context, p *Plan) string {
	ctx, cancel := context.WithTimeout(ctx, storeProbe)
	defer cancel()
	values, err := inputs(p.release.chart, p.request.Values, p.choices.Namespace)
	if err != nil || settingText(values, "secretStore", "bundled") != "on" {
		return StoreSnapshotHint
	}
	source := installationBackupSource{engine: e, info: installationBackupInfo{Namespace: p.choices.Namespace, Values: values}}
	available, err := source.snapshotAvailable(ctx)
	if err != nil {
		return backupUnverified
	}
	if !available {
		return backupSetupReason + " " + backupSetupRemedy
	}
	return StoreSnapshotHint
}

func storeAccessProblem() error {
	return publicerr.New(publicerr.Forbidden, "Store snapshot access is missing.", backupSetupRemedy, nil)
}

func (e *Engine) reviewBackup(ctx context.Context, p *Plan) []string {
	values := p.request.Values
	if p.history.Deployed.Number > 0 {
		values = p.history.Deployed.Values
	}
	if settingText(values, "secretStore", "bundled") != "on" {
		return []string{"Full backup: external store data is operator-owned."}
	}
	if p.history.Deployed.Number == 0 {
		return nil // The bundled-store setting names its bootstrap provisioning.
	}
	pending, err := e.Credentials.read("store-init.json")
	clear(pending)
	if err == nil {
		return []string{"Full backup: unavailable until saved store setup completes."}
	}
	if p.previous.BootstrapPending {
		return []string{"Full backup: unverified during administrator handoff."}
	}
	ctx, cancel := context.WithTimeout(ctx, storeProbe)
	defer cancel()
	source := installationBackupSource{engine: e, info: installationBackupInfo{Namespace: p.choices.Namespace, Values: values}}
	available, err := source.snapshotAvailable(ctx)
	if err != nil {
		return []string{backupUnverified, "Check store readiness and backup permissions; run oberth backup --out ARCHIVE before upgrading."}
	}
	if !available {
		return []string{"Full backup: unavailable; store snapshot access is missing.", backupSetupRemedy}
	}
	return []string{"Full backup: bundled-store snapshot access verified."}
}

type installationBackupSource struct {
	database SnapshotPort
	engine   *Engine
	info     installationBackupInfo
	manifest *bundleManifest
}

func (s installationBackupSource) Snapshot(ctx context.Context, options stateport.Options, out io.Writer) (stateport.BackupReport, error) {
	private, err := s.engine.backupSecrets(ctx, s.info.Namespace)
	if err != nil {
		return stateport.BackupReport{}, err
	}
	defer clear(private)
	return (installationBundle{info: s.info, secrets: private, database: s.database, store: s.storeSnapshot, manifest: s.manifest}).write(ctx, out, options)
}

func (e *Engine) backupSecrets(ctx context.Context, namespace string) ([]byte, error) {
	var saved []backupSecret
	defer func() {
		for _, secret := range saved {
			for _, value := range secret.Data {
				clear(value)
			}
		}
	}()
	for _, name := range installationSecretNames() {
		secret, err := e.Cluster.Client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
		valid := validSecret(secret)
		if secret != nil && name == "oberth-admin" {
			valid = len(secret.Data["admin.pub"]) > 0 && len(secret.Data["push.pub"]) > 0
		}
		if err != nil || !valid {
			return nil, recoveryProblem()
		}
		saved = append(saved, backupSecret{Name: name, Type: secret.Type, Data: secret.DeepCopy().Data})
	}
	return json.Marshal(saved)
}

func (s installationBackupSource) storeSnapshot(ctx context.Context, out io.Writer, limit int64) error {
	available, err := s.withBackupStore(ctx, func(client *secretstore.Client, request secretstore.SnapshotRequest) error {
		request.Limit = limit
		return client.Snapshot(ctx, request, out)
	})
	if !available && err == nil {
		return storeAccessProblem()
	}
	return err
}

func (s installationBackupSource) snapshotAvailable(ctx context.Context) (bool, error) {
	var available bool
	_, err := s.withBackupStore(ctx, func(client *secretstore.Client, request secretstore.SnapshotRequest) (err error) {
		available, err = client.SnapshotAvailable(ctx, request)
		return err
	})
	return available, err
}

func (s installationBackupSource) withBackupStore(ctx context.Context, call func(*secretstore.Client, secretstore.SnapshotRequest) error) (bool, error) {
	cfg := secretstore.Config{ServerNamespace: s.info.Namespace,
		AuthMount: valueText(s.info.Values, "secretStore", "auth_mount"),
		Audience:  valueText(s.info.Values, "secretStore", "audience"),
	}
	jwt, err := BackupProjection(ctx, s.engine.Cluster.Client, cfg.ServerNamespace, cfg.Audience)
	if apierrors.IsNotFound(err) || apierrors.IsForbidden(err) {
		return false, nil
	}
	if err != nil {
		return false, recoveryProblem()
	}
	defer clear(jwt)
	client, closeClient, err := s.engine.storeClient(ctx, cfg)
	if err != nil {
		return false, recoveryProblem()
	}
	defer closeClient()
	defer client.Close()
	if err = call(client, secretstore.SnapshotRequest{Config: cfg, JWT: jwt}); err != nil {
		if errors.Is(err, secretstore.ErrSnapshotAccess) {
			return false, storeAccessProblem()
		}
		return false, err
	}
	return true, nil
}

func valueText(values map[string]any, section, field string) string {
	block, _ := values[section].(map[string]any)
	text, _ := block[field].(string)
	return text
}

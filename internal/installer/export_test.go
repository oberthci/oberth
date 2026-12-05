package installer

import (
	"context"
	"crypto/ed25519"
	"time"
)

import "helm.sh/helm/v3/pkg/action"
import "helm.sh/helm/v3/pkg/chart"
import "helm.sh/helm/v3/pkg/storage/driver"
import typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"

// ChartForTest injects native action storage without exposing a production override.
func ChartForTest(config *action.Configuration) ChartLibrary { return ChartLibrary{config: config} }

func ReleaseSecretsForTest(secrets typedcorev1.SecretInterface) driver.Driver {
	return newReleaseSecrets(secrets)
}

func (e *Engine) StorePodForTest(ctx context.Context, namespace string) (string, error) {
	return e.storePod(ctx, namespace)
}

func ReleaseChartForTest(r Release) *chart.Chart { return r.chart }

func RevisionLabelsForTest(r ChartRequest) map[string]string { return revisionLabels(r) }

func RevisionBindingForTest(number int, kind, version string) string {
	return revisionBinding(number, kind, version)
}

// FullArchiveForTest signs like an installation backup, so retention treats the archive as full.
func FullArchiveForTest(c BackupConfig) BackupConfig {
	_, c.signing, _ = ed25519.GenerateKey(nil)
	c.manifest, c.Installation = &bundleManifest{}, true
	return c
}

// UnreadableServerProbeForTest replaces the bypass probe delays and returns the
// production delays, so tests can keep the 30-second rule without waiting it.
func UnreadableServerProbeForTest(delays [3]time.Duration) (production [3]time.Duration, restore func()) {
	previous := unreadableServerProbe
	unreadableServerProbe = delays
	return previous, func() { unreadableServerProbe = previous }
}

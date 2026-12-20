package installer

import (
	"context"
	"crypto/ed25519"
	"reflect"
	"testing"
	"time"
)

import "helm.sh/helm/v3/pkg/action"
import "helm.sh/helm/v3/pkg/chart"
import "helm.sh/helm/v3/pkg/storage/driver"
import definitions "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
import typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
import "sigs.k8s.io/yaml"

// ChartForTest injects native action storage without exposing a production override.
func ChartForTest(config *action.Configuration) ChartLibrary { return ChartLibrary{config: config} }

func ReleaseSecretsForTest(secrets typedcorev1.SecretInterface) driver.Driver {
	return newReleaseSecrets(secrets)
}

func (e *Engine) StorePodForTest(ctx context.Context, namespace string) (string, error) {
	return e.storePod(ctx, namespace)
}

func ReleaseChartForTest(r Release) *chart.Chart { return r.chart }

func CopyReleaseForTest(t *testing.T, release Release) Release {
	t.Helper()
	ch, err := copyChartInput(release.chart)
	if err != nil {
		t.Fatal(err)
	}
	release.chart = ch
	return release
}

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

// UnreadableServerProbeForTest returns the production bypass probe delays.
func UnreadableServerProbeForTest() [3]time.Duration { return unreadableServerProbe() }

// ShortenUnreadableServerProbeForTest replaces the probe delays for one value.
func (m *Maintenance) ShortenUnreadableServerProbeForTest(delays [3]time.Duration) {
	m.probeDelays = &delays
}

// DefinitionHasPayloadForTest keeps reduced fixtures outside submitted-kind coverage.
func DefinitionHasPayloadForTest(kind string) bool {
	return definitionPayload(nil, kind) == "schema missing"
}

func AssertDefinitionCacheUnchangedForTest(t *testing.T) {
	t.Helper()
	definitionFiles.Lock()
	defer definitionFiles.Unlock()
	if len(definitionFiles.byContent) == 0 {
		t.Fatal("workflow definitions did not reach the cache")
	}
	for input, cached := range definitionFiles.byContent {
		var original definitions.CustomResourceDefinition
		if err := yaml.Unmarshal([]byte(input), &original); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(original, cached) {
			t.Errorf("cached workflow definition %s was changed", original.Name)
		}
	}
}

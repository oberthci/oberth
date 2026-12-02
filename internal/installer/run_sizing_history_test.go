package installer

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/kubeconfig"
	"helm.sh/helm/v3/pkg/chart/loader"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kfake "k8s.io/client-go/kubernetes/fake"
)

func TestHistoricalControlRequestsKeepBackupAndDeletionAvailable(t *testing.T) {
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	values, err := ResourceChoices(`{"server":{"requests":{"cpu":"1m","memory":"1Mi"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	p := &Plan{identities: Identities{CA: &corev1.Secret{}}, release: Release{chart: ch}, request: ChartRequest{Chart: ch, Namespace: "oberth", Values: values}}
	// Sizing on and off must both allow historical reads. Review still refuses
	// the same resources, while rollback keeps the recorded choices.
	for _, sized := range []bool{false, true} {
		if sized {
			choice, err := RunSizingChoices(`{"allocatableMilliCPU":10500,"nonRunMilliCPU":1100,"typicalPodMilliCPU":[2000,500,500]}`)
			if err != nil {
				t.Fatal(err)
			}
			values["runs"] = choice["runs"]
		}
		assertHistoricalControlReads(t, p)
	}
}

func assertHistoricalControlReads(t *testing.T, p *Plan) {
	t.Helper()
	resolved, err := inputs(p.release.chart, p.request.Values, "oberth")
	if err != nil || settingText(resolved, "secretStore", "bundled") != "on" {
		t.Fatal("historical read lost bundled-store custody", err)
	}
	if err = reviewControlFloors(p.release, Choices{}, resolved); err == nil {
		t.Fatal("install/upgrade review allowed a starved control")
	}
	if err = reviewControlFloors(p.release, Choices{keepAdministrator: true}, resolved); err != nil {
		t.Fatal("rollback refused recorded resources", err)
	}
	if err = checkDeletions(t.Context(), p.request, nil); err != nil {
		t.Fatal("floor prevented native deletion review", err)
	}
	assertHistoricalBackupCustody(t, p)
}

func assertHistoricalBackupCustody(t *testing.T, p *Plan) {
	t.Helper()
	e := &Engine{Cluster: kubeconfig.Target{Client: kfake.NewClientset()}, Credentials: &ConfigDir{path: t.TempDir()}}
	profile, err := e.profileForPlan(p)
	if err != nil || profile.RecoveryKey != e.Credentials.pathFor("recovery") {
		t.Fatal("historical resources lost RecoveryKey", profile, err)
	}
	if err = e.saveBackupJob(t.Context(), p, Profile{Namespace: "oberth"}); err != nil {
		t.Fatal("floor prevented backup configuration", err)
	}
	cm, err := e.Cluster.Client.CoreV1().ConfigMaps("oberth").Get(t.Context(), "oberth-backup", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var config BackupJobConfig
	if err = json.Unmarshal([]byte(cm.Data["configuration.json"]), &config); err != nil || !config.Installation.BundledStore {
		t.Fatal("backup lost bundled-store recovery", config, err)
	}
}

func TestSaveProfileRefusesInvalidInputsBeforeWritingCustody(t *testing.T) {
	ch, err := loader.Load("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	p := &Plan{identities: Identities{CA: &corev1.Secret{}}, release: Release{chart: ch}, request: ChartRequest{Values: map[string]any{"runs": map[string]any{"sizing": "invalid"}}}}
	_, err = (&Engine{}).saveProfile(t.Context(), p, Identities{}, admin{})
	if err == nil || !strings.Contains(err.Error(), "sizing") {
		t.Fatal("profile ignored failed inputs", err)
	}
}

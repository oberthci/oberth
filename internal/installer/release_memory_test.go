package installer

import (
	"encoding/json"
	"maps"
	"reflect"
	"strconv"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	clientfake "k8s.io/client-go/kubernetes/fake"
)

// ReleaseSnapshotForTest keeps history as the Secret store does, as the JSON of
// each release, without its compression and API objects. A record that a caller
// changes reaches the history only through Create or Update.
func ReleaseSnapshotForTest() *storage.Storage {
	return storage.Init(releaseSnapshots{driver.NewMemory()})
}

type releaseSnapshots struct{ *driver.Memory }

func (m releaseSnapshots) Create(key string, record *release.Release) error {
	stored, err := storedRelease(record)
	if err != nil {
		return err
	}
	return m.Memory.Create(key, stored)
}

func (m releaseSnapshots) Update(key string, record *release.Release) error {
	stored, err := storedRelease(record)
	if err != nil {
		return err
	}
	return m.Memory.Update(key, stored)
}

func (m releaseSnapshots) Get(key string) (*release.Release, error) {
	stored, err := m.Memory.Get(key)
	if err != nil {
		return nil, err
	}
	return storedRelease(stored)
}

func (m releaseSnapshots) Query(labels map[string]string) ([]*release.Release, error) {
	stored, err := m.Memory.Query(labels)
	if err != nil {
		return nil, err
	}
	records := make([]*release.Release, len(stored))
	for i, record := range stored {
		if records[i], err = storedRelease(record); err != nil {
			return nil, err
		}
		// A Secret query, unlike Get, also returns Helm's own labels.
		own := map[string]string{"name": record.Name, "owner": "helm", "status": record.Info.Status.String(), "version": strconv.Itoa(record.Version)}
		if records[i].Labels == nil {
			records[i].Labels = own
		}
		maps.Copy(records[i].Labels, own)
	}
	return records, nil
}

func storedRelease(record *release.Release) (*release.Release, error) {
	raw, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	stored := &release.Release{}
	err = json.Unmarshal(raw, stored)
	stored.Labels = maps.Clone(record.Labels) // Kept beside the JSON, as Secret labels are.
	return stored, err
}

func TestReleaseSnapshotsReadLikeSecrets(t *testing.T) {
	t.Parallel()
	secrets := storage.Init(newReleaseSecrets(clientfake.NewClientset().CoreV1().Secrets("oberth")))
	var read [2]*release.Release
	for i, store := range []*storage.Storage{secrets, ReleaseSnapshotForTest()} {
		ch := &chart.Chart{Metadata: &chart.Metadata{Name: "oberth", AppVersion: "v1"}, Raw: []*chart.File{{Name: "Chart.yaml"}}, Values: map[string]any{"count": 1}}
		ch.AddDependency(&chart.Chart{Metadata: &chart.Metadata{Name: "child"}})
		record := &release.Release{Name: "oberth", Namespace: "oberth", Version: 1, Chart: ch, Config: map[string]any{"count": 2}, Info: &release.Info{Status: release.StatusDeployed}, Labels: map[string]string{"oberth.ci/release-kind": "local"}}
		if err := store.Create(record); err != nil {
			t.Fatal(err)
		}
		for _, change := range []*release.Release{record, lastRelease(t, store), lastRelease(t, store)} {
			change.Info.Status, change.Chart.Values["count"], change.Labels["oberth.ci/release-kind"] = release.StatusFailed, 9, "other"
		}
		read[i] = lastRelease(t, store)
		delete(read[i].Labels, "createdAt")
	}
	if !reflect.DeepEqual(read[0], read[1]) || read[1].Info.Status != release.StatusDeployed || read[1].Chart.Raw != nil {
		t.Fatalf("snapshots differ from Secrets:\n%+v\n%+v", read[0], read[1])
	}
}

func lastRelease(t *testing.T, store *storage.Storage) *release.Release {
	t.Helper()
	last, err := store.Last("oberth")
	if err != nil {
		t.Fatal(err)
	}
	return last
}

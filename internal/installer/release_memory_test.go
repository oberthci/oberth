package installer

import (
	"encoding/json"

	"github.com/mitchellh/copystructure"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
)

// ReleaseMemoryForTest keeps Helm's revision selection and gives each caller
// a detached release, as Secret storage does after decoding.
func ReleaseMemoryForTest() *storage.Storage {
	return storage.Init(releaseMemory{Memory: driver.NewMemory()})
}

// ReleaseSnapshotForTest handles histories whose seed records otherwise go
// through the Secret representation.
func ReleaseSnapshotForTest() *storage.Storage {
	return storage.Init(releaseMemory{Memory: driver.NewMemory(), serialized: true})
}

type releaseMemory struct {
	*driver.Memory
	serialized bool
}

func (m releaseMemory) Create(key string, record *release.Release) error {
	snapshot, err := m.snapshot(record)
	if err != nil {
		return err
	}
	return m.Memory.Create(key, snapshot)
}

func (m releaseMemory) Update(key string, record *release.Release) error {
	snapshot, err := m.snapshot(record)
	if err != nil {
		return err
	}
	return m.Memory.Update(key, snapshot)
}

func (m releaseMemory) Get(key string) (*release.Release, error) {
	record, err := m.Memory.Get(key)
	if err != nil {
		return nil, err
	}
	return cloneStoredRelease(record)
}

func (m releaseMemory) Delete(key string) (*release.Release, error) {
	record, err := m.Memory.Delete(key)
	if err != nil {
		return nil, err
	}
	return cloneStoredRelease(record)
}

func (m releaseMemory) Query(labels map[string]string) ([]*release.Release, error) {
	records, err := m.Memory.Query(labels)
	if err != nil {
		return nil, err
	}
	return cloneStoredReleases(records, func(*release.Release) bool { return true })
}

func (m releaseMemory) List(filter func(*release.Release) bool) ([]*release.Release, error) {
	records, err := m.Memory.List(func(*release.Release) bool { return true })
	if err != nil {
		return nil, err
	}
	return cloneStoredReleases(records, filter)
}

func cloneStoredReleases(records []*release.Release, filter func(*release.Release) bool) ([]*release.Release, error) {
	var result []*release.Release
	for _, record := range records {
		snapshot, err := cloneStoredRelease(record)
		if err != nil {
			return nil, err
		}
		if filter(snapshot) {
			result = append(result, snapshot)
		}
	}
	return result, nil
}

func (m releaseMemory) snapshot(record *release.Release) (*release.Release, error) {
	if !m.serialized {
		return cloneStoredRelease(record)
	}
	source := *record
	source.Config = nil
	if record.Chart != nil {
		// Helm's persisted release holds the chart's public fields.
		chart := *record.Chart
		chart.Raw = nil
		chart.Values = nil
		chart.SetDependencies()
		source.Chart = &chart
	}
	stored, err := cloneStoredRelease(&source)
	if err != nil {
		return nil, err
	}
	// History consumers see JSON values, including float64 for numbers.
	if stored.Config, err = historyJSONValues(record.Config); err != nil {
		return nil, err
	}
	if stored.Chart != nil {
		stored.Chart.Values, err = historyJSONValues(record.Chart.Values)
	}
	return stored, err
}

func cloneStoredRelease(record *release.Release) (*release.Release, error) {
	source := *record
	source.Chart = nil
	source.Config = nil
	copied, err := copystructure.Copy(&source)
	if err != nil {
		return nil, err
	}
	result := copied.(*release.Release)
	result.Config = copyValues(record.Config)
	if record.Chart != nil {
		result.Chart, err = copyChartInput(record.Chart)
	}
	return result, err
}

func historyJSONValues(values map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	var copied map[string]any
	err = json.Unmarshal(raw, &copied)
	return copied, err
}

package installer

import (
	"bytes"
	"slices"
	"sync"

	"github.com/mitchellh/copystructure"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
)

//nolint:gochecknoglobals // Parsed inputs are immutable and always leave the cache as private copies.
var chartInputs struct {
	sync.Mutex
	recent []chartInput
}

type chartInput struct {
	archive []byte
	chart   *chart.Chart
}

const maxCachedChartBytes = 4 << 20

func reloadChart(raw []*chart.File) (*chart.Chart, error) {
	source, err := parsedChartInput(raw)
	if err != nil {
		return nil, err
	}
	return copyChartInput(source)
}

func loadReleaseChart(archive []byte) (*chart.Chart, error) {
	source, err := parsedReleaseChart(archive)
	if err != nil {
		return nil, err
	}
	return copyChartInput(source)
}

func parsedReleaseChart(archive []byte) (*chart.Chart, error) {
	chartInputs.Lock()
	defer chartInputs.Unlock()
	for i, entry := range chartInputs.recent {
		if len(entry.archive) > 0 && bytes.Equal(entry.archive, archive) {
			return useChartInput(i), nil
		}
	}
	source, err := loader.LoadArchive(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	if len(archive) <= maxCachedChartBytes && chartInputSize(source) <= maxCachedChartBytes {
		rememberChartInput(chartInput{archive: bytes.Clone(archive), chart: source})
	}
	return source, nil
}

func parsedChartInput(raw []*chart.File) (*chart.Chart, error) {
	chartInputs.Lock()
	defer chartInputs.Unlock()
	for i, entry := range chartInputs.recent {
		if slices.EqualFunc(entry.chart.Raw, raw, sameChartFile) {
			return useChartInput(i), nil
		}
	}
	files := make([]*loader.BufferedFile, 0, len(raw))
	for _, file := range raw {
		files = append(files, &loader.BufferedFile{Name: file.Name, Data: bytes.Clone(file.Data)})
	}
	source, err := loader.LoadFiles(files)
	if err != nil {
		return nil, err
	}
	if chartInputSize(source) <= maxCachedChartBytes {
		rememberChartInput(chartInput{chart: source})
	}
	return source, nil
}

func useChartInput(index int) *chart.Chart {
	entry := chartInputs.recent[index]
	copy(chartInputs.recent[1:index+1], chartInputs.recent[:index])
	chartInputs.recent[0] = entry
	return entry.chart
}

func rememberChartInput(entry chartInput) {
	const maxRecent = 4
	if len(chartInputs.recent) < maxRecent {
		chartInputs.recent = append(chartInputs.recent, chartInput{})
	}
	copy(chartInputs.recent[1:], chartInputs.recent)
	chartInputs.recent[0] = entry
}

func chartInputSize(source *chart.Chart) int {
	n := 0
	for _, file := range source.Raw {
		n += len(file.Data)
	}
	for _, child := range source.Dependencies() {
		n += chartInputSize(child)
	}
	return n
}

func sameChartFile(a, b *chart.File) bool {
	return a.Name == b.Name && bytes.Equal(a.Data, b.Data)
}

func copyChartInput(source *chart.Chart) (*chart.Chart, error) {
	metadata, err := copystructure.Copy(source.Metadata)
	if err != nil {
		return nil, err
	}
	lock, err := copystructure.Copy(source.Lock)
	if err != nil {
		return nil, err
	}
	clone := &chart.Chart{
		Metadata:  metadata.(*chart.Metadata),
		Lock:      lock.(*chart.Lock),
		Values:    copyValues(source.Values),
		Schema:    bytes.Clone(source.Schema),
		Raw:       copyChartFiles(source.Raw),
		Templates: copyChartFiles(source.Templates),
		Files:     copyChartFiles(source.Files),
	}
	for _, dependency := range source.Dependencies() {
		child, err := copyChartInput(dependency)
		if err != nil {
			return nil, err
		}
		clone.AddDependency(child)
	}
	return clone, nil
}

func copyChartFiles(files []*chart.File) []*chart.File {
	clone := slices.Clone(files)
	for i, file := range files {
		clone[i] = &chart.File{Name: file.Name, Data: bytes.Clone(file.Data)}
	}
	return clone
}

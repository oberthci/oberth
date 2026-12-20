package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// BenchmarkStoreWriteLatency measures the production physical-transaction
// histogram on a real filesystem. Run with a fixed iteration count both
// alone and while a Go build competes for the same filesystem and CPU.
func BenchmarkStoreWriteLatency(b *testing.B) {
	for _, kind := range []string{"audit", "progress", "timing"} {
		b.Run(kind, func(b *testing.B) {
			options := DefaultOptions(time.Now) //nolint:forbidigo // The histogram measures real commit time.
			s, err := Create(b.Context(), filepath.Join(b.TempDir(), "state.sqlite"), options)
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() {
				if err := s.Close(); err != nil {
					b.Error(err)
				}
			})
			write := latencyWrite(b, s, kind)
			var bytes int
			for b.Loop() {
				bytes, err = write()
				if err != nil {
					b.Fatal(err)
				}
			}
			checkLatencyWrites(b, s, kind)
			reportWriteLatency(b, s, bytes)
		})
	}
}

func latencyWrite(b *testing.B, s *Store, kind string) func() (int, error) {
	b.Helper()
	ctx := b.Context()
	if kind == "audit" {
		action := model.AuditAction{Actor: "operator", Action: "fixture.audit", ResourceType: "fixture", ResourceID: "record", Details: `{"message":"` + strings.Repeat("x", 256) + `"}`}
		return func() (int, error) { return len(encode(action)), s.RecordAction(ctx, action) }
	}
	const steps = 41
	id := seedRunView(b, s, steps)
	if kind == "progress" {
		p := stateport.Progress{Steps: make([]stepmodel.RunStep, steps)}
		for i := range p.Steps {
			path := fmt.Sprintf("step-%02d", i)
			p.Steps[i] = stepmodel.RunStep{Path: path, Name: path, Status: stepmodel.StepRunning, StartedAt: new(s.options.Clock().UTC())}
		}
		return func() (int, error) {
			// Change the observed report on every write, avoiding the no-op path.
			p.Diagnostic = &stepmodel.NativeDiagnostic{HoldReportUnavailable: p.Diagnostic == nil || !p.Diagnostic.HoldReportUnavailable}
			return len(encode(p)), s.SaveProgress(ctx, id, p)
		}
	}
	_, err := s.writer.ExecContext(ctx, `UPDATE runs SET origin=? WHERE id=?`, encode(model.RunOrigin{WorkflowUID: "workflow"}), id)
	if err != nil {
		b.Fatal(err)
	}
	value := stepmodel.NativeTiming{WorkflowUID: "workflow", Process: "process"}
	for i := range 12 {
		value.Sources = append(value.Sources, stepmodel.NativeCoverage{Source: fmt.Sprintf("source-%02d", i), Epoch: 1, Healthy: true, LastTrusted: new(s.options.Clock().UTC())})
	}
	batch := stateport.NativeTimingBatch{RunID: id, Workflow: value, Steps: make(map[string]stepmodel.NativeTiming, steps)}
	return func() (int, error) {
		value.Sequence++
		batch.Workflow = value
		for i := range steps {
			batch.Steps[fmt.Sprintf("step-%02d", i)] = value
		}
		return len(encode(batch)), s.SaveNativeTiming(ctx, batch)
	}
}

// All writes must change durable state, not just acquire and roll back a scope.
func checkLatencyWrites(b *testing.B, s *Store, kind string) {
	b.Helper()
	var query string
	switch kind {
	case "audit":
		query = `SELECT count(*) FROM audit`
	case "progress":
		query = `SELECT count(*) FROM events`
	case "timing":
		query = `SELECT min(json_extract(value,'$.sequence')) FROM native_timing WHERE kind IN ('workflow','step')`
	}
	var n int
	if err := s.readers.QueryRowContext(b.Context(), query).Scan(&n); err != nil || n != b.N {
		b.Fatalf("durable %s writes = %d, want %d: %v", kind, n, b.N, err)
	}
}

func reportWriteLatency(b *testing.B, s *Store, bytes int) {
	b.Helper()
	b.Log(s.Metrics())
	h := &s.metrics.transaction
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.count != uint64(b.N) {
		b.Fatalf("physical transactions = %d, want %d", h.count, b.N)
	}
	b.ReportMetric(float64(bytes), "input-B")
	b.ReportMetric(1000*h.seconds/float64(h.count), "ms/tx")
	b.ReportMetric(float64(h.count-h.buckets[5]), "over100ms")
	b.ReportMetric(float64(h.count-h.buckets[6]), "over1s")
}

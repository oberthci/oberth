//go:build observe_cost

package argojob_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Ten percent is the predeclared host-noise allowance. Compare this identical
// replay at each slice; unrelated reads and p95 >=100ms always fail outright.
func TestObserveNativeDatabaseCost(t *testing.T) {
	for _, total := range []int{30, 100} {
		for _, matching := range []int{10, total} {
			t.Run(fmt.Sprintf("observers%d_matching%d", total, matching), func(t *testing.T) { nativeCostReplay(t, total, matching) })
		}
	}
}

func nativeCostReplay(t *testing.T, total, matching int) {
	f := newNativeCostFixture(t, total, matching)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	deadline, ok := t.Deadline()
	if !ok {
		deadline = costNow().Add(2 * time.Minute)
	}
	startup, stopStartup := context.WithDeadline(ctx, deadline)
	defer stopStartup()
	started := costNow()
	ready, watchDone, nativeDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() { defer close(watchDone); _ = f.hub.Run(ctx, func() { close(ready) }) }()
	select {
	case <-ready:
	case <-startup.Done():
		t.Fatalf("shared native watches did not synchronize after %s: %v; reads=%v", costNow().Sub(started), startup.Err(), f.hub.readCounts())
	}
	startupReads := f.hub.readCounts()
	go func() { defer close(nativeDone); _ = f.executor.Run(ctx) }()
	defer func() { cancel(); <-nativeDone; <-watchDone }()
	// Track/Create's initial pass and startup recovery both run before measuring
	// steady-state invalidation. Binding checks above are counted separately.
	costUntil(t, func() bool {
		writes, _ := f.progress.counts()
		return writes >= total && f.hub.observedTwice(f.names, startupReads)
	})
	warmWrites, warmEvidence := f.progress.counts()
	watchCalls := costWatchCalls(f)
	f.argo.ClearActions()
	f.kube.ClearActions()
	f.hub.reset()
	subs := make([]stateport.Subscription, total)
	cursors := make([]int64, total)
	for i := range subs {
		subs[i] = f.store.Subscribe(stateport.ChangeScope{Runs: []string{f.ids[i]}})
		defer subs[i].Close()
		p, err := f.store.Events(ctx, stateport.EventFilter{RunIDs: []string{f.ids[i]}, Limit: 500})
		compositionOK(t, err)
		cursors[i] = p.NextAfterID
	}
	allowed := map[string]bool{}
	for _, name := range f.names[:matching] {
		allowed[name] = true
	}
	trace := costTrace(t, f.path)
	defer func() { compositionOK(t, trace.Close()) }()
	walBefore := costWAL(f.path)
	ioBefore, cpuBefore := costProcessUsage(t)
	storeBefore := costStoreCounters(f.store)
	steadyStart := costNow()
	var reads []time.Duration
	for wave := range 8 {
		costWave(t, steadyStart, wave)
		before, _ := f.progress.counts()
		f.pulse(t, wave)
		costUntil(t, func() bool {
			count, _ := f.progress.counts()
			if count < before+matching {
				return false
			}
			for _, sub := range subs[:matching] {
				if len(sub.C) == 0 {
					return false
				}
			}
			return true
		})
		for i, sub := range subs {
			select {
			case <-sub.C:
				if i >= matching {
					t.Fatal("unrelated durable reader woke", i)
				}
				start := costNow()
				p, err := f.store.Events(ctx, stateport.EventFilter{RunIDs: []string{f.ids[i]}, After: cursors[i], Limit: 500})
				compositionOK(t, err)
				reads = append(reads, costNow().Sub(start))
				cursors[i] = p.NextAfterID
			default:
				if i < matching {
					t.Fatal("matching reader lost committed native change", i)
				}
			}
		}
	}
	// Let the already scheduled, one-second receipt flush finish before sizing WAL.
	select {
	case <-time.After(1100 * time.Millisecond):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if count := f.hub.unrelated(allowed); count != 0 {
		t.Fatal("unrelated native observer reread", count)
	}
	reads = append(reads, nativeCostRawChurn(t, f, subs, cursors)...)
	drainStart := costNow()
	cancel()
	<-nativeDone
	<-watchDone
	t.Logf("startup_native_observations=%d shutdown_drain_ms=%.4f", total*2, float64(costNow().Sub(drainStart))/float64(time.Millisecond))
	writeP95, readP95 := costP95(f.progress.latencies()[warmWrites:]), costP95(reads)
	if writeP95 >= 100*time.Millisecond || readP95 >= 100*time.Millisecond {
		t.Fatal("native p95 exceeds budget", writeP95, readP95)
	}
	metrics := costRows(t, f.path)
	writes := costTraceCounts(t, trace)
	var combined int64
	compositionOK(t, trace.QueryRowContext(t.Context(), `SELECT coalesce(sum(length(CAST(value AS BLOB))),0) FROM native_steps`).Scan(&combined))
	t.Logf("combined_native_projection_and_receipt_bytes=%d (native_steps plus workflow/step/dictionary receipts)", combined+int64(metrics[3]))
	walAfter := costWAL(f.path)
	compositionOK(t, trace.Close())
	compositionOK(t, f.store.Close())
	t.Logf("shutdown_including_database_close_ms=%.4f", float64(costNow().Sub(drainStart))/float64(time.Millisecond))
	storeAfter := costStoreCounters(f.store)
	for name, count := range storeAfter {
		storeAfter[name] = count - storeBefore[name]
	}
	t.Logf("actual_store_latency_counter_deltas=%v (includes silent transactions and shutdown)", storeAfter)
	ioAfter, cpuAfter := costProcessUsage(t)
	t.Logf("steady_wall_ms=%.4f process_cpu_ms=%.4f cumulative_process_write_bytes=%d (all files; not WAL-only)", float64(costNow().Sub(steadyStart))/float64(time.Millisecond), cpuAfter-cpuBefore, ioAfter-ioBefore)
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	totalWrites, evidenceWrites := f.progress.counts()
	t.Logf("progress_transactions=%d evidence_completions=%d event_reader_acquisitions=%d row_mutations=%v", totalWrites-warmWrites, evidenceWrites-warmEvidence, len(reads), writes)
	t.Logf("total=%d matching=%d p95_write_ms=%.4f p95_read_ms=%.4f unrelated_native_reads=0 shared_watches=%d wal_delta=%d heap_bytes=%d native_steps=%d nodes=%d timing_rows=%d timing_bytes=%d", total, matching, float64(writeP95)/float64(time.Millisecond), float64(readP95)/float64(time.Millisecond), watchCalls, walAfter-walBefore, memory.HeapAlloc, metrics[0], metrics[1], metrics[2], metrics[3])
}

func nativeCostRawChurn(t *testing.T, f *nativeCostFixture, subs []stateport.Subscription, cursors []int64) []time.Duration {
	t.Helper()
	before, evidenceBefore := f.progress.counts()
	start := costNow()
	for wave := range 8 {
		costWave(t, start, wave)
		for _, name := range f.pods[:f.matching] {
			pod, err := f.kube.CoreV1().Pods("ci").Get(t.Context(), name, meta.GetOptions{})
			compositionOK(t, err)
			pod.Status.Message = fmt.Sprintf("memory pressure raw-only-%d", wave)
			_, err = f.kube.CoreV1().Pods("ci").UpdateStatus(t.Context(), pod, meta.UpdateOptions{})
			compositionOK(t, err)
		}
	}
	costUntil(t, func() bool { return rawCostSettled(f) })
	select {
	case <-time.After(1100 * time.Millisecond):
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	after, evidenceAfter := f.progress.counts()
	_, currentFacts := reflect.TypeFor[stateport.Progress]().FieldByName("Diagnostic")
	if currentFacts && (after != before || evidenceAfter != evidenceBefore) {
		t.Fatal("raw-only churn rewrote public facts or evidence generations", after-before, evidenceAfter-evidenceBefore)
	}
	reads := rawCostWakes(t, f, subs, cursors)
	wakes := len(reads)
	if currentFacts && wakes != 0 {
		t.Fatal("raw-only receipt refreshed observers", wakes)
	}
	t.Logf("raw_only_progress_transactions=%d raw_only_evidence_completions=%d raw_only_wakes=%d", after-before, evidenceAfter-evidenceBefore, wakes)
	return reads
}

func rawCostSettled(f *nativeCostFixture) bool {
	for _, name := range f.names[:f.matching] {
		pods := f.hub.Pods(name)
		if len(pods) != 1 || pods[0].Status.Message != "memory pressure raw-only-7" {
			return false
		}
	}
	return true
}

func rawCostWakes(t *testing.T, f *nativeCostFixture, subs []stateport.Subscription, cursors []int64) []time.Duration {
	t.Helper()
	var reads []time.Duration
	for i, sub := range subs {
		select {
		case <-sub.C:
			if i >= f.matching {
				t.Fatal("raw-only update woke an unrelated reader", i)
			}
			start := costNow()
			_, err := f.store.Events(t.Context(), stateport.EventFilter{RunIDs: []string{f.ids[i]}, After: cursors[i], Limit: 500})
			compositionOK(t, err)
			reads = append(reads, costNow().Sub(start))
		default:
		}
	}
	return reads
}

func (f *nativeCostFixture) pulse(t *testing.T, wave int) {
	t.Helper()
	ctx := t.Context()
	node, err := f.kube.CoreV1().Nodes().Get(ctx, "assigned", meta.GetOptions{})
	compositionOK(t, err)
	node.Status.Conditions[0].Status = core.ConditionTrue
	if wave%2 == 1 {
		node.Status.Conditions[0].Status = core.ConditionFalse
	}
	want := node.Status.Conditions[0].Status
	_, err = f.kube.CoreV1().Nodes().UpdateStatus(ctx, node, meta.UpdateOptions{})
	compositionOK(t, err)
	// Heartbeats change raw resource versions but no public evidence. Keep the
	// same unrelated traffic and large cache in both slices of the replay.
	for offset := range 16 {
		name := fmt.Sprintf("unrelated-%04d", wave*16+offset)
		unrelated, err := f.kube.CoreV1().Nodes().Get(ctx, name, meta.GetOptions{})
		compositionOK(t, err)
		unrelated.Status.Conditions[0].LastHeartbeatTime = meta.NewTime(compositionClock().Add(time.Duration(wave+1) * time.Second))
		_, err = f.kube.CoreV1().Nodes().UpdateStatus(ctx, unrelated, meta.UpdateOptions{})
		compositionOK(t, err)
	}
	if cache, ok := any(f.hub.Hub).(interface {
		NodesForPods([]*core.Pod) []*core.Node
	}); ok {
		costUntil(t, func() bool {
			nodes := cache.NodesForPods([]*core.Pod{{Spec: core.PodSpec{NodeName: "assigned"}}})
			return len(nodes) == 1 && nodes[0].Status.Conditions[0].Status == want
		})
	}
	for _, name := range f.pods[:f.matching] {
		pod, err := f.kube.CoreV1().Pods("ci").Get(ctx, name, meta.GetOptions{})
		compositionOK(t, err)
		pod.Status.Message = fmt.Sprintf("memory pressure raw-%d", wave+1)
		_, err = f.kube.CoreV1().Pods("ci").UpdateStatus(ctx, pod, meta.UpdateOptions{})
		compositionOK(t, err)
	}
}

func costWave(t *testing.T, start time.Time, wave int) {
	t.Helper()
	remaining := start.Add(time.Duration(wave) * 250 * time.Millisecond).Sub(costNow())
	if remaining > 0 {
		select {
		case <-time.After(remaining):
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
}

func costWatchCalls(f *nativeCostFixture) int {
	count := 0
	for _, a := range f.argo.Actions() {
		if a.GetVerb() == "watch" && a.(interface{ GetListOptions() meta.ListOptions }).GetListOptions().SendInitialEvents == nil {
			count++
		}
	}
	for _, a := range f.kube.Actions() {
		if a.GetVerb() == "watch" && a.(interface{ GetListOptions() meta.ListOptions }).GetListOptions().SendInitialEvents == nil {
			count++
		}
	}
	return count
}
func costP95(values []time.Duration) time.Duration {
	if len(values) == 0 {
		return 0
	}
	slices.Sort(values)
	return values[(len(values)-1)*95/100]
}
func costWAL(path string) int64 {
	if info, err := os.Stat(path + "-wal"); err == nil {
		return info.Size()
	}
	return 0
}

func costRows(t *testing.T, path string) [4]int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	compositionOK(t, err)
	defer func() { compositionOK(t, db.Close()) }()
	var out [4]int
	compositionOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM native_steps`).Scan(&out[0]))
	compositionOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM nodes`).Scan(&out[1]))
	var exists int
	compositionOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_master WHERE name='native_timing'`).Scan(&exists))
	if exists > 0 {
		compositionOK(t, db.QueryRowContext(t.Context(), `SELECT count(*),coalesce(sum(length(CAST(value AS BLOB))+length(path)),0) FROM native_timing`).Scan(&out[2], &out[3]))
	}
	return out
}

// Test-only SQL triggers count actual old and new row mutations, including
// replacements. Their identical tracing overhead is included in every slice.
func costTrace(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	compositionOK(t, err)
	_, err = db.ExecContext(t.Context(), `PRAGMA busy_timeout=5000`)
	compositionOK(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE TABLE observe_cost_writes(kind TEXT PRIMARY KEY, writes INTEGER NOT NULL)`)
	compositionOK(t, err)
	for _, table := range []string{"runs", "native_steps", "nodes", "native_timing", "events"} {
		var exists int
		compositionOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&exists))
		if exists == 0 {
			continue
		}
		for _, action := range []string{"INSERT", "UPDATE", "DELETE"} {
			statement := fmt.Sprintf("CREATE TRIGGER observe_cost_%s_%s AFTER %s ON %s BEGIN INSERT INTO observe_cost_writes(kind,writes) VALUES('%s',1) ON CONFLICT(kind) DO UPDATE SET writes=writes+1; END", table, action, action, table, table)
			_, err = db.ExecContext(t.Context(), statement)
			compositionOK(t, err)
		}
	}
	return db
}
func costTraceCounts(t *testing.T, db *sql.DB) map[string]int {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT kind,writes FROM observe_cost_writes ORDER BY kind`)
	compositionOK(t, err)
	defer func() { compositionOK(t, rows.Close()) }()
	out := map[string]int{}
	for rows.Next() {
		var kind string
		var count int
		compositionOK(t, rows.Scan(&kind, &count))
		out[kind] = count
	}
	compositionOK(t, rows.Err())
	return out
}

func costStoreCounters(value any) map[string]int64 {
	port, ok := value.(interface{ Metrics() string })
	if !ok {
		return nil
	}
	counts := map[string]int64{}
	for _, line := range strings.Split(port.Metrics(), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || !strings.HasPrefix(fields[0], "oberth_") || !strings.HasSuffix(fields[0], "_seconds_count") {
			continue
		}
		if count, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
			counts[fields[0]] = count
		}
	}
	return counts
}

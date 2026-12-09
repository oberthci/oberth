package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/internal/api/fake"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestStatusReportsRetainedLogBytesAndEvictions(t *testing.T) {
	f, _ := archiveTransferFixture(t)
	r, err := f.o.c.store.Run(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	f.o.c.logs.BindRetention(1, f.o.c.store.LogRetentionCandidates)
	archiveTestOK(t, f.o.c.logs.CompleteArchive(t.Context(), r.ID, string(f.w.UID), false))
	archiveTestOK(t, f.o.c.logs.EnforceRetention(t.Context()))
	rows := settingsRows{}
	rows.observations(t.Context(), serverAdministration{f.o}, nil)
	preview, err := f.o.c.logs.Inventory(t.Context(), f.o.c.clock.Now)
	archiveTestOK(t, err)
	values := map[string]string{}
	for _, row := range rows.values {
		values[row.Name] = row.Value
	}
	if values["log trims refused"] != "0" || values["log accounting complete"] != "true" || values["log evictions"] != "1" || values["retained log bytes"] != fmt.Sprint(preview.RetainedBytes) || preview.Body.Logical != 0 {
		t.Fatal("status counters missing", values, preview)
	}
	usage, err := (serverLogs{f.o}).Usage(t.Context(), r)
	archiveTestOK(t, err)
	if !usage.Trimmed || usage.Body.Logical != 0 || usage.Index.Logical == 0 {
		t.Fatal("per-run eviction lost", usage)
	}
}

func TestCLILogUsageShowsTrimmed(t *testing.T) {
	var out bytes.Buffer
	session := flowSession{app: application{out: &out}}
	if err := session.printLogUsage(&logcontract.Usage{Trimmed: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "log trimmed") {
		t.Fatal(out.String())
	}
}

func TestStorageOpensWithoutRetention(t *testing.T) {
	t.Parallel()
	for _, replaced := range []bool{false, true} {
		t.Run(fmt.Sprint(replaced), func(t *testing.T) { storageDefersLogBudget(t, replaced) })
	}
}

func storageDefersLogBudget(t *testing.T, replaced bool) {
	f, _ := archiveTransferFixture(t)
	c := f.o.c
	if replaced {
		replaceRetainedBody(t, f)
	}
	archiveTestOK(t, c.logs.Close())
	archiveTestOK(t, c.store.Close())
	archiveTestOK(t, os.Rename(f.logDir, filepath.Join(filepath.Dir(c.config.DatabaseFile), "logs")))
	c.config.Logs.RetentionBudgetBytes = 1
	parts, err := openStorage(t.Context(), c)
	archiveTestOK(t, err)
	t.Cleanup(func() {
		for _, part := range parts {
			if part.Close != nil {
				_ = part.Close(t.Context())
			}
		}
	})
	usage, err := c.logs.Usage(t.Context(), f.run.ID, c.clock.Now())
	archiveTestOK(t, err)
	if usage.Trimmed || usage.Body.Logical == 0 {
		t.Fatal("startup enforced retention", usage)
	}
	err = c.logs.EnforceRetention(t.Context())
	if replaced {
		if err == nil {
			t.Fatal("maintenance hid replaced archive refusal")
		}
		return
	}
	archiveTestOK(t, err)
	usage, err = c.logs.Usage(t.Context(), f.run.ID, c.clock.Now())
	archiveTestOK(t, err)
	if !usage.Trimmed {
		t.Fatal("configured maintenance budget not applied", usage)
	}
}

func TestLogRetentionBudgetRequiresPositiveConfig(t *testing.T) {
	for _, value := range []any{0, -1, nil, "2Gi", 1.5, int64(1)} {
		var raw map[string]any
		if err := json.Unmarshal(validConfig(), &raw); err != nil {
			t.Fatal(err)
		}
		raw["logs"].(map[string]any)["retention_budget_bytes"] = value
		body, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		_, err = decodeConfig(body)
		positive := value == int64(1)
		if (err == nil) != positive {
			t.Fatal("invalid retention config accepted", value, err)
		}
	}
}

func replaceRetainedBody(t *testing.T, f deliveryFixture) {
	t.Helper()
	path := filepath.Join(f.logDir, f.run.ID+".log")
	body, err := os.ReadFile(path)
	archiveTestOK(t, err)
	archiveTestOK(t, os.Rename(path, path+".original"))
	archiveTestOK(t, os.WriteFile(path, body, 0600))
}

func TestLogRetentionFailuresUseLogHealth(t *testing.T) {
	f, _ := archiveTransferFixture(t)
	replaceRetainedBody(t, f)
	c := f.o.c
	clock := fake.NewClock()
	c.clock = serverClock{clock.Now, clock.Ticker}
	c.health = &health{clock: c.clock, readySignal: make(chan struct{}), success: clock.Now(), validLeaf: func() bool { return true }}
	<-c.logs.RetentionNeeded()
	c.cacheGC = func(context.Context) error { return nil }
	out := maintenanceLog{make(chan string, 4)}
	c.diagnostic = out
	c.logs.BindRetention(1, c.store.LogRetentionCandidates)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.maintainCache(ctx) }()
	defer func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	if interval := <-clock.Started; interval != time.Hour {
		t.Fatal(interval)
	}
	preview, err := c.logs.Inventory(t.Context(), clock.Now)
	archiveTestOK(t, err)
	if preview.TrimsRefused != 0 {
		t.Fatal("retention ran before readiness", preview)
	}
	for count := 1; count <= 4; count++ {
		switch count {
		case 1:
			c.health.setStarted(true)
		case 2:
			archiveTestOK(t, c.logs.CompleteArchive(t.Context(), f.run.ID, string(f.w.UID), false))
		default:
			clock.Advance(time.Hour)
		}
		assertLogRetentionFailure(t, f, out, count)
		if count <= 2 {
			archiveTestOK(t, c.health.ready(t.Context()))
		}
	}
}

func assertLogRetentionFailure(t *testing.T, f deliveryFixture, out maintenanceLog, count int) {
	t.Helper()
	select {
	case line := <-out.lines:
		if !strings.Contains(line, "Log retention failed.") || !strings.Contains(line, "retention continues after handoff") || strings.Contains(line, "Git maintenance") {
			t.Fatal(line)
		}
	case <-time.After(time.Second):
		t.Fatal("retention pass did not log its failure")
	}
	assertLogRetentionHealth(t, f, count)
}

func assertLogRetentionHealth(t *testing.T, f deliveryFixture, count int) {
	t.Helper()
	metrics := f.o.c.health.metrics(t.Context())
	if !strings.Contains(metrics, fmt.Sprintf("oberth_log_retention_failures_total %d\n", count)) || !strings.Contains(metrics, "oberth_git_maintenance_failures_total 0\n") {
		t.Fatal(metrics)
	}
	rows := settingsRows{}
	rows.observations(t.Context(), serverAdministration{f.o}, nil)
	for _, row := range rows.values {
		if row.Name == "log trims refused" && row.Value == fmt.Sprint(count) {
			return
		}
	}
	t.Fatal("status hid refused trims", rows.values)
}

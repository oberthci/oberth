package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestStatusReportsRetainedLogBytesAndEvictions(t *testing.T) {
	f, _ := archiveTransferFixture(t)
	r, err := f.o.c.store.Run(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	f.o.c.logs.BindRetention(1, f.o.c.store.LogRetentionCandidates)
	archiveTestOK(t, f.o.c.logs.CompleteArchive(t.Context(), r.ID, string(f.w.UID), false))
	rows := settingsRows{}
	rows.observations(t.Context(), serverAdministration{f.o}, nil)
	preview, err := f.o.c.logs.Inventory(t.Context(), f.o.c.clock.Now)
	archiveTestOK(t, err)
	values := map[string]string{}
	for _, row := range rows.values {
		values[row.Name] = row.Value
	}
	if values["log accounting complete"] != "true" || values["log evictions"] != "1" || values["retained log bytes"] != fmt.Sprint(preview.RetainedBytes) || preview.Body.Logical != 0 {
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

func TestStorageAppliesLogBudgetAtStartup(t *testing.T) {
	f, _ := archiveTransferFixture(t)
	c := f.o.c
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
	if !usage.Trimmed || usage.Body.Logical != 0 {
		t.Fatal("startup did not apply configured log budget", usage)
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

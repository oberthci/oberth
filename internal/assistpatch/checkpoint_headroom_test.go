package assistpatch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCheckpointPressureReclaimsOnlyOldestEndedRuns(t *testing.T) {
	for _, mode := range []string{"bytes", "runs"} {
		t.Run(mode, func(t *testing.T) {
			checkOldestReclaim(t, mode)
		})
	}
}

func checkOldestReclaim(t *testing.T, mode string) {
	t.Helper()
	c := privateCheckpoints(t)
	// Hash ordering and filesystem mtime must not decide retention order.
	runs := []string{"live", "newer", "oldest", "middle"}
	for _, run := range runs {
		r := checkpointRecord(t, run, "source\n")
		r.ExportParts = map[string]ExportPart{"checks": {Files: r.Files}}
		if err := c.Save(t.Context(), EmptyChain(), r); err != nil {
			t.Fatal(err)
		}
	}
	next := checkpointRecord(t, "next", "source\n")
	body, err := c.candidate(t.Context(), EmptyChain(), next)
	if err != nil {
		t.Fatal(err)
	}
	fillCheckpointPressure(t, c, mode, len(body))
	c = NewCheckpoints(c.directory)
	ended := func(_ context.Context, run string) (time.Time, func(), error) {
		order := map[string]int64{"oldest": 1, "middle": 2, "newer": 3}
		if n := order[run]; n != 0 {
			return time.Unix(n, 0), nil, nil
		}
		return time.Time{}, nil, nil
	}
	if err := c.SaveRetaining(t.Context(), EmptyChain(), next, ended); err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		got, err := c.Load(t.Context(), run, checkpointRecord(t, run, "source\n").Manifest.Chain)
		if run == "oldest" {
			if err == nil {
				t.Fatal("oldest ended repair retained")
			}
		} else if err != nil || len(got.ExportParts["checks"].Files) == 0 {
			t.Fatal("reclaimed more than necessary or touched live content", run, err)
		}
	}
}

func fillCheckpointPressure(t *testing.T, c *Checkpoints, mode string, size int) {
	t.Helper()
	entries, err := os.ReadDir(c.directory)
	if err != nil {
		t.Fatal(err)
	}
	if mode == "runs" {
		for i := len(entries); i < 256; i++ {
			if err := os.WriteFile(filepath.Join(c.directory, fmt.Sprint("occupied-", i)), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	total := int64(size) - 1
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		total += info.Size()
	}
	f, err := os.Create(filepath.Join(c.directory, "occupied"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(GlobalBytes - total); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckpointPressureUnknownOwnerKeepsAllContent(t *testing.T) {
	c := privateCheckpoints(t)
	r := checkpointRecord(t, "unavailable", "source\n")
	if err := c.Save(t.Context(), EmptyChain(), r); err != nil {
		t.Fatal(err)
	}
	fillCheckpointPressure(t, c, "runs", 0)
	err := c.SaveRetaining(t.Context(), EmptyChain(), checkpointRecord(t, "next", "source\n"), func(context.Context, string) (time.Time, func(), error) {
		return time.Time{}, nil, context.DeadlineExceeded
	})
	if err == nil {
		t.Fatal("unconfirmed owner removed")
	}
	if _, err := c.Load(t.Context(), r.Manifest.Run, r.Manifest.Chain); err != nil {
		t.Fatal("unconfirmed source removed", err)
	}
}

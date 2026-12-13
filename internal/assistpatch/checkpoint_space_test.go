package assistpatch

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestCheckpointVolumePressureReclaimsOnlyEnoughEndedSpace(t *testing.T) {
	c := privateCheckpoints(t)
	for _, run := range []string{"oldest", "newer", "live", "unknown"} {
		if err := c.Save(t.Context(), EmptyChain(), checkpointRecord(t, run, strings.Repeat("x\n", 512))); err != nil {
			t.Fatal(err)
		}
	}
	next := checkpointRecord(t, "next", "next repair\n")
	body, err := c.candidate(t.Context(), EmptyChain(), next)
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	c.freeSpace = func(path string) (checkpointSpace, error) {
		reads++
		if path != c.directory {
			t.Fatal("measured a different filesystem", path)
		}
		return checkpointSpace{bytes: logcontract.ArchiveTransferReserve + int64(len(body)) - 1, inodes: math.MaxUint64}, nil
	}

	if err := c.SaveRetaining(t.Context(), EmptyChain(), next, volumeEndedOwner); err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Fatal("free space must be sampled once per save", reads)
	}
	for _, run := range []string{"oldest", "newer", "live", "unknown", "next"} {
		exists, err := c.Exists(run)
		if err != nil || exists != (run != "oldest") {
			t.Fatal("physical pressure touched the wrong checkpoint", run, exists, err)
		}
	}
}

func TestCheckpointVolumeRefusalPreservesPriorHead(t *testing.T) {
	for _, mode := range []string{"live", "unknown", "statfs", "inodes"} {
		t.Run(mode, func(t *testing.T) {
			checkCheckpointVolumeRefusal(t, mode)
		})
	}
}

func TestCheckpointEvictionRechecksAndHoldsOperationGate(t *testing.T) {
	for _, busy := range []bool{false, true} {
		checkCheckpointEvictionGate(t, busy)
	}
}

func volumeEndedOwner(_ context.Context, run string) (time.Time, func(), error) {
	switch run {
	case "oldest":
		return time.Unix(1, 0), nil, nil
	case "newer":
		return time.Unix(2, 0), nil, nil
	case "unknown":
		return time.Time{}, nil, errors.New("owner unavailable")
	default:
		return time.Time{}, nil, nil
	}
}

func checkCheckpointVolumeRefusal(t *testing.T, mode string) {
	t.Helper()
	c := privateCheckpoints(t)
	first := checkpointRecord(t, "run", "first repair\n")
	if err := c.Save(t.Context(), EmptyChain(), first); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(t.Context(), EmptyChain(), checkpointRecord(t, "protected", "another repair\n")); err != nil {
		t.Fatal(err)
	}
	next := checkpointRecord(t, "run", "next repair\n")
	c.freeSpace = func(string) (checkpointSpace, error) {
		if mode == "inodes" {
			return checkpointSpace{bytes: GlobalBytes, inodes: 1}, nil
		}
		if mode == "statfs" {
			return checkpointSpace{}, errors.New("cannot inspect volume")
		}
		return checkpointSpace{bytes: logcontract.ArchiveTransferReserve, inodes: 2}, nil
	}
	ended := func(context.Context, string) (time.Time, func(), error) {
		if mode == "unknown" {
			return time.Time{}, nil, errors.New("owner unavailable")
		}
		return time.Time{}, nil, nil
	}
	err := c.SaveRetaining(t.Context(), first.Manifest.Chain, next, ended)
	e := publicerr.Classify(err)
	if e.Reason() != "state volume is full" || !strings.Contains(e.Remedy(), "expand the server state volume") {
		t.Fatal("physical refusal lacks volume and remedy", err)
	}
	if _, err := NewCheckpoints(filepath.Clean(c.directory)).Load(t.Context(), "run", first.Manifest.Chain); err != nil {
		t.Fatal("refusal lost the previous committed head", err)
	}
	if exists, err := c.Exists("protected"); err != nil || !exists {
		t.Fatal("refusal removed a protected owner", err)
	}
}

func checkCheckpointEvictionGate(t *testing.T, busy bool) {
	t.Helper()
	c := privateCheckpoints(t)
	old := checkpointRecord(t, "ended", "saved repair\n")
	if err := c.Save(t.Context(), EmptyChain(), old); err != nil {
		t.Fatal(err)
	}
	c.freeSpace = func(string) (checkpointSpace, error) {
		return checkpointSpace{bytes: logcontract.ArchiveTransferReserve, inodes: 2}, nil
	}
	calls, releases := 0, 0
	ended := func(context.Context, string) (time.Time, func(), error) {
		calls++
		if calls == 2 && busy {
			return time.Time{}, nil, nil
		}
		return time.Unix(1, 0), func() {
			releases++
			assertCheckpointGateRelease(t, c, calls)
		}, nil
	}
	err := c.SaveRetaining(t.Context(), EmptyChain(), checkpointRecord(t, "incoming", "new repair\n"), ended)
	expectedReleases := 2
	if busy {
		expectedReleases--
	}
	if (err != nil) != busy || calls != 2 || releases != expectedReleases {
		t.Fatal("operation eligibility was not rechecked", busy, calls, releases, err)
	}
}

func assertCheckpointGateRelease(t *testing.T, c *Checkpoints, calls int) {
	t.Helper()
	_, err := os.Stat(filepath.Join(c.directory, CheckpointName("ended")))
	if (calls == 1 && err != nil) || (calls == 2 && !os.IsNotExist(err)) {
		t.Fatal("operation gate released outside removal lifetime", calls, err)
	}
}

func TestCheckpointInodePressurePreservesStateReserve(t *testing.T) {
	c := privateCheckpoints(t)
	for _, run := range []string{"oldest", "newer", "live", "unknown"} {
		if err := c.Save(t.Context(), EmptyChain(), checkpointRecord(t, run, "retained\n")); err != nil {
			t.Fatal(err)
		}
	}
	reads := 0
	c.freeSpace = func(string) (checkpointSpace, error) {
		reads++
		return checkpointSpace{bytes: GlobalBytes, inodes: 1}, nil
	}
	err := c.SaveRetaining(t.Context(), EmptyChain(), checkpointRecord(t, "next", "new repair\n"), volumeEndedOwner)
	if err != nil || reads != 1 {
		t.Fatal("inode pressure did not use one admission sample", reads, err)
	}
	for _, run := range []string{"oldest", "newer", "live", "unknown", "next"} {
		exists, err := c.Exists(run)
		if err != nil || exists != (run != "oldest") {
			t.Fatal("inode pressure consumed the state reserve or removed a protected owner", run, exists, err)
		}
	}
}

func TestCheckpointFreeSpaceSampleFollowsCrashCleanup(t *testing.T) {
	c := privateCheckpoints(t)
	first := checkpointRecord(t, "saved", "saved repair\n")
	if err := c.Save(t.Context(), EmptyChain(), first); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(c.directory, ".checkpoint-crashed")
	if err := os.WriteFile(orphan, []byte("unpublished"), 0600); err != nil {
		t.Fatal(err)
	}
	c.freeSpace = func(string) (checkpointSpace, error) {
		if _, err := os.Stat(orphan); !os.IsNotExist(err) {
			t.Fatal("free-space sample still charges the removed crash temporary", err)
		}
		return checkpointSpace{bytes: 1 << 30, inodes: 2}, nil
	}
	if err := c.Save(t.Context(), EmptyChain(), checkpointRecord(t, "incoming", "new repair\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Load(t.Context(), first.Manifest.Run, first.Manifest.Chain); err != nil {
		t.Fatal("crash cleanup reclaimed a saved patch", err)
	}
}

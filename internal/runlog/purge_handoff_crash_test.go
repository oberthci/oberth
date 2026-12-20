package runlog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
)

func handoffFilePoints() []string {
	return []string{"handoff.before-body-sync", "handoff.after-body-sync", "index.before-write", "index.after-write", "index.before-sync", "index.after-sync", "index.before-rename", "index.after-rename", "index.before-directory-sync", "index.after-directory-sync"}
}

func TestPurgeHandoffFileCrashMatrix(t *testing.T) {
	if directory := os.Getenv("OBERTH_HANDOFF_CHILD_ROOT"); directory != "" {
		data, err := os.ReadFile(filepath.Join(directory, ".owner"))
		requireArchiveOK(t, err)
		var state logcontract.ArchiveState
		requireArchiveOK(t, json.Unmarshal(data, &state))
		s, err := Open(t.Context(), directory, 4096)
		requireArchiveOK(t, err)
		s.BindArchiveOwner(&archiveTestOwner{state: state})
		s.archiveFault = func(point string) error {
			if point == os.Getenv("OBERTH_HANDOFF_CHILD_POINT") {
				os.Exit(91)
			}
			return nil
		}
		_ = s.CompleteArchive(t.Context(), "run", "workflow", false)
		t.Fatal("child missed handoff file boundary")
	}
	for _, point := range handoffFilePoints() {
		for _, mode := range []string{"io-error", "process-death"} {
			t.Run(point+"/"+mode, func(t *testing.T) {
				checkPurgeHandoffFileCrash(t, point, mode)
			})
		}
	}
}

func TestPurgePreparationCrashKeepsFilesAndBoundsConcurrentTargets(t *testing.T) {
	s, o, proof := purgeFaultFixture(t)
	// Use the same durable generation before the ownership transfer.
	o.state.Receipt, o.state.Snapshot = "", nil
	o.state.Handoff = &proof
	body, err := os.ReadFile(filepath.Join(s.directory, "run.log"))
	requireArchiveOK(t, err)
	p, err := s.PrepareArchive(t.Context(), "run")
	requireArchiveOK(t, err)
	if _, err := s.PrepareArchive(t.Context(), "other"); err == nil {
		t.Fatal("concurrent target bypassed bounded preparation")
	}
	if _, err := s.PrepareArchive(t.Context(), "run"); err == nil {
		t.Fatal("concurrent same target replaced active preparation")
	}
	if err := s.Append(t.Context(), "run", []byte("late")); err == nil {
		t.Fatal("prepared target admitted writer")
	}
	if len(s.preparing) != 1 || s.seal.preparation != p {
		t.Fatal("preparation ownership changed")
	}
	requireArchiveOK(t, s.Close())
	restarted, err := Open(t.Context(), s.directory, 4096)
	requireArchiveOK(t, err)
	defer func() { _ = restarted.Close() }()
	restarted.BindArchiveOwner(o)
	got, err := os.ReadFile(filepath.Join(s.directory, "run.log"))
	requireArchiveOK(t, err)
	if strings.Compare(string(got), string(body)) != 0 {
		t.Fatal("pre-intent restart lost bytes")
	}
	if len(restarted.preparing) != 0 || restarted.seal != nil {
		t.Fatal("purely transient seal survived process restart")
	}
	requireArchiveOK(t, restarted.Append(t.Context(), "run", nil))
	if o.state.Handoff != nil {
		t.Fatal("reopen retained stale completion proof")
	}
}

func checkPurgeHandoffFileCrash(t *testing.T, point string, mode string) {
	t.Helper()

	s, o := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("durable bytes\n")))
	r := InfrastructureReceipt{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "pod", Kind: "secret", Delivered: true}
	requireArchiveOK(t, s.RecordInfrastructure(t.Context(), r))
	before, err := s.load("run")
	requireArchiveOK(t, err)
	if mode == "io-error" {
		hit := false
		s.archiveFault = func(p string) error {
			if p == point {
				hit = true
				return errPurgeFault
			}
			return nil
		}
		err = s.CompleteArchive(t.Context(), "run", "workflow", false)
		s.archiveFault = nil
		if !hit || !errors.Is(err, errPurgeFault) {
			t.Fatal("file fault not reached", hit, err)
		}
		requireArchiveOK(t, s.Close())
	} else {
		killHandoffFileChild(t, s, o, point)
	}
	restarted, err := Open(t.Context(), s.directory, 4096)
	requireArchiveOK(t, err)
	defer func() { _ = restarted.Close() }()
	restarted.BindArchiveOwner(o)
	body, err := os.ReadFile(filepath.Join(s.directory, "run.log"))
	requireArchiveOK(t, err)
	if string(body) != "durable bytes\n" {
		t.Fatal("handoff crash changed body")
	}
	after, err := restarted.load("run")
	requireArchiveOK(t, err)
	if !reflect.DeepEqual(before.Infrastructure, after.Infrastructure) || before.Size != after.Size || !reflect.DeepEqual(before.Containers, after.Containers) {
		t.Fatal("handoff crash changed persisted evidence")
	}
	if _, err := restarted.PrepareArchive(t.Context(), "run"); err == nil {
		t.Fatal("file sync without SQL handoff authorized transfer")
	}
	requireArchiveOK(t, restarted.CompleteArchive(t.Context(), "run", "workflow", false))
	if o.state.Handoff == nil {
		t.Fatal("authorized native retry could not hand off")
	}

}

func killHandoffFileChild(t *testing.T, s *Store, o *archiveTestOwner, point string) {
	t.Helper()

	data, err := json.Marshal(o.state)
	requireArchiveOK(t, err)
	requireArchiveOK(t, os.WriteFile(filepath.Join(s.directory, ".owner"), data, 0600))
	requireArchiveOK(t, s.Close())
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPurgeHandoffFileCrashMatrix$", "-test.timeout=30s")
	child.Env = append(os.Environ(), "OBERTH_HANDOFF_CHILD_ROOT="+s.directory, "OBERTH_HANDOFF_CHILD_POINT="+point)
	data, err = child.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 91 {
		t.Fatal("child missed handoff boundary", err, string(data))
	}
}

func TestPurgeSnapshotPreparationLeavesOtherWritersFree(t *testing.T) {
	s, _ := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("stable")))
	requireArchiveOK(t, s.Append(t.Context(), "other", []byte("live")))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	started, release := make(chan struct{}), make(chan struct{})
	s.archiveFault = func(point string) error {
		if point == "prepare.before-snapshot" {
			close(started)
			<-release
		}
		return nil
	}
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	go func() {
		p, err := s.PrepareArchive(ctx, "run")
		if err == nil {
			_, err = p.Resolve(ctx)
		}
		done <- err
	}()
	<-started
	progress, stop := context.WithTimeout(t.Context(), 30*time.Second)
	err := s.Append(progress, "other", []byte(" continues before snapshot completes"))
	stop()
	close(release)
	requireArchiveOK(t, err)
	requireArchiveOK(t, <-done)
}

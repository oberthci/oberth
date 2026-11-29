package runlog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
)

type purgeTestFault string

func (e purgeTestFault) Error() string { return string(e) }

const errPurgeFault purgeTestFault = "injected storage fault"

func purgeFaultFixture(t *testing.T) (*Store, *archiveTestOwner, logcontract.ArchiveProof) {
	t.Helper()
	s, o := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("retained body\n")))
	requireArchiveOK(t, s.RecordInfrastructure(t.Context(), InfrastructureReceipt{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "pod", Kind: "source", Delivered: true}))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	p, err := s.PrepareArchive(t.Context(), "run")
	requireArchiveOK(t, err)
	o.state.Receipt, o.state.Snapshot = "receipt", &p.Snapshot
	_, err = p.Resolve(t.Context())
	requireArchiveOK(t, err)
	return s, o, p.Snapshot.Proof
}

func withRemovalSeal(t *testing.T, s *Store, fn func() (logcontract.ArchiveRemoval, error)) (logcontract.ArchiveRemoval, error) {
	t.Helper()
	requireArchiveOK(t, s.startPreparation(t.Context(), "run"))
	s.seal.transfer = true
	defer func() { s.retireSeal(t.Context(), "run"); <-s.preparing }()
	return fn()
}

func removalOpsAt(s *Store, point string, hit func() error) archiveRemovalOps {
	return archiveRemovalOps{
		remove: func(name string) error {
			step := "body"
			if strings.HasSuffix(name, ".json") {
				step = "index"
			}
			if point == step+".before" {
				if err := hit(); err != nil {
					return err
				}
			}
			if err := s.root.Remove(name); err != nil {
				return err
			}
			if point == step+".after" {
				return hit()
			}
			return nil
		},
		sync: func() error {
			if point == "sync.before" {
				if err := hit(); err != nil {
					return err
				}
			}
			if err := s.syncDirectory(); err != nil {
				return err
			}
			if point == "sync.after" {
				return hit()
			}
			return nil
		},
	}
}

func TestPurgeCrashMatrix(t *testing.T) {
	for _, point := range []string{"body.before", "body.after", "index.before", "index.after", "sync.before", "sync.after"} {
		for _, mode := range []string{"io-error", "cancel", "restart", "power-loss"} {
			t.Run(point+"/"+mode, func(t *testing.T) {
				checkPurgeRemovalCrash(t, point, mode)
			})
		}
	}
}

func TestPurgeRemovesBodyBeforeIndex(t *testing.T) {
	s, _, proof := purgeFaultFixture(t)
	var removed []string
	progress, err := withRemovalSeal(t, s, func() (logcontract.ArchiveRemoval, error) {
		return s.removeArchive(t.Context(), "run", proof, archiveRemovalOps{
			remove: func(name string) error {
				removed = append(removed, name)
				if err := s.root.Remove(name); err != nil {
					return err
				}
				if len(removed) == 1 {
					_, bodyErr := s.root.Lstat("run.log")
					_, indexErr := s.root.Lstat("run.index.json")
					if !errors.Is(bodyErr, os.ErrNotExist) || indexErr != nil {
						t.Error("first unlink must remove body and retain index proof", bodyErr, indexErr)
					}
				}
				return nil
			}, sync: s.syncDirectory,
		})
	})
	requireArchiveOK(t, err)
	if !reflect.DeepEqual(removed, []string{"run.log", "run.index.json"}) || !progress.DirectorySynced {
		t.Fatal("removal did not unlink body then index and sync", removed, progress)
	}
}

func TestPurgeRemovalProcessDeath(t *testing.T) {
	if directory := os.Getenv("OBERTH_PURGE_CHILD_ROOT"); directory != "" {
		s, err := Open(t.Context(), directory, 4096)
		requireArchiveOK(t, err)
		data, err := os.ReadFile(filepath.Join(directory, ".receipt"))
		requireArchiveOK(t, err)
		var state logcontract.ArchiveState
		requireArchiveOK(t, json.Unmarshal(data, &state))
		s.BindArchiveOwner(&archiveTestOwner{state: state})
		_, _ = withRemovalSeal(t, s, func() (logcontract.ArchiveRemoval, error) {
			return s.removeArchive(t.Context(), "run", state.Snapshot.Proof, removalOpsAt(s, os.Getenv("OBERTH_PURGE_CHILD_POINT"), func() error { os.Exit(91); return nil }))
		})
		t.Fatal("child missed crash point")
	}
	for _, point := range []string{"body.before", "body.after", "index.before", "index.after", "sync.before", "sync.after"} {
		t.Run(point, func(t *testing.T) {
			s, o, _ := purgeFaultFixture(t)
			state := o.state
			data, err := json.Marshal(state)
			requireArchiveOK(t, err)
			requireArchiveOK(t, os.WriteFile(filepath.Join(s.directory, ".receipt"), data, 0600))
			requireArchiveOK(t, s.Close())
			child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPurgeRemovalProcessDeath$", "-test.timeout=30s")
			child.Env = append(os.Environ(), "OBERTH_PURGE_CHILD_ROOT="+s.directory, "OBERTH_PURGE_CHILD_POINT="+point)
			body, err := child.CombinedOutput()
			var status *exec.ExitError
			if !errors.As(err, &status) || status.ExitCode() != 91 {
				t.Fatal("child did not reach boundary", err, string(body))
			}
			restarted, err := Open(t.Context(), s.directory, 4096)
			requireArchiveOK(t, err)
			defer func() { _ = restarted.Close() }()
			restarted.BindArchiveOwner(o)
			progress, err := restarted.Purge(t.Context(), "run")
			requireArchiveOK(t, err)
			if !progress.DirectorySynced || !reflect.DeepEqual(state, o.state) {
				t.Fatal("process death lost durable receipt", progress)
			}
			assertNoPurgeEvidence(t, restarted)
		})
	}
}

func TestPurgeRemovalRejectsChangedOwnedEvidence(t *testing.T) {
	for _, kind := range []string{"unbound", "no-receipt", "legacy", "body-inode", "index-inode", "body-size", "index-digest", "symlink", "directory", "initial-body-absence", "metadata"} {
		t.Run(kind, func(t *testing.T) {
			checkPurgeChangedEvidence(t, kind)
		})
	}
}

func TestPurgeOpenReadersStayCharged(t *testing.T) {
	s, o := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("retained output\n")))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	first := openUsageStream(t, s)
	defer func() { _ = first.Close() }()
	second := openUsageStream(t, s)
	defer func() { _ = second.Close() }()
	before := inventoryUsage(t, s)
	p, err := s.PrepareArchive(t.Context(), "run")
	requireArchiveOK(t, err)
	o.state.Receipt, o.state.Snapshot = "receipt", &p.Snapshot
	_, err = p.Resolve(t.Context())
	requireArchiveOK(t, err)
	progress, err := s.Purge(t.Context(), "run")
	requireArchiveOK(t, err)
	if !progress.DirectorySynced {
		t.Fatal("reader prevented durable name removal")
	}
	checkReaderCharge(t, inventoryUsage(t, s), readerCharge{bytes: before.Body, descriptors: 2, inodes: 1})
	data := make([]byte, 32)
	n, err := first.Read(data)
	if err != nil || string(data[:n]) != "retained output\n" {
		t.Fatal("preexisting reader lost its snapshot", err)
	}
	if _, err := s.OpenStream(t.Context(), "run", ReadRequest{}); err == nil {
		t.Fatal("new reader bypassed transfer")
	}
	requireArchiveOK(t, first.Close())
	checkReaderCharge(t, inventoryUsage(t, s), readerCharge{bytes: before.Body, descriptors: 1, inodes: 1})
	requireArchiveOK(t, second.Close())
	checkReaderCharge(t, inventoryUsage(t, s), readerCharge{})
}

func checkPurgeRemovalCrash(t *testing.T, point string, mode string) {
	t.Helper()

	s, o, proof := purgeFaultFixture(t)
	want := *o.state.Snapshot
	original := map[string][]byte{}
	// Hard links model durable pre-unlink directory entries. Reappearance
	// retains the original inode, unlike copying bytes to a new file.
	for _, name := range []string{"run.log", "run.index.json"} {
		data, err := os.ReadFile(filepath.Join(s.directory, name))
		requireArchiveOK(t, err)
		original[name] = data
		requireArchiveOK(t, os.Link(filepath.Join(s.directory, name), filepath.Join(s.directory, ".durable-"+name)))
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hit := false
	progress, err := withRemovalSeal(t, s, func() (logcontract.ArchiveRemoval, error) {
		return s.removeArchive(ctx, "run", proof, removalOpsAt(s, point, func() error {
			hit = true
			if mode == "cancel" {
				cancel()
				return context.Canceled
			}
			return errPurgeFault
		}))
	})
	if !hit || err == nil || progress.DirectorySynced {
		t.Fatal("fault falsely completed removal", hit, progress, err)
	}
	if !reflect.DeepEqual(want, *o.state.Snapshot) {
		t.Fatal("removal changed immutable receipt")
	}
	modelRemovalDirectory(t, s, original, mode == "power-loss" && point != "sync.after")
	assertRemovalReplay(t, s, o, want)

}

func checkPurgeChangedEvidence(t *testing.T, kind string) {
	t.Helper()

	s, o, _ := purgeFaultFixture(t)

	alterPurgeEvidence(t, s, o, kind)
	before, err := os.ReadDir(s.directory)
	requireArchiveOK(t, err)
	if _, err := s.Purge(t.Context(), "run"); err == nil {
		t.Fatal("changed or unowned evidence was removed", kind)
	}
	after, err := os.ReadDir(s.directory)
	requireArchiveOK(t, err)
	if fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatal("refused removal changed owned names")
	}

}

func modelRemovalDirectory(t *testing.T, s *Store, original map[string][]byte, restore bool) {
	t.Helper()
	for name, data := range original {
		got, err := os.ReadFile(filepath.Join(s.directory, name))
		if err == nil && string(data) != string(got) {
			t.Fatal("surviving file changed")
		}
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if restore {
		for name := range original {
			if _, err := os.Lstat(filepath.Join(s.directory, name)); os.IsNotExist(err) {
				requireArchiveOK(t, os.Link(filepath.Join(s.directory, ".durable-"+name), filepath.Join(s.directory, name)))
			}
		}
	}
}

func alterPurgeEvidence(t *testing.T, s *Store, o *archiveTestOwner, kind string) {
	t.Helper()
	name := "run.log"
	if strings.HasPrefix(kind, "index") {
		name = "run.index.json"
	}
	switch kind {
	case "unbound":
		s.owner = nil
	case "no-receipt":
		o.state.Receipt = ""
	case "legacy":
		o.state.Snapshot = nil
	case "metadata":
		o.state.Snapshot.Proof.WorkflowUID = strings.Repeat("w", 1300)
	case "initial-body-absence":
		o.state.Snapshot.Proof.Body = logcontract.ArchiveFile{}
	case "body-inode", "index-inode":
		data, err := os.ReadFile(filepath.Join(s.directory, name))
		requireArchiveOK(t, err)
		requireArchiveOK(t, s.root.Rename(name, ".old"))
		requireArchiveOK(t, os.WriteFile(filepath.Join(s.directory, name), data, 0600))
	case "body-size":
		requireArchiveOK(t, os.WriteFile(filepath.Join(s.directory, name), []byte("changed"), 0600))
	case "index-digest":
		changePurgeIndexDigest(t, s, name)
	case "symlink", "directory":
		requireArchiveOK(t, s.root.Rename(name, ".old"))
		if kind == "symlink" {
			requireArchiveOK(t, os.Symlink(".old", filepath.Join(s.directory, name)))
		} else {
			requireArchiveOK(t, os.Mkdir(filepath.Join(s.directory, name), 0700))
		}
	}
}

func changePurgeIndexDigest(t *testing.T, s *Store, name string) {
	t.Helper()
	data, err := s.indexBytes("run")
	requireArchiveOK(t, err)
	for i, c := range data {
		if c == 's' {
			data[i] = 'x'
			break
		}
	}
	requireArchiveOK(t, os.WriteFile(filepath.Join(s.directory, name), data, 0600))
}

func TestPurgeRemovalRequiresSeal(t *testing.T) {
	s, _, proof := purgeFaultFixture(t)
	if _, err := s.removeArchive(t.Context(), "run", proof, archiveRemovalOps{s.root.Remove, s.syncDirectory}); err == nil {
		t.Fatal("removal bypassed target seal")
	}
	if _, err := s.root.Lstat("run.log"); err != nil {
		t.Fatal("unsealed removal changed body", err)
	}
}

func TestPurgeCompletedReplayDoesNoFileWork(t *testing.T) {
	s, o, _ := purgeFaultFixture(t)
	o.state.Completed = true
	s.gate <- struct{}{}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	progress, err := s.Purge(ctx, "run")
	<-s.gate
	requireArchiveOK(t, err)
	if progress.DirectorySynced || progress.RemovedLogical != 0 {
		t.Fatal("completed replay repeated file work", progress)
	}
}

func TestPurgeSealRefusesBusyTarget(t *testing.T) {
	for _, kind := range []string{"opening", "delivery", "following", "reservation"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := archiveStore(t)
			requireArchiveOK(t, s.Append(t.Context(), "run", []byte("kept")))
			switch kind {
			case "opening":
				s.opening["run"] = make(chan struct{})
			case "delivery":
				done, err := s.BeginDelivery(t.Context(), "run")
				requireArchiveOK(t, err)
				defer done()
			case "following":
				entry := native("node")
				entry.State = Following
				requireArchiveOK(t, s.Track(t.Context(), "run", []ContainerLog{entry}))
			case "reservation":
				_, err := s.Reserve(t.Context(), "run", native("node"))
				requireArchiveOK(t, err)
			}
			before, err := s.indexBytes("run")
			requireArchiveOK(t, err)
			if err := s.sealArchive(t.Context(), "run"); err == nil {
				t.Fatal("busy target was sealed", kind)
			}
			after, err := s.indexBytes("run")
			requireArchiveOK(t, err)
			if string(before) != string(after) {
				t.Fatal("refused seal changed index")
			}
		})
	}
}

func assertRemovalReplay(t *testing.T, s *Store, o *archiveTestOwner, want logcontract.ArchiveSnapshot) {
	t.Helper()
	requireArchiveOK(t, s.Close())
	restarted, err := Open(t.Context(), s.directory, 4096)
	requireArchiveOK(t, err)
	defer func() { _ = restarted.Close() }()
	restarted.BindArchiveOwner(o)
	if err := restarted.Append(t.Context(), "run", []byte("late")); err == nil {
		t.Fatal("restart reopened committed fence")
	}
	progress, err := restarted.Purge(t.Context(), "run")
	requireArchiveOK(t, err)
	if !progress.DirectorySynced || progress.BodyRemaining || progress.IndexRemaining {
		t.Fatal("replay missed durable removal", progress)
	}
	if !reflect.DeepEqual(want, *o.state.Snapshot) {
		t.Fatal("replay lost receipt")
	}
	assertNoPurgeEvidence(t, restarted)

}

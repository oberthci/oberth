package main

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestAssistPatchMetadataOnly(t *testing.T) {
	for _, refusal := range []bool{false, true} {
		t.Run(map[bool]string{false: "read", true: "secret-refusal"}[refusal], func(t *testing.T) { checkPatchChannels(t, refusal) })
	}
}

func checkPatchChannels(t *testing.T, refusal bool) {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("TMPDIR", root)
	var diagnostics bytes.Buffer
	var secretError error
	if refusal {
		secretError = errors.New(patchChannelCanary)
	}
	f := newPatchChannelFixture(t, &diagnostics, secretError)
	t.Setenv("OBERTH_TEST_CHANNEL_DB", f.o.c.config.DatabaseFile)
	holds, err := f.native.Holds(t.Context(), recordedRunBinding(f.run))
	if err != nil || len(holds) != 1 {
		t.Fatal("composed hold missing", holds, err)
	}
	if err := f.service.Held(t.Context(), holds[0].HeldNotice); err != nil {
		t.Fatal(err)
	}
	capturePatchDiagnostics(t, root, &diagnostics)
	roots := []string{root, filepath.Dir(f.o.c.config.DatabaseFile), f.logDir}
	before := patchDiskFiles(t, roots)
	call, err := f.service.PrepareRunPatch(t.Context(), f.caller, apicontract.RunPatchArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	assertPatchReply(t, page, err, refusal)
	assertPatchChannel(t, "diagnostics", diagnostics.Bytes())
	for _, path := range roots {
		assertPatchDisk(t, path)
	}
	for path := range patchDiskFiles(t, roots) {
		if !before[path] {
			t.Errorf("patch read created disk archive/spool: %s", path)
		}
	}
	raw, err := os.ReadFile(f.o.c.config.DatabaseFile + "-wal")
	if err != nil {
		t.Fatal("live WAL missing", err)
	}
	assertPatchChannel(t, "WAL", raw)
	assertPatchViews(t, f)
	assertPatchBackup(t, f)
}

func assertPatchReply(t *testing.T, page apicontract.RunPatch, err error, refusal bool) {
	t.Helper()
	if refusal {
		if err == nil || page.Patch != "" || len(page.Files) != 0 {
			t.Fatal("secret refusal disclosed patch", page, err)
		}
		assertPatchChannel(t, "refusal", []byte(err.Error()))
	} else if err != nil || !strings.Contains(page.Patch, patchChannelCanary) || !page.Complete {
		t.Fatal("complete composed patch read", page, err)
	}
}

func patchDiskFiles(t *testing.T, roots []string) map[string]bool {
	t.Helper()
	files := map[string]bool{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				files[path] = true
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func capturePatchDiagnostics(t *testing.T, root string, diagnostics *bytes.Buffer) {
	t.Helper()
	file, err := os.Create(filepath.Join(root, "process-diagnostics"))
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr := os.Stdout, os.Stderr
	writer, flags := log.Writer(), log.Flags()
	logger := slog.Default()
	os.Stdout, os.Stderr = file, file
	slog.SetDefault(slog.New(slog.NewTextHandler(diagnostics, nil)))
	log.SetOutput(diagnostics)
	t.Cleanup(func() {
		os.Stdout, os.Stderr = stdout, stderr
		slog.SetDefault(logger)
		log.SetOutput(writer)
		log.SetFlags(flags)
		if err := file.Close(); err != nil {
			t.Error(err)
		}
	})
}

func assertPatchChannel(t *testing.T, channel string, raw []byte) {
	t.Helper()
	for _, needle := range []string{patchChannelCanary, patchChannelPath} {
		if bytes.Contains(raw, []byte(needle)) {
			t.Errorf("patch entered %s", channel)
		}
	}
}

func assertPatchDisk(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err == nil {
			assertPatchChannel(t, "disk/SQL/WAL/spool: "+path, raw)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertPatchViews(t *testing.T, f *patchChannelFixture) {
	t.Helper()
	get, err := f.service.PrepareRunGet(t.Context(), f.caller, apicontract.RunGetArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	record, err := get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	assertPatchChannel(t, "run status JSON", raw)
	var output bytes.Buffer
	if err := (application{out: &output}).render(raw, false, commonOptions{detail: true}); err != nil {
		t.Fatal(err)
	}
	assertPatchChannel(t, "status block", output.Bytes())
	events, err := f.o.c.store.Events(t.Context(), stateport.EventFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	assertPatchChannel(t, "events/notices", raw)
	audits, _, err := f.o.c.store.Audit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(audits)
	if err != nil {
		t.Fatal(err)
	}
	assertPatchChannel(t, "audit", raw)
}

func assertPatchBackup(t *testing.T, f *patchChannelFixture) {
	t.Helper()
	var archive bytes.Buffer
	_, err := f.o.c.store.Snapshot(t.Context(), stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema, WithHistory: true}, &archive)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(archive.Bytes()))
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		assertPatchChannel(t, "backup member "+header.Name, raw)
	}
}

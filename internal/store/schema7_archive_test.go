package store

import (
	"bytes"
	"os"
	"strconv"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestRecordedArchiveVerificationPreservesPriorSchemas(t *testing.T) {
	t.Parallel()
	for _, source := range []int{6, 7} {
		t.Run(strconv.Itoa(source), func(t *testing.T) {
			path, _ := migrationFixturePath(t, source)
			before, err := os.ReadFile(path)
			requireOK(t, err)
			options := backupOptions(&Store{options: testOptions()})
			options.Schema = source
			report, err := verifyDatabase(t.Context(), path, options)
			if err != nil {
				t.Fatalf("schema-%d archive refused: %v", source, err)
			}
			if report.Schema != source {
				t.Fatal("verification changed recorded schema", report.Schema, source)
			}
			for _, wrong := range []int{source - 1, Schema, Schema + 1} {
				options.Schema = wrong
				_, err := verifyDatabase(t.Context(), path, options)
				requireCode(t, err, publicerr.SchemaRefused)
			}
			after, err := os.ReadFile(path)
			requireOK(t, err)
			if !bytes.Equal(before, after) {
				t.Fatalf("schema-%d verification changed bytes", source)
			}
		})
	}
}

func TestRecordedSchema7ArchiveInspectionHonorsSchemaBound(t *testing.T) {
	t.Parallel()
	path, _ := migrationFixturePath(t, 7)
	options := backupOptions(&Store{options: testOptions()})
	options.Schema = 7
	backup, err := NewBackup(path)
	requireOK(t, err)
	var archive bytes.Buffer
	report, err := backup.Snapshot(t.Context(), options, &archive)
	requireOK(t, err)
	options.Schema = Schema
	got, err := backup.InspectRecorded(t.Context(), options, bytes.NewReader(archive.Bytes()))
	requireOK(t, err)
	if got != report || got.Schema != 7 {
		t.Fatal("inspection changed schema-7 archive evidence", got, report)
	}
	options.Schema = 6
	_, err = backup.InspectRecorded(t.Context(), options, bytes.NewReader(archive.Bytes()))
	requireCode(t, err, publicerr.SchemaRefused)
}

func TestRecordedArchiveVerificationRefusesUnsupportedSchemas(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	options := backupOptions(s)
	var archive bytes.Buffer
	report, err := s.Snapshot(t.Context(), options, &archive)
	requireOK(t, err)
	backup := backupForTest(t, s)
	got, err := backup.InspectRecorded(t.Context(), options, bytes.NewReader(archive.Bytes()))
	requireOK(t, err)
	if got != report || got.Schema != Schema {
		t.Fatal("inspection changed current archive evidence", got, report)
	}
	options.Schema = 7
	_, err = backup.InspectRecorded(t.Context(), options, bytes.NewReader(archive.Bytes()))
	requireCode(t, err, publicerr.SchemaRefused)
	for _, wrong := range []int{7, Schema + 1} {
		options.Schema = wrong
		_, err := verifyDatabase(t.Context(), s.path, options)
		requireCode(t, err, publicerr.SchemaRefused)
	}
	for _, unknown := range []int{5, Schema + 1} {
		_, err := currentSchema().layout(unknown)
		requireCode(t, err, publicerr.SchemaRefused)
	}
}

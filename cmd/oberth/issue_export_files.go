package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

// Stage only bounded issue files. Publish the first part last, after inspection
// and all later parts succeeded. Existing destinations are never replaced.
type issueFiles struct {
	stage          string
	writePart      func(string) error
	writeErr       error
	summary        issueExportSummary
	records        bytes.Buffer
	encoded, count int
}

func newIssueFiles(dir string) (*issueFiles, error) {
	stage, err := os.MkdirTemp(dir, ".oberth-issues-")
	if err != nil {
		return nil, exportFileError(err)
	}
	return &issueFiles{stage: stage}, nil
}

func exportFileError(err error) error {
	return publicerr.New(publicerr.InvalidInput, "Cannot write plaintext issue files.", "Choose a writable directory and new filenames for all parts.", err)
}

func (f *issueFiles) cleanup() {
	if f != nil {
		_ = os.RemoveAll(f.stage)
	}
}

// Reserve the count header, optional upstream mapping and RPC envelope. The
// import request JSON-encodes each line again as part of the JSONL string.
const issueEnvelopeBytes = 4096

func (f *issueFiles) add(v model.IssueImportRecord) error {
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(line) > apicontract.AdminBytes {
		return stateport.ImportProblem(stateport.ImportLineSize, f.count+2, v.ID, nil)
	}
	encoded, _ := json.Marshal(string(line))
	if f.encoded+len(encoded)+issueEnvelopeBytes > apicontract.RequestBytes {
		if err := f.flush(); err != nil {
			return err
		}
	}
	f.records.Write(line)
	f.records.WriteByte('\n')
	// The two outer quotes take the same space as the escaped newline.
	f.encoded += len(encoded)
	f.count++
	f.summary.Count++
	if v.VerifyLive {
		f.summary.ImportNotice = "Issues with verify_live require schema 36 or newer."
	}
	return nil
}

func (f *issueFiles) part(i int) string {
	return filepath.Join(f.stage, fmt.Sprintf("issues-%06d.jsonl", i))
}

func (f *issueFiles) flush() error {
	if f.count == 0 {
		return nil
	}
	var file bytes.Buffer
	if err := json.NewEncoder(&file).Encode(model.IssueImportHeader{Count: f.count}); err != nil {
		return err
	}
	file.Write(f.records.Bytes())
	if err := checkExportFile(file.String()); err != nil {
		return err
	}
	if f.writePart != nil {
		if err := f.writePart(file.String()); err != nil {
			return err
		}
	} else if err := client.WritePrivate(f.part(f.summary.Files+1), file.Bytes()); err != nil {
		return exportFileError(err)
	}
	f.summary.Files++
	f.records.Reset()
	f.encoded, f.count = 0, 0
	return nil
}

func issuePartPath(path string, i int) string {
	if i == 1 {
		return path
	}
	return fmt.Sprintf("%s.%06d.jsonl", path, i)
}

// A failed plaintext copy must not interrupt encryption of the database.
func (f *issueFiles) addToBackup(v model.IssueImportRecord) error {
	if f.writeErr == nil {
		f.writeErr = f.add(v)
	}
	return nil
}

func (f *issueFiles) publish(path string) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	if err := f.flush(); err != nil {
		return err
	}
	if f.summary.Files == 0 {
		return nil
	}
	for i := f.summary.Files; i > 0; i-- {
		if err := os.Link(f.part(i), issuePartPath(path, i)); err != nil {
			return exportFileError(errors.Join(err, f.rollback(path, i+1)))
		}
	}
	f.summary.First = path
	dir, err := os.Open(filepath.Dir(path))
	if err == nil {
		err = errors.Join(dir.Sync(), dir.Close())
	}
	if err != nil {
		return exportFileError(err)
	}
	return nil
}

func (f *issueFiles) rollback(path string, first int) error {
	var err error
	for i := first; i <= f.summary.Files; i++ {
		dest := issuePartPath(path, i)
		orig, e1 := os.Stat(f.part(i))
		linked, e2 := os.Lstat(dest)
		if e1 == nil && e2 == nil && os.SameFile(orig, linked) {
			err = errors.Join(err, os.Remove(dest))
		}
	}
	return err
}

// Validate the exact output with the same decoder, replay identity and issue
// budget as the receiving installation. A failure leaves every part private.
func checkExportFile(data string) error {
	_, err := decodeExportFile(data)
	return err
}

func decodeExportFile(data string) (stateport.IssueImport, error) {
	batch, err := service.DecodeIssueImport(apicontract.IssueImportArgs{JSONL: data})
	if err != nil {
		return batch, err
	}
	source, err := batch.Source()
	if err != nil {
		return batch, err
	}
	for i, record := range batch.Records {
		if err := model.CheckIssueBudget(record.Issue(source)); err != nil {
			return batch, stateport.ImportContext(err, batch.Line(i), record.ID)
		}
	}
	return batch, nil
}

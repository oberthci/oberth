package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (s installationSession) backup(ctx context.Context, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := s.prepareIssueExport(); err != nil {
		return err
	}
	defer s.issueFiles.cleanup()
	source, err := s.snapshotSource()
	if err != nil {
		return err
	}
	defer source.close()
	config := installer.BackupConfig{Source: source, Options: s.options, Recipient: s.profile.BackupRecipient, Path: s.request.text("out"), DryRun: s.request.enabled("dry-run")}
	config.Directory, config.Now = s.request.text("directory"), s.app.config.Time()
	config.AllowSharedDirectory = s.request.enabled("allow-shared-directory")
	config.Keep, _ = strconv.Atoi(s.request.text("keep"))
	var archive installer.Archive
	if config.DryRun || s.request.enabled("database-only") {
		archive, err = installer.Backup(ctx, config)
	} else {
		if err = s.openEngine(); err != nil {
			return err
		}
		defer s.engine.Credentials.Close()
		archive, err = s.engine.BackupInstallation(ctx, config)
	}
	return s.backupResult(out, archive, err)
}

func (s installationSession) backupResult(out io.Writer, archive installer.Archive, err error) error {
	var warning *publicerr.Error
	if err != nil {
		var problem *installer.Problem
		if !errors.As(err, &problem) || (problem.Code != "backup-directory-sync" && problem.Code != "backup-cleanup" && problem.Code != "backup-retention") {
			return err
		}
		warning = publicerr.Classify(installationFailure(err))
		s.app.failed(warning)
	}
	if err := s.publishIssueExport(archive.Path); err != nil {
		return err
	}
	var issues *issueExportSummary
	if s.issueFiles != nil {
		issues = &s.issueFiles.summary
	}
	if s.request.text("output") == "json" {
		return json.NewEncoder(out).Encode(struct {
			installer.Archive
			Warning *publicerr.Error    `json:"warning,omitempty"`
			Issues  *issueExportSummary `json:"plaintext_issues,omitempty"`
		}{archive, warning, issues})
	}
	return printBackupResult(out, archive, issues)
}

func printBackupResult(out io.Writer, archive installer.Archive, issues *issueExportSummary) error {
	if issues != nil {
		if _, err := fmt.Fprintf(out, "Plaintext issues: %d issues in %d files %s%s\n", issues.Count, issues.Files, issues.First, issues.notice()); err != nil {
			return err
		}
	}
	if archive.DryRun {
		_, err := fmt.Fprintln(out, "Planned backup: "+archive.Path)
		return err
	}
	if _, err := fmt.Fprintln(out, "Backup: "+archive.Path); err != nil {
		return err
	}
	for _, line := range []string{"SHA256: " + archive.SHA256, "Backup scope: " + archive.Report.BackupScope(), fmt.Sprintf("Database schema: %d", archive.Report.Schema), archive.StoreSnapshotHint, archive.LogHint} {
		if err := writeWrapped(out, line); err != nil {
			return err
		}
	}
	return nil
}

package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func exportIssues(s *flowSession, args []string) error {
	flags := flowFlags("issue export")
	if _, err := parseFlow(flags, args); err != nil {
		return err
	}
	path := *flagValue[string](flags, "out")
	upstream := *flagValue[string](flags, "upstream")
	if path == "" || flagProvided(flags, "upstream") && reponame.ValidateUpstreamName(upstream) != nil {
		return usageProblems{"Choose a new --out file and a valid upstream name."}
	}
	if err := s.connect(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Minute)
	defer cancel()
	files, err := newIssueFiles(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer files.cleanup()
	if err := s.readExport(ctx, files, upstream); err != nil {
		return err
	}
	if err = files.publish(path); err != nil {
		return err
	}
	s.last, err = json.Marshal(files.summary)
	if err != nil {
		return err
	}
	if files.summary.Count == 0 {
		return s.fact("No matching issues. No files written.")
	}
	return s.fact("Exported %d issues in %d plaintext files starting at %s.%s", files.summary.Count, files.summary.Files, path, files.summary.notice())
}

type issueExportSummary struct {
	Count        int    `json:"count"`
	Files        int    `json:"files"`
	First        string `json:"first,omitempty"`
	ImportNotice string `json:"import_notice,omitempty"`
}

func (v issueExportSummary) notice() string {
	if v.ImportNotice == "" {
		return ""
	}
	return "\n" + v.ImportNotice
}

func (s *installationSession) prepareIssueExport() error {
	if !s.request.enabled("export-issues") || s.request.enabled("dry-run") {
		return nil
	}
	parent := s.request.text("directory")
	if parent == "" {
		parent = filepath.Dir(s.request.text("out"))
	}
	files, err := newIssueFiles(parent)
	if err == nil {
		s.issueFiles = files
	}
	return err
}

func (s installationSession) attachIssueExport(inspector *store.Backup) {
	if s.issueFiles != nil {
		inspector.IssueExport = &store.IssueExport{Write: s.issueFiles.addToBackup}
	}
}

func (s installationSession) publishIssueExport(path string) error {
	if s.issueFiles == nil {
		return nil
	}
	if err := s.issueFiles.publish(path + ".issues.jsonl"); err != nil {
		problem := installationProblem("Backup written but issue export failed.", "Keep the archive and run oberth issue export --out <new-file>.")
		problem.Context = []string{"Backup: " + path}
		return problem
	}
	return nil
}

func checkScheduleOptions(r installationRequest) error {
	var conflict bool
	r.flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "profile", "detail", "print-schedule", "export-issues", "with-history":
		default:
			conflict = true
		}
	})
	if conflict {
		return installationProblem("Option does not apply to a schedule.", "Use --with-history or --export-issues for scope and edit other settings in the printed CronJob.")
	}
	return nil
}

func writeBackupSchedule(out io.Writer, r installationRequest, schedule string) error {
	var extra string
	if r.enabled("with-history") {
		extra += "                - --with-history\n"
	}
	if r.enabled("export-issues") {
		extra += "                - --export-issues\n                # Store plaintext issue files on the backup volume.\n"
	}
	if extra != "" {
		const marker = "                - --in-cluster\n"
		before, after, ok := strings.Cut(schedule, marker)
		if !ok {
			return installationProblem("Cannot set scheduled backup options.", "Check the backup CronJob template.")
		}
		schedule = before + marker + extra + after
	}
	_, err := io.WriteString(out, schedule)
	return err
}

func (s *flowSession) readExport(ctx context.Context, files *issueFiles, upstream string) error {
	return readIssueSnapshot(ctx, s.remote, files.stage, &store.IssueExport{Upstream: upstream, Write: files.add})
}

func readIssueSnapshot(ctx context.Context, remote *client.Client, stage string, export *store.IssueExport) error {
	inspector, err := store.NewBackup(filepath.Join(stage, "inspect.sqlite"))
	if err != nil {
		return err
	}
	inspector.IssueExport = export
	// The full snapshot carries native issue closure attribution in audit and events.
	source := installationSnapshot{remote: remote, inspector: inspector, requestMaxBytes: new(int64)}
	opts, err := liveInstallationState(ctx, remote)
	if err != nil {
		return err
	}
	opts.WithHistory = true
	opts.MaxBytes = stateport.HardMaxBytes
	if _, err = source.Snapshot(ctx, opts, io.Discard); err != nil {
		return err
	}
	return nil
}

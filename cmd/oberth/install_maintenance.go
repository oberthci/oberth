package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

type installationSnapshot struct {
	remote          *client.Client
	inspector       stateport.Backup
	previous        *client.Client
	connectPrevious func() (*client.Client, error)
	holdNotes       io.Writer
	holdProfile     string
	holdsUnread     bool
	// The producer enforces this bound; local inspection can accept its full hard limit.
	requestMaxBytes *int64
}

func (s *installationSnapshot) Snapshot(ctx context.Context, options stateport.Options, out io.Writer) (stateport.BackupReport, error) {
	limit := options.MaxBytes
	if s.requestMaxBytes != nil {
		limit = *s.requestMaxBytes
	}
	stream, err := s.remote.DatabaseBackup(ctx, limit, options.WithHistory)
	if s.connectPrevious != nil && err != nil && publicerr.Classify(err).Code() == publicerr.Forbidden {
		previous, previousErr := s.previousClient()
		if previousErr != nil {
			return stateport.BackupReport{}, previousErr
		}
		stream, err = previous.DatabaseBackup(ctx, limit, options.WithHistory)
	}
	if err != nil {
		return stateport.BackupReport{}, err
	}
	defer stream.Close()
	report, err := s.inspector.Inspect(ctx, options, io.TeeReader(stream, out))
	if err == nil {
		err = checkBackupScope(report, options, s.holdNotes)
	}
	return report, err
}

func (s *installationSnapshot) liveState(ctx context.Context) (stateport.Options, error) {
	options, err := liveInstallationState(ctx, s.remote)
	if s.connectPrevious != nil && err != nil && publicerr.Classify(err).Code() == publicerr.Forbidden {
		previous, previousErr := s.previousClient()
		if previousErr != nil {
			return options, previousErr
		}
		return liveInstallationState(ctx, previous)
	}
	return options, err
}

func (s *installationSnapshot) previousClient() (*client.Client, error) {
	if s.previous == nil {
		previous, err := s.connectPrevious()
		if err != nil {
			return nil, err
		}
		s.previous = previous
	}
	return s.previous, nil
}

func (s *installationSnapshot) close() {
	s.remote.Close()
	if s.previous != nil {
		s.previous.Close()
	}
}

// profileClient reads the named profile files on every connection.
func (s installationSession) profileClient(p installer.Profile) (*client.Client, error) {
	cfg := s.app.config
	cfg.Options = client.Options{URL: p.ServerURL, CAFile: p.CAFile, ClientCert: p.AdminCert, ClientKey: p.AdminKey}
	return client.New(cfg)
}

func (s installationSession) snapshotSource() (*installationSnapshot, error) {
	remote, err := s.profileClient(s.profile)
	if err != nil {
		return nil, err
	}
	dir, err := client.ProfileDir(s.app.base, s.name)
	if err != nil {
		remote.Close()
		return nil, err
	}
	inspector, err := store.NewBackup(filepath.Join(dir, "backup-inspection.sqlite"))
	if err != nil {
		remote.Close()
		return nil, err
	}
	return &installationSnapshot{remote: remote, inspector: inspector, requestMaxBytes: &s.requestMaxBytes, holdNotes: s.app.diagnostic}, nil
}

func (s installationSession) maintenance(source *installationSnapshot) installer.Maintenance {
	return installer.Maintenance{Engine: s.engine, Source: source,
		Options: s.options, AuthorityGrants: source.authorityGrants, LiveHolds: source.liveHolds,
		ReleaseFiles: func(ctx context.Context, version string) (fs.FS, error) {
			return installationReleaseFiles(ctx, s.request, version)
		}}
}

func installationStateOptions(r installationRequest) (stateport.Options, int64, error) {
	options := stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema}
	var limit int64
	if path := r.text("config"); path != "" {
		cfg, err := readConfig(path)
		if err != nil {
			return options, 0, err
		}
		options.Protocol = cfg.Protocol
		limit = cfg.Backup.MaxDatabaseBytes
	}
	r.flags.Visit(func(f *flag.Flag) {
		if f.Name == "max-database-bytes" {
			limit, _ = strconv.ParseInt(f.Value.String(), 10, 64)
		}
	})
	options.WithHistory = r.enabled("with-history")
	options.MaxBytes = limit
	// Consumers accept every archive the producer can make. A zero producer
	// request keeps the server setting while local inspection uses the ceiling.
	if r.name == "restore" || r.name == "backup verify" || limit == 0 && (r.name == "backup" || r.name == "upgrade") {
		options.MaxBytes = stateport.HardMaxBytes
	}
	return options, limit, options.Validate()
}

func installationRequestedLimit(r installationRequest) (int64, error) {
	_, limit, err := installationStateOptions(r)
	return limit, err
}

func (s installationSession) changeInstallation(ctx context.Context, in io.Reader, out io.Writer) error {
	release, err := installationRelease(ctx, s.request)
	if err != nil {
		return err
	}

	source, err := s.snapshotSource()
	if err != nil {
		return err
	}
	defer source.close()
	s.configureHoldSource(source, out)
	maintenance := s.maintenance(source)
	maintenance.LiveState = func(ctx context.Context) (stateport.Options, error) {
		options, err := source.liveState(ctx)
		if err != nil {
			return options, installationProblem("Cannot read the live database schema.", "Run oberth rollback --yes for a recorded same-schema rollback; otherwise recover service, then retry.")
		}
		options.MaxBytes = s.options.MaxBytes
		return options, nil
	}
	plan, err := maintenance.PlanUpgrade(ctx, release, s.choices, installer.UpgradeOptions{NoBackup: s.request.enabled("no-backup"), MaxDatabaseBytes: &s.requestMaxBytes, WithHistory: s.request.enabled("with-history")})
	if err != nil {
		return err
	}
	defer plan.Plan.Close()
	return s.applyUpgrade(ctx, plan, upgradeApplication{maintenance: maintenance, in: in, out: out})
}

type upgradeApplication struct {
	maintenance installer.Maintenance
	in          io.Reader
	out         io.Writer
}

func (s installationSession) applyUpgrade(ctx context.Context, plan *installer.UpgradePlan, apply upgradeApplication) error {
	approved, err := installationApproval(ctx, installationReview{request: s.request, plan: plan.Plan, detail: plan.Plan.Detail(), scanner: s.input}, apply.in, apply.out)
	if err != nil || approved == "" {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, installer.ReadinessTimeout+10*time.Minute)
	defer cancel()
	rolled := s.engine.WatchController(ctx)
	progress := func(phase installer.Phase) error {
		if strings.HasPrefix(string(phase), string(installer.Waiting)) {
			return writeWrapped(apply.out, string(phase))
		}
		return nil
	}
	result, err := apply.maintenance.Upgrade(ctx, plan, approved, progress)
	if err != nil {
		return err
	}
	// An upgrade issues a new administrator certificate file, so the audit uses the one it left.
	remote, err := s.profileClient(result.Profile)
	if err == nil {
		defer remote.Close()
	}
	s.recordLifecycle(ctx, remote, result.Upgrade, false)
	if err = showInstallation(apply.out, result); err != nil {
		return err
	}
	return controllerRestart(apply.out, rolled())
}

// controllerRestart says, once, that the apply rolled the workflow controller.
func controllerRestart(out io.Writer, rolled bool) error {
	if !rolled {
		return nil
	}
	return writeWrapped(out, installer.ControllerRestart)
}

func (s installationSession) rollback(ctx context.Context, out io.Writer) error {
	source, err := s.snapshotSource()
	if err != nil {
		return installer.NewProblem("rollback-stopped", err, fmt.Sprintf("Step: connect rollback client\nObject: installation profile %s\nCause: %s\nChanges: none; rollback writes have not started.", s.name, err))
	}
	defer source.close()
	s.configureHoldSource(source, out)
	maintenance := s.maintenance(source)
	maintenance.LiveState = source.liveState
	maintenance.LiveHolds = source.rollbackHolds
	maintenance.ForceDowngradeWithoutGrantCheck = s.request.enabled("force-downgrade-without-grant-check")
	warned := false
	maintenance.DowngradeWarning = func(message string) error {
		if warned {
			return nil
		}
		if _, err := fmt.Fprintln(out, message); err != nil {
			return err
		}
		warned = true
		return nil
	}
	finished := maintenance.RollbackFinished()
	rolled := s.engine.WatchController(ctx)
	if err = maintenance.Rollback(ctx); err != nil {
		return err
	}
	done, err := maintenance.RolledBack(ctx)
	if err != nil {
		return err
	}
	if finished {
		_, err = fmt.Fprintf(out, "Already rolled back to %s, revision %d.\n", done.To, done.Revision)
		return err
	}
	// Rollback keeps the profile's files, so the session's client still names them.
	s.recordLifecycle(ctx, source.remote, done, true)
	if _, err = fmt.Fprintf(out, "Rolled back to %s, revision %d.\n", done.To, done.Revision); err != nil {
		return err
	}
	return controllerRestart(out, rolled())
}

func liveInstallationState(ctx context.Context, remote *client.Client) (stateport.Options, error) {
	status, err := remote.InstallationState(ctx)
	if err != nil {
		return stateport.Options{}, err
	}
	options := stateport.Options{Protocol: status.Protocol, Schema: status.SchemaVersion}
	if options.Validate() != nil {
		return options, installationProblem("Live installation metadata is missing or invalid.", "Use an administrator profile and check oberth system status.")
	}
	return options, nil
}

func (s installationSession) reviewRollback(out io.Writer) error {
	lines, refusal := (installer.Maintenance{Engine: s.engine}).RollbackReview()
	for _, line := range lines {
		if _, err := fmt.Fprintln(out, safeDisplay(line)); err != nil {
			return err
		}
	}
	if refusal != nil {
		return refusal
	}
	if s.request.enabled("dry-run") {
		return nil
	}
	return installationProblem("Rollback requires explicit approval.", "Run oberth rollback --dry-run to review the record, then oberth rollback --yes to apply it.")
}

// A full response from an older server is safe, but must be named accurately.
// Content can be essential even when a lossless history backup was requested.
func checkBackupScope(report stateport.BackupReport, options stateport.Options, notes io.Writer) error {
	if !options.WithHistory && !report.Essential && notes != nil {
		_, err := fmt.Fprintln(notes, "server made a full backup; it does not know backup scopes")
		return err
	}
	return nil
}

func (s installationSession) configureHoldSource(source *installationSnapshot, out io.Writer) {
	source.holdNotes = out
	source.holdProfile = s.name
	if s.profile.BootstrapPending && s.profile.PreviousAdminKey != "" {
		source.connectPrevious = func() (*client.Client, error) {
			previous, err := s.engine.Credentials.PreviousAdministrator(s.app.config.Time())
			if err != nil {
				return nil, err
			}
			return s.profileClient(previous)
		}
	}
}

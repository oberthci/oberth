package service

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"io"
)

// Backup holds the single slot through the sink's close. The configured main
// Snapshotter owns the archive format; the service does not invent encryption.
func (s *Service) Backup(ctx context.Context, a actor.Actor, out io.WriteCloser, request apicontract.DatabaseBackupArgs) (report stateport.BackupReport, err error) {
	a, err = s.peopleAllow(ctx, a, "backup")
	if err != nil {
		return report, err
	}
	return s.backupSnapshot(ctx, a, out, request)
}

// CheckBackupAccount accepts only the live Kubernetes identity authenticated by
// the dedicated snapshot transport. It grants no other service operation.
func (s *Service) CheckBackupAccount(ctx context.Context, a actor.Actor) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.ctx.Err() != nil || s.c.People.BackupAccount == "" || a.Identity != s.c.People.BackupAccount || a.AuthMethod != "service-account" || a.Admin {
		return refuse(forbidden)
	}
	return nil
}

func (s *Service) BackupAccount(ctx context.Context, a actor.Actor, out io.WriteCloser, request apicontract.DatabaseBackupArgs) (stateport.BackupReport, error) {
	if err := s.CheckBackupAccount(ctx, a); err != nil {
		return stateport.BackupReport{}, err
	}
	return s.backupSnapshot(ctx, a, out, request)
}

func (s *Service) backupSnapshot(ctx context.Context, a actor.Actor, out io.WriteCloser, request apicontract.DatabaseBackupArgs) (report stateport.BackupReport, err error) {
	if out == nil {
		return report, bad("backup_sink")
	}
	if !s.backup.TryLock() {
		return report, refuse(backupRunning)
	}
	defer s.backup.Unlock()
	closed := false
	defer func() {
		if !closed {
			err = errors.Join(err, out.Close())
		}
	}()
	options := s.c.People.BackupOptions
	options.WithHistory = request.WithHistory
	if request.MaxDatabaseBytes != 0 {
		options.MaxBytes = request.MaxDatabaseBytes
	}
	if err = options.Validate(); err != nil {
		return report, err
	}
	if err = s.c.People.Admin.RecordAdministration(ctx, s.peopleAction(a, "administration", "", ""), model.AuditAction{Actor: a.Identity, Action: "backup.started", ResourceType: "installation"}); err != nil {
		return report, err
	}
	report, err = s.c.People.Backup.Snapshot(ctx, options, out)
	if err != nil {
		return report, err
	}
	closed = true
	if err = out.Close(); err != nil {
		return report, err
	}
	err = s.c.People.Admin.RecordAdministration(ctx, s.peopleAction(a, "administration", "", ""), model.AuditAction{Actor: a.Identity, Action: "backup.completed", ResourceType: "installation"})
	return report, err
}

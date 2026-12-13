package main

import (
	"errors"
	"os"
	"strings"

	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
)

type gitAdministrator struct {
	key     string
	pending bool
}

func (a application) administratorGitIdentity(dir string) (string, gitAdministrator, error) {
	credentials, err := installer.OpenConfigDir(dir)
	if err != nil {
		return "", gitAdministrator{}, err
	}
	defer func() { _ = credentials.Close() }()
	selected, pending, err := credentials.GitAdministrator(a.config.Time())
	return selected.AdminKey, gitAdministrator{key: selected.AdminKey, pending: pending}, err
}

func (a application) administratorGitProblem(err error, selected gitAdministrator, cfg gitssh.Config) error {
	var refusal *publicerr.Error
	if selected.key == "" || !errors.As(err, &refusal) {
		return err
	}
	if refusal.Reason() != gitssh.ReasonIdentityRefused {
		// Rotation can prune the selected file before the transport reads it.
		// Only local setup failures qualify; a submitted push keeps its outcome.
		if refusal.Reason() != "Git SSH configuration is invalid." && refusal.Reason() != gitssh.PushLocalRefusal {
			return err
		}
		if _, statErr := os.Stat(selected.key); !errors.Is(statErr, os.ErrNotExist) {
			return err
		}
	}
	_, current, profileErr := a.profileGitIdentity(cfg.Scratch)
	if profileErr != nil || current.key == "" {
		return err
	}
	verb := "Fetch"
	if strings.HasPrefix(cfg.Command, "git-receive-pack ") {
		verb = "Push"
	}
	reason, remedy := "Upgrade changed the administrator key.", verb+" again with the current profile."
	if current.pending {
		reason, remedy = "Administrator upgrade has not completed.", "Complete the upgrade, then "+strings.ToLower(verb)+" again."
	} else if current.key == selected.key {
		return err
	}
	return publicerr.New(publicerr.Unavailable, reason, remedy, nil)
}

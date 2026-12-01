package service

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

const reasonSecretAbsent = "Secret value is absent."

func (s *Service) secretPresence(ctx context.Context, g stateport.GrantChange) ([]apicontract.Check, error) {
	accounts, err := s.secretAccounts(g)
	if err != nil {
		return nil, bad("grant")
	}
	if s.c.People.SecretWriter == nil {
		return nil, secretPresenceRefusal()
	}
	var checks []apicontract.Check
	for _, account := range accounts {
		present, err := s.c.People.SecretWriter.Present(ctx, account, g.Path)
		if err != nil {
			return nil, secretPresenceRefusal()
		}
		state := "absent"
		if present {
			state = "present"
		}
		checks = append(checks, apicontract.Check{Name: account, State: state})
	}
	return checks, nil
}

func secretPresenceRefusal() *publicerr.Error {
	return publicerr.New(publicerr.Unavailable, "Secret presence check failed.", "Run oberth secretstore check, then repeat oberth access list.", nil)
}

// A saved approval stays successful when its follow-up presence check fails.
func (s *Service) grantPresence(ctx context.Context, g stateport.GrantChange, out *apicontract.Grant) {
	checks, err := s.secretPresence(ctx, g)
	lines := []string{out.Warning}
	if err != nil {
		problem := secretPresenceRefusal()
		lines = append(lines, problem.Reason(), problem.Remedy())
	} else {
		out.Presence = checks
		for _, check := range checks {
			if check.State == "absent" {
				lines = append(lines, reasonSecretAbsent, "Account: "+check.Name)
			}
		}
		if len(lines) > 1 {
			command := publicerr.SecretPutCommand(publicerr.Grant{Repo: g.Repository, File: g.File, Step: g.Step, Path: g.Path, DefaultBranchOnly: g.DefaultBranchOnly})
			lines = append(lines, publicerr.AdministratorLine(command))
		}
	}
	out.Warning = strings.TrimSpace(strings.Join(lines, "\n"))
}

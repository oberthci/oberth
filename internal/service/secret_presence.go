package service

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

const reasonSecretAbsent = "Secret value is absent."

// A failed account check is a fact about that account, never a page failure.
func (s *Service) secretPresence(ctx context.Context, g stateport.GrantChange) []apicontract.Check {
	accounts, err := s.secretAccounts(g)
	if err != nil {
		return []apicontract.Check{{State: "unknown", Reason: "Invalid grant account."}}
	}
	var checks []apicontract.Check
	for _, account := range accounts {
		check := apicontract.Check{Name: account, State: "unknown", Reason: secretPresenceRefusal().Reason()}
		if s.c.People.SecretWriter != nil {
			present, err := s.c.People.SecretWriter.Present(ctx, account, g.Path)
			if err == nil {
				check.State, check.Reason = "missing", ""
				if present {
					check.State = "present"
				}
			}
		}
		checks = append(checks, check)
	}
	return checks
}

func secretPresenceRefusal() *publicerr.Error {
	return publicerr.New(publicerr.Unavailable, "Secret presence check failed.", "Repeat oberth access list; if still unknown, ask the installation administrator to inspect store access.", nil)
}

// A saved approval stays successful when its follow-up presence check fails.
func (s *Service) grantPresence(ctx context.Context, g stateport.GrantChange, out *apicontract.Grant) {
	checks := s.secretPresence(ctx, g)
	out.Presence = checks
	lines := []string{out.Warning}
	missing := false
	for _, check := range checks {
		switch check.State {
		case "unknown":
			problem := secretPresenceRefusal()
			lines = append(lines, check.Reason, "Account: "+check.Name, problem.Remedy())
		case "missing":
			missing = true
			lines = append(lines, reasonSecretAbsent, "Account: "+check.Name)
		}
	}
	if missing {
		command := publicerr.SecretPutCommand(publicerr.Grant{Repo: g.Repository, File: g.File, Step: g.Step, Path: g.Path, DefaultBranchOnly: g.DefaultBranchOnly})
		lines = append(lines, publicerr.AdministratorLine(command))
	}
	out.Warning = strings.TrimSpace(strings.Join(lines, "\n"))
}

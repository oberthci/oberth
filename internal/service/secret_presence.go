package service

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

const reasonSecretAbsent = "Secret value is absent."
const reasonGrantAccountInvalid = "Grant account is invalid."

// A failed account check is a fact about that account, never a page failure.
func (s *Service) secretPresence(ctx context.Context, g stateport.GrantChange) []apicontract.Check {
	accounts, err := s.secretAccounts(g)
	if err != nil {
		return []apicontract.Check{{Name: grantID(g), State: "unknown", Reason: reasonGrantAccountInvalid, Owner: publicerr.OwnerOperator}}
	}
	var checks []apicontract.Check
	for _, account := range accounts {
		check := apicontract.Check{Name: account, State: "unknown", Reason: secretPresenceRefusal(publicerr.OwnerOperator).Reason(), Owner: publicerr.OwnerOperator}
		if s.c.People.SecretWriter != nil {
			present, err := s.c.People.SecretWriter.Present(ctx, account, g.Path)
			if err == nil {
				check.State, check.Reason, check.Owner = "missing", "", ""
				if present {
					check.State = "present"
				}
			} else {
				check.Owner = publicerr.Dependency("Secret presence", err).Owner()
			}
		}
		checks = append(checks, check)
	}
	return checks
}

func secretPresenceRefusal(owner publicerr.Owner) *publicerr.Error {
	return publicerr.New(publicerr.Unavailable, "Secret presence check failed.", publicerr.OwnerRemedy(owner), nil).WithOwner(owner)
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
			problem := secretPresenceRefusal(check.Owner)
			remedy := problem.Remedy()
			label := "Account: "
			if check.Reason == reasonGrantAccountInvalid {
				grant := publicerr.Grant{Repo: g.Repository, File: g.File, Step: g.Step, Path: g.Path, DefaultBranchOnly: g.DefaultBranchOnly}
				label = "Grant: "
				remedy = "Run " + publicerr.AccessRevokeIDCommand(g.Repository, grantID(g)) + "; correct the grant selectors, then run " + publicerr.AccessAllowCommand("", grant) + "."
			}
			lines = append(lines, check.Reason, label+check.Name, remedy)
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

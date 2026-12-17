package service

import (
	"errors"
	"fmt"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
)

// These Git reads and object writes precede the promotion record and never
// publish a ref. Their native cause belongs in the operator log only.
func (s *Service) promotionGitFailure(repo, sha, stage string, err error) error {
	var outage *gitport.UnavailableError
	if !errors.As(err, &outage) {
		return err
	}
	side, label := "server", "Server"
	remedy := "Safe to call promote again; ask the operator to check the server Git cache if it fails again."
	if outage.Op == "forge" {
		side, label = "forge", "Forge"
		remedy = "Safe to call promote again after the operator restores forge access."
	}
	operation := outage.Command
	if operation == "" {
		operation = stage
	}
	if outage.Op == "refresh" {
		operation = "refresh"
	}
	s.c.OnError(fmt.Errorf("promote repo=%q source=%q step=%q operation=%q side=%s cache_operation=%q before record: cause=%q", repo, sha, stage, operation, side, outage.Op, fmt.Sprint(outage.Cause)))
	code := publicerr.Unavailable
	failure := " failed"
	if outage.DeniedKey != "" {
		code = publicerr.Forbidden
		failure = " denied the key"
	}
	problem := publicerr.New(code, label+" Git "+operation+failure+"; no promotion recorded.", remedy, nil)
	problem.Context = []string{"Repository: " + repo, "Source commit: " + sha, "Step: " + stage}
	if outage.DeniedKey != "" {
		problem.Context = append(problem.Context, "Public key fingerprint: "+outage.DeniedKey)
	}
	return problem
}

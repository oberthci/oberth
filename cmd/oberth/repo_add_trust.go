package main

import (
	"errors"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func repoAddTrustFailure(err error, address, known string, input apicontract.RepoAddArgs) error {
	var problem *publicerr.Error
	if !errors.As(err, &problem) || problem.ID != forgeTrustID {
		return err
	}
	keyFlag := ""
	if input.DedicatedKey {
		keyFlag = " --dedicated-key"
	}
	problem.Context = append(problem.Context, "Retry: "+publicerr.RepoAddTrustCommand(address, known, input.Upstream, false)+keyFlag, "Changed key only: "+publicerr.RepoAddTrustCommand(address, known, input.Upstream, true)+keyFlag)
	return err
}

func shellArgument(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

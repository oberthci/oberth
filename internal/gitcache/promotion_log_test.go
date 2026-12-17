package gitcache

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
)

func TestForgeDiagnosticOwnerKeepsOrdinaryLoggingAndSafeFacts(t *testing.T) {
	for _, owned := range []bool{false, true} {
		var cacheLogs, promotionLogs []string
		c := &Cache{config: Config{Log: func(_, detail string) { cacheLogs = append(cacheLogs, detail) }}}
		remote := &Remote{repository: "origin/team/widget"}
		if owned {
			owner := gitport.PromotionFailure{Repository: remote.repository, Source: strings.Repeat("a", 40), Stage: "policy read"}
			owner.Report = func(err *gitport.UnavailableError) {
				promotionLogs = append(promotionLogs, owner.Diagnostic(err).Error())
			}
			remote.promotionFailure = &owner
		}
		detail := &nativeDetail{}
		_, _ = detail.Write([]byte("permission denied; https://fixture-user:credential-SENTINEL@forge.example/repo; token=token-SENTINEL"))
		_ = c.commandFailure(command{remote: remote, args: []string{"fetch", "argument-SENTINEL"}}, detail, errors.New("fixture transport failed"))
		if len(cacheLogs)+len(promotionLogs) != 1 || owned != (len(promotionLogs) == 1) {
			t.Fatal("failure lost its owner or ordinary cache logging changed")
		}
		line := strings.Join(append(cacheLogs, promotionLogs...), "")
		if strings.Contains(line, "SENTINEL") || !strings.Contains(line, "permission denied") || !strings.Contains(line, "fetch") {
			t.Fatal("diagnostic copied credentials/arguments or lost safe native facts")
		}
	}
}

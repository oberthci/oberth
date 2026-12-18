package gitcache

import (
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/gitssh"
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

func TestNativeFailureCauseNamesShimReasons(t *testing.T) {
	for _, reason := range []string{gitssh.ReasonUnanswered, gitssh.ReasonLost, gitssh.ReasonTransport, gitssh.ReasonEnded, gitssh.ReasonRefused, gitssh.ReasonIdentityRefused, gitssh.ReasonNoPin, gitssh.HostKeyMismatchReason} {
		t.Run(reason, func(t *testing.T) {
			detail := &nativeDetail{}
			_, _ = detail.Write([]byte(reason + "\nfatal: Could not read from remote repository. https://user:credential-SENTINEL@forge.example/repo"))
			var logs []string
			c := &Cache{config: Config{Log: func(_, detail string) { logs = append(logs, detail) }}}
			err := c.commandFailure(command{remote: &Remote{repository: "origin/team/widget"}, args: []string{"fetch"}}, detail, errors.New("fixture transport failed"))
			var outage *gitport.UnavailableError
			if !errors.As(err, &outage) {
				t.Fatal("shim failure lost outage", err)
			}
			want := strings.TrimSuffix(strings.ToLower(reason), ".")
			if got := outage.NativeFailureCause(); got != want || len(logs) != 1 || !strings.HasSuffix(logs[0], "cause="+want) {
				t.Fatalf("shim cause lost or leaked: %q, logs %q", got, logs)
			}
		})
	}
}

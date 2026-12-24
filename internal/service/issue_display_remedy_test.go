package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestIssueLockDisplayRefusalNamesCLIFlags(t *testing.T) {
	p := people(t)
	v := createTask(t, p, "origin", "display validation")
	for _, operation := range []string{"claim", "release", "takeover", "update"} {
		t.Run(operation, func(t *testing.T) {
			c := workerCaller()
			c.AgentVendor = "invalid"
			var err error
			if operation == "update" {
				_, err = p.f.s.PrepareIssueUpdate(t.Context(), c, apicontract.IssueUpdateArgs{ID: v.ID, Vendor: "invalid"})
			} else {
				_, err = p.f.s.PrepareIssueLock(t.Context(), c, apicontract.IssueLockArgs{ID: v.ID, Release: operation == "release", Takeover: operation == "takeover"})
			}
			requireCode(t, err, publicerr.InvalidInput)
			message := err.Error()
			for _, flag := range []string{"--account", "--vendor", "--host"} {
				if !strings.Contains(message, flag) {
					t.Errorf("refusal lacks %s: %v", flag, err)
				}
			}
		})
	}
}

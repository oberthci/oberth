package api

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runtimeconfig"
)

func TestLongPollQuotaSharesIdentityAcrossCredentials(t *testing.T) {
	s := &Server{config: Config{Capacity: &runtimeconfig.Capacity{ConcurrentRuns: 4}}, reservations: reservations{counts: map[string]int{}}}
	caller := apicontract.Caller{}
	caller.Actor.Identity = "uplink"
	var releases []func()
	defer func() {
		for _, release := range releases {
			release()
		}
	}()
	for range 64 {
		release, err := s.reserveCall(caller, apicontract.Metadata{LongPoll: true})
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	caller.CredentialID = "rotated"
	if _, err := s.reserveCall(caller, apicontract.Metadata{LongPoll: true}); err == nil {
		t.Fatal("credential rotation bypassed identity quota")
	}
	if release, err := s.reserveCall(caller, apicontract.Metadata{}); err != nil {
		t.Fatal(err)
	} else {
		release()
	}
	caller.Actor.Identity = "another"
	if release, err := s.reserveCall(caller, apicontract.Metadata{LongPoll: true}); err != nil {
		t.Fatal("another identity lost its slot", err)
	} else {
		release()
	}
}

func TestAgentBudgetMessagesStayShort(t *testing.T) {
	for _, key := range []string{"capacity", "waitIdentity", "waitInstallation", "nativeIdentity", "nativeInstallation"} {
		m := messages()[key]
		if err := publicerr.CheckMessage(m.reason, 40); err != nil {
			t.Error(key, err)
		}
		if err := publicerr.CheckMessage(m.remedy, 120); err != nil {
			t.Error(key, err)
		}
	}
}

func TestSharedPoolRemediesPointToIndependentIdentities(t *testing.T) {
	for _, key := range []string{"waitInstallation", "nativeInstallation"} {
		remedy := messages()[key].remedy
		if !strings.Contains(remedy, "each agent its own uplink identity") || strings.Contains(remedy, "--source-concurrent-runs") {
			t.Fatal("shared pool remedy lacks an effective action", key, remedy)
		}
	}
}

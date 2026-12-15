package api

import (
	"testing"
	"time"
)

func TestIssueSessionOverflowReferencesStayStableAndScoped(t *testing.T) {
	for _, global := range []bool{false, true} {
		t.Run(map[bool]string{false: "credential", true: "installation"}[global], func(t *testing.T) {
			now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			p := agentPresence{started: now, now: func() time.Time { return now }}
			c := presenceCaller("holder", "origin")
			first := capacitySessionRequest("first-bridge-0001")
			p.testSession(t, first, c, now)
			p.fillSessionCapacity(t, global, first, c)
			request := capacitySessionRequest("overflow-bridge-0001")
			ref := p.testSession(t, request, c, now)
			if ref == "" || p.Ended(ref) == nil {
				t.Fatal("overflow reference became live")
			}
			if again := p.testSession(t, request, c, now); again != ref {
				t.Fatal("one watch session received a new retention bucket on its next request")
			}
			other := p.testSession(t, capacitySessionRequest("overflow-bridge-0002"), c, now)
			if other == ref {
				t.Fatal("different sessions shared an overflow retention bucket")
			}
			c.CredentialID = "another-credential"
			if other := p.testSession(t, request, c, now); other == ref {
				t.Fatal("different credentials shared an overflow retention bucket")
			}
		})
	}
}

package gitcache

import (
	"strings"
	"testing"
)

func TestDeletionOnlyHookUsesSameRunlessRuleForBothActors(t *testing.T) {
	for _, operator := range []bool{false, true} {
		t.Run(map[bool]string{false: "agent", true: "operator"}[operator], func(t *testing.T) {
			t.Setenv("GIT_PUSH_OPTION_COUNT", "0")
			t.Setenv("OBERTH_RECEIVE_GATE", "") // Any CI admission attempt must fail.
			r := Reservation{State: "reserved", AlwaysRun: operator, AllowDefault: operator, Event: ReceiveEvent{ID: strings.Repeat("ab", 16), Actor: "worker", Fingerprint: "key", Repository: "origin/team/widget", Admission: ReleaseAdmission{DefaultBranch: "refs/heads/main", SHA: strings.Repeat("a", 40)}}}
			input := strings.Repeat("a", 40) + " " + strings.Repeat("0", 40) + " refs/heads/topic\n"
			if err := receiveHook(t.Context(), strings.NewReader(input), t.TempDir(), &r); err != nil {
				t.Fatal("ordinary branch deletion incorrectly required CI admission", err)
			}
			if r.State != "ready" || len(r.Event.Updates) != 1 || r.Event.Updates[0].NewSHA != "" {
				t.Fatal("deletion did not retain its receipt-only update", r)
			}
		})
	}
}

func TestDeletionHookKeepsProtectedAndForeignRefsRefused(t *testing.T) {
	for _, operator := range []bool{false, true} {
		for _, ref := range []string{"refs/heads/main", "refs/heads/release/stable", "refs/tags/v1.2.3", "refs/oberth/keep/foreign"} {
			t.Run(map[bool]string{false: "agent", true: "operator"}[operator]+"/"+ref, func(t *testing.T) {
				t.Setenv("GIT_PUSH_OPTION_COUNT", "0")
				r := Reservation{State: "reserved", AlwaysRun: operator, AllowDefault: operator, ReservedBranches: []string{"release/*"}, Event: ReceiveEvent{ID: strings.Repeat("ab", 16), Admission: ReleaseAdmission{DefaultBranch: "refs/heads/main"}}}
				input := strings.Repeat("a", 40) + " " + strings.Repeat("0", 40) + " " + ref + "\n"
				if err := receiveHook(t.Context(), strings.NewReader(input), t.TempDir(), &r); err == nil || r.State != "reserved" {
					t.Fatal("protected deletion was accepted", ref, err)
				}
			})
		}
	}
}

func TestDeletionRunOptionRefusalIsRoleIndependent(t *testing.T) {
	for _, operator := range []bool{false, true} {
		t.Run(map[bool]string{false: "agent", true: "operator"}[operator], func(t *testing.T) {
			record := Reservation{AlwaysRun: operator, Event: ReceiveEvent{Options: PushOptions{Run: true}, Updates: []RefUpdate{{Ref: "refs/heads/topic", OldSHA: strings.Repeat("a", 40)}}}}
			source, err := (&Cache{}).receiveSource(t.Context(), t.TempDir(), record, "")
			if source != nil || err == nil || !strings.Contains(err.Error(), "Push the deletion again without -o oberth.run=1.") {
				t.Fatal("explicit deletion run option lost shared refusal", source, err)
			}
		})
	}
}

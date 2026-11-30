package model

import "testing"

func TestAssistPatchChainRefusesInvalidBranches(t *testing.T) {
	for name, cycles := range map[string][]AssistCycle{
		"fork": {{BeforeDigest: "a", AfterDigest: "b"}, {BeforeDigest: "a", AfterDigest: "c"}},
		"gap":  {{BeforeDigest: "a", AfterDigest: "b"}, {BeforeDigest: "c", AfterDigest: "d"}},
		"loop": {{BeforeDigest: "a", AfterDigest: "b"}, {BeforeDigest: "b", AfterDigest: "a"}},
		"self": {{BeforeDigest: "a", AfterDigest: "a"}},
	} {
		t.Run(name, func(t *testing.T) {
			for i := range cycles {
				cycles[i].Patch = AssistPatch{State: "sealed", Version: int64(i + 1), Digest: "patch"}
			}
			if p := CurrentAssistPatch(cycles); p.State != "blocked" || p.Digest != "" {
				t.Fatal("unverified chain has readable head", p)
			}
		})
	}
}

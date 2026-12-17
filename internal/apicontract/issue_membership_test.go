package apicontract

import (
	"encoding/json"
	"testing"
)

func TestIssueMembershipReplacementPresence(t *testing.T) {
	for _, test := range []struct {
		ids  []int64
		want string
	}{{nil, `{"id":1}`}, {[]int64{}, `{"milestones":[],"id":1}`}, {[]int64{2, 3}, `{"milestones":[2,3],"id":1}`}} {
		raw, err := json.Marshal(IssueUpdateArgs{ID: 1, Milestones: test.ids})
		if err != nil || string(raw) != test.want {
			t.Fatal(string(raw), err)
		}
	}
}

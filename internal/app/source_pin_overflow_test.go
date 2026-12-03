package app_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

// A refused overflow preserves admission, using the same policy validator
// the administrator command supplies to the real grant transaction.
func TestReviewSourcePinOverflowCannotBreakExistingAdmission(t *testing.T) {
	producers := []string{}
	for i := 0; i < workflowpolicy.MaxSourceProducers; i++ {
		producers = append(producers, fmt.Sprintf("origin/team/source%d", i))
	}
	bootstrap := workflowpolicy.SourcePolicy{request().Repository: producers}
	raw, err := json.Marshal(bootstrap)
	if err != nil {
		t.Fatal(err)
	}
	f := pinFixture(t, string(raw), producers[0])
	s := f.new(t)
	if _, err = s.Admit(t.Context(), request(), f.source); err != nil {
		t.Fatal("baseline admission", err)
	}
	before, err := f.runs.Grants(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	g := stateport.GrantChange{Kind: stateport.GrantSourcePin, Repository: request().Repository, Path: "origin/team/source64"}
	_, err = f.runs.ChangeGrant(t.Context(), stateport.Action{Actor: "operator"}, g, func(next stateport.AuthoritySnapshot) error {
		_, err := service.EffectiveSourcePolicy(bootstrap, next, nil)
		return err
	})
	if err == nil {
		t.Fatal("overflow accepted before admission")
	}
	after, err := f.runs.Grants(t.Context(), nil)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("overflow changed durable policy", after, err)
	}
	if _, err = s.Admit(t.Context(), request(), f.source); err != nil {
		t.Fatal("rejected overflow broke existing admission", err)
	}
	if _, err = s.Check(t.Context(), request()); err != nil {
		t.Fatal("rejected overflow broke existing check", err)
	}
}

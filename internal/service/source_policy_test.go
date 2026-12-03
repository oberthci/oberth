package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

// The next allow must refuse before saving an effective policy that would
// disable the preceding 64 allowed producers.
func TestReviewSourcePinCommandRejectsOverflow(t *testing.T) {
	p := people(t)
	for i := 0; i <= workflowpolicy.MaxSourceProducers; i++ {
		q := apicontract.AccessAllowArgs{Kind: "source-pin", Repo: repository, Producer: fmt.Sprintf("origin/team/source%d", i)}
		call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), q)
		grant, err := execute(t.Context(), call, err)
		if i < workflowpolicy.MaxSourceProducers {
			if err != nil || grant.Status != "approved" {
				t.Fatalf("baseline allow %d: %+v %v", i, grant, err)
			}
		} else if err == nil {
			t.Fatalf("65th producer must be rejected before committing unusable policy, got %+v", grant)
		}
	}
}

func TestSourcePinPolicyLimitsIncludeBootstrapAndRollBack(t *testing.T) {
	for _, kind := range []string{"producers", "consumers", "bytes"} {
		t.Run(kind, func(t *testing.T) {
			p := people(t)
			policy, producer := sourcePolicyBoundary(t, kind)
			raw, err := json.Marshal(policy)
			if err != nil {
				t.Fatal(err)
			}
			p.f.c.People.SourcePolicy = raw
			p.f.restart(t)
			after := assertRefusedSourcePinRollback(t, p, producer)
			effective, err := service.EffectiveSourcePolicy(policy, after, nil)
			if err != nil || !reflect.DeepEqual(effective, policy) {
				t.Fatal("refusal damaged the existing policy", err)
			}
		})
	}
}

func assertRefusedSourcePinRollback(t *testing.T, p *peopleFixture, producer string) stateport.AuthoritySnapshot {
	t.Helper()
	before, err := p.state.Grants(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, head, err := p.state.Audit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	published := p.publish.Snapshot.Clone()
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), apicontract.AccessAllowArgs{Kind: "source-pin", Repo: repository, Producer: producer})
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.InvalidInput)
	after, err := p.state.Grants(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, next, err := p.state.Audit(t.Context(), 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) || head != next || !reflect.DeepEqual(published, p.publish.Snapshot.Clone()) {
		t.Fatal("refused source pin changed grant, revision, audit or publication")
	}
	return after
}

func sourcePolicyBoundary(t *testing.T, kind string) (workflowpolicy.SourcePolicy, string) {
	t.Helper()
	policy := workflowpolicy.SourcePolicy{}
	producer := "origin/team/extra"
	switch kind {
	case "producers":
		for i := 0; i < workflowpolicy.MaxSourceProducers; i++ {
			policy[repository] = append(policy[repository], fmt.Sprintf("origin/team/source%d", i))
		}
	case "consumers":
		for i := 0; i < workflowpolicy.MaxSourceConsumers; i++ {
			policy[fmt.Sprintf("origin/team/consumer%d", i)] = []string{producer}
		}
	case "bytes":
		policy, producer = sourceByteBoundary(t)
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = workflowpolicy.ParseSourcePolicy(raw); err != nil {
		t.Fatal("invalid boundary fixture", err)
	}
	raw, err = json.Marshal(sourcePolicyWithPin(policy, repository, producer))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = workflowpolicy.ParseSourcePolicy(raw); err == nil {
		t.Fatal("fixture is not at policy boundary")
	}
	return policy, producer
}

func sourceByteBoundary(t *testing.T) (workflowpolicy.SourcePolicy, string) {
	t.Helper()
	policy := workflowpolicy.SourcePolicy{}
	producer := strings.Repeat("a", 53) + "/" + strings.Repeat("b", 128) + "/" + strings.Repeat("c", 128)
	for i := 0; i < 4; i++ {
		policy[fmt.Sprintf("origin/team/consumer%d", i)] = []string{}
	}
	policy[repository] = []string{}
	for i := 0; ; i++ {
		candidate := sourcePolicyWithPin(policy, repository, producer)
		raw, err := json.Marshal(candidate)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > workflowpolicy.MaxSourcePolicyBytes {
			break
		}
		key := fmt.Sprintf("origin/team/consumer%d", i/workflowpolicy.MaxSourceProducers)
		policy[key] = append(policy[key], producer[:len(producer)-3]+fmt.Sprintf("%03d", i))
	}
	return policy, producer
}

func sourcePolicyWithPin(policy workflowpolicy.SourcePolicy, consumer, producer string) workflowpolicy.SourcePolicy {
	candidate := workflowpolicy.SourcePolicy{}
	for c, p := range policy {
		candidate[c] = append([]string{}, p...)
	}
	candidate[consumer] = append(candidate[consumer], producer)
	return candidate
}

// Publication intentionally permits overlapping applies. The durable writer,
// shared by both Service instances, must decide the last available policy slot.
type concurrentSourcePublication struct{}

func (concurrentSourcePublication) Publish(ctx context.Context, _ string, apply func(context.Context) (stateport.AuthoritySnapshot, error)) (error, error) {
	_, err := apply(ctx)
	return nil, err
}

func TestConcurrentSourcePinAllowsShareTheLastSlot(t *testing.T) {
	p := people(t)
	policy, _ := sourcePolicyBoundary(t, "producers")
	policy[repository] = policy[repository][:workflowpolicy.MaxSourceProducers-1]
	raw, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	p.f.c.People.SourcePolicy = raw
	p.f.c.People.Publication = concurrentSourcePublication{}
	results := concurrentSourceAllows(t, p)
	approved := 0
	for _, err := range results {
		if err == nil {
			approved++
		} else {
			requireCode(t, err, publicerr.InvalidInput)
		}
	}
	if approved != 1 {
		t.Fatalf("concurrent allows committed %d producers into one remaining slot", approved)
	}
	snapshot, err := p.state.Grants(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	effective, err := service.EffectiveSourcePolicy(policy, snapshot, nil)
	if err != nil || len(snapshot.Grants) != 1 || snapshot.Revision != 1 || len(effective[repository]) != workflowpolicy.MaxSourceProducers {
		t.Fatal("concurrent allows damaged effective policy", snapshot, err)
	}
	audits, err := p.state.AdministrativeAudit(t.Context(), nil, stateport.AdministrativeFilter{Action: "authority.changed", Limit: 20})
	if err != nil || len(audits) != 1 {
		t.Fatal("rejected concurrent allows left audit effects", audits, err)
	}
}

func TestSourcePinLimitPermitsRepeatedAllowAndRevokedReplacement(t *testing.T) {
	p := people(t)
	policy, extra := sourcePolicyBoundary(t, "producers")
	raw, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	p.f.c.People.SourcePolicy = raw
	p.f.restart(t)
	original := policy[repository][0]
	allow := func(producer string) {
		t.Helper()
		call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), apicontract.AccessAllowArgs{Kind: "source-pin", Repo: repository, Producer: producer})
		grant, err := execute(t.Context(), call, err)
		if err != nil || grant.Status != "approved" {
			t.Fatal("valid boundary allow refused", grant, err)
		}
	}
	allow(original)
	revoke, err := p.f.s.PrepareAccessRevoke(t.Context(), adminCaller(), apicontract.AccessRevokeArgs{Kind: "source-pin", Repo: repository, Producer: original})
	if _, err = execute(t.Context(), revoke, err); err != nil {
		t.Fatal("boundary revoke refused", err)
	}
	allow(extra)
	snapshot, err := p.state.Grants(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	effective, err := service.EffectiveSourcePolicy(policy, snapshot, nil)
	if err != nil || effective.Allows(repository, original) || !effective.Allows(repository, extra) || len(effective[repository]) != workflowpolicy.MaxSourceProducers {
		t.Fatal("revoked bootstrap pair did not release its slot", effective, err)
	}
}

func concurrentSourceAllows(t *testing.T, p *peopleFixture) []error {
	t.Helper()
	var err error
	const commands = 8
	calls := make([]apicontract.Call[apicontract.Grant], commands)
	for i := range commands {
		// Separate Services rule out an instance-local check-then-write lock.
		p.f.restart(t)
		calls[i], err = p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), apicontract.AccessAllowArgs{Kind: "source-pin", Repo: repository, Producer: fmt.Sprintf("origin/team/extra%d", i)})
		if err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	results := make(chan error, commands)
	for _, call := range calls {
		go func() { <-start; _, err := call(t.Context()); results <- err }()
	}
	close(start)
	outcomes := make([]error, commands)
	for i := range outcomes {
		outcomes[i] = <-results
	}
	return outcomes
}

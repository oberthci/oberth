package service

import (
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

// EffectiveSourcePolicy overlays durable decisions on installer policy. A
// revocation shadows its bootstrap pair. Admission scopes its read; mutations
// validate the complete resulting policy before committing.
func EffectiveSourcePolicy(bootstrap workflowpolicy.SourcePolicy, snapshot stateport.AuthoritySnapshot, scope []string) (workflowpolicy.SourcePolicy, error) {
	policy := workflowpolicy.SourcePolicy{}
	for consumer, producers := range bootstrap {
		if scope == nil || slices.Contains(scope, consumer) {
			policy[consumer] = slices.Clone(producers)
		}
	}
	for _, g := range snapshot.Grants {
		if g.Kind != stateport.GrantSourcePin || scope != nil && !slices.Contains(scope, g.Repository) {
			continue
		}
		producers := slices.DeleteFunc(policy[g.Repository], func(p string) bool { return p == g.Path })
		if !g.Revoke && !g.Dismiss {
			producers = append(producers, g.Path)
		}
		if len(producers) == 0 {
			delete(policy, g.Repository)
		} else {
			policy[g.Repository] = producers
		}
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		return nil, err
	}
	return workflowpolicy.ParseSourcePolicy(raw)
}

func (s *Service) validateSourcePolicy(snapshot stateport.AuthoritySnapshot) error {
	if _, err := EffectiveSourcePolicy(s.sourcePolicy, snapshot, nil); err != nil {
		return publicerr.New(publicerr.InvalidInput, "Source pin policy exceeds its limits.", "Revoke a source pin before adding another.", err)
	}
	return nil
}

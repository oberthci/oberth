package publicerr

import (
	"k8s.io/apimachinery/pkg/api/resource"
	"strings"
)

// Quota decodes the API's measured request and complete quota, not its free text.
// A request that fits the quota can succeed unchanged after other users finish.
func Quota(message string) (name string, owner Owner, ok bool) {
	_, rest, ok := strings.Cut(message, "is forbidden: exceeded quota: ")
	if !ok {
		return "", "", false
	}
	owner = OwnerOperator
	name, requested, found := strings.Cut(rest, ", requested: ")
	if !NativeName(name) {
		name = ""
	}
	if !found {
		return name, owner, true
	}
	request, usage, found := strings.Cut(requested, ", used: ")
	if !found {
		return name, owner, true
	}
	_, limited, found := strings.Cut(usage, ", limited: ")
	if !found {
		return name, owner, true
	}
	requests, limits := quotaQuantities(request), quotaQuantities(limited)
	if len(requests) == 0 || len(limits) == 0 {
		return name, owner, true
	}
	for key, quantity := range requests {
		limit, present := limits[key]
		if !present {
			return name, OwnerOperator, true
		}
		if quantity.Cmp(limit) > 0 {
			return name, OwnerAuthor, true
		}
	}
	return name, OwnerInfrastructure, true
}

func quotaQuantities(text string) map[string]resource.Quantity {
	values := map[string]resource.Quantity{}
	for _, entry := range strings.Split(text, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(entry), "=")
		quantity, err := resource.ParseQuantity(value)
		if !ok || err != nil || quantity.Sign() < 0 {
			return nil
		}
		values[key] = quantity
	}
	return values
}

// QuotaRemedy separates impossible requests from releasable competing usage.
func QuotaRemedy(owner Owner) string {
	switch owner {
	case OwnerAuthor:
		return "Lower the workflow's requests to fit this quota or ask the operator to change it."
	case OwnerInfrastructure:
		return "The request fits the quota; another run can succeed after competing usage is released."
	default:
		return "Ask the operator to check this quota before starting a new run."
	}
}

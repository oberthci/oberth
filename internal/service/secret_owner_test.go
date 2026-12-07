package service

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestPartialRevocationAndPresenceRetainFailureOwner(t *testing.T) {
	for _, owner := range []publicerr.Owner{publicerr.OwnerAuthor, publicerr.OwnerOperator, publicerr.OwnerInfrastructure, publicerr.OwnerInvariant} {
		source := publicerr.New(publicerr.Unavailable, "Secret delivery did not finish", "Inspect its recorded state.", nil).WithOwner(owner)
		for _, p := range []*publicerr.Error{publicerr.Classify(secretDeleteRefusal("store", source)), secretPresenceRefusal(owner)} {
			if p.Owner() != owner || p.Retryable() != (owner == publicerr.OwnerInfrastructure) {
				t.Fatal("secret failure lost its producing owner", p)
			}
		}
	}
}

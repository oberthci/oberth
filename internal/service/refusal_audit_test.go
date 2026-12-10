package service

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestMissingServiceRequiresOperatorRepair(t *testing.T) {
	p := refuse(unavailable)
	if p.Remedy() != "Ask the operator to restore the required service before repeating this operation." || p.Code() != publicerr.Unavailable {
		t.Fatal("missing dependency offers an unchanged retry", p)
	}
}

package service

import "testing"

func TestDelegationReviewMissingAuditFailsClosed(t *testing.T) {
	s := &Service{}
	if err := s.auditDelegation(t.Context(), delegationUse{}, nil); err == nil {
		t.Fatal("missing audit port authorized a delegated effect")
	}
}

package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestSecretRestoreChecksLiveAccountsBeforeWriting(t *testing.T) {
	p := people(t)
	q := secretTarget()
	approveSecret(t, p, q)
	f := attachRevokeStore(t, p)
	writes := 0
	f.beforeWrite = func() { writes++ }
	for _, tc := range []struct {
		scope                apicontract.SecretScope
		unavailable, success bool
	}{
		{apicontract.SecretScope{Tier: "release"}, false, false},
		{apicontract.SecretScope{Tier: "ci", DefaultBranchOnly: true}, false, false},
		{apicontract.SecretScope{Tier: "ci"}, true, false},
		{apicontract.SecretScope{Tier: "ci"}, false, true},
		{apicontract.SecretScope{Tier: "ci"}, false, false},
	} {
		f.unreachable = tc.unavailable
		ctx := apicontract.WithSecretValue(t.Context(), []byte("test value"))
		ctx = apicontract.WithRestoreScope(ctx, tc.scope)
		call, err := p.f.s.PrepareSecretPut(ctx, adminCaller(), q)
		before := writes
		_, err = execute(t.Context(), call, err)
		if tc.success != (err == nil) || !tc.success && before != writes {
			t.Fatal("unsafe restore", tc, writes, err)
		}
	}
	if writes != 2 {
		t.Fatal("restore did not write both principals exactly once", writes)
	}
}

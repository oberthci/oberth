package argojob_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/nativebinding"
)

func TestRepairTimeHooksUseServerAssistWindows(t *testing.T) {
	executor := newTestExecutor(t, argojob.Config{})
	for _, p := range []nativebinding.Preparation{
		{Assist: true},
		{Assist: true, HoldNoticeTTL: 90 * time.Second, HoldTTL: 12 * time.Minute},
		{Assist: false, HoldNoticeTTL: time.Minute, HoldTTL: time.Minute},
		{Assist: true, Release: true},
	} {
		hooks := executor.Hooks(p)
		notice, assist := p.HoldNoticeTTL, p.HoldTTL
		if notice == 0 {
			notice = admissioncontract.DefaultHoldNoticeTTL
		}
		if assist == 0 {
			assist = admissioncontract.DefaultHoldTTL
		}
		if !p.Assist || p.Release {
			notice, assist = 0, 0
		}
		if hooks.HoldNoticeTTL != notice || hooks.HoldTTL != assist {
			t.Fatal(p, hooks.HoldNoticeTTL, hooks.HoldTTL)
		}
	}
}

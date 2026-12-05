package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeLogMetaUsesNativeDisclosurePolicy(t *testing.T) {
	t.Parallel()
	for _, diagnostic := range []*stepmodel.NativeDiagnostic{nil, {Source: "pod", Cause: "image"}, {Source: "foreign-SENTINEL", Cause: "image"}} {
		step := stepmodel.RunStep{DisplayReason: "opaque-SENTINEL", Detail: "opaque-SENTINEL", Diagnostic: diagnostic}
		meta := logcontract.Meta{Follow: true, Tail: true, NextByteOffset: 7, ReturnedLines: 3}
		got := service.NativeLogMeta(step, meta)
		if strings.Contains(got.Detail, "SENTINEL") || got.Reason != "" || got.Follow || !got.Tail || got.NextByteOffset != 7 || got.ReturnedLines != 3 {
			t.Fatal("native log metadata crossed disclosure boundary or lost read metadata", got)
		}
		if diagnostic != nil && diagnostic.Source == "pod" {
			if !strings.Contains(got.Detail, "container image") {
				t.Fatal("allowlisted native explanation lost", got)
			}
		} else if got.Detail != "native detail restricted" {
			t.Fatal("opaque native metadata was not explicitly withheld", got)
		}
	}
}

func TestResourceWaitPublicReasonAndWholeSchedulerDetail(t *testing.T) {
	const scheduler = "0/1 nodes are available: 1 Insufficient cpu. preemption: not eligible due to preemptionPolicy=Never."
	for _, reason := range []string{"needs 3.0 CPU; 1.2 free", "needs 4 GiB memory; 2 GiB free", "not enough CPU on any node", "not enough memory on any node"} {
		step := stepmodel.RunStep{DisplayReason: reason, Detail: scheduler, Diagnostic: &stepmodel.NativeDiagnostic{Cause: "node", Source: "pod", Constraints: []string{"cpu"}}}
		got := service.NativeLogMeta(step, logcontract.Meta{})
		if got.Reason != reason || !strings.Contains(got.Detail, scheduler) {
			t.Fatalf("resource diagnosis lost: %+v", got)
		}
		step.Detail += " other-tenant-SENTINEL"
		got = service.NativeLogMeta(step, logcontract.Meta{})
		if strings.Contains(got.Detail, "SENTINEL") {
			t.Fatal("opaque scheduler suffix disclosed", got)
		}
	}
}

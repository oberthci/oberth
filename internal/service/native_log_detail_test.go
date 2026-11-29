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

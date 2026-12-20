package apicontract_test

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"reflect"
	"strings"
	"testing"
)

func TestResumePatchAdvertisesEncodedRequestLimit(t *testing.T) {
	f, _ := reflect.TypeFor[apicontract.RunResumeArgs]().FieldByName("Patch")
	description := f.Tag.Get("desc")
	if !strings.Contains(description, "1 MiB JSON-RPC request") || !strings.Contains(description, "escaping") || strings.Contains(description, "4 MiB") {
		t.Fatal("patch limit must describe the entire encoded public request", description)
	}
}

func TestResumeDescriptionAcceptsPatchOnExecHold(t *testing.T) {
	for _, d := range apicontract.Definitions(apicontract.Bindings{}) {
		if d.Name == "run_resume" {
			if !strings.Contains(d.Description, "A live hold with delivered source accepts a source patch.") {
				t.Fatal(d.Description)
			}
			return
		}
	}
	t.Fatal("run_resume definition missing")
}

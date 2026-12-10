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

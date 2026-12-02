package apicontract_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestResumeNoteDeclaresPublicStepLogVisibility(t *testing.T) {
	for _, a := range apicontract.Arguments(reflect.TypeFor[apicontract.RunResumeArgs]()) {
		if a.Name != "note" {
			continue
		}
		desc := a.Field.Tag.Get("desc")
		if a.Sensitive || !strings.Contains(desc, "step log for all repository readers") {
			t.Fatal("resume note conceals public log visibility", a.Sensitive, desc)
		}
		return
	}
	t.Fatal("resume note declaration missing")
}

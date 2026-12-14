package apicontract_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestAfterTaskDescriptionNamesServerTaskID(t *testing.T) {
	field, _ := reflect.TypeFor[apicontract.RunWaitArgs]().FieldByName("AfterTask")
	description := field.Tag.Get("desc")
	for _, phrase := range []string{"continue notices", "server taskId", "26", "background ID", "same run/owner"} {
		if !strings.Contains(description, phrase) {
			t.Fatalf("after_task description omits %q: %s", phrase, description)
		}
	}
}

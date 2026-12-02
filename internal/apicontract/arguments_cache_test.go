package apicontract_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestLiveInputReusesArgumentMetadata(t *testing.T) {
	input := apicontract.EventsWaitArgs{}
	value := reflect.ValueOf(&input).Elem()
	apicontract.ApplyDefaults(value)
	apicontract.InputTimeout(value, time.Second)
	allocations := testing.AllocsPerRun(100, func() {
		input = apicontract.EventsWaitArgs{}
		apicontract.ApplyDefaults(value)
		if duration := apicontract.InputTimeout(value, 2*time.Second); duration != 2*time.Second {
			t.Fatal("cached declaration lost defaults or timeout clamping", input, duration)
		}
	})
	if allocations != 0 {
		t.Fatal("live input rebuilds argument declaration metadata", allocations)
	}
}

func TestArgumentsDetachCachedIndexes(t *testing.T) {
	typ := reflect.TypeFor[apicontract.EventsWaitArgs]()
	first := apicontract.Arguments(typ)
	other := apicontract.Arguments(typ)
	if &first[0].Field.Index[0] == &other[0].Field.Index[0] {
		t.Fatal("argument caller mutated declaration metadata: indexes alias")
	}
	original := first[0].Field.Index[0]
	first[0].Field.Index[0] = 1000
	first[0].Name = "changed"
	second := apicontract.Arguments(typ)
	if second[0].Field.Index[0] != original || second[0].Name == "changed" {
		t.Fatal("argument caller mutated declaration metadata", second)
	}
	for _, field := range first {
		field.Field.Index[0] = 1000
	}
	input := apicontract.EventsWaitArgs{}
	value := reflect.ValueOf(&input).Elem()
	apicontract.ApplyDefaults(value)
	if duration := apicontract.InputTimeout(value, time.Second); duration != time.Second {
		t.Fatal("timeout caller mutated declaration metadata", duration)
	}
}

package api

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"reflect"
)

func TestNextFormDropsInvalidCallWithoutProse(t *testing.T) {
	registry := &Registry{entries: map[string]Tool{"run_get": {meta: apicontract.Metadata{Access: apicontract.Read, InputBytes: apicontract.RequestBytes}, inputType: reflect.TypeFor[apicontract.RunGetArgs]()}}}
	server := Server{config: Config{Registry: registry}}
	caller := apicontract.Caller{Actor: actor.Actor{Admin: true}}
	raw, err := server.projectNext(json.RawMessage(`{"remedy":{"name":"run_get","arguments":{"id":42}}}`), caller)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["remedy"] != nil {
		t.Fatal("invalid call survived without authored prose", string(raw))
	}
}

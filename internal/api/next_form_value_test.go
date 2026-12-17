package api

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestNextFormKeepsNonCallValues(t *testing.T) {
	server := Server{config: Config{Registry: &Registry{}}}
	for _, key := range []string{"next", "remedy", "first_command", "next_command"} {
		for _, value := range []string{
			`1`, `"authored text"`, `null`, `[]`, `{}`, `{"name":"run_list"}`, `{"arguments":{}}`,
			`{"next":{"name":"run_list","arguments":{}}}`,
		} {
			t.Run(key+"/"+value, func(t *testing.T) {
				data := json.RawMessage(`{"` + key + `":` + value + `}`)
				got, err := server.projectNext(data, apicontract.Caller{})
				if err != nil || !bytes.Equal(got, data) {
					t.Fatal("non-call value became advice", string(data), string(got), err)
				}
			})
		}
	}
}

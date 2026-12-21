package main

import (
	"encoding/json"
	"reflect"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func runListNextCommand(cursor string, input json.RawMessage) (string, error) {
	command := "oberth run list --before " + publicerr.ShellWord(cursor)
	if len(input) == 0 {
		return command, nil
	}
	var args map[string]json.RawMessage
	if err := json.Unmarshal(input, &args); err != nil {
		return "", err
	}
	for _, field := range argumentFields(reflect.TypeFor[apicontract.RunListArgs]()) {
		raw := args[field.name]
		if len(raw) == 0 || field.name == "before" || field.name == "after" {
			continue
		}
		values := []string{string(raw)}
		switch {
		case field.repeatRepository():
			if err := json.Unmarshal(raw, &values); err != nil {
				return "", err
			}
		case argumentType(field).Kind() == reflect.String:
			if err := json.Unmarshal(raw, &values[0]); err != nil {
				return "", err
			}
		}
		for _, value := range values {
			command += " --" + field.flag + "=" + publicerr.ShellWord(value)
		}
	}
	return command, nil
}

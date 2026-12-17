package main

import (
	"os"
	"strings"
	"testing"
)

func TestAdviceCallShapeIsShared(t *testing.T) {
	for _, path := range []string{"../../internal/api/next_form.go", "../../cmd/oberth/hold_remedy.go"} {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(source), "stepmodel.IsNextCall(") {
			t.Fatal("consumer duplicates the call shape rule", path)
		}
	}
}

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHoldExecPipedStdin(t *testing.T) {
	row, _, _ := findCommand(commands(), []string{"run", "hold", "exec"})
	for _, size := range []int{0, 65536, 65537} {
		data, problems := toolArgs(t.Context(), row, []string{"--id", "12345678", "--argv", `["cat"]`, "--stdin"}, strings.NewReader(strings.Repeat("x", size)), nil)
		if size > 65536 {
			if len(problems) != 1 || !strings.Contains(problems[0], "65536 bytes") {
				t.Fatal("missing named bound", problems)
			}
			continue
		}
		var q struct {
			Stdin string `json:"stdin"`
		}
		if len(problems) != 0 || json.Unmarshal(data, &q) != nil || len(q.Stdin) != size {
			t.Fatal("piped input lost", size, problems, string(data[:min(200, len(data))]))
		}
	}
}

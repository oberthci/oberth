package gitcache

import (
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestUnsupportedServerPlatformNamesLinux(t *testing.T) {
	problem := publicerr.Classify(refuse("process platform"))
	if problem.Reason() != "Git server requires Linux" || problem.Remedy() != "Run the server on Linux; the CLI also supports macOS." {
		t.Fatal("unsupported server platform gave source-input advice", problem)
	}
}

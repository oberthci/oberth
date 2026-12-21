package assistpatch

import (
	"github.com/oberthci/oberth/internal/publicerr"
	"strconv"
	"strings"
)

// Keep source edits consistent with the frozen admission, including commit fixes.
func oberthPath(path string) error {
	if path != ".oberth" && !strings.HasPrefix(path, ".oberth/") {
		return nil
	}
	e := publicerr.Classify(Refuse("patch includes .oberth files"))
	e.Detail = "First refused path: " + strings.ReplaceAll(strconv.Quote(path), ":", `\x3a`) + "."
	return e
}

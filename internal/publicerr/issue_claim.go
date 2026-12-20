package publicerr

import (
	"fmt"
	"strconv"
)

// IssueClaimLine owns the bounded receipt copy and its next command.
func IssueClaimLine(id int64, reason string) string {
	path := ""
	switch reason {
	case "closed":
		path = "issue reopen"
		reason = fmt.Sprintf("#%d %s", id, reason)
	case "in review", "waiting":
		path = "issue update"
	case "branch differs", "branch merged", "issue full; not claimed":
		path = "issue get"
	default:
		return fmt.Sprintf("#%d %s", id, reason)
	}
	command := newLine(path).word(strconv.FormatInt(id, 10))
	if path == "issue update" {
		command.flag("work-status", "")
	}
	if reason == "branch merged" {
		reason += "; use a new fix branch"
	}
	if reason == "issue full; not claimed" {
		reason += "; shorten text"
	}
	return reason + "; " + command.String()
}

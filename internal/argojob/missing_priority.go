package argojob

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"regexp"
	"strings"
)

var missingPriorityForm = regexp.MustCompile(`^(?:no PriorityClass with name ([a-z0-9.-]+) was found|(?i:priorityclass(?:es)?(?:\.scheduling\.k8s\.io)?) "([a-z0-9.-]+)" not found)$`)

func nameMissingPriority(d diagnosis, message string) diagnosis {
	_, body, ok := strings.Cut(message, " is forbidden: ")
	if !ok {
		return d
	}
	match := missingPriorityForm.FindStringSubmatch(body)
	if match == nil {
		return d
	}
	fact := &stepmodel.NativeDiagnostic{Source: "node", Cause: "missing_priority_class", ResourceName: match[1] + match[2]}
	if reason, detail, valid := stepmodel.MissingPriority(fact); valid {
		d.reason, d.detail, d.fact = reason, detail, fact
		d.class = stepmodel.FailureAuthor
	}
	return d
}

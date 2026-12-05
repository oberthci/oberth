package service

import "regexp"

// Only resource-only scheduler messages have no tenant/node identifiers. Keep
// those whole; mixed placement diagnostics still use the finite public catalogue.
func schedulerResourceMessage(message string) bool {
	if len(message) > 16<<10 {
		return false
	}
	const resource = `[0-9]+ Insufficient (?:cpu|memory)`
	const shortage = `0/[0-9]+ nodes are available: ` + resource + `(?:, ` + resource + `)*\.`
	const preemption = `(?: preemption: (?:not eligible due to preemptionPolicy=Never\.|0/[0-9]+ nodes are available: [0-9]+ No preemption victims found for incoming pod\.))?`
	ok, _ := regexp.MatchString(`^`+shortage+preemption+`$`, message)
	return ok
}

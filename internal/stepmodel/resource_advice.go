package stepmodel

// ResourceRequestAdvice shares the YAML remedy for measured use and scheduling.
func ResourceRequestAdvice(cpu, memory bool) string {
	requests := "CPU request"
	if cpu && memory {
		requests = "CPU and memory requests"
	} else if memory {
		requests = "memory request"
	} else if !cpu {
		return ""
	}
	return "Lower the " + requests + " in YAML to typical use if appropriate."
}

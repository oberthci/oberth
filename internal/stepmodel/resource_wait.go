package stepmodel

import "strings"

// ResourceWait accepts bounded resource summaries, never native message text.
func ResourceWait(reason string) bool {
	if reason == "not enough CPU on any node" || reason == "not enough memory on any node" {
		return true
	}
	if len(reason) > 40 || !strings.HasPrefix(reason, "needs ") {
		return false
	}
	fields := strings.Split(reason, " ")
	switch len(fields) {
	case 5:
		return cpuWaitFields(fields)
	case 7:
		return memoryWaitFields(fields)
	}
	return false
}

func cpuWaitFields(fields []string) bool {
	return fields[0] == "needs" && fields[2] == "CPU;" && fields[4] == "free" && resourceNumber(fields[1]) && resourceNumber(fields[3])
}

func memoryWaitFields(fields []string) bool {
	return fields[0] == "needs" && fields[2] == "GiB" && fields[3] == "memory;" && fields[5] == "GiB" && fields[6] == "free" && resourceNumber(fields[1]) && resourceNumber(fields[4])
}

func resourceNumber(value string) bool {
	if value == "" || value[0] == '.' || value[len(value)-1] == '.' {
		return false
	}
	dots := 0
	for _, r := range value {
		if r == '.' {
			dots++
			continue
		}
		if r < '0' || r > '9' {
			return false
		}
	}
	return dots <= 1
}

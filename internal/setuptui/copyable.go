package setuptui

import "strings"

// CopyableLines separates a labelled path, key, address or command from prose.
// A nil result leaves prose wrapping to the caller.
func CopyableLines(text string) []string {
	label, value, labelled := strings.Cut(text, ": ")
	if !labelled || containsCommand(label) {
		labelled = false
		value = text
	}
	if !copyValue(value) {
		if containsCommand(text) {
			return []string{text}
		}
		return nil
	}
	if labelled {
		return []string{label + ":", value}
	}
	return []string{value}
}

func copyValue(value string) bool {
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return false
	}
	word := fields[0]
	if strings.Contains(word, "/") || len(fields) == 1 && strings.ContainsAny(strings.TrimRight(word, ".,;!?"), ".:") {
		return true
	}
	prefix, _, _ := strings.Cut(word, "-")
	switch prefix {
	case "ssh", "ecdsa", "sk":
		return true
	}
	return commandStart(fields) || strings.HasPrefix(word, "SHA256:")
}

// Commands embedded in remedies must stay whole, including their arguments.
func containsCommand(text string) bool {
	fields := strings.Fields(text)
	for i := range fields {
		if commandStart(fields[i:]) {
			return true
		}
	}
	return false
}

func commandStart(fields []string) bool {
	if len(fields) < 2 || fields[1] == "/" {
		return false
	}
	switch fields[0] {
	case "oberth", "git", "kubectl", "helm":
		return true
	}
	return false
}
